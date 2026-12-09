package whatsapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const apiBase = "https://graph.facebook.com/v21.0"

// ErrCodeOutsideWindow is Meta's error code for a free-form message sent to
// someone who has not messaged the business in the last 24 hours. Such
// messages must be sent as an approved template instead.
const ErrCodeOutsideWindow = 131047

// Client sends messages via the Meta WhatsApp Business Cloud API.
type Client struct {
	phoneNumberID     string
	accessToken       string
	businessAccountID string
	http              *http.Client
}

func NewClient(phoneNumberID, accessToken string) *Client {
	return &Client{
		phoneNumberID: phoneNumberID,
		accessToken:   accessToken,
		http:          &http.Client{Timeout: 10 * time.Second},
	}
}

// WithBusinessAccount sets the WABA ID used to list message templates.
func (c *Client) WithBusinessAccount(wabaID string) *Client {
	c.businessAccountID = strings.TrimSpace(wabaID)
	return c
}

// Enabled returns false when the credentials are not configured, so callers
// can skip the send gracefully in environments without WA credentials.
func (c *Client) Enabled() bool {
	return c.phoneNumberID != "" && c.accessToken != ""
}

// APIError is a non-2xx response from the Cloud API.
type APIError struct {
	Status int
	Code   int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("whatsapp API %d (code %d): %s", e.Status, e.Code, e.Body)
}

// IsOutsideWindow reports whether err is Meta's "outside the 24-hour customer
// service window" error.
func IsOutsideWindow(err error) bool {
	apiErr, ok := err.(*APIError)
	return ok && apiErr.Code == ErrCodeOutsideWindow
}

type sendTextReq struct {
	MessagingProduct string   `json:"messaging_product"`
	To               string   `json:"to"`
	Type             string   `json:"type"`
	Text             textBody `json:"text"`
}

type textBody struct {
	PreviewURL bool   `json:"preview_url"`
	Body       string `json:"body"`
}

type sendTemplateReq struct {
	MessagingProduct string       `json:"messaging_product"`
	To               string       `json:"to"`
	Type             string       `json:"type"`
	Template         templateBody `json:"template"`
}

type templateBody struct {
	Name       string              `json:"name"`
	Language   templateLanguage    `json:"language"`
	Components []templateComponent `json:"components,omitempty"`
}

type templateLanguage struct {
	Code string `json:"code"`
}

type templateComponent struct {
	Type       string              `json:"type"`
	Parameters []templateParameter `json:"parameters"`
}

type templateParameter struct {
	Type          string    `json:"type"`
	ParameterName string    `json:"parameter_name,omitempty"` // required for named-variable templates ({{city}} etc.)
	Text          string    `json:"text,omitempty"`
	Image         *mediaRef `json:"image,omitempty"`
}

// BodyParam is a template body parameter. Set Name to the template variable's
// name for templates that use named variables (e.g. "city" for {{city}});
// leave it empty for positional templates ({{1}}, {{2}}, …).
type BodyParam struct {
	Name string
	Text string
}

// mediaRef points at a header image: either a public https link or the ID of
// media already uploaded to WhatsApp.
type mediaRef struct {
	ID   string `json:"id,omitempty"`
	Link string `json:"link,omitempty"`
}

type sendResp struct {
	Messages []struct {
		ID string `json:"id"`
	} `json:"messages"`
}

type errResp struct {
	Error struct {
		Code int `json:"code"`
	} `json:"error"`
}

// SendImage sends an image message with an optional caption to `to` (E.164 without '+').
// imageURL must be a publicly accessible https URL.
func (c *Client) SendImage(to, imageURL, caption string) error {
	type imageBody struct {
		Link    string `json:"link"`
		Caption string `json:"caption,omitempty"`
	}
	type sendImageReq struct {
		MessagingProduct string    `json:"messaging_product"`
		To               string    `json:"to"`
		Type             string    `json:"type"`
		Image            imageBody `json:"image"`
	}
	_, err := c.post(sendImageReq{
		MessagingProduct: "whatsapp",
		To:               to,
		Type:             "image",
		Image:            imageBody{Link: imageURL, Caption: caption},
	})
	return err
}

// SendText sends a plain text message to `to` (E.164 without '+').
func (c *Client) SendText(to, body string) error {
	_, err := c.SendTextWithID(to, body)
	return err
}

