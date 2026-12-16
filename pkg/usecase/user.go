package usecase

import (
	"context"
	"errors"
	"fmt"
	"github.com/rohit221990/mandi-backend/pkg/service/enquirymode"
	"log"
	"mime/multipart"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/request"
	"github.com/rohit221990/mandi-backend/pkg/api/handler/response"
	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	service "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
	"github.com/rohit221990/mandi-backend/pkg/utils"
	"golang.org/x/crypto/bcrypt"
	"googlemaps.github.io/maps"
	"gorm.io/gorm"
)

type userUserCase struct {
	userRepo      interfaces.UserRepository
	cartRepo      interfaces.CartRepository
	productRepo   interfaces.ProductRepository
	imageUploader cloud.CloudService
	// enquiry decides, per item, negotiation vs availability-only enquiries.
	enquiry *enquirymode.Resolver
}

// UploadProfileImage implements interfaces.UserUseCase.

type S3ImageUploader struct {
	// add AWS S3 client config here
	uploader *manager.Uploader
	bucket   string
}

func NewUserUseCase(userRepo interfaces.UserRepository, cartRepo interfaces.CartRepository,
	productRepo interfaces.ProductRepository, imageUploader cloud.CloudService, db *gorm.DB) service.UserUseCase {
	return &userUserCase{
		userRepo:      userRepo,
		cartRepo:      cartRepo,
		productRepo:   productRepo,
		imageUploader: imageUploader,
		enquiry:       newEnquiryResolver(db),
	}
}

func (c *userUserCase) FindProfile(ctx context.Context, userID string) (domain.User, error) {

	user, err := c.userRepo.FindUserByUserID(ctx, userID)
	if err != nil {
		return domain.User{}, utils.PrependMessageToError(err, "failed to find user details")
	}

	return user, nil
}

func (c *userUserCase) UpdateProfile(ctx context.Context, user domain.User) error {

	// first check any other user exist with this entered unique fields
	checkUser, err := c.userRepo.FindUserByUserNameEmailOrPhoneNotID(ctx, user)
	if err != nil {
		return err
	}
	if checkUser.ID != "" { // if there is an user exist with given details then make it as error
		err = utils.CompareUserExistingDetails(user, checkUser)
		return err
	}

	// if user password given then hash the password
	if user.Password != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(user.Password), 10)
		if err != nil {
			return fmt.Errorf("failed to generate hash password for user")
		}
		user.Password = string(hash)
	}

	err = c.userRepo.UpdateUser(ctx, user)

	if err != nil {
		return err
	}

	return nil
}

// adddress
func (c *userUserCase) SaveAddress(ctx context.Context, userID string, address domain.Address, isDefault bool) error {

	exist, err := c.userRepo.IsAddressAlreadyExistForUser(ctx, address, userID)
	if err != nil {
		return fmt.Errorf("failed to check address already exist \nerror:%v", err.Error())
	}
	if exist {
		return fmt.Errorf("given address already exist for user")
	}

	// check the country id is valid or not
	country, err := c.userRepo.FindCountryByID(ctx, address.CountryID)
	if err != nil {
		return err
	} else if country.ID == "" {
		return errors.New("invalid country id")
	}

	// Set the user ID on the address before saving
	address.UserID = userID

	// save the address on database
	addressID, err := c.userRepo.SaveAddress(ctx, address)
	if err != nil {
		return err
	}

	//creating a user address with this given value
	var userAddress = domain.UserAddress{
		UserID:    userID,
		AddressID: addressID,
		IsDefault: isDefault,
	}

	// then update the address with user
	err = c.userRepo.SaveUserAddress(ctx, userAddress)

	if err != nil {
		return err
	}

	return nil
}

