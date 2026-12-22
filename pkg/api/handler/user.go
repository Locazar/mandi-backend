package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jinzhu/copier"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/usecase"
	usecaseInterface "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
)

type UserHandler struct {
	userUseCase  usecaseInterface.UserUseCase
	cloudService cloud.CloudService
}

func NewUserHandler(userUsecase usecaseInterface.UserUseCase, cloudService cloud.CloudService) *UserHandler {
	return &UserHandler{
		userUseCase:  userUsecase,
		cloudService: cloudService,
	}
}

// // Logout godoc
// // @summary api for user to logout
// // @description user can logout
// // @security ApiKeyAuth
// // @id UserLogout
// // @tags User Logout
// // @Router /logout [post]
// // @Success 200 "successfully logged out"
func (u *UserHandler) UserLogout(ctx *gin.Context) {

	ctx.SetCookie("user-auth", "", -1, "", "", false, true)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully logged out", nil)
}

// PublicListShops is the PUBLIC (no-auth) directory listing that powers the SEO
// pages (locazar.com/{city}/{category}). GET /api/public/shops?city=&category=
// &limit=&offset=. Returns only public-safe fields for active shops.
func (u *UserHandler) PublicListShops(ctx *gin.Context) {
	city := strings.TrimSpace(ctx.Query("city"))
	category := strings.TrimSpace(ctx.Query("category"))

	limit := 24
	if v, err := strconv.Atoi(ctx.Query("limit")); err == nil && v > 0 {
		limit = v
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if v, err := strconv.Atoi(ctx.Query("offset")); err == nil && v > 0 {
		offset = v
	}

	shops, err := u.userUseCase.PublicListShops(ctx, city, category, limit, offset)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to list shops", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "shops", shops)
}

// PublicListProducts is the PUBLIC (no-auth) product directory that powers the
// SEO product pages. GET /api/public/products?city=&category=&shop=&limit=&offset=.
// Public-safe fields only (no price); active shops only.
func (u *UserHandler) PublicListProducts(ctx *gin.Context) {
	city := strings.TrimSpace(ctx.Query("city"))
	category := strings.TrimSpace(ctx.Query("category"))
	shopID := strings.TrimSpace(ctx.Query("shop"))

	limit := 24
	if v, err := strconv.Atoi(ctx.Query("limit")); err == nil && v > 0 {
		limit = v
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if v, err := strconv.Atoi(ctx.Query("offset")); err == nil && v > 0 {
		offset = v
	}

	products, err := u.userUseCase.PublicListProducts(ctx, city, category, shopID, limit, offset)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to list products", err, nil)
		return
	}
	response.SuccessResponse(ctx, http.StatusOK, "products", products)
}

// // CheckOutCart godoc
// // @summary api for cart checkout
// // @description user can checkout user cart items
// // @Security BearerAuth
// // @id CheckOutCart
// // @tags User Cart
// // @Router /carts/checkout [get]
// // @Success 200 {object} response.Response{} "successfully got checkout data"
// // @Failure 401 {object} res.Response{} "cart is empty so user can't call this api"
// // @Failure 500 {object} res.Response{} "failed to get checkout items"
// func (c *UserHandler) CheckOutCart(ctx *gin.Context) {

// 	userId := utils.GetUserIdFromContext(ctx)

// 	resCheckOut, err := c.userUseCase.CheckOutCart(ctx, userId)

// 	if err != nil {
// 		response.ErrorResponse(500, "failed to get checkout items", err.Error(), nil)
// 		ctx.AbortWithStatusJSON(http.StatusInternalServerError, response)
// 		return
// 	}

// 	if resCheckOut.ProductItems == nil {
// 		response.ErrorResponse(401, "cart is empty can't checkout cart", "", nil)
// 		ctx.AbortWithStatusJSON(http.StatusUnauthorized, response)
// 		return
// 	}

// 	responser := res.SuccessResponse(200, "successfully got checkout data", resCheckOut)
// 	ctx.JSON(http.StatusOK, responser)
// }

// GetProfile godoc
//
//	@Summary		Get User Profile (User)
//	@Security		BearerAuth
//	@Description	API for user to get all user details
//	@Id				GetProfile
//	@Tags			User Profile
//	@Router			/account [get]
//	@Success		200	"Successfully retrieved user details"
//	@Failure		500	{object}	response.Response{}	"Failed to retrieve user details"
func (u *UserHandler) GetProfile(ctx *gin.Context) {

	userID := utils.GetUserIdFromContext(ctx)

	user, err := u.userUseCase.FindProfile(ctx, userID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to retrieve user details", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved user details", user)
}

// UpdateProfile godoc
//
//	@Summary		Edit profile (User)
//	@Security		BearerAuth
//	@Description	API for user to edit user details
//	@Id				UpdateProfile
//	@Tags			User Profile
//	@Param			input	body	request.EditUser{}	true	"User details input"
//	@Router			/account [put]
//	@Success		200	{object}	response.Response{}	"Successfully profile updated"
//	@Failure		400	{object}	response.Response{}	"Invalid inputs"
//	@Failure		500	{object}	response.Response{}	"Failed to update profile"
func (u *UserHandler) UpdateProfile(ctx *gin.Context) {

	userID := utils.GetUserIdFromContext(ctx)

	var body request.EditUser

	if err := ctx.ShouldBindJSON(&body); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, BindJsonFailMessage, err, nil)
		return
	}

	var user domain.User
	copier.Copy(&user, &body)
	user.ID = userID

	err := u.userUseCase.UpdateProfile(ctx, user)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to update profile", err, nil)
		return
	}

	updatedUser, err := u.userUseCase.FindProfile(ctx, userID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to retrieve updated profile", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "Successfully profile updated", updatedUser)
}

