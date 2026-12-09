package erp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const orderFixture = `{"id":"11111111-1111-4111-8111-111111111111","legacy_order_id":"507f1f77bcf86cd799439011","source":"WEB","customer":{"title":"Test","detail":"Test address"},"payment_method":"cash","payment_status":"unpaid","status":"pending","total_amount":"10.20","version":1,"created_at":"2026-12-07T10:00:00Z","updated_at":"2026-12-07T10:00:00Z","items":[{"product_id":"7","barcode":"00123","product_name":"Product","quantity":"1.00","unit_price":"10.20","line_total":"10.20"}]}`

func TestCreateCentralOrderForwardsIdempotencyAndExactDecimalDTO(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/integration/orders" || r.Header.Get("Idempotency-Key") != "same-attempt-key-123" {
			t.Error("idempotency contract lost")
		}
		var body map[string]interface{}
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["source"] != "WEB" {
			t.Error("source lost")
		}
		item := body["items"].([]interface{})[0].(map[string]interface{})
		if item["product_id"] != json.Number("7") || item["quantity"] != "1" {
			t.Errorf("numeric identity/quantity changed: %v", item)
		}
		fmt.Fprint(w, orderFixture)
	}))
	defer server.Close()
	client, _ := NewClient(Config{BaseURL: server.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	snapshot, err := client.CreateOrder(context.Background(), CreateOrderRequest{Source: "WEB", Items: []OrderRequestItem{{ProductID: json.Number("7"), Quantity: "1"}}}, "same-attempt-key-123")
	if err != nil || snapshot.TotalAmount != "10.20" || snapshot.LegacyOrderID != "507f1f77bcf86cd799439011" {
		t.Fatalf("order adapter: %+v %v", snapshot, err)
	}
}

func TestCentralOrderAdapterRejectsInvalidTotalsAndSanitizesConflicts(t *testing.T) {
	for _, test := range []struct {
		body   string
		status int
	}{
		{strings.Replace(orderFixture, `"total_amount":"10.20"`, `"total_amount":"0.01"`, 1), 200},
		{strings.Replace(orderFixture, `"quantity":"1.00"`, `"quantity":"NaN"`, 1), 200},
		{`{"code":"INSUFFICIENT_STOCK","error":"PRIVATE-DB-DIAGNOSTIC"}`, 409},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); fmt.Fprint(w, test.body) }))
		client, _ := NewClient(Config{BaseURL: server.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
		_, err := client.CreateOrder(context.Background(), CreateOrderRequest{}, "same-attempt-key-123")
		server.Close()
		if err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("unsafe ERP response accepted: %v", err)
		}
		if test.status == 409 {
			var apiError *APIError
			if !errors.As(err, &apiError) || apiError.Status != 409 || apiError.Code != "INSUFFICIENT_STOCK" {
				t.Errorf("conflict type lost: %v", err)
			}
		}
	}
}
