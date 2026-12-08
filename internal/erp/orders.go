package erp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("central ERP rejected request (HTTP %d, %s)", e.Status, e.Code)
}

type OrderCustomer struct {
	Title    string `json:"title" bson:"title"`
	Detail   string `json:"detail" bson:"detail"`
	Note     string `json:"note,omitempty" bson:"note,omitempty"`
	FullName string `json:"fullName,omitempty" bson:"fullName,omitempty"`
	Phone    string `json:"phone,omitempty" bson:"phone,omitempty"`
	Email    string `json:"email,omitempty" bson:"email,omitempty"`
}
type OrderRequestItem struct {
	ProductID json.Number `json:"product_id"`
	Quantity  string      `json:"quantity"`
}
type CreateOrderRequest struct {
	Principal     string             `json:"principal"`
	Source        string             `json:"source"`
	LegacyOrderID string             `json:"legacy_order_id"`
	UserID        string             `json:"user_id,omitempty"`
	Customer      OrderCustomer      `json:"customer"`
	PaymentMethod string             `json:"payment_method"`
	Items         []OrderRequestItem `json:"items"`
	ExpectedTotal *string            `json:"expected_total,omitempty"`
}
type OrderItemSnapshot struct {
	ProductID   string `json:"product_id"`
	Barcode     string `json:"barcode"`
	ProductName string `json:"product_name"`
	Quantity    string `json:"quantity"`
	UnitPrice   string `json:"unit_price"`
	LineTotal   string `json:"line_total"`
}
type OrderSnapshot struct {
	ID            string              `json:"id"`
	LegacyOrderID string              `json:"legacy_order_id"`
	UserID        string              `json:"user_id,omitempty"`
	Source        string              `json:"source"`
	Customer      OrderCustomer       `json:"customer"`
	PaymentMethod string              `json:"payment_method"`
	PaymentStatus string              `json:"payment_status"`
	Status        string              `json:"status"`
	TotalAmount   string              `json:"total_amount"`
	SaleID        *uint64             `json:"sale_id,omitempty"`
	Version       int64               `json:"version"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
	Items         []OrderItemSnapshot `json:"items"`
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var legacyPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{16,128}$`)

