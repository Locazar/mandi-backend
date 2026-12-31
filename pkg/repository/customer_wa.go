package repository

import (
	"context"
	"time"

	"github.com/rohit221990/mandi-backend/pkg/domain"
	"github.com/rohit221990/mandi-backend/pkg/repository/interfaces"
	"gorm.io/gorm"
)

type customerWARepository struct{ db *gorm.DB }

func NewCustomerWARepository(db *gorm.DB) interfaces.CustomerWARepository {
	return &customerWARepository{db: db}
}

func (r *customerWARepository) ensureLogTable() error {
	if r.db.Migrator().HasTable(&domain.CustomerWALog{}) {
		return nil
	}
	return r.db.AutoMigrate(&domain.CustomerWALog{})
}

func (r *customerWARepository) ListCustomers(ctx context.Context, search string, limit, offset int) ([]domain.CustomerWACandidate, int64, error) {
	q := r.db.WithContext(ctx).Table("users").
		Select("id AS user_id, first_name, last_name, phone").
		Where("phone != '' AND deleted_at IS NULL")

	if search != "" {
		like := "%" + search + "%"
		q = q.Where("first_name ILIKE ? OR last_name ILIKE ? OR phone ILIKE ?", like, like, like)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var rows []domain.CustomerWACandidate
	err := q.Order("id DESC").Limit(limit).Offset(offset).Scan(&rows).Error
	return rows, total, err
}

func (r *customerWARepository) PhonesSentToday(ctx context.Context, phones []string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(phones) == 0 {
		return result, nil
	}
	if err := r.ensureLogTable(); err != nil {
		return nil, err
	}
	var sent []string
	err := r.db.WithContext(ctx).Model(&domain.CustomerWALog{}).
		Where("status = ? AND sent_date = ? AND phone IN ?", "sent", time.Now().Format("2006-01-02"), phones).
		Distinct("phone").
		Pluck("phone", &sent).Error
	if err != nil {
		return nil, err
	}
	for _, p := range sent {
		result[p] = true
	}
	return result, nil
}

func (r *customerWARepository) SaveLog(ctx context.Context, entry *domain.CustomerWALog) error {
	if err := r.ensureLogTable(); err != nil {
		return err
	}
	if entry.SentDate == "" {
		entry.SentDate = time.Now().Format("2006-01-02")
	}
	return r.db.WithContext(ctx).Create(entry).Error
}

func (r *customerWARepository) SentPhones(ctx context.Context, templateName string) ([]domain.CustomerWASentPhone, error) {
	if err := r.ensureLogTable(); err != nil {
		return nil, err
	}
	q := r.db.WithContext(ctx).Model(&domain.CustomerWALog{}).
		Select("phone, MAX(created_at) AS last_sent, COUNT(*) AS times").
		Where("status = ? AND phone <> ''", "sent")
	if templateName != "" {
		q = q.Where("template_name = ?", templateName)
	}
	var rows []domain.CustomerWASentPhone
	err := q.Group("phone").Scan(&rows).Error
	return rows, err
}

func (r *customerWARepository) ListLogs(ctx context.Context, limit int) ([]domain.CustomerWALog, error) {
	if err := r.ensureLogTable(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows []domain.CustomerWALog
	err := r.db.WithContext(ctx).Order("id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}
