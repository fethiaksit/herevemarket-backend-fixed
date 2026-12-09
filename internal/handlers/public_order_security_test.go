package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"backend/internal/models"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestOrderTotalUsesExactCentsAndRejectsInvalidPrices(t *testing.T) {
	req := createOrderRequest{Customer: &createOrderCustomerRequest{Title: "Test", Detail: "Test"}, PaymentMethod: &createOrderPaymentMethodRequest{ID: "cash"}}
	order, err := buildOrderFromResolvedItems(req, []models.OrderItem{{Price: 0.1, Quantity: 1}, {Price: 0.2, Quantity: 1}})
	if err != nil || order.TotalPrice != 0.3 {
		t.Fatalf("expected exact 0.30, got %v, %v", order.TotalPrice, err)
	}
	for _, price := range []float64{0, -1, math.NaN(), math.Inf(1), math.MaxFloat64} {
		if _, err := buildOrderFromResolvedItems(req, []models.OrderItem{{Price: price, Quantity: 1}}); err == nil {
			t.Errorf("accepted invalid stored price %v", price)
		}
	}
}

func securityTestDB(t *testing.T) *mongo.Database {
	t.Helper()
	uri := os.Getenv("MONGO_SECURITY_TEST_URI")
	if uri == "" {
		t.Skip("set MONGO_SECURITY_TEST_URI to a disposable local replica set")
	}
	u, parseErr := url.Parse(uri)
	if parseErr != nil || u.Scheme != "mongodb" || u.Hostname() != "127.0.0.1" || u.Port() != "27029" || (u.Path != "" && u.Path != "/") {
		t.Fatal("refusing Mongo tests outside dedicated local replica set on 127.0.0.1:27029")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Ping(ctx, nil); err != nil {
		t.Fatal(err)
	}
	db := client.Database("central_erp_security_test_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = db.Drop(ctx)
		_ = client.Disconnect(ctx)
	})
	return db
}

func TestCreateOrderSecurityAgainstRealMongo(t *testing.T) {
	db := securityTestDB(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/orders", CreateOrder(db, "test-secret"))
	for _, active := range []bool{false, true} {
		t.Run(fmt.Sprintf("active_%v", active), func(t *testing.T) {
			id := primitive.NewObjectID()
			_, err := db.Collection("products").InsertOne(context.Background(), bson.M{"_id": id, "name": "ERP-aday", "price": 12.34, "stock": 10, "isActive": active, "isDeleted": false})
			if err != nil {
				t.Fatal(err)
			}
			payload := fmt.Sprintf(`{"items":[{"productId":%q,"name":"forged","price":0.01,"quantity":2}],"totalPrice":0.02,"customer":{"title":"PRIVATE-CUSTOMER-MARKER","detail":"PRIVATE-ADDRESS-MARKER"},"paymentMethod":{"id":"cash"}}`, id.Hex())
			var logs bytes.Buffer
			oldOutput := log.Writer()
			log.SetOutput(&logs)
			defer log.SetOutput(oldOutput)
			res := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(res, req)
			if strings.Contains(logs.String(), "PRIVATE-") {
				t.Error("customer payload was logged")
			}
			if !active {
				if res.Code < 400 {
					t.Errorf("inactive product ordered: HTTP %d", res.Code)
				}
				count, _ := db.Collection("orders").CountDocuments(context.Background(), bson.M{"items.productId": id})
				if count != 0 {
					t.Error("inactive order persisted")
				}
				var product models.Product
				_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": id}).Decode(&product)
				if product.Stock != 10 {
					t.Error("inactive stock changed")
				}
				return
			}
			if res.Code != http.StatusCreated {
				t.Fatalf("expected 201, got %d", res.Code)
			}
			var response struct {
				OrderID string `json:"orderId"`
			}
			if err = json.Unmarshal(res.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			orderID, _ := primitive.ObjectIDFromHex(response.OrderID)
			var order models.Order
			if err = db.Collection("orders").FindOne(context.Background(), bson.M{"_id": orderID}).Decode(&order); err != nil {
				t.Fatal(err)
			}
			if order.TotalPrice != 24.68 || len(order.Items) != 1 || order.Items[0].Name != "ERP-aday" || order.Items[0].Price != 12.34 {
				t.Errorf("trusted client pricing/name: %+v", order.Items)
			}
		})
	}
}

func TestPublicProductDetailHidesInactiveAndPrivateFields(t *testing.T) {
	db := securityTestDB(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/products/:id", GetPublicProduct(db))
	for _, active := range []bool{false, true} {
		id := primitive.NewObjectID()
		_, err := db.Collection("products").InsertOne(context.Background(), bson.M{"_id": id, "name": "Catalog", "price": 12.34, "stock": 10, "isActive": active, "purchase_price": 9.5, "supplier": "PRIVATE-SUPPLIER"})
		if err != nil {
			t.Fatal(err)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/products/"+id.Hex(), nil))
		want := http.StatusNotFound
		if active {
			want = http.StatusOK
		}
		if res.Code != want {
			t.Errorf("active=%v: expected %d, got %d", active, want, res.Code)
		}
		if strings.Contains(res.Body.String(), "purchase_price") || strings.Contains(res.Body.String(), "PRIVATE-SUPPLIER") {
			t.Error("private product fields exposed")
		}
	}
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/products/not-an-id", nil))
	if res.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", res.Code)
	}
}