func ValidProductID(id string) bool { return validProductID(id) }
func ValidOrderKey(key string) bool { return keyPattern.MatchString(key) }
func ValidQuantity(q string) bool {
	v, err := decimalValue(q)
	return err == nil && v.Sign() > 0 && v.Cmp(big.NewRat(999999999999, 100)) <= 0
}
func ValidateOrderSnapshot(order OrderSnapshot) error {
	total, err := decimalValue(order.TotalAmount)
	if err != nil || total.Sign() <= 0 || total.Cmp(big.NewRat(999999999999, 100)) > 0 || !uuidPattern.MatchString(order.ID) || !legacyPattern.MatchString(order.LegacyOrderID) || (order.UserID != "" && !legacyPattern.MatchString(order.UserID)) || order.Version < 1 || (order.Source != "WEB" && order.Source != "MOBILE") || (order.PaymentMethod != "cash" && order.PaymentMethod != "card") || (order.PaymentStatus != "unpaid" && order.PaymentStatus != "paid") || (order.PaymentStatus == "paid" && (order.SaleID == nil || *order.SaleID == 0 || order.Status != "delivered")) || order.Customer.Title == "" || order.Customer.Detail == "" || order.CreatedAt.IsZero() || order.UpdatedAt.IsZero() || len(order.Items) < 1 || len(order.Items) > 100 {
		return ErrInvalidData
	}
	statuses := map[string]bool{"pending": true, "confirmed": true, "preparing": true, "ready": true, "out_for_delivery": true, "delivered": true, "cancelled": true}
	if !statuses[order.Status] {
		return ErrInvalidData
	}
	sum := new(big.Rat)
	seen := map[string]bool{}
	for _, item := range order.Items {
		price, e1 := decimalValue(item.UnitPrice)
		line, e2 := decimalValue(item.LineTotal)
		if e1 != nil || e2 != nil || price.Sign() <= 0 || line.Sign() <= 0 || !ValidQuantity(item.Quantity) || !validProductID(item.ProductID) || seen[item.ProductID] || item.ProductName == "" {
			return ErrInvalidData
		}
		seen[item.ProductID] = true
		sum.Add(sum, line)
	}
	if sum.Cmp(total) != 0 {
		return ErrInvalidData
	}
	return nil
}
func (c *Client) orderRequest(ctx context.Context, method, path string, body interface{}, key string) (OrderSnapshot, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return OrderSnapshot{}, ErrInvalidData
	}
	headers := map[string]string{}
	if key != "" {
		headers["Idempotency-Key"] = key
	}
	var order OrderSnapshot
	if err = c.requestWithHeaders(ctx, method, path, nil, bytes.NewReader(raw), headers, &order); err != nil {
		return order, err
	}
	return order, ValidateOrderSnapshot(order)
}
func (c *Client) CreateOrder(ctx context.Context, req CreateOrderRequest, key string) (OrderSnapshot, error) {
	if !ValidOrderKey(key) {
		return OrderSnapshot{}, ErrInvalidData
	}
	order, err := c.orderRequest(ctx, http.MethodPost, "/api/integration/orders", req, key)
	if err == nil && (order.Source != req.Source || order.UserID != req.UserID) {
		return order, ErrInvalidData
	}
	return order, err
}
func (c *Client) GetOrder(ctx context.Context, id string) (OrderSnapshot, error) {
	if !uuidPattern.MatchString(id) {
		return OrderSnapshot{}, ErrNotFound
	}
	var order OrderSnapshot
	if err := c.request(ctx, http.MethodGet, "/api/integration/orders/"+id, nil, nil, &order); err != nil {
		return order, err
	}
	if order.ID != id {
		return order, ErrInvalidData
	}
	return order, ValidateOrderSnapshot(order)
}
func (c *Client) SetOrderStatus(ctx context.Context, id, status string) (OrderSnapshot, error) {
	if !uuidPattern.MatchString(id) {
		return OrderSnapshot{}, ErrNotFound
	}
	order, err := c.orderRequest(ctx, http.MethodPut, "/api/integration/orders/"+id+"/status", map[string]string{"status": status}, "")
	if err == nil && order.ID != id {
		return order, ErrInvalidData
	}
	return order, err
}
func (c *Client) CollectOrder(ctx context.Context, id string) (OrderSnapshot, error) {
	if !uuidPattern.MatchString(id) {
		return OrderSnapshot{}, ErrNotFound
	}
	order, err := c.orderRequest(ctx, http.MethodPost, "/api/integration/orders/"+id+"/collect", struct{}{}, "")
	if err == nil && order.ID != id {
		return order, ErrInvalidData
	}
	return order, err
}

type OutboxEvent struct {
	ID      int64         `json:"id"`
	OrderID string        `json:"order_id"`
	Version int64         `json:"version"`
	Payload OrderSnapshot `json:"payload"`
}

func (c *Client) PendingOrderEvents(ctx context.Context) ([]OutboxEvent, error) {
	var result struct {
		Data []OutboxEvent `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/integration/outbox", url.Values{"limit": {"10"}}, nil, &result); err != nil {
		return nil, err
	}
	if result.Data == nil || len(result.Data) > 10 {
		return nil, ErrInvalidData
	}
	for _, event := range result.Data {
		if event.ID < 1 || event.OrderID != event.Payload.ID || event.Version != event.Payload.Version || ValidateOrderSnapshot(event.Payload) != nil {
			return nil, ErrInvalidData
		}
	}
	return result.Data, nil
}
func (c *Client) AckOrderEvent(ctx context.Context, id int64) error {
	if id < 1 {
		return ErrInvalidData
	}
	return c.request(ctx, http.MethodPost, "/api/integration/outbox/"+strconv.FormatInt(id, 10)+"/ack", nil, bytes.NewReader([]byte("{}")), nil)
}