// SaveAddress godoc
//
//	@Summary		Add a new address (User)
//	@Security		BearerAuth
//	@Description	API for user to add a new address
//	@Id				SaveAddress
//	@Tags			User Profile
//	@Param			inputs	body	request.Address{}	true	"Address input"
//	@Router			/account/address [post]
//	@Success		200	{object}	response.Response{}	"Successfully address added"
//	@Failure		400	{object}	response.Response{}	"invalid input"
//	@Failure		500	{object}	response.Response{}	"Failed to save address"
func (u *UserHandler) SaveAddress(ctx *gin.Context) {

	var body request.Address
	if err := ctx.ShouldBindJSON(&body); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, BindJsonFailMessage, err, nil)
		return
	}

	userID := utils.GetUserIdFromContext(ctx)

	var address domain.Address
	address.LandMark = body.LandMark
	address.Area = body.Area
	address.City = body.City
	address.Pincode = body.Pincode
	address.CountryID = body.CountryID
	address.Latitude = body.Latitude
	address.Longitude = body.Longitude
	address.PhoneNumber = body.PhoneNumber
	address.AddressType = domain.AddressType(body.AddressType)
	address.AddressLine1 = body.AddressLine1
	address.AddressLine2 = body.AddressLine2
	address.IsDefault = body.IsDefault

	// check is default is null
	if body.IsDefault == nil {
		body.IsDefault = new(bool)
	}

	err := u.userUseCase.SaveAddress(ctx, userID, address, *body.IsDefault)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to save address", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusCreated, "Successfully address saved")
}

// GetAllAddresses godoc
//
//	@Summary		Get all addresses (User)
//	@Security		BearerAuth
//	@Description	API for user to get all user addresses
//	@Id				GetAllAddresses
//	@Tags			User Profile
//	@Router			/account/address [get]
//	@Success		200	{object}	response.Response{}	"successfully retrieved all user addresses"
//	@Failure		500	{object}	response.Response{}	"failed to show user addresses"
func (u *UserHandler) GetAllAddresses(ctx *gin.Context) {

	userID := utils.GetUserIdFromContext(ctx)

	addresses, err := u.userUseCase.FindAddresses(ctx, userID)

	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get user addresses", err, nil)
		return
	}

	if addresses == nil {
		response.SuccessResponse(ctx, http.StatusOK, "No addresses found", []interface{}{})
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved all user addresses", addresses)
}

// UpdateAddress godoc
//
//	@Summary		Update address (User)
//	@Security		BearerAuth
//	@Description	API for user to update user address
//	@Id				UpdateAddress
//	@Tags			User Profile
//	@Param			input	body	request.EditAddress{}	true	"Address input"
//	@Router			/account/address [put]
//	@Success		200	{object}	response.Response{}	"successfully addresses updated"
//	@Failure		400	{object}	response.Response{}	"can't update the address"
func (u *UserHandler) UpdateAddress(ctx *gin.Context) {

	userID := utils.GetUserIdFromContext(ctx)
	var body request.EditAddress

	if err := ctx.ShouldBindJSON(&body); err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, BindJsonFailMessage, err, nil)
		return
	}

	err := u.userUseCase.UpdateAddress(ctx, body, userID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to update user address", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "successfully addresses updated", body)

}

