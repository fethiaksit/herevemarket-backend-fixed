package erp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCatalogAdapterPreservesIdentityMoneyCampaignAndImage(t *testing.T) {
	var seen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.RawQuery
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("s", 32) {
			t.Error("missing service credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"7","name":"Ürün","barcode":"00123","category":"Gıda","sale_price":"10.20","price":"9.10","stock":"2.5","in_stock":true,"is_campaign":true,"is_active":true,"is_online_active":true,"image_url":"/api/product-images/test.jpg","purchase_price":"PRIVATE"}],"pagination":{"page":1,"limit":20,"total":1,"totalPages":1}}`)
	}))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	page, err := client.Products(context.Background(), url.Values{"search": {"00123"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 {
		t.Fatal("product missing")
	}
	p := page.Data[0]
	if p.ID != "7" || p.Barcode != "00123" || p.Price.String() != "10.20" || p.SalePrice.String() != "9.10" || !p.SaleEnabled || p.Stock.String() != "2.5" || !p.InStock || p.ImagePath != server.URL+"/api/product-images/test.jpg" {
		t.Errorf("bad mapping: %+v", p)
	}
	if seen != "search=00123" {
		t.Errorf("query lost: %s", seen)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "purchase_price") {
		t.Error("private ERP fields exposed")
	}
}

func TestCatalogAdapterRejectsInvalidDataAndUpstreamErrors(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"outage", `{"error":"private database info"}`, 503},
		{"bad_json", `not-json`, 200},
		{"fractional_money", `{"id":"1","name":"x","price":"1.005","sale_price":"2","stock":"1","is_active":true,"is_online_active":true}`, 200},
		{"unpublished", `{"id":"1","name":"x","price":"1","sale_price":"2","stock":"1","is_active":false,"is_online_active":true}`, 200},
		{"objectid", `{"id":"507f1f77bcf86cd799439011","name":"x","price":"1","sale_price":"2","stock":"1","is_active":true,"is_online_active":true}`, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); fmt.Fprint(w, test.body) }))
			defer server.Close()
			client, err := NewClient(Config{BaseURL: server.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = client.Product(context.Background(), "1"); err == nil {
				t.Fatal("accepted invalid ERP response")
			}
		})
	}
}

func TestCatalogAdapterTimeoutAndURLValidation(t *testing.T) {
	for _, base := range []string{"http://example.com", "https://user:password@example.com", "https://example.com?token=secret", "https://example.com/#fragment"} {
		if _, err := NewClient(Config{BaseURL: base, Token: strings.Repeat("s", 32), AllowLocalHTTP: true}); err == nil {
			t.Errorf("accepted unsafe config %s", base)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true, Timeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Product(context.Background(), "1"); err == nil {
		t.Fatal("timeout was ignored")
	}
}
