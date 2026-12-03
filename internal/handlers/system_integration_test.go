package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/crypto/bcrypt"

	"backend/internal/config"
	"backend/internal/handlers"
	"backend/internal/middleware"
	"backend/internal/models"
)

func TestFAZ023_RegisterPhoneLoginAndProfileFlow(t *testing.T) {
	_, _, r := setupTestEnv(t)

	// 1. Register user with phone number
	regResp := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     "Zeynep Kaya",
		"email":    "zeynep.faz023@test.local",
		"password": "StrongPassword2026!",
		"phone":    "0532 555 44 33",
	}, nil)
	if regResp.Code != http.StatusCreated {
		t.Fatalf("expected 201 on register, got %d: %s", regResp.Code, regResp.Body.String())
	}

	var regBody map[string]interface{}
	_ = json.Unmarshal(regResp.Body.Bytes(), &regBody)
	userObj, _ := regBody["user"].(map[string]interface{})
	if gotPhone, _ := userObj["phone"].(string); gotPhone != "0532 555 44 33" {
		t.Fatalf("expected phone persisted in register response, got %q", gotPhone)
	}
	if tok, _ := regBody["refreshToken"].(string); tok == "" {
		t.Fatalf("expected refreshToken in register response")
	}

	// 2. Login via email
	emailLogin := performJSONRequest(r, http.MethodPost, "/auth/login", map[string]interface{}{
		"email":    "zeynep.faz023@test.local",
		"password": "StrongPassword2026!",
	}, nil)
	if emailLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 on email login, got %d: %s", emailLogin.Code, emailLogin.Body.String())
	}

	// 3. Login via phone number in multiple Turkish formats and payload keys
	phoneCases := []map[string]interface{}{
		{"phone": "05325554433", "password": "StrongPassword2026!"},
		{"identifier": "+905325554433", "password": "StrongPassword2026!"},
		{"email": "532 555 44 33", "password": "StrongPassword2026!"},
	}
	for i, payload := range phoneCases {
		w := performJSONRequest(r, http.MethodPost, "/auth/login", payload, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("phone login case %d failed: got %d %s", i, w.Code, w.Body.String())
		}
		var body map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if tok, _ := body["accessToken"].(string); tok == "" {
			t.Fatalf("phone login case %d missing accessToken", i)
		}
	}

	// 4. Wrong password with phone returns 401
	badPhoneLogin := performJSONRequest(r, http.MethodPost, "/auth/login", map[string]interface{}{
		"phone":    "05325554433",
		"password": "WrongPassword2026!",
	}, nil)
	if badPhoneLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password on phone login, got %d", badPhoneLogin.Code)
	}
}