// SaveToWishList godoc
//
//	@Summary		Add to whish list (User)
//	@Security		BearerAuth
//	@Descriptions	API for user to add product item to wish list
//	@Id				SaveToWishList
//	@Tags			User Profile
//	@Param			product_item_id	path	int	true	"Product Item ID"
//	@Router			/account/wishlist/{product_item_id} [post]
//	@Success		200	{object}	response.Response{}	"Successfully product items added to whish list"
//	@Failure		400	{object}	response.Response{}	"invalid input"
//	@Failure		409	{object}	response.Response{}	"Product item already exist on wish list"
//	@Failure		500	{object}	response.Response{}	"Failed to add product item to wishlist"
func (u *UserHandler) SaveToWishList(ctx *gin.Context) {

		productItemID := ctx.Param("product_item_id")

	if productItemID == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, BindParamFailMessage, nil, nil)
		return
	}

	userID := utils.GetUserIdFromContext(ctx)

	var wishList = domain.WishList{
		ProductItemID: productItemID,
		UserID:        userID,
	}

	if err := u.userUseCase.SaveToWishList(ctx, wishList); err != nil {
		errResponse(ctx, "Failed to add product item to wishlist", err)
		return
	}
	response.SuccessResponse(ctx, http.StatusCreated, "Successfully product items added to whish list", nil)
}

// RemoveFromWishList godoc
//
//	@Summary		Remove from whish list (User)
//	@Security		BearerAuth
//	@Descriptions	API for user to remove a product item from whish list
//	@Id				RemoveFromWishList
//	@Tags			User Profile
//	@Param			product_item_id	path	int	true	"Product Item ID"
//	@Router			/account/wishlist/{product_item_id} [delete]
//	@Success		200	{object}	response.Response{}	"successfully removed product item from wishlist"
//	@Failure		400	{object}	response.Response{}	"invalid input"
func (u *UserHandler) RemoveFromWishList(ctx *gin.Context) {

		productItemID := ctx.Param("product_item_id")

	if productItemID == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, BindParamFailMessage, nil, nil)
		return
	}

	userID := utils.GetUserIdFromContext(ctx)

	// remove form wishlist
	if err := u.userUseCase.RemoveFromWishList(ctx, userID, productItemID); err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to remove product item from wishlist", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "Successfully removed product item from wishlist", nil)
}

// GetWishList godoc
//
//	@Summary		Get whish list product items (User)
//	@Security		BearerAuth
//	@Descriptions	API for user to get product items in the wish list
//	@Id				GetWishList
//	@Tags			User Profile
//	@Router			/account/wishlist [get]
//	@Success		200	"Successfully retrieved all product items in th wish list"
//	@Failure		500	"Failed to retrieve product items from the wish list"
func (u *UserHandler) GetWishList(ctx *gin.Context) {

	userID := utils.GetUserIdFromContext(ctx)

	wishListItems, err := u.userUseCase.FindAllWishListItems(ctx, userID)

	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to retrieve product items from the wish list", err, nil)
		return
	}

	if len(wishListItems) == 0 {
		response.SuccessResponse(ctx, http.StatusOK, "No wishlist items found", []interface{}{})
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved all product items in th wish list", wishListItems)
}

// UploadProfileImage godoc
//
//	@Summary		Upload profile image to S3
//	@Description	API endpoint to upload a user profile image file and save it to AWS S3 storage.
//	@Tags			User Profile, File Upload
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			image	formData	file	true	"Profile image file to upload"
//	@Success		200	{object}	map[string]string	"Returns URL of the uploaded image"
//	@Failure		400	{object}	map[string]string	"Image file is required or invalid request"
//	@Failure		500	{object}	map[string]string	"Failed to upload image to storage"
//	@Router			/api/upload-profile-image [post]
// func UploadProfileImage(c *gin.Context) {
// 	file, err := c.FormFile("image")
// 	if err != nil {
// 		c.JSON(http.StatusBadRequest, gin.H{"error": "Image file is required"})
// 		return
// 	}

// 	openedFile, err := file.Open()
// 	if err != nil {
// 		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to open image"})
// 		return
// 	}
// 	defer openedFile.Close()

