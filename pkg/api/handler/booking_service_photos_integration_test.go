//go:build integration

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingaccess"
	"github.com/rohit221990/mandi-backend/pkg/service/bookingphotos"
	"github.com/rohit221990/mandi-backend/pkg/service/cloud"
	"github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type photoAdmin struct {
	interfaces.BookingAdminUseCase
	shop     string
	services []domain.BookingService
}

func (a photoAdmin) ShopIDForAdmin(context.Context, string) (string, error) { return a.shop, nil }
func (a photoAdmin) ListServices(context.Context, string, bool) ([]domain.BookingService, error) {
	return a.services, nil
}

// memCloud keeps uploads in memory.
type memCloud struct{ files map[string]bool }

func (m *memCloud) SaveFile(_ context.Context, fh *multipart.FileHeader, _ cloud.SaveOptions) (string, error) {
	k := fmt.Sprintf("booking-services/%d-%s", time.Now().UnixNano(), fh.Filename)
	m.files[k] = true
	return k, nil
}
func (m *memCloud) SaveBytes(context.Context, []byte, cloud.SaveOptions) (string, error) {
	return "", nil
}
func (m *memCloud) PublicURL(k string) string { return "https://cdn.test/" + k }
func (m *memCloud) PresignedURL(context.Context, string, time.Duration, ...string) (string, error) {
	return "", nil
}
func (m *memCloud) DeleteObject(_ context.Context, k string) error        { delete(m.files, k); return nil }
func (m *memCloud) ListObjects(context.Context, string) ([]string, error) { return nil, nil }
func (m *memCloud) GetBytes(context.Context, string) ([]byte, error)      { return nil, nil }

func upload(r *gin.Engine, path, field, filename string, body []byte) (int, map[string]any) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": filename}))
	part, _ := w.CreatePart(h)
	part.Write(body)
	w.Close()
	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// A tiny valid PNG.
var png1x1 = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89}

func TestServicePhotos_UploadListDeleteOverHTTP(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	down, _ := os.ReadFile("../../db/migrations/000080_booking_service_photos.down.sql")
	up, _ := os.ReadFile("../../db/migrations/000080_booking_service_photos.up.sql")
	db.Exec(`CREATE TABLE IF NOT EXISTS booking_services (id varchar(32) primary key, shop_id varchar(32))`)
	db.Exec(string(down))
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	shop, svc := fmt.Sprintf("shp-%d", time.Now().UnixNano()), fmt.Sprintf("svc-%d", time.Now().UnixNano())
	db.Exec(`INSERT INTO booking_services (id, shop_id) VALUES (?,?)`, svc, shop)

	cs := &memCloud{files: map[string]bool{}}
	h := NewBookingSellerHandler(photoAdmin{shop: shop, services: []domain.BookingService{{ID: svc, ShopID: shop}}},
		nil, nil, "s", cs, bookingaccess.New(nil), bookingphotos.New(db))
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userId", "owner") })
	r.GET("/s/:id/photos", h.ListServicePhotos)
	r.POST("/s/:id/photos", h.AddServicePhoto)
	r.DELETE("/s/:id/photos/:photo_id", h.DeleteServicePhoto)

	// Not an image: refused, nothing stored.
	if code, _ := upload(r, "/s/"+svc+"/photos", "image", "x.txt", []byte("hello, I am not a picture")); code != 400 {
		t.Fatalf("text file = %d", code)
	}
	// A picture of someone else's service is a 404.
	if code, _ := upload(r, "/s/other-service/photos", "image", "a.png", png1x1); code != 404 {
		t.Fatalf("foreign service = %d", code)
	}
	// Eight pictures fit, the ninth is refused and leaves no orphan file.
	var firstID float64
	for i := 0; i < bookingphotos.MaxPerService; i++ {
		code, res := upload(r, "/s/"+svc+"/photos", "image", fmt.Sprintf("p%d.png", i), png1x1)
		if code != 201 {
			t.Fatalf("upload %d = %d %v", i, code, res)
		}
		if i == 0 {
			firstID = res["data"].(map[string]any)["id"].(float64)
		}
	}
	files := len(cs.files)
	if code, _ := upload(r, "/s/"+svc+"/photos", "image", "ninth.png", png1x1); code != 409 {
		t.Fatalf("ninth = %d", code)
	}
	if len(cs.files) != files {
		t.Fatalf("a refused upload left a file behind")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/s/"+svc+"/photos", nil))
	var list map[string]any
	json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list["data"].([]any)) != 8 {
		t.Fatalf("list = %v", list)
	}
	// Delete one: the row and the file go.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("DELETE", fmt.Sprintf("/s/%s/photos/%d", svc, int64(firstID)), nil))
	if rec.Code != 200 || len(cs.files) != files-1 {
		t.Fatalf("delete = %d, files %d→%d", rec.Code, files, len(cs.files))
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("DELETE", fmt.Sprintf("/s/%s/photos/%d", svc, int64(firstID)), nil))
	if rec.Code != 404 {
		t.Fatalf("second delete = %d", rec.Code)
	}
}