func (c *userUserCase) UpdateAddress(ctx context.Context, addressBody request.EditAddress, userID string) error {

	if exist, err := c.userRepo.IsAddressIDExist(ctx, addressBody.ID); err != nil {
		return err
	} else if !exist {
		return errors.New("invalid address id")
	}

	var address domain.Address
	address.ID = addressBody.ID
	address.LandMark = addressBody.LandMark
	address.Area = addressBody.Area
	address.City = addressBody.City
	address.Pincode = addressBody.Pincode
	address.CountryID = addressBody.CountryID
	address.Latitude = addressBody.Latitude
	address.Longitude = addressBody.Longitude
	address.PhoneNumber = addressBody.PhoneNumber
	address.AddressType = domain.AddressType(addressBody.AddressType)
	address.AddressLine1 = addressBody.AddressLine1
	address.AddressLine2 = addressBody.AddressLine2

	if err := c.userRepo.UpdateAddress(ctx, address); err != nil {
		return err
	}

	// check the user address need to set default or not if it need then set it as default
	if addressBody.IsDefault != nil && *addressBody.IsDefault {
		userAddress := domain.UserAddress{
			UserID:    userID,
			AddressID: address.ID,
			IsDefault: *addressBody.IsDefault,
		}

		err := c.userRepo.UpdateUserAddress(ctx, userAddress)
		if err != nil {
			return err
		}
	}
	log.Printf("successfully address saved for user with user_id %v", userID)
	return nil
}

// get all address
func (c *userUserCase) FindAddresses(ctx context.Context, userID string) ([]response.Address, error) {

	return c.userRepo.FindAllAddressByUserID(ctx, userID)
}

// to add new productItem to wishlist
func (c *userUserCase) SaveToWishList(ctx context.Context, wishList domain.WishList) error {

	// check the productItem already exist on wishlist for user
	checkWishList, err := c.userRepo.FindWishListItem(ctx, wishList.ProductItemID, wishList.UserID)
	if err != nil {
		return utils.PrependMessageToError(err, "failed to check product item already exist on wish list")
	}
	if checkWishList.ID != "" {
		return ErrExistWishListProductItem
	}

	err = c.userRepo.SaveWishListItem(ctx, wishList)
	if err != nil {
		return utils.PrependMessageToError(err, "failed to save product item on wish list")
	}

	return nil
}

// remove from wishlist
func (c *userUserCase) RemoveFromWishList(ctx context.Context, userID, productItemID string) error {

	err := c.userRepo.RemoveWishListItem(ctx, userID, productItemID)
	if err != nil {
		return utils.PrependMessageToError(err, "failed to remove product item form wish list")
	}

	return nil
}

func (c *userUserCase) FindAllWishListItems(ctx context.Context, userID string) ([]response.WishListItem, error) {

	wishListItems, err := c.userRepo.FindAllWishListItemsByUserID(ctx, userID)
	if err != nil {
		return nil, utils.PrependMessageToError(err, "failed to find wish list product items")
	}

	return wishListItems, nil
}

func (c *userUserCase) FindLocation(ctx context.Context, lat string, long string) {

	apiKey := "YOUR_API_KEY" // Replace with your actual API key
	client, err := maps.NewClient(maps.WithAPIKey(apiKey))
	if err != nil {
		log.Fatalf("fatal error: %s", err)
	}

	// Example: Reverse Geocoding coordinates to an address
	r := &maps.GeocodingRequest{
		LatLng: &maps.LatLng{
			Lat: 34.052235,
			Lng: -118.243683,
		},
	}
	resp, err := client.Geocode(context.Background(), r)
	if err != nil {
		log.Fatalf("fatal error: %s", err)
	}

	if len(resp) > 0 {
		address := resp[0]
		for _, component := range address.AddressComponents {
			for _, t := range component.Types {
				switch t {
				case "locality":
				case "administrative_area_level_1":
				case "country":
				}
			}
		}
	} else {
	}
}

func (u *userUserCase) UploadProfileImage(ctx context.Context, userID string, fileHeader *multipart.FileHeader, imageSize int64, filename string, headerContent string) (string, error) {
	key, err := u.imageUploader.SaveFile(ctx, fileHeader, cloud.SaveOptions{
		Namespace:   "user-profiles",
		Visibility:  cloud.VisibilityPrivate,
		ContentType: headerContent,
	})
	if err != nil {
		return "", utils.PrependMessageToError(err, "failed to save image on cloud storage")
	}
	url, err := u.imageUploader.PresignedURL(ctx, key, 12*time.Hour)
	if err != nil {
		return "", utils.PrependMessageToError(err, "failed to presign image URL")
	}
	return url, nil
}

func (c *userUserCase) GetSellersByRadius(ctx context.Context, reqData request.SellerRadiusRequest) (sellers []response.Shop, err error) {
	sellers, err = c.userRepo.FindSellersByRadius(ctx, reqData)

	if err != nil {
		return sellers, fmt.Errorf("failed to get sellers by radius \nerror:%v", err.Error())
	}

	log.Printf("successfully got sellers within %v km radius", reqData.RadiusKm)

	return sellers, nil
}