// 	ctx := context.Background()
// 	region := "ap-south-1" // Replace with your AWS region
// 	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
// 	if err != nil {
// 		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load AWS config"})
// 		return
// 	}

// 	s3Client := s3.NewFromConfig(cfg)
// 	uploader := manager.NewUploader(s3Client)

// 	// Unique filename with timestamp and original extension
// 	fileName := fmt.Sprintf("user-profile/%d%s", time.Now().UnixNano(), filepath.Ext(file.Filename))

// 	bucketName := "s3-mandi-bucket" // Replace with your actual bucket name
// 	contentType := file.Header.Get("Content-Type")
// 	result, err := uploader.Upload(ctx, &s3.PutObjectInput{
// 		Bucket:      &bucketName,
// 		Key:         &fileName,
// 		Body:        openedFile,
// 		ContentType: &contentType,
// 		ACL:         "public-read", // Adjust according to your bucket policy
// 	})

// 	if err != nil {
// 		c.JSON(http.StatusInternalServerError, gin.H{"error": "Upload to S3 failed"})
// 		return
// 	}

// 	c.JSON(http.StatusOK, gin.H{
// 		"message":   "Upload successful",
// 		"image_url": result.Location,
// 	})
// }

//// UploadProfileImage godoc

// @Summary		Upload profile image (User)
// @Security		BearerAuth
// @Description	API for user to upload profile image
// @Id				UploadProfileImage
// @Tags			User Profile
// @Accept			multipart/form-data
// @Param			image	formData	file	true	"Profile image file to upload"
// @Router			/account/profile-image [post]
// @Success		200	{object}	response.Response{}	"Successfully uploaded profile image"
// @Failure		400	{object}	response.Response{}	"Image file is required or invalid request"
// @Failure		500	{object}	response.Response{}	"Failed to upload image"
func (h *UserHandler) UploadProfileImage(c *gin.Context) {
	var req request.UploadImageRequest
	if err := c.ShouldBind(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Image file is required"})
		return
	}

	file, err := req.Image.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to open image"})
		return
	}
	defer file.Close()

	// Generate unique filename
	fileName := fmt.Sprintf("user-profile/%d%s", time.Now().UnixNano(), filepath.Ext(req.Image.Filename))

	ctx := context.Background()
	imageURL, err := h.userUseCase.UploadProfileImage(ctx, req.UserID, req.Image, req.Image.Size, fileName, req.Image.Header.Get("Content-Type"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to upload image"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":   "Upload successful",
		"image_url": imageURL,
	})
}

// GetSellerByRadius godoc
//
//	@Summary		Get sellers by radius (User)
//	@Security		BearerAuth
//	@Description	API for user to get sellers within a specified radius from given latitude and longitude
//	@Id				GetSellerByRadius
//	@Tags			User Profile
//	@Param			latitude	query	float64	true	"Latitude"
//	@Param			longitude	query	float64	true	"Longitude"
//	@Param			radius_km	query	float64	true	"Radius in kilometers"
//	@Router			/shop/search/radius [get]
//	@Success		200	{object}	response.Response{}	"Successfully found sellers in the given radius"
//	@Success		204	{object}	response.Response{}	"No sellers found in the given radius"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Failed to get sellers by radius"
func (c *UserHandler) GetSellerByRadius(ctx *gin.Context) {
	// get latitude, longitude and radius from query params
	latitudeStr := ctx.Query("lat")
	longitudeStr := ctx.Query("lng")
	radiusStr := ctx.Query("radius")

	latitude, err1 := strconv.ParseFloat(latitudeStr, 64)
	longitude, err2 := strconv.ParseFloat(longitudeStr, 64)
	radius, err3 := strconv.ParseFloat(radiusStr, 64)

	// join all error and send it if its not nil
	err := errors.Join(err1, err2, err3)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, BindQueryFailMessage, err, nil)
		return
	}

	pagination := request.GetPagination(ctx)

	reqData := request.SellerRadiusRequest{
		Latitude:   latitude,
		Longitude:  longitude,
		RadiusKm:   radius,
		Pagination: pagination,
	}

	sellers, err := c.userUseCase.GetSellersByRadius(ctx, reqData)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get sellers by radius", err, nil)
		return
	}

	if len(sellers) == 0 {
		response.SuccessResponse(ctx, http.StatusNoContent, "No sellers found in the given radius", []interface{}{})
		return
	}

	response.ResolveShopsImages(c.cloudService, sellers)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully found sellers in the given radius", sellers)
}

