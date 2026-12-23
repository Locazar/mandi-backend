package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/service/servicetypes"
	"github.com/rohit221990/mandi-backend/pkg/service/shopfeatures"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

// ServiceTypeHandler serves services that are not products. The service types
// are the sub-categories of the Services department; a seller whose plan
// includes the feature picks one and adds it with its duration, price and
// place, with no product registered first. It is a paid feature (services_standalone).
//
// Everything is additive: it reads the admin's list, links the shop to the
// chosen type and then uses the same EnableService call the seller app already
// uses, so a service added this way is an ordinary booking service.
type ServiceTypeHandler struct {
	types  *servicetypes.Store
	admin  interfaces.BookingAdminUseCase
	access *bookingaccess.Store
	cloud  cloud.CloudService
}

func NewServiceTypeHandler(t *servicetypes.Store, admin interfaces.BookingAdminUseCase, access *bookingaccess.Store, cl cloud.CloudService) *ServiceTypeHandler {
	return &ServiceTypeHandler{types: t, admin: admin, access: access, cloud: cl}
}

func (h *ServiceTypeHandler) sellerShop(c *gin.Context) (string, bool) {
	adminID := c.GetString("userId")
	if adminID == "" {
		wicErr(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Please sign in")
		return "", false
	}
	shop, err := h.admin.ShopIDForAdmin(c.Request.Context(), adminID)
	if err != nil || shop == "" {
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "No shop found for this seller")
		return "", false
	}
	return shop, true
}

func (h *ServiceTypeHandler) imageURL(key string) string {
	if h.cloud == nil || key == "" {
		return key
	}
	return cloud.ResolveURL(h.cloud, key)
}

// sellerType is one entry of the seller's picker.
type sellerType struct {
	servicetypes.Type
	// Added is true when the shop already has this service.
	Added bool `json:"added"`
	// Enabled is true when that service is switched on for customers.
	Enabled bool `json:"enabled"`
}

// List returns the service types a seller can add. feature_enabled tells the
// app whether to show the picker or a locked card; a shop without the feature
// gets no types, so the list can never be used to add one.
func (h *ServiceTypeHandler) List(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if !shopfeatures.Enabled(ctx, shop, shopfeatures.ServicesStandalone) {
		response.SuccessResponse(c, http.StatusOK, "Service types", gin.H{"feature_enabled": false, "types": []sellerType{}})
		return
	}
	types, err := h.types.List(ctx)
	if err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not load the service list")
		return
	}
	have := map[string]bool{} // sub-category id -> enabled
	if svcs, err := h.admin.ListServices(ctx, shop, false); err == nil {
		for _, s := range svcs {
			have[s.SubCategoryID] = s.Active
		}
	}
	out := make([]sellerType, 0, len(types))
	for _, t := range types {
		t.ImageURL = h.imageURL(t.ImageURL)
		on, added := have[t.ID]
		out = append(out, sellerType{Type: t, Added: added, Enabled: added && on})
	}
	response.SuccessResponse(c, http.StatusOK, "Service types", gin.H{"feature_enabled": true, "types": out})
}

type addServiceTypeRequest struct {
	Name            string  `json:"name"`
	Mode            string  `json:"mode"`
	MenuDurationMin int     `json:"menu_duration_min"`
	PriceMinor      int64   `json:"price_minor"`
	Location        string  `json:"location"`
	Active          *bool   `json:"active"`
	SlotStepMin     *int    `json:"slot_step_min"`
	AppointmentType *string `json:"appointment_type"`
	// Attributes are the answers to the type's questions, by attribute name.
	Attributes map[string]any `json:"attributes"`
}