func (c *userUserCase) GetSellersByPincode(ctx context.Context, reqData request.SellerPincodeRequest) (sellers []response.Shop, err error) {
	sellers, err = c.userRepo.FindSellersByPincode(ctx, reqData)

	if err != nil {
		return sellers, fmt.Errorf("failed to get sellers by pincode \nerror:%v", err.Error())
	}

	log.Printf("successfully got sellers in pincode %v", reqData.Pincode)

	return sellers, nil
}

// PublicListShops proxies the read-only public directory listing (no auth path).
func (c *userUserCase) PublicListShops(ctx context.Context, city, category string, limit, offset int) ([]response.PublicShop, error) {
	return c.userRepo.PublicListShops(ctx, city, category, limit, offset)
}

// PublicListProducts proxies the read-only public product listing (no auth path).
func (c *userUserCase) PublicListProducts(ctx context.Context, city, category, shopID string, limit, offset int) ([]response.PublicProduct, error) {
	products, err := c.userRepo.PublicListProducts(ctx, city, category, shopID, limit, offset)
	if err != nil {
		return products, err
	}
	return withPublicEnquiryMode(ctx, c.enquiry, products), nil
}

func (c *userUserCase) SearchShopList(ctx context.Context, reqData request.SearchShopListRequest) (shops []response.Shop, err error) {
	shops, err = c.userRepo.SearchShopList(ctx, reqData)

	if err != nil {
		return shops, fmt.Errorf("failed to search shops \nerror:%v", err.Error())
	}

	log.Printf("successfully searched shops with query: %s, latitude: %f, longitude: %f, radius: %f", reqData.Query, reqData.Latitude, reqData.Longitude, reqData.Radius)

	return shops, nil
}

func (c *userUserCase) GetProductItemsByDepartment(ctx context.Context, documentID string) ([]response.ProductItems, error) {
	items, err := c.productRepo.GetProductItemsByDepartment(ctx, documentID)
	if err != nil {
		return items, err
	}
	return withEnquiryMode(ctx, c.enquiry, items), nil
}

func (c *userUserCase) GetProductItemsByCategory(ctx context.Context, categoryID string) ([]response.ProductItems, error) {
	items, err := c.productRepo.GetProductItemsByCategory(ctx, categoryID)
	if err != nil {
		return items, err
	}
	return withEnquiryMode(ctx, c.enquiry, items), nil
}

func (c *userUserCase) GetProductItemsBySubCategory(ctx context.Context, subCategoryID string) ([]response.ProductItems, error) {
	items, err := c.productRepo.GetProductItemsBySubCategory(ctx, subCategoryID)
	if err != nil {
		return items, err
	}
	return withEnquiryMode(ctx, c.enquiry, items), nil
}

func (c *userUserCase) GetProductItemsByShop(ctx context.Context, adminID string) ([]response.ProductItems, error) {
	items, err := c.productRepo.GetProductItemsByShop(ctx, adminID)
	if err != nil {
		return items, err
	}
	return withEnquiryMode(ctx, c.enquiry, items), nil
}

func (c *userUserCase) GetShopByID(ctx context.Context, shopID string, withProducts bool) (response.Shop, error) {
	shop, err := c.userRepo.FindShopByID(ctx, shopID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.Shop{}, ErrShopNotAvailable
		}
		return response.Shop{}, fmt.Errorf("failed to find shop by ID: %v", err)
	}

	// Store discount is a single-row lookup — always included, negligible cost.
	if d, err := c.userRepo.GetStoreDiscountByShopID(ctx, shopID); err == nil {
		shop.StoreDiscount = d
	}

	// Products are opt-in; the query is expensive (offer subqueries per row).
	// Cap at 50 to avoid unbounded payloads on shops with many products.
	if withProducts {
		pagination := &request.Pagination{Limit: 50, Offset: 0}
		if items, err := c.productRepo.FindAllProductItems(ctx, "", "", nil, nil, nil, "true", "created_at", pagination, shopID, true); err == nil {
			shop.Products = withEnquiryMode(ctx, c.enquiry, items)
		}
	}

	return shop, nil
}