// GetSellerByPincode godoc
//
//	@Summary		Get sellers by pincode (User)
//	@Security		BearerAuth
//	@Description	API for user to get sellers in a specified pincode
//	@Id				GetSellerByPincode
//	@Tags			User Profile
//	@Param			pincode	query	uint	true	"Pincode"
//	@Router			/shop/search/pincode [get]
//	@Success		200	{object}	response.Response{}	"Successfully found sellers in the given pincode"
//	@Success		204	{object}	response.Response{}	"No sellers found in the given pincode"
//	@Failure		400	{object}	response.Response{}	"Invalid input"
//	@Failure		500	{object}	response.Response{}	"Failed to get sellers by pincode"
func (c *UserHandler) GetSellerByPincode(ctx *gin.Context) {
	// get pincode from query params
	pincodeStr := ctx.Query("pincode")

	pincode, err := strconv.ParseUint(pincodeStr, 10, 32)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid pincode", err, nil)
		return
	}

	pagination := request.GetPagination(ctx)

	reqData := request.SellerPincodeRequest{
		Pincode:    uint(pincode),
		Pagination: pagination,
	}

	sellers, err := c.userUseCase.GetSellersByPincode(ctx, reqData)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get sellers by pincode", err, nil)
		return
	}

	if len(sellers) == 0 {
		response.SuccessResponse(ctx, http.StatusNoContent, "No sellers found in the given pincode", []interface{}{})
		return
	}

	response.ResolveShopsImages(c.cloudService, sellers)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully found sellers in the given pincode", sellers)
}

// SearchShopList godoc
//
//	@Summary		Search shops (User)
//	@Security		BearerAuth
//	@Description	API for user to search shops by query, location, and radius (all optional)
//	@Id				SearchShopList
//	@Tags			User Profile
//	@Param			q		query	string	false	"Search query for shop name"
//	@Param			lat		query	float64	false	"Latitude"
//	@Param			lng		query	float64	false	"Longitude"
//	@Param			radius	query	float64	false	"Radius in kilometers"
//	@Router			/shop/search [get]
//	@Success		200	{object}	response.Response{}	"Successfully found shops"
//	@Success		204	{object}	response.Response{}	"No shops found"
//	@Failure		500	{object}	response.Response{}	"Failed to search shops"
func (c *UserHandler) SearchShopList(ctx *gin.Context) {
	// get optional query parameters
	query := ctx.Query("q")
	latStr := ctx.Query("lat")
	lngStr := ctx.Query("lng")
	if lngStr == "" {
		lngStr = ctx.Query("long")
	}
	radiusStr := ctx.Query("radius")
	pincodeStr := ctx.Query("pincode")
	departmentIDStr := ctx.Query("department_id")
	categoryIDStr := ctx.Query("category_id")

	var latitude, longitude, radius float64
	var pincode *uint
	var departmentID *string
	var categoryID *string
	var err error

	// parse latitude if provided
	if latStr != "" {
		latitude, err = strconv.ParseFloat(latStr, 64)
		if err != nil {
			response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid latitude", err, nil)
			return
		}
	}

	// parse longitude if provided
	if lngStr != "" {
		longitude, err = strconv.ParseFloat(lngStr, 64)
		if err != nil {
			response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid longitude", err, nil)
			return
		}
	}

	// parse radius if provided
	if radiusStr != "" {
		radius, err = strconv.ParseFloat(radiusStr, 64)
		if err != nil {
			response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid radius", err, nil)
			return
		}
	}

	// parse pincode if provided
	if pincodeStr != "" {
		if p, err := strconv.ParseUint(pincodeStr, 10, 32); err == nil {
			pincodeVal := uint(p)
			pincode = &pincodeVal
		}
	}

	// parse department_id if provided
	if departmentIDStr != "" {
		departmentID = &departmentIDStr
	}

	// parse category_id if provided
	if categoryIDStr != "" {
		categoryID = &categoryIDStr
	}

	pagination := request.GetPagination(ctx)

	reqData := request.SearchShopListRequest{
		Query:        query,
		Latitude:     latitude,
		Longitude:    longitude,
		Radius:       radius,
		Pincode:      pincode,
		DepartmentID: departmentID,
		CategoryID:   categoryID,
		Pagination:   pagination,
	}

	shops, err := c.userUseCase.SearchShopList(ctx, reqData)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to search shops", err, nil)
		return
	}

	if len(shops) == 0 {
		response.SuccessResponse(ctx, http.StatusNoContent, "No shops found", []interface{}{})
		return
	}

	response.ResolveShopsImages(c.cloudService, shops)
	response.SuccessResponse(ctx, http.StatusOK, "Successfully found shops", shops)
}

