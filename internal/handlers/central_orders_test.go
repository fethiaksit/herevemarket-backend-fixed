package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend/internal/erp"
	"backend/internal/models"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func orderSnapshotFixture() erp.OrderSnapshot {
	return erp.OrderSnapshot{ID: "11111111-1111-4111-8111-111111111111", LegacyOrderID: primitive.NewObjectID().Hex(), Source: "WEB", Customer: erp.OrderCustomer{Title: "Test", Detail: "Test address", Phone: "05550000000"}, PaymentMethod: "cash", PaymentStatus: "unpaid", Status: "pending", TotalAmount: "10.20", Version: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(), Items: []erp.OrderItemSnapshot{{ProductID: "7", Barcode: "00123", ProductName: "Central product", Quantity: "1.00", UnitPrice: "10.20", LineTotal: "10.20"}}}
}
func TestCentralOrderProjectionPreservesHistoryAndRejectsStaleVersions(t *testing.T) {
	db := securityTestDB(t)
	h := NewCentralOrderHandler(nil, db)
	ctx := context.Background()
	order := orderSnapshotFixture()
	oldID := primitive.NewObjectID()
	_, err := db.Collection("orders").InsertOne(ctx, bson.M{"_id": oldID, "status": "delivered", "items": bson.A{bson.M{"productId": primitive.NewObjectID(), "name": "History", "price": 1.0, "quantity": 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.ProjectOrder(ctx, order); err != nil {
		t.Fatal(err)
	}
	newer := order
	newer.Version = 2
	newer.Status = "cancelled"
	for _, event := range []erp.OrderSnapshot{newer, newer, order} {
		if err = h.ProjectOrder(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	var stored models.Order
	id, _ := primitive.ObjectIDFromHex(order.LegacyOrderID)
	if err = db.Collection("orders").FindOne(ctx, bson.M{"_id": id}).Decode(&stored); err != nil {
		t.Fatal(err)
	}
	if stored.ERPOrderID != order.ID || stored.ERPVersion != 2 || stored.Status != "cancelled" {
		t.Fatalf("stale event overwrote current order: %+v", stored)
	}
	raw, err := json.Marshal(stored)
	if err != nil || !strings.Contains(string(raw), `"productId":"7"`) || !strings.Contains(string(raw), `"quantity":1.00`) {
		t.Errorf("central item compatibility: %s %v", raw, err)
	}
	count, _ := db.Collection("orders").CountDocuments(ctx, bson.M{})
	if count != 2 {
		t.Errorf("history lost or projection duplicated: %d", count)
	}
	collision := order
	collision.ID = "22222222-2222-4222-8222-222222222222"
	collision.LegacyOrderID = oldID.Hex()
	if err = h.ProjectOrder(ctx, collision); err == nil {
		t.Error("historical order was overwritten by ERP projection")
	}
}

func TestCentralOutboxRetriesWithoutAcknowledgingFailedProjection(t *testing.T) {
	db := securityTestDB(t)
	order := orderSnapshotFixture()
	acks := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/ack") {
			acks++
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": []erp.OutboxEvent{{ID: 1, OrderID: order.ID, Version: 1, Payload: order}}})
	}))
	defer upstream.Close()
	client, _ := erp.NewClient(erp.Config{BaseURL: upstream.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	h := NewCentralOrderHandler(client, nil)
	if err := h.SyncOutbox(context.Background()); err == nil || acks != 0 {
		t.Fatal("failed projection was acknowledged")
	}
	h.DB = db
	for i := 0; i < 2; i++ {
		if err := h.SyncOutbox(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	count, _ := db.Collection("orders").CountDocuments(context.Background(), bson.M{})
	if count != 1 || acks != 2 {
		t.Errorf("retry duplicated projection: count=%d acks=%d", count, acks)
	}
}

func TestCentralCheckoutUsesPostgresIdentityAndPriceNotMongo(t *testing.T) {
	db := securityTestDB(t)
	order := orderSnapshotFixture()
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/integration/orders" {
			t.Errorf("unexpected catalog/stock fallback: %s", r.URL.Path)
			w.WriteHeader(500)
			return
		}
		calls++
		var req erp.CreateOrderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if calls == 1 {
			order.LegacyOrderID = req.LegacyOrderID
		}
		if req.Source != "WEB" || len(req.Items) != 1 || req.Items[0].ProductID.String() != "7" || r.Header.Get("Idempotency-Key") != "same-attempt-key-123" {
			t.Errorf("invalid ERP request %+v", req)
		}
		_ = json.NewEncoder(w).Encode(order)
	}))
	defer upstream.Close()
	client, _ := erp.NewClient(erp.Config{BaseURL: upstream.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	h := NewCentralOrderHandler(client, db)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/orders", h.Create("test-secret"))
	payload := `{"source":"WEB","items":[{"productId":"7","quantity":1,"price":0.01,"name":"forged"}],"totalPrice":10.20,"customer":{"title":"Test","detail":"Address","phone":"05550000000"},"paymentMethod":{"id":"cash"}}`
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "/orders", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "same-attempt-key-123")
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != 201 || !strings.Contains(res.Body.String(), order.LegacyOrderID) {
			t.Fatalf("checkout failed: %d %s", res.Code, res.Body.String())
		}
	}
	var stored models.Order
	id, _ := primitive.ObjectIDFromHex(order.LegacyOrderID)
	if err := db.Collection("orders").FindOne(context.Background(), bson.M{"_id": id}).Decode(&stored); err != nil {
		t.Fatal(err)
	}
	if stored.TotalPrice != 10.2 || stored.Items[0].Name != "Central product" {
		t.Error("client supplied price/name were used")
	}
	count, _ := db.Collection("products").CountDocuments(context.Background(), bson.M{})
	if count != 0 {
		t.Error("a secondary Mongo catalog was created")
	}
}