func TestFAZ023_MobileAdminUnifiedOrderAddressPriceStockCancelFlow(t *testing.T) {
	db, r, adminToken := setupFullAdminTestRouter(t)

	// Attach user routes + delivery-zones to the full router
	cfg := config.AppEnv
	r.GET("/delivery-zones", handlers.GetDeliveryZones())
	r.GET("/orders", middleware.UserAuth(cfg.JWTSecret), handlers.GetMyOrders(db))
	r.POST("/orders/:id/cancel", middleware.UserAuth(cfg.JWTSecret), handlers.CancelOrderHandler(db))
	userGroup := r.Group("/user")
	userGroup.Use(middleware.UserAuth(cfg.JWTSecret))
	{
		userGroup.GET("/addresses", handlers.GetUserAddresses(db))
		userGroup.POST("/addresses", handlers.CreateUserAddress(db))
		userGroup.PUT("/addresses/:id", handlers.UpdateUserAddress(db))
		userGroup.DELETE("/addresses/:id", handlers.DeleteUserAddress(db))
	}

	// 1. Seed a category & product via DB
	prodID := primitive.NewObjectID()
	_, err := db.Collection("products").InsertOne(context.Background(), models.Product{
		ID:          prodID,
		Name:        "Entegrasyon Test Süt 1L",
		Price:       49.90,
		SaleEnabled: false,
		SalePrice:   0,
		Category:    []string{"Süt Ürünleri"},
		Description: "Test ürünü",
		Barcode:     "8690230000001",
		Brand:       "TestMarka",
		ImagePath:   "uploads/products/demo_sut_1l.jpg",
		Stock:       20,
		InStock:     true,
		IsActive:    true,
		CreatedAt:   time.Now(),
	})
	if err != nil {
		t.Fatalf("failed to seed product: %v", err)
	}

	// 2. Mobile user registers
	regResp := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     "Ali Veli",
		"email":    "ali.faz023@test.local",
		"password": "MobileUser2026!",
		"phone":    "05331112233",
	}, nil)
	if regResp.Code != http.StatusCreated {
		t.Fatalf("register failed: %d %s", regResp.Code, regResp.Body.String())
	}
	var regData map[string]interface{}
	_ = json.Unmarshal(regResp.Body.Bytes(), &regData)
	userToken, _ := regData["accessToken"].(string)
	userHeaders := map[string]string{"Authorization": "Bearer " + userToken}
	adminHeaders := map[string]string{"Authorization": "Bearer " + adminToken}

	// 3. Invalid coordinates rejected with 400
	badAddr := performJSONRequest(r, http.MethodPost, "/user/addresses", map[string]interface{}{
		"title":     "Hatalı Konum",
		"detail":    "Test Mah. No:1",
		"latitude":  99.5,
		"longitude": 29.0,
	}, userHeaders)
	if badAddr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid latitude, got %d: %s", badAddr.Code, badAddr.Body.String())
	}

	// 4. Mobile user adds structured Turkish address with valid GPS coordinates
	lat, lng := 40.987654, 29.028123
	addrResp := performJSONRequest(r, http.MethodPost, "/user/addresses", map[string]interface{}{
		"title":        "Ev",
		"city":         "İstanbul",
		"district":     "Kadıköy",
		"neighborhood": "Caferağa Mah.",
		"street":       "Moda Cad.",
		"buildingNo":   "12",
		"floor":        "3",
		"apartmentNo":  "5",
		"detail":       "Caferağa Mah. Moda Cad. No:12 K:3 D:5 Kadıköy/İstanbul",
		"note":         "Kapıya bırakılabilir",
		"latitude":     lat,
		"longitude":    lng,
	}, userHeaders)
	if addrResp.Code != http.StatusCreated && addrResp.Code != http.StatusOK {
		t.Fatalf("create address failed: %d %s", addrResp.Code, addrResp.Body.String())
	}

	// 5. Mobile user creates order with idempotency key and structured coordinates
	orderPayload := map[string]interface{}{
		"items": []map[string]interface{}{
			{"productId": prodID.Hex(), "quantity": 3},
		},
		"paymentMethod": "card",
		"customer": map[string]interface{}{
			"title":        "Ev",
			"fullName":     "Ali Veli",
			"phone":        "05331112233",
			"city":         "İstanbul",
			"district":     "Kadıköy",
			"neighborhood": "Caferağa Mah.",
			"street":       "Moda Cad.",
			"buildingNo":   "12",
			"floor":        "3",
			"apartmentNo":  "5",
			"detail":       "Caferağa Mah. Moda Cad. No:12 K:3 D:5 Kadıköy/İstanbul",
			"note":         "Kapıya bırakılabilir",
			"latitude":     lat,
			"longitude":    lng,
		},
	}
	idemHeaders := map[string]string{
		"Authorization":   "Bearer " + userToken,
		"Idempotency-Key": "faz023-idem-order-001",
	}
	orderResp := performJSONRequest(r, http.MethodPost, "/orders", orderPayload, idemHeaders)
	if orderResp.Code != http.StatusCreated && orderResp.Code != http.StatusOK {
		t.Fatalf("create order failed: %d %s", orderResp.Code, orderResp.Body.String())
	}
	var orderBody map[string]interface{}
	_ = json.Unmarshal(orderResp.Body.Bytes(), &orderBody)
	orderID, _ := orderBody["orderId"].(string)
	if orderID == "" {
		orderID, _ = orderBody["id"].(string)
	}
	if orderID == "" {
		if d, ok := orderBody["data"].(map[string]interface{}); ok {
			orderID, _ = d["id"].(string)
		}
	}
	if orderID == "" {
		t.Fatalf("missing orderId in order response: %s", orderResp.Body.String())
	}

	// Idempotent replay with same key must NOT deduct stock a second time
	replayResp := performJSONRequest(r, http.MethodPost, "/orders", orderPayload, idemHeaders)
	if replayResp.Code != http.StatusOK && replayResp.Code != http.StatusCreated {
		t.Fatalf("idempotent replay failed: %d %s", replayResp.Code, replayResp.Body.String())
	}

	// Verify stock deducted exactly once (20 - 3 = 17)
	var pAfterOrder models.Product
	_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": prodID}).Decode(&pAfterOrder)
	if pAfterOrder.Stock != 17 {
		t.Fatalf("expected stock 17 after idempotent order, got %d", pAfterOrder.Stock)
	}

	// 6. Admin panel sees the created order with structured address & GPS coordinates
	adminOrdersResp := performJSONRequest(r, http.MethodGet, "/admin/api/orders?page=1&limit=10", nil, adminHeaders)
	if adminOrdersResp.Code != http.StatusOK {
		t.Fatalf("admin orders list failed: %d %s", adminOrdersResp.Code, adminOrdersResp.Body.String())
	}
	var adminOrdersData struct {
		Data []struct {
			ID      string `json:"id"`
			Address *struct {
				City         string   `json:"city"`
				District     string   `json:"district"`
				Neighborhood string   `json:"neighborhood"`
				Latitude     *float64 `json:"latitude"`
				Longitude    *float64 `json:"longitude"`
			} `json:"address"`
		} `json:"data"`
	}
	_ = json.Unmarshal(adminOrdersResp.Body.Bytes(), &adminOrdersData)
	if len(adminOrdersData.Data) != 1 || adminOrdersData.Data[0].Address == nil {
		t.Fatalf("expected 1 order with address in admin list, got %s", adminOrdersResp.Body.String())
	}
	addr := adminOrdersData.Data[0].Address
	if addr.City != "İstanbul" || addr.District != "Kadıköy" || addr.Latitude == nil || *addr.Latitude != lat {
		t.Fatalf("unexpected admin order address/coords: %+v", addr)
	}

	// 7. Admin updates product price & stock -> mobile public API reflects it immediately
	adminUpdateResp := performJSONRequest(r, http.MethodPut, "/admin/api/products/"+prodID.Hex(), map[string]interface{}{
		"price":       59.90,
		"saleEnabled": true,
		"salePrice":   44.90,
		"stock":       25,
	}, adminHeaders)
	if adminUpdateResp.Code != http.StatusOK {
		t.Fatalf("admin product update failed: %d %s", adminUpdateResp.Code, adminUpdateResp.Body.String())
	}

	mobileProdResp := performJSONRequest(r, http.MethodGet, "/products/"+prodID.Hex(), nil, nil)
	if mobileProdResp.Code != http.StatusOK {
		t.Fatalf("mobile get product failed: %d %s", mobileProdResp.Code, mobileProdResp.Body.String())
	}
	var mobileProd struct {
		Price       float64 `json:"price"`
		SaleEnabled bool    `json:"saleEnabled"`
		SalePrice   float64 `json:"salePrice"`
		Stock       int     `json:"stock"`
	}
	_ = json.Unmarshal(mobileProdResp.Body.Bytes(), &mobileProd)
	if mobileProd.Price != 59.90 || !mobileProd.SaleEnabled || mobileProd.SalePrice != 44.90 || mobileProd.Stock != 25 {
		t.Fatalf("mobile API did not reflect admin update: %+v", mobileProd)
	}

	// 8. Cancel order -> atomically restores stock once (25 + 3 = 28)
	cancel1 := performJSONRequest(r, http.MethodPost, "/orders/"+orderID+"/cancel", nil, userHeaders)
	if cancel1.Code != http.StatusOK {
		t.Fatalf("first cancel failed: %d %s", cancel1.Code, cancel1.Body.String())
	}
	// Second cancel must be idempotent (stock stays 28)
	cancel2 := performJSONRequest(r, http.MethodPost, "/orders/"+orderID+"/cancel", nil, userHeaders)
	if cancel2.Code != http.StatusOK {
		t.Fatalf("second idempotent cancel failed: %d %s", cancel2.Code, cancel2.Body.String())
	}

	var pAfterCancel models.Product
	_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": prodID}).Decode(&pAfterCancel)
	if pAfterCancel.Stock != 28 {
		t.Fatalf("expected stock 28 after cancel & idempotent retry, got %d", pAfterCancel.Stock)
	}
}