// SendTextWithID sends a plain text message and returns Meta's message ID,
// which the relay stores so swipe-replies can be routed back.
func (c *Client) SendTextWithID(to, body string) (string, error) {
	return c.post(sendTextReq{
		MessagingProduct: "whatsapp",
		To:               to,
		Type:             "text",
		Text:             textBody{Body: body},
	})
}

// SendTemplate sends an approved template with positional body parameters
// ({{1}}, {{2}}, ...) and returns Meta's message ID. Templates are the only
// way to message someone outside the 24-hour service window.
func (c *Client) SendTemplate(to, name, lang string, bodyParams ...string) (string, error) {
	params := make([]templateParameter, 0, len(bodyParams))
	for _, p := range bodyParams {
		params = append(params, templateParameter{Type: "text", Text: templateSafe(p)})
	}
	tpl := templateBody{Name: name, Language: templateLanguage{Code: lang}}
	if len(params) > 0 {
		tpl.Components = []templateComponent{{Type: "body", Parameters: params}}
	}
	return c.post(sendTemplateReq{
		MessagingProduct: "whatsapp",
		To:               to,
		Type:             "template",
		Template:         tpl,
	})
}

// SendTemplateWithImage sends an approved template that has an IMAGE header.
// headerImage is a public https URL or a WhatsApp media ID (all digits); when
// it is empty this behaves exactly like SendTemplate.
func (c *Client) SendTemplateWithImage(to, name, lang, headerImage string, bodyParams ...string) (string, error) {
	headerImage = strings.TrimSpace(headerImage)
	if headerImage == "" {
		return c.SendTemplate(to, name, lang, bodyParams...)
	}
	img := &mediaRef{Link: headerImage}
	if isAllDigits(headerImage) {
		img = &mediaRef{ID: headerImage}
	}
	tpl := templateBody{
		Name:     name,
		Language: templateLanguage{Code: lang},
		Components: []templateComponent{{
			Type:       "header",
			Parameters: []templateParameter{{Type: "image", Image: img}},
		}},
	}
	if len(bodyParams) > 0 {
		params := make([]templateParameter, 0, len(bodyParams))
		for _, p := range bodyParams {
			params = append(params, templateParameter{Type: "text", Text: templateSafe(p)})
		}
		tpl.Components = append(tpl.Components, templateComponent{Type: "body", Parameters: params})
	}
	return c.post(sendTemplateReq{
		MessagingProduct: "whatsapp",
		To:               to,
		Type:             "template",
		Template:         tpl,
	})
}

