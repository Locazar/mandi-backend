package request

// UpdateSubscriptionExpiredNudgeSettings configures the automated sweep for already-expired sellers.
type UpdateSubscriptionExpiredNudgeSettings struct {
	Enabled       bool `json:"enabled"`
	FireHourIST   int  `json:"fire_hour_ist"`
	FireMinuteIST int  `json:"fire_minute_ist"`
}

// UpdateSubscriptionExpiredNudgeTemplate edits the push notification content.
type UpdateSubscriptionExpiredNudgeTemplate struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	ImageURL string `json:"image_url"`
	Route    string `json:"route"`
}

// SendSubscriptionExpiredWhatsApp sends an approved WhatsApp template to the
// selected sellers (or to one test number). Params fill the template body
// {{1}}, {{2}}... in order and may use {{owner_name}}, {{shop_name}}, {{city}}
// and {{days_expired}}.
type SendSubscriptionExpiredWhatsApp struct {
	UserIDs      []string `json:"user_ids"`
	TestPhone    string   `json:"test_phone"`
	TemplateName string   `json:"template_name" binding:"required"`
	Language     string   `json:"language"`
	HeaderImage  string   `json:"header_image"`
	Params       []string `json:"params"`
	ResendToday  bool     `json:"resend_today"`
	DryRun       bool     `json:"dry_run"`
}