// Add links the shop to the service type and creates (or updates) the booking
// service. It is safe to repeat: both steps are idempotent, so a retry after a
// dropped connection changes nothing twice.
func (h *ServiceTypeHandler) Add(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if !shopfeatures.Enabled(ctx, shop, shopfeatures.ServicesStandalone) {
		wicErr(c, http.StatusForbidden, "FEATURE_DISABLED", "Adding services is not part of your plan. Upgrade your plan to use it.")
		return
	}
	if !h.access.Allowed(ctx, shop) {
		wicErr(c, http.StatusForbidden, "FEATURE_DISABLED", "Appointments aren't enabled for your shop yet. Please contact Locazar support.")
		return
	}
	var req addServiceTypeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please check the details and try again")
		return
	}
	id := strings.TrimSpace(c.Param("sub_category_id"))
	t, err := h.types.Get(ctx, id)
	if err != nil {
		if errors.Is(err, servicetypes.ErrNotFound) {
			wicErr(c, http.StatusNotFound, "NOT_FOUND", "That service is not available")
			return
		}
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not add the service")
		return
	}

	mode := domain.BookingMode(strings.ToUpper(strings.TrimSpace(req.Mode)))
	if mode == "" {
		mode = domain.BookingMode("SLOT")
	}
	if !mode.Valid() {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "That booking style is not supported")
		return
	}
	if req.MenuDurationMin == 0 {
		req.MenuDurationMin = 30
	}
	if req.MenuDurationMin < 5 || req.MenuDurationMin > 1440 {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Duration must be between 5 minutes and 24 hours")
		return
	}
	if req.PriceMinor < 0 || req.PriceMinor > 100000000 {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please enter a valid price")
		return
	}
	loc := domain.ServiceLocation(strings.ToUpper(strings.TrimSpace(req.Location)))
	if loc == "" {
		loc = domain.LocationInShop
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = t.Name
	}
	if len([]rune(name)) > 100 {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "The name is too long")
		return
	}
	active := true
	if req.Active != nil {
		active = *req.Active
	}
	if req.AppointmentType != nil {
		key := strings.ToUpper(strings.TrimSpace(*req.AppointmentType))
		if key != "" && !h.access.HasType(ctx, shop, key) {
			wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "That appointment type isn't enabled for your shop")
			return
		}
		req.AppointmentType = &key
	}

	// Check the answers before anything is written, so a bad value leaves nothing behind.
	values, err := servicetypes.BuildValues(t.Attributes, req.Attributes)
	if err != nil {
		var bad *servicetypes.BadAttributeError
		if errors.As(err, &bad) {
			wicErr(c, http.StatusBadRequest, "BAD_REQUEST", bad.Msg)
		} else {
			wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please check the details and try again")
		}
		return
	}

	if err := h.types.Attach(ctx, shop, id); err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not add the service")
		return
	}
	svc, err := h.admin.EnableService(ctx, interfaces.EnableServiceInput{
		ShopID:          shop,
		SubCategoryID:   id,
		Name:            name,
		Mode:            mode,
		MenuDurationMin: req.MenuDurationMin,
		PriceMinor:      req.PriceMinor,
		Location:        loc,
		Active:          active,
		SlotStepMin:     req.SlotStepMin,
		AppointmentType: req.AppointmentType,
	})
	if err != nil {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Could not save the service. Please check the details.")
		return
	}
	// Answers are saved only when there are some, so a type with no attributes
	// never touches the column.
	if len(values) > 0 {
		if err := h.types.SaveValues(ctx, shop, id, values); err != nil {
			// The service exists; repeating the request saves the answers.
			wicErr(c, http.StatusInternalServerError, "INTERNAL", "The service was added but its details could not be saved. Please try again.")
			return
		}
	}
	invalidateShopServices(shop)
	response.SuccessResponse(c, http.StatusOK, "Service saved", svc)
}

// ── Attributes of the shop's own services ───────────────────────────────────

// MyAttributes lists the questions for every service type, with this shop's
// saved answers. The Services tab uses it so a service the shop already has
// (added from a product, or with the older flow) asks the same questions as
// one added from the list. It is not part of the paid add-without-product
// feature: the questions are the same attributes products already ask.
func (h *ServiceTypeHandler) MyAttributes(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	rows, err := h.types.ShopView(c.Request.Context(), shop)
	if err != nil {
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not load the service details")
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Service attributes", gin.H{"services": rows})
}

type saveAttributesRequest struct {
	Attributes map[string]any `json:"attributes"`
}

// SaveMyAttributes stores the answers for a service the shop already has. An
// empty set clears them. The answers are checked against the type's questions
// before anything is written.
func (h *ServiceTypeHandler) SaveMyAttributes(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if !h.access.Allowed(ctx, shop) {
		wicErr(c, http.StatusForbidden, "FEATURE_DISABLED", "Appointments aren't enabled for your shop yet. Please contact Locazar support.")
		return
	}
	var req saveAttributesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please check the details and try again")
		return
	}
	id := strings.TrimSpace(c.Param("sub_category_id"))
	t, err := h.types.Get(ctx, id)
	if err != nil {
		if errors.Is(err, servicetypes.ErrNotFound) {
			wicErr(c, http.StatusNotFound, "NOT_FOUND", "That service is not available")
			return
		}
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not save the details")
		return
	}
	values, err := servicetypes.BuildValues(t.Attributes, req.Attributes)
	if err != nil {
		var bad *servicetypes.BadAttributeError
		if errors.As(err, &bad) {
			wicErr(c, http.StatusBadRequest, "BAD_REQUEST", bad.Msg)
		} else {
			wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please check the details and try again")
		}
		return
	}
	if err := h.types.SaveValues(ctx, shop, id, values); err != nil {
		if errors.Is(err, servicetypes.ErrNotFound) {
			wicErr(c, http.StatusNotFound, "NOT_FOUND", "Add this service first, then fill in its details")
			return
		}
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not save the details")
		return
	}
	invalidateShopServices(shop)
	response.SuccessResponse(c, http.StatusOK, "Saved", gin.H{"attributes": values})
}

