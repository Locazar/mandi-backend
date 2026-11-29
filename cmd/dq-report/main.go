// cmd/dq-report — data quality CSV report for shop_details.
//
// Usage:
//   DB_HOST=... DB_USER=... DB_PASSWORD=... DB_NAME=... DB_PORT=5432 \
//     go run ./cmd/dq-report > dq_report.csv
//
// Output columns: shop_id, shop_name, issue_type, detail
//
// Issue types emitted:
//   city_spelling    — city value not in the canonical set (flags Bangalore,
//                      Banglore, Bengaluru (alt spelling), etc.)
//   address_comma    — address contains ",," or has a trailing comma/space
//   zero_distance    — lat/lon exactly matches one of the known city centres
//   missing_photo    — shop_image_url is NULL or empty
//   missing_products — no product_items rows for this shop
//   missing_hours    — no shop_times rows for this shop
//
// This script opens the DB directly (no AutoMigrate / triggers) so it is safe
// to run against production.
package main

import (
	"encoding/csv"
	"fmt"
	"log"
	"math"
	"os"
	"strings"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// ---------------------------------------------------------------------------
// Canonical city list (lower-cased for comparison).
// ---------------------------------------------------------------------------

var canonicalCities = map[string]struct{}{
	"jaipur":      {},
	"ajmer":       {},
	"bhilwara":    {},
	"udaipur":     {},
	"kishangarh":  {},
	"gulabpura":   {},
	"barmer":      {},
	"banswara":    {},
	"bengaluru":   {},
	"jodhpur":     {},
	"kota":        {},
	"bikaner":     {},
	"alwar":       {},
	"sikar":       {},
	"pali":        {},
	"beawar":      {},
	"nagaur":      {},
	"hanumangarh": {},
	"tonk":        {},
	"chittorgarh": {},
	"rajsamand":   {},
	"bharatpur":   {},
	"sri ganganagar": {},
}

// Known city-centre coordinates (lat, lon) used to flag zero_distance.
// A shop whose lat/lon exactly matches a city centre almost certainly has the
// default "0,0" or city-centre placeholder set rather than a real GPS fix.
var cityCentres = []struct{ lat, lon float64 }{
	{26.9124, 75.7873}, // Jaipur
	{26.4499, 74.6399}, // Ajmer
	{25.3407, 74.6313}, // Bhilwara
	{24.5854, 73.7125}, // Udaipur
	{26.5905, 74.8608}, // Kishangarh
	{25.9086, 74.6589}, // Gulabpura
	{25.7521, 71.3967}, // Barmer
	{23.5461, 74.4349}, // Banswara
	{12.9716, 77.5946}, // Bengaluru
	{26.2389, 73.0243}, // Jodhpur
	{25.2138, 75.8648}, // Kota
	{28.0229, 73.3119}, // Bikaner
}

// haversineKm returns the great-circle distance in km between two points.
func haversineKm(aLat, aLon, bLat, bLon float64) float64 {
	const r = 6371.0
	dLat := (bLat - aLat) * math.Pi / 180
	dLon := (bLon - aLon) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(aLat*math.Pi/180)*math.Cos(bLat*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// atCityCentre returns true when the point is within 50 m of any known city
// centre (i.e. it was almost certainly copied from the city-centre coords).
func atCityCentre(lat, lon float64) bool {
	for _, c := range cityCentres {
		if haversineKm(lat, lon, c.lat, c.lon) < 0.05 {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// DB row types — only the columns we need.
// ---------------------------------------------------------------------------

type shopRow struct {
	ID                     string  `gorm:"column:id"`
	ShopName               string  `gorm:"column:shop_name"`
	City                   string  `gorm:"column:city"`
	AddressLine1           string  `gorm:"column:address_line1"`
	AddressLine2           string  `gorm:"column:address_line2"`
	ShopImageURL           string  `gorm:"column:shop_image_url"`
	Latitude               float64 `gorm:"column:latitude"`
	Longitude              float64 `gorm:"column:longitude"`
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	dsn := fmt.Sprintf(
		"host=%s user=%s dbname=%s port=%s password=%s sslmode=disable",
		getenv("DB_HOST", "localhost"),
		getenv("DB_USER", "postgres"),
		getenv("DB_NAME", "mandi"),
		getenv("DB_PORT", "5432"),
		getenv("DB_PASSWORD", ""),
	)
	if cert := os.Getenv("DB_SSL_ROOT_CERT"); cert != "" {
		dsn = strings.Replace(dsn, "sslmode=disable",
			fmt.Sprintf("sslmode=verify-full sslrootcert=%s", cert), 1)
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}

	// --- fetch all active shops -----------------------------------------
	var shops []shopRow
	if err := db.Raw(`
		SELECT id, shop_name, city, address_line1, address_line2,
		       COALESCE(shop_image_url, '') AS shop_image_url,
		       COALESCE(latitude,  0)       AS latitude,
		       COALESCE(longitude, 0)       AS longitude
		FROM   shop_details
		WHERE  shop_status = 'active'
		ORDER  BY shop_name
	`).Scan(&shops).Error; err != nil {
		log.Fatalf("query shops: %v", err)
	}

	// --- shops with ≥1 product ------------------------------------------
	var productShopIDs []string
	if err := db.Raw(`SELECT DISTINCT shop_id FROM product_items`).Scan(&productShopIDs).Error; err != nil {
		log.Fatalf("query product_items: %v", err)
	}
	hasProducts := make(map[string]bool, len(productShopIDs))
	for _, id := range productShopIDs {
		hasProducts[id] = true
	}

	// --- shops with ≥1 opening-hours entry ------------------------------
	var hoursShopIDs []string
	if err := db.Raw(`SELECT DISTINCT shop_id FROM shop_times`).Scan(&hoursShopIDs).Error; err != nil {
		log.Fatalf("query shop_times: %v", err)
	}
	hasHours := make(map[string]bool, len(hoursShopIDs))
	for _, id := range hoursShopIDs {
		hasHours[id] = true
	}

	// --- write CSV -------------------------------------------------------
	w := csv.NewWriter(os.Stdout)
	defer w.Flush()

	_ = w.Write([]string{"shop_id", "shop_name", "issue_type", "detail"})

	emit := func(id, name, issue, detail string) {
		_ = w.Write([]string{id, name, issue, detail})
	}

	for _, s := range shops {
		// city_spelling
		city := strings.TrimSpace(s.City)
		if _, ok := canonicalCities[strings.ToLower(city)]; !ok && city != "" {
			emit(s.ID, s.ShopName, "city_spelling",
				fmt.Sprintf("stored city=%q not in canonical set", city))
		}

		// address_comma
		addr := strings.TrimSpace(s.AddressLine1 + ", " + s.AddressLine2)
		if strings.Contains(addr, ",,") || strings.HasSuffix(strings.TrimRight(addr, " "), ",") {
			emit(s.ID, s.ShopName, "address_comma",
				fmt.Sprintf("address=%q", addr))
		}

		// zero_distance — lat/lon at a city centre or at 0,0
		if s.Latitude == 0 && s.Longitude == 0 {
			emit(s.ID, s.ShopName, "zero_distance", "lat=0 lon=0 (no GPS set)")
		} else if atCityCentre(s.Latitude, s.Longitude) {
			emit(s.ID, s.ShopName, "zero_distance",
				fmt.Sprintf("lat=%.4f lon=%.4f matches a city centre", s.Latitude, s.Longitude))
		}

		// missing_photo
		if strings.TrimSpace(s.ShopImageURL) == "" {
			emit(s.ID, s.ShopName, "missing_photo", "shop_image_url is empty")
		}

		// missing_products
		if !hasProducts[s.ID] {
			emit(s.ID, s.ShopName, "missing_products", "no product_items rows")
		}

		// missing_hours
		if !hasHours[s.ID] {
			emit(s.ID, s.ShopName, "missing_hours", "no shop_times rows")
		}
	}

	log.Printf("done: %d shops checked", len(shops))
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
