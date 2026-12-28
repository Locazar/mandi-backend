package notification

import (
	"context"
	"fmt"
	"time"

	"cloud.google.com/go/firestore"
)

// CallRequestRecord is one customer "Request Call" document.
type CallRequestRecord struct {
	ID            string     `json:"id"`
	ShopID        string     `json:"shop_id"`
	ShopName      string     `json:"shop_name"`
	CustomerName  string     `json:"customer_name"`
	CustomerPhone string     `json:"customer_phone"`
	PreferredTime string     `json:"preferred_time"`
	CreatedAt     *time.Time `json:"created_at"`
}

// ListCallRequests reads the newest call requests from Firestore, newest first.
func ListCallRequests(ctx context.Context, limit int) ([]CallRequestRecord, error) {
	client, err := SharedFirestoreClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("firestore client: %w", err)
	}
	defer client.Close()

	docs, err := client.Collection("call_requests").
		OrderBy("created_at", firestore.Desc).Limit(limit).Documents(ctx).GetAll()
	if err != nil {
		return nil, fmt.Errorf("read call_requests: %w", err)
	}
	out := make([]CallRequestRecord, 0, len(docs))
	for _, d := range docs {
		out = append(out, callRequestFromDoc(d.Ref.ID, d.Data()))
	}
	return out, nil
}

// callRequestFromDoc tolerates missing or oddly typed fields: the documents
// are written by the public web app.
func callRequestFromDoc(id string, data map[string]interface{}) CallRequestRecord {
	str := func(k string) string { s, _ := data[k].(string); return s }
	r := CallRequestRecord{
		ID:            id,
		ShopID:        str("shop_id"),
		ShopName:      str("shop_name"),
		CustomerName:  str("customer_name"),
		CustomerPhone: str("customer_phone"),
		PreferredTime: str("preferred_time"),
	}
	if t, ok := data["created_at"].(time.Time); ok {
		r.CreatedAt = &t
	}
	return r
}