// Remove takes one service off the seller's list. It works on every plan (a
// shop that may no longer add services can still tidy its list) and only for
// Services-department types. Existing appointments are kept.
func (h *ServiceTypeHandler) Remove(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("sub_category_id"))
	if id == "" {
		wicErr(c, http.StatusBadRequest, "BAD_REQUEST", "Please choose a service")
		return
	}
	switch err := h.types.Remove(c.Request.Context(), shop, id); {
	case err == nil:
		response.SuccessResponse(c, http.StatusOK, "Service removed", gin.H{"sub_category_id": id})
	case errors.Is(err, servicetypes.ErrNotFound):
		wicErr(c, http.StatusNotFound, "NOT_FOUND", "This service is not on your list any more")
	case errors.Is(err, servicetypes.ErrHasProducts):
		wicErr(c, http.StatusConflict, "HAS_PRODUCTS", "This service has products listed in your store. Delete them in Inventory first, then remove the service.")
	default:
		wicErr(c, http.StatusInternalServerError, "INTERNAL", "Could not remove the service. Please try again.")
	}
}

// ProductBulk returns whether bulk orders are on for one of the seller's products.
func (h *ServiceTypeHandler) ProductBulk(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	on, err := h.access.ProductBulk(c.Request.Context(), shop, c.Param("product_item_id"))
	if err != nil {
		h.productBulkError(c, err)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Product large orders", gin.H{"enabled": on})
}

// SetProductBulk switches bulk orders on or off for one of the seller's products.
func (h *ServiceTypeHandler) SetProductBulk(c *gin.Context) {
	shop, ok := h.sellerShop(c)
	if !ok {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Enabled == nil {
		response.ErrorResponse(c, http.StatusBadRequest, "enabled (true or false) is required", err, nil)
		return
	}
	if err := h.access.SetProductBulk(c.Request.Context(), shop, c.Param("product_item_id"), *body.Enabled); err != nil {
		h.productBulkError(c, err)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Product large orders saved", gin.H{"enabled": *body.Enabled})
}

func (h *ServiceTypeHandler) productBulkError(c *gin.Context, err error) {
	if errors.Is(err, bookingaccess.ErrProductNotOwned) {
		response.ErrorResponse(c, http.StatusNotFound, "Product not found", err, nil)
		return
	}
	response.ErrorResponse(c, http.StatusInternalServerError, "Could not load large orders", err, nil)
}

// PublicProductBulk answers, for ?ids=a,b,c, which of those products take bulk
// orders. No sign-in: customers see it on the shop and product pages.
func (h *ServiceTypeHandler) PublicProductBulk(c *gin.Context) {
	seen := map[string]bool{}
	ids := []string{}
	for _, p := range strings.Split(c.Query("ids"), ",") {
		p = strings.TrimSpace(p)
		if p == "" || len(p) > 32 || seen[p] {
			continue
		}
		seen[p] = true
		ids = append(ids, p)
		if len(ids) >= 100 {
			break
		}
	}
	out, err := h.access.ProductBulkEnabled(c.Request.Context(), ids)
	if err != nil {
		response.ErrorResponse(c, http.StatusInternalServerError, "Could not load large orders", err, nil)
		return
	}
	response.SuccessResponse(c, http.StatusOK, "Large Order products", gin.H{"product_item_ids": out})
}