func TestFAZ023_AdminStagingPrefixCookieAndRateLimitIsolation(t *testing.T) {
	_, db, _ := setupTestEnv(t)
	cfg := config.AppEnv

	// Seed admin
	hash, _ := bcrypt.GenerateFromPassword([]byte("AdminPass123!"), bcrypt.DefaultCost)
	isActive := true
	_, _ = db.Collection("users").InsertOne(context.Background(), models.User{
		ID:           primitive.NewObjectID(),
		Email:        "staging.admin@test.local",
		PasswordHash: string(hash),
		Name:         "Staging Admin",
		Role:         "admin",
		IsActive:     &isActive,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	})

	r := gin.New()
	r.GET("/", handlers.Home())
	limiter := middleware.NewIPRateLimiter(time.Minute, 3)
	r.POST("/admin/login", limiter.Middleware(), handlers.AdminLogin(db, cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL))

	// 1. Staging prefix redirect isolation
	reqHome := httptest.NewRequest(http.MethodGet, "/", nil)
	reqHome.Header.Set("X-Forwarded-Prefix", "/staging")
	wHome := httptest.NewRecorder()
	r.ServeHTTP(wHome, reqHome)
	if wHome.Code != http.StatusFound || wHome.Header().Get("Location") != "/staging/admin/login" {
		t.Fatalf("expected 302 -> /staging/admin/login, got %d -> %q", wHome.Code, wHome.Header().Get("Location"))
	}

	// 2. Staging cookie isolation (refresh_token_staging on Path=/staging)
	wStaging := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "staging.admin@test.local",
		"password": "AdminPass123!",
	}, map[string]string{"X-Forwarded-Prefix": "/staging"})
	if wStaging.Code != http.StatusOK {
		t.Fatalf("staging admin login failed: %d", wStaging.Code)
	}
	stagingCookies := strings.Join(wStaging.Header().Values("Set-Cookie"), "; ")
	if !strings.Contains(stagingCookies, "refresh_token_staging=") || !strings.Contains(stagingCookies, "Path=/staging") {
		t.Fatalf("expected isolated staging refresh cookie, got %q", stagingCookies)
	}

	// 3. Default cookie isolation (refresh_token on Path=/)
	wDefault := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "staging.admin@test.local",
		"password": "AdminPass123!",
	}, nil)
	if wDefault.Code != http.StatusOK {
		t.Fatalf("default admin login failed: %d", wDefault.Code)
	}
	defaultCookies := strings.Join(wDefault.Header().Values("Set-Cookie"), "; ")
	if !strings.Contains(defaultCookies, "refresh_token=") || strings.Contains(defaultCookies, "refresh_token_staging=") {
		t.Fatalf("expected default refresh_token cookie without staging bleed, got %q", defaultCookies)
	}

	// 4. Rate limiter enforcement (3 allowed per IP; 4th must return 429)
	_ = performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "staging.admin@test.local",
		"password": "WrongPassword!",
	}, nil)
	wLimited := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "staging.admin@test.local",
		"password": "WrongPassword!",
	}, nil)
	if wLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 Too Many Requests on 4th login attempt, got %d", wLimited.Code)
	}
}
