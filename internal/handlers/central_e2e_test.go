package handlers

import (
	"backend/internal/database"
	"backend/internal/erp"
	"backend/internal/models"
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCentralCheckoutAcrossRealERPProcess(t *testing.T) {
	repo := os.Getenv("ERP_E2E_REPO")
	if repo == "" {
		t.Skip("set ERP_E2E_REPO, ERP_TEST_POSTGRES_DSN and MONGO_SECURITY_TEST_URI for opt-in cross-process E2E")
	}
	db := securityTestDB(t)
	if err := database.EnsureCentralOrderIndexes(db); err != nil {
		t.Fatal(err)
	}
	const token = "synthetic-local-e2e-service-token-only"
	ready := filepath.Join(t.TempDir(), "erp-ready")
	logFile, err := os.CreateTemp("", "central-erp-e2e-*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(logFile.Name())
	defer logFile.Close()
	cmd := exec.Command("go", "test", "./internal/handlers", "-run", "^TestERPHTTPFixtureProcess$", "-count=1", "-timeout=90s")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "ERP_E2E_READY_FILE="+ready, "ERP_E2E_TOKEN="+token)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	base := ""
	completed := false
	httpClient := &http.Client{Timeout: 5 * time.Second}
	defer func() {
		if completed {
			return
		}
		if base != "" {
			req, _ := http.NewRequest("POST", base+"/api/integration/__test_stop", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if res, e := httpClient.Do(req); e == nil {
				res.Body.Close()
			}
		}
		select {
		case err := <-done:
			if err != nil {
				data, _ := os.ReadFile(logFile.Name())
				t.Errorf("ERP fixture: %v\n%s", err, data)
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Error("ERP fixture did not stop cleanly")
		}
	}()
	deadline := time.After(30 * time.Second)
	for base == "" {
		select {
		case err := <-done:
			completed = true
			data, _ := os.ReadFile(logFile.Name())
			t.Fatalf("ERP exited before ready: %v\n%s", err, data)
		case <-deadline:
			t.Fatal("ERP startup deadline exceeded")
		default:
		}
		if data, e := os.ReadFile(ready); e == nil {
			base = string(data)
		} else {
			time.Sleep(50 * time.Millisecond)
		}
	}
	client, err := erp.NewClient(erp.Config{BaseURL: base, Token: token, AllowLocalHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	h := NewCentralOrderHandler(client, db)
	r := gin.New()
	r.POST("/orders", h.Create("test-secret"))
	r.GET("/orders", AdminGetOrders(db))
	r.PUT("/orders/:id/status", h.AdminStatus)
	r.POST("/orders/:id/collect", h.AdminCollect)
	server := httptest.NewServer(r)
	defer server.Close()
	request := func(method, path, body, key string, want int) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		res, e := httpClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, res.StatusCode, want, data)
		}
		out := map[string]any{}
		if e := json.Unmarshal(data, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	stats := func(orders, sales, out int64) int64 {
		t.Helper()
		req, _ := http.NewRequest("GET", base+"/api/integration/__test_stats", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, e := httpClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		var got struct {
			Orders, Sales, Out, Pending int64
			SaleItems                   int64 `json:"sale_items"`
		}
		if e = json.NewDecoder(res.Body).Decode(&got); e != nil {
			t.Fatal(e)
		}
		if got.Orders != orders || got.Sales != sales || got.Out != out || got.SaleItems != sales {
			t.Fatalf("ERP counts=%+v, want orders/sales/out=%d/%d/%d", got, orders, sales, out)
		}
		return got.Pending
	}
	payload := func(source string, qty int, total string) string {
		return fmt.Sprintf(`{"source":%q,"items":[{"productId":"1","quantity":%d,"price":0.01,"name":"forged"}],"totalPrice":%s,"customer":{"title":"Test","detail":"Test address","phone":"05550000000"},"paymentMethod":{"id":"cash"}}`, source, qty, total)
	}
	web := request("POST", "/orders", payload("WEB", 2, "17.00"), "web-e2e-key-00001", 201)
	request("PUT", "/orders/"+web["orderId"].(string)+"/status", `{"status":"confirmed"}`, "", 200)
	confirmed, _ := request("GET", "/orders?status=confirmed", "", "", 200)["data"].([]any)
	if len(confirmed) != 1 || confirmed[0].(map[string]any)["status"] != "confirmed" {
		t.Fatalf("canonical confirmed filter/DTO=%v", confirmed)
	}
	replay := request("POST", "/orders", payload("WEB", 2, "17.00"), "web-e2e-key-00001", 201)
	if web["orderId"] != replay["orderId"] {
		t.Fatal("retry created a new identity")
	}
	mobile := request("POST", "/orders", payload("MOBILE", 1, "8.50"), "mobile-e2e-key-00001", 201)
	request("POST", "/orders", payload("WEB", 1, "8.50"), "stock-e2e-key-00001", 409)
	stats(2, 0, 0)
	p, err := client.Product(context.Background(), "1")
	if err != nil || p.Stock.String() != "0" {
		t.Fatalf("reserved stock=%v err=%v", p.Stock, err)
	}
	request("PUT", "/orders/"+mobile["orderId"].(string)+"/status", `{"status":"cancelled"}`, "", 200)
	request("PUT", "/orders/"+mobile["orderId"].(string)+"/status", `{"status":"cancelled"}`, "", 200)
	p, err = client.Product(context.Background(), "1")
	if err != nil || p.Stock.String() != "1" {
		t.Fatalf("cancel stock=%v err=%v", p.Stock, err)
	}
	request("PUT", "/orders/"+web["orderId"].(string)+"/status", `{"status":"delivered"}`, "", 200)
	stats(2, 0, 1)
	for i := 0; i < 2; i++ {
		request("POST", "/orders/"+web["orderId"].(string)+"/collect", "{}", "", 200)
	}
	stats(2, 1, 1)
	if err = h.SyncOutbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stats(2, 1, 1) != 0 {
		t.Fatal("outbox was not acknowledged after durable projection")
	}
	listed := request("GET", "/orders?status=delivered", "", "", 200)
	rows := listed["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("delivered list=%v", rows)
	}
	row := rows[0].(map[string]any)
	if row["paymentStatus"] != "paid" || row["source"] != "WEB" || row["erpOrderId"] == "" || row["userPhone"] != "05550000000" {
		t.Fatalf("admin central fields=%v", row)
	}
	var projected []models.Order
	cur, err := db.Collection("orders").Find(context.Background(), bson.M{})
	if err != nil {
		t.Fatal(err)
	}
	defer cur.Close(context.Background())
	if err = cur.All(context.Background(), &projected); err != nil {
		t.Fatal(err)
	}
	if len(projected) != 2 {
		t.Fatalf("projected orders=%d", len(projected))
	}
	for _, o := range projected {
		if o.Items[0].Name != "Central E2E" || o.Items[0].Price != 8.5 {
			t.Fatal("client price/name reached projection")
		}
	}
	count, _ := db.Collection("products").CountDocuments(context.Background(), bson.M{})
	if count != 0 {
		t.Fatal("secondary Mongo catalog created")
	}
}
