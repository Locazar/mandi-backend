package servicetypes

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// ErrHasProducts means the shop still lists products under the service, so
// removing it would leave those products without their category.
var ErrHasProducts = errors.New("service has products listed")

// Remove takes a service off the shop's list. In one transaction it:
//   - checks the sub-category is in the Services department (never a product
//     category) and that the shop has it;
//   - refuses when the shop lists products under it (ErrHasProducts);
//   - switches its booking service off, keeping the row, so existing and
//     upcoming appointments still point at it and adding the service again
//     brings back its duration and price;
//   - deletes the shop's link to it, so it leaves the Services tab.
//
// Removing a service the shop doesn't have returns ErrNotFound, so a retry
// after a dropped connection is reported, not silently repeated.
func (s *Store) Remove(ctx context.Context, shopID, subCategoryID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var linked int64
		if err := tx.Raw(`
			SELECT COUNT(*)
			FROM shop_departments sd
			JOIN sub_categories sc ON sc.id = sd.sub_category_id
			JOIN departments d ON d.id = sc.department_id
			WHERE sd.shop_id = ? AND sd.sub_category_id = ?
			  AND LOWER(TRIM(d.name)) = '`+DepartmentName+`'`,
			shopID, subCategoryID).Scan(&linked).Error; err != nil {
			return err
		}
		if linked == 0 {
			return ErrNotFound
		}
		var products int64
		if err := tx.Raw(`
			SELECT COUNT(*) FROM product_items WHERE shop_id = ? AND sub_category_id = ?`,
			shopID, subCategoryID).Scan(&products).Error; err != nil {
			return err
		}
		if products > 0 {
			return ErrHasProducts
		}
		if err := tx.Exec(`
			UPDATE booking_services SET active = FALSE, updated_at = NOW()
			WHERE shop_id = ? AND sub_category_id = ?`,
			shopID, subCategoryID).Error; err != nil {
			return err
		}
		return tx.Exec(`
			DELETE FROM shop_departments WHERE shop_id = ? AND sub_category_id = ?`,
			shopID, subCategoryID).Error
	})
}