func (c *UserHandler) GetProductItemsByDepartment(ctx *gin.Context) {
	// GetProductItemsByDepartment godoc
	//
	//	@Summary		Get product items by department (User)
	//	@Security		BearerAuth
	//	@Description	API for user to get all product items belonging to a department
	//	@Id				GetProductItemsByDepartment
	//	@Tags			User Product
	//	@Param			department_id	path	int	true	"Department ID"
	//	@Router			/departments/{department_id}/product-items [get]
	//	@Success		200	{object}	response.Response{}	"Successfully retrieved product items by department"
	//	@Failure		400	{object}	response.Response{}	"Invalid department ID"
	//	@Failure		500	{object}	response.Response{}	"Failed to get product items by department"
	// Route may provide department_id or document_id depending on routes setup.
	idStr := ctx.Param("department_id")
	if idStr == "" {
		idStr = ctx.Param("document_id")
	}

	if idStr == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid document ID", fmt.Errorf("missing id param"), nil)
		return
	}

	documentID := idStr

	products, err := c.userUseCase.GetProductItemsByDepartment(ctx, documentID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get product items by document", err, nil)
		return
	}

	// Ensure we return an empty array instead of null when no products found
	if products == nil {
		products = []response.ProductItems{}
	}

	response.ResolveProductItemsImages(c.cloudService, products)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved product items by document", products)
}

func (c *UserHandler) GetProductItemsByCategory(ctx *gin.Context) {
	// GetProductItemsByCategory godoc
	//
	//	@Summary		Get product items by category (User)
	//	@Security		BearerAuth
	//	@Description	API for user to get all product items belonging to a category
	//	@Id				GetProductItemsByCategory
	//	@Tags			User Product
	//	@Param			category_id	path	int	true	"Category ID"
	//	@Router			/categories/{category_id}/product-items [get]
	//	@Success		200	{object}	response.Response{}	"Successfully retrieved product items by category"
	//	@Failure		400	{object}	response.Response{}	"Invalid category ID"
	//	@Failure		500	{object}	response.Response{}	"Failed to get product items by category"
	idStr := ctx.Param("category_id")
	if idStr == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid category ID", fmt.Errorf("missing id param"), nil)
		return
	}

	categoryID := idStr

	products, err := c.userUseCase.GetProductItemsByCategory(ctx, categoryID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get product items by category", err, nil)
		return
	}

	if products == nil {
		products = []response.ProductItems{}
	}

	response.ResolveProductItemsImages(c.cloudService, products)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved product items by category", products)
}

func (c *UserHandler) GetProductItemsBySubCategory(ctx *gin.Context) {
	// GetProductItemsBySubCategory godoc
	//
	//	@Summary		Get product items by sub-category (User)
	//	@Security		BearerAuth
	//	@Description	API for user to get all product items belonging to a sub-category
	//	@Id				GetProductItemsBySubCategory
	//	@Tags			User Product
	//	@Param			sub_category_id	path	int	true	"Sub-category ID"
	//	@Router			/sub-categories/{sub_category_id}/product-items [get]
	//	@Success		200	{object}	response.Response{}	"Successfully retrieved product items by sub-category"
	//	@Failure		400	{object}	response.Response{}	"Invalid sub-category ID"
	//	@Failure		500	{object}	response.Response{}	"Failed to get product items by sub-category"
	idStr := ctx.Param("sub_category_id")
	if idStr == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid sub-category ID", fmt.Errorf("missing id param"), nil)
		return
	}

	subCategoryID := idStr

	products, err := c.userUseCase.GetProductItemsBySubCategory(ctx, subCategoryID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get product items by sub-category", err, nil)
		return
	}

	if products == nil {
		products = []response.ProductItems{}
	}

	response.ResolveProductItemsImages(c.cloudService, products)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved product items by sub-category", products)
}