// SendTemplateWithImageNamed sends an approved template that may have an IMAGE
// header and body parameters with optional variable names. Use this instead of
// SendTemplateWithImage when the template was created with named variables
// ({{city}}, {{owner_name}}, …) so that parameter_name is included in the
// send request as Meta's Cloud API v19+ requires.
func (c *Client) SendTemplateWithImageNamed(to, name, lang, headerImage string, bodyParams []BodyParam) (string, error) {
	headerImage = strings.TrimSpace(headerImage)

	var components []templateComponent
	if headerImage != "" {
		img := &mediaRef{Link: headerImage}
		if isAllDigits(headerImage) {
			img = &mediaRef{ID: headerImage}
		}
		components = append(components, templateComponent{
			Type:       "header",
			Parameters: []templateParameter{{Type: "image", Image: img}},
		})
	}
	if len(bodyParams) > 0 {
		params := make([]templateParameter, 0, len(bodyParams))
		for _, p := range bodyParams {
			tp := templateParameter{Type: "text", Text: templateSafe(p.Text)}
			if p.Name != "" {
				tp.ParameterName = p.Name
			}
			params = append(params, tp)
		}
		components = append(components, templateComponent{Type: "body", Parameters: params})
	}
	return c.post(sendTemplateReq{
		MessagingProduct: "whatsapp",
		To:               to,
		Type:             "template",
		Template: templateBody{
			Name:       name,
			Language:   templateLanguage{Code: lang},
			Components: components,
		},
	})
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ErrNotConfigured is returned when WA_PHONE_NUMBER_ID or WA_ACCESS_TOKEN is
// missing, so a misconfigured server shows up in the logs instead of
// silently sending nothing.
var ErrNotConfigured = errors.New("whatsapp client not configured: set WA_PHONE_NUMBER_ID and WA_ACCESS_TOKEN")

func (c *Client) post(payload any) (string, error) {
	if !c.Enabled() {
		return "", ErrNotConfigured
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	url := fmt.Sprintf("%s/%s/messages", apiBase, c.phoneNumberID)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var e errResp
		_ = json.Unmarshal(raw, &e)
		return "", &APIError{Status: resp.StatusCode, Code: e.Error.Code, Body: string(raw)}
	}
	var out sendResp
	if err := json.Unmarshal(raw, &out); err == nil && len(out.Messages) > 0 {
		return out.Messages[0].ID, nil
	}
	return "", nil
}

// templateSafe makes a value acceptable as a template parameter: Meta rejects
// newlines, tabs and runs of more than four spaces, and caps length.
func templateSafe(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const max = 900
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	if s == "" {
		s = "-"
	}
	return s
}

// Template is one message template from the WhatsApp Business Account.
type Template struct {
	Name           string `json:"name"`
	Language       string `json:"language"`
	Status         string `json:"status"`
	Category       string `json:"category"`
	HeaderFormat   string `json:"header_format,omitempty"` // IMAGE | TEXT | VIDEO | DOCUMENT
	HeaderText     string `json:"header_text,omitempty"`
	HeaderExample  string `json:"header_example,omitempty"` // sample image URL Meta stored at approval
	Body           string `json:"body"`
	BodyParamCount int    `json:"body_param_count"`
	Footer         string `json:"footer,omitempty"`
}

// ErrNoBusinessAccount is returned by ListTemplates when WA_BUSINESS_ACCOUNT_ID is not set.
var ErrNoBusinessAccount = errors.New("set WA_BUSINESS_ACCOUNT_ID to list WhatsApp templates")

var bodyParamRe = regexp.MustCompile(`\{\{\s*(\d+)\s*\}\}`)

// ListTemplates returns the message templates of the WhatsApp Business
// Account (all statuses; callers filter for APPROVED).
func (c *Client) ListTemplates() ([]Template, error) {
	if c.accessToken == "" {
		return nil, ErrNotConfigured
	}
	if c.businessAccountID == "" {
		return nil, ErrNoBusinessAccount
	}
	next := fmt.Sprintf("%s/%s/message_templates?fields=name,language,status,category,components&limit=100", apiBase, c.businessAccountID)
	var out []Template
	for page := 0; next != "" && page < 10; page++ {
		req, err := http.NewRequest(http.MethodGet, next, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.accessToken)
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			var e errResp
			_ = json.Unmarshal(raw, &e)
			return nil, &APIError{Status: resp.StatusCode, Code: e.Error.Code, Body: string(raw)}
		}
		var parsed struct {
			Data []struct {
				Name       string `json:"name"`
				Language   string `json:"language"`
				Status     string `json:"status"`
				Category   string `json:"category"`
				Components []struct {
					Type    string `json:"type"`
					Format  string `json:"format"`
					Text    string `json:"text"`
					Example struct {
						HeaderHandle []string `json:"header_handle"`
					} `json:"example"`
				} `json:"components"`
			} `json:"data"`
			Paging struct {
				Next string `json:"next"`
			} `json:"paging"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		for _, d := range parsed.Data {
			t := Template{Name: d.Name, Language: d.Language, Status: d.Status, Category: d.Category}
			for _, comp := range d.Components {
				switch strings.ToUpper(comp.Type) {
				case "HEADER":
					t.HeaderFormat = strings.ToUpper(comp.Format)
					t.HeaderText = comp.Text
					if len(comp.Example.HeaderHandle) > 0 {
						t.HeaderExample = comp.Example.HeaderHandle[0]
					}
				case "BODY":
					t.Body = comp.Text
					max := 0
					for _, m := range bodyParamRe.FindAllStringSubmatch(comp.Text, -1) {
						var n int
						fmt.Sscanf(m[1], "%d", &n)
						if n > max {
							max = n
						}
					}
					t.BodyParamCount = max
				case "FOOTER":
					t.Footer = comp.Text
				}
			}
			out = append(out, t)
		}
		next = parsed.Paging.Next
	}
	return out, nil
}