func (c *UserHandler) GetProductItemsByShop(ctx *gin.Context) {
	// GetProductItemsByShop godoc
	//
	//	@Summary		Get product items by shop (User)
	//	@Security		BearerAuth
	//	@Description	API for user to get all product items belonging to a shop
	//	@Id				GetProductItemsByShop
	//	@Tags			User Product
	//	@Param			admin_id	path	int	true	"Admin (Shop Owner) ID"
	//	@Router			/shops/{admin_id}/products [get]
	//	@Success		200	{object}	response.Response{}	"Successfully retrieved product items by shop"
	//	@Failure		400	{object}	response.Response{}	"Invalid admin ID"
	//	@Failure		500	{object}	response.Response{}	"Failed to get product items by shop"
	idStr := ctx.Param("admin_id")
	if idStr == "" {
		response.ErrorResponse(ctx, http.StatusBadRequest, "Invalid admin ID", fmt.Errorf("missing id param"), nil)
		return
	}

	adminID := idStr

	products, err := c.userUseCase.GetProductItemsByShop(ctx, adminID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get product items by shop", err, nil)
		return
	}

	if products == nil {
		products = []response.ProductItems{}
	}

	response.ResolveProductItemsImages(c.cloudService, products)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully retrieved product items by shop", products)
}

func (c *UserHandler) GetShopByID(ctx *gin.Context) {
	// GetShopByID godoc
	//
	//	@Summary		Get shop by ID (User)
	//	@Security		BearerAuth
	//	@Description	API for user to get shop details by shop ID
	//	@Id				GetShopByIDUser
	//	@Tags			User Shop
	//	@Param			shop_id	path	int	true	"Shop ID"
	//	@Router			/shop/{shop_id} [get]
	//	@Success		200	{object}	response.Response{}	"Successfully got shop by ID"
	//	@Failure		400	{object}	response.Response{}	"Invalid shop ID"
	//	@Failure		500	{object}	response.Response{}	"Failed to get shop by ID"
	shopIDStr := ctx.Param("shop_id")
	shopID := resolveShopRef(ctx, shopIDStr)
	userID := utils.GetUserIdFromContext(ctx)
	withProducts := ctx.Query("with_products") == "true"

	shop, err := c.userUseCase.GetShopByID(ctx, shopID, withProducts)
	if err != nil {
		if errors.Is(err, usecase.ErrShopNotAvailable) {
			response.ErrorResponse(ctx, http.StatusNotFound, "Shop not found", err, nil)
			return
		}
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get shop by ID", err, nil)
		return
	}

	socialSummary, err := c.userUseCase.GetShopSocialDetails(ctx, shopID, userID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get shop social summary", err, nil)
		return
	}

	shop.FollowerCount = socialSummary.FollowerCount
	shop.FollowingCount = socialSummary.FollowingCount
	shop.LikeCount = socialSummary.LikeCount
	shop.RatingCount = socialSummary.RatingCount
	shop.ReviewCount = socialSummary.ReviewCount
	shop.AverageRating = socialSummary.AverageRating
	shop.IsFollowing = socialSummary.IsFollowing
	shop.IsLiked = socialSummary.IsLiked
	shop.UserRating = socialSummary.UserRating
	shop.UserReview = socialSummary.UserReview

	shop.ResolveImages(c.cloudService)

	response.SuccessResponse(ctx, http.StatusOK, "Successfully got shop by ID", shop)

}

func (c *UserHandler) GetShopSocialDetails(ctx *gin.Context) {
	// GetShopSocialDetails godoc
	//
	//	@Summary		Get shop social details (User)
	//	@Security		BearerAuth
	//	@Description	API for user to get social media and contact details of a shop
	//	@Id				GetShopSocialDetailsUser
	//	@Tags			User Shop
	//	@Param			shop_id	path	int	true	"Shop ID"
	//	@Router			/shop/{shop_id}/social [get]
	//	@Success		200	{object}	response.Response{}	"Successfully got shop social details"
	//	@Failure		400	{object}	response.Response{}	"Invalid shop ID"
	//	@Failure		500	{object}	response.Response{}	"Failed to get shop social details"
	shopIDStr := ctx.Param("shop_id")
	shopID := resolveShopRef(ctx, shopIDStr)
	userID := utils.GetUserIdFromContext(ctx)

	socialDetails, err := c.userUseCase.GetShopSocialDetails(ctx, shopID, userID)
	if err != nil {
		response.ErrorResponse(ctx, http.StatusInternalServerError, "Failed to get shop social details", err, nil)
		return
	}

	response.SuccessResponse(ctx, http.StatusOK, "Successfully got shop social details", socialDetails)

}
