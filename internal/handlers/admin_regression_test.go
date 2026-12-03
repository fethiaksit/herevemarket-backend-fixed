package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/crypto/bcrypt"

	"backend/internal/config"
	"backend/internal/handlers"
	"backend/internal/middleware"
	"backend/internal/models"
)

func setupFullAdminTestRouter(t *testing.T) (*mongo.Database, *gin.Engine, string) {
	t.Helper()
	_, db, _ := setupTestEnv(t)

	cfg := config.AppEnv
	r := gin.New()
	r.Use(gin.Recovery())

	r.GET("/", handlers.Home())
	r.GET("/admin/login", handlers.AdminLoginPage)
	r.GET("/admin/categories", handlers.AdminCategoriesPage)
	r.GET("/admin/products", handlers.AdminProductsPage)
	r.GET("/admin/orders", handlers.AdminOrdersPage)
	r.GET("/admin/images", handlers.AdminImagesPage)

	r.POST("/auth/register", handlers.Register(db, cfg.JWTSecret, cfg.AccessTokenTTL))
	r.POST("/auth/login", handlers.Login(db, cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL))
	r.POST("/auth/refresh", handlers.Refresh(db, cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL))
	r.POST("/auth/logout", handlers.Logout(db))
	r.POST("/admin/login", handlers.AdminLogin(db, cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL))

	r.GET("/products", handlers.GetProducts(db))
	r.GET("/products/campaign", handlers.GetCampaignProducts(db))
	r.GET("/products/campaigns", handlers.GetCampaignProducts(db))
	r.GET("/products/:id", handlers.GetPublicProductByID(db))
	r.GET("/categories", handlers.GetCategories(db))
	r.POST("/orders", handlers.CreateOrder(db, cfg.JWTSecret))

	admin := r.Group("/admin/api")
	admin.Use(middleware.AdminAuth(cfg.JWTSecret))
	{
		admin.GET("/me", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})
		admin.GET("/products", handlers.GetAllProducts(db))
		admin.GET("/products/:id", handlers.GetProductByID(db))
		admin.POST("/products", handlers.CreateProduct(db))
		admin.PUT("/products/:id", handlers.UpdateProduct(db))
		admin.DELETE("/products/:id", handlers.DeleteProduct(db))

		admin.GET("/images/audit", handlers.AdminAuditProductImages(db))
		admin.POST("/products/:id/ai-image/generate", handlers.AdminGenerateProductAIImage(db))
		admin.POST("/products/:id/ai-image/approve", handlers.AdminApproveProductAIImage(db))
		admin.POST("/products/:id/ai-image/revert", handlers.AdminRevertProductImage(db))

		admin.GET("/categories", handlers.GetAllCategories(db))
		admin.POST("/categories", handlers.CreateCategory(db))
		admin.PUT("/categories/:id", handlers.UpdateCategory(db))
		admin.DELETE("/categories/:id", handlers.DeleteCategory(db))

		admin.GET("/orders", handlers.AdminGetOrders(db))
		admin.GET("/orders/:id", handlers.AdminGetOrderByID(db))
		admin.PUT("/orders/:id/status", handlers.AdminUpdateOrderStatus(db))
		admin.POST("/orders/:id/cancel", handlers.CancelOrderHandler(db))
		admin.DELETE("/orders/:id", handlers.DeleteOrder(db))
	}

	// Seed an admin account in `users` collection
	hash, err := bcrypt.GenerateFromPassword([]byte("AdminPass123!"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("failed to hash admin password: %v", err)
	}
	isActive := true
	_, err = db.Collection("users").InsertOne(context.Background(), models.User{
		ID:           primitive.NewObjectID(),
		Email:        "admin@herevemarket.com",
		PasswordHash: string(hash),
		Name:         "Sistem Yöneticisi",
		Role:         "admin",
		IsActive:     &isActive,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	})
	if err != nil {
		t.Fatalf("failed to seed admin user: %v", err)
	}

	loginResp := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "admin@herevemarket.com",
		"password": "AdminPass123!",
	}, nil)
	if loginResp.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d %s", loginResp.Code, loginResp.Body.String())
	}

	var loginData map[string]interface{}
	_ = json.Unmarshal(loginResp.Body.Bytes(), &loginData)
	token, _ := loginData["token"].(string)
	if token == "" {
		t.Fatalf("expected token from /admin/login, got %v", loginData)
	}

	return db, r, token
}

func performMultipartProductRequest(
	t *testing.T,
	r *gin.Engine,
	method, path, token string,
	fields map[string][]string,
	imageFilename string,
	imageContent []byte,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	for k, vals := range fields {
		for _, v := range vals {
			if err := writer.WriteField(k, v); err != nil {
				t.Fatalf("WriteField %s failed: %v", k, err)
			}
		}
	}

	if imageFilename != "" {
		part, err := writer.CreateFormFile("image", imageFilename)
		if err != nil {
			t.Fatalf("CreateFormFile failed: %v", err)
		}
		if _, err := io.Copy(part, bytes.NewReader(imageContent)); err != nil {
			t.Fatalf("Write image bytes failed: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("writer.Close failed: %v", err)
	}

	req := httptest.NewRequest(method, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// 1. Admin Login, Logout, Refresh, and Unauthorized Access Regression Tests
func TestAdminAuthLoginLogoutRefreshAndUnauthorized(t *testing.T) {
	_, r, adminToken := setupFullAdminTestRouter(t)

	// Invalid password -> 401
	badLogin := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "admin@herevemarket.com",
		"password": "WrongPassword!",
	}, nil)
	if badLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong admin password, got %d", badLogin.Code)
	}

	// Non-admin user trying /admin/login -> 401
	_ = performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     "Normal Müşteri",
		"email":    "customer@herevemarket.com",
		"password": "CustomerPass123!",
	}, nil)
	nonAdminLogin := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "customer@herevemarket.com",
		"password": "CustomerPass123!",
	}, nil)
	if nonAdminLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when non-admin logs into /admin/login, got %d", nonAdminLogin.Code)
	}

	// Valid admin login returns token, accessToken, refreshToken
	validLogin := performJSONRequest(r, http.MethodPost, "/admin/login", map[string]interface{}{
		"email":    "admin@herevemarket.com",
		"password": "AdminPass123!",
	}, nil)
	if validLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin login, got %d", validLogin.Code)
	}
	var loginPayload map[string]interface{}
	_ = json.Unmarshal(validLogin.Body.Bytes(), &loginPayload)
	refreshToken, _ := loginPayload["refreshToken"].(string)
	if refreshToken == "" {
		t.Fatal("expected refreshToken in admin login response")
	}

	// Verify /admin/api/me works with adminToken
	meResp := performJSONRequest(r, http.MethodGet, "/admin/api/me", nil, map[string]string{
		"Authorization": "Bearer " + adminToken,
	})
	if meResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on /admin/api/me, got %d", meResp.Code)
	}

	// Unauthorized access without token -> 401 across all admin API endpoints
	for _, ep := range []struct {
		Method string
		Path   string
	}{
		{http.MethodGet, "/admin/api/me"},
		{http.MethodGet, "/admin/api/products"},
		{http.MethodPost, "/admin/api/products"},
		{http.MethodGet, "/admin/api/categories"},
		{http.MethodPost, "/admin/api/categories"},
		{http.MethodGet, "/admin/api/orders"},
		{http.MethodGet, "/admin/api/images/audit"},
	} {
		w := performJSONRequest(r, ep.Method, ep.Path, nil, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on unauthenticated %s %s, got %d", ep.Method, ep.Path, w.Code)
		}
	}

	// Token refresh works for admin account and preserves admin role
	refreshResp := performJSONRequest(r, http.MethodPost, "/auth/refresh", map[string]interface{}{
		"refreshToken": refreshToken,
	}, nil)
	if refreshResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin token refresh, got %d %s", refreshResp.Code, refreshResp.Body.String())
	}
	var refreshed map[string]interface{}
	_ = json.Unmarshal(refreshResp.Body.Bytes(), &refreshed)
	newAccessToken, _ := refreshed["accessToken"].(string)
	newRefreshToken, _ := refreshed["refreshToken"].(string)

	meAfterRefresh := performJSONRequest(r, http.MethodGet, "/admin/api/me", nil, map[string]string{
		"Authorization": "Bearer " + newAccessToken,
	})
	if meAfterRefresh.Code != http.StatusOK {
		t.Fatalf("expected 200 on /admin/api/me with refreshed admin access token, got %d", meAfterRefresh.Code)
	}

	// Logout revokes the refresh token
	logoutResp := performJSONRequest(r, http.MethodPost, "/auth/logout", map[string]interface{}{
		"refreshToken": newRefreshToken,
	}, nil)
	if logoutResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d", logoutResp.Code)
	}

	refreshAfterLogout := performJSONRequest(r, http.MethodPost, "/auth/refresh", map[string]interface{}{
		"refreshToken": newRefreshToken,
	}, nil)
	if refreshAfterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when using refresh token after logout, got %d", refreshAfterLogout.Code)
	}
}

// 2. Category CRUD & Product CRUD, Search, Pagination, Sale Pricing, Stock, Barcode, and Image Upload Regression Tests
func TestAdminCategoryAndProductFullLifecycle(t *testing.T) {
	_, r, adminToken := setupFullAdminTestRouter(t)
	authHeaders := map[string]string{"Authorization": "Bearer " + adminToken}

	// Ensure upload dir is writable for tests (if /app/public is not writable on macOS host, check or create temp symlink/fallback)
	if err := os.MkdirAll("/app/public/uploads/products", 0o755); err != nil {
		// Wait: on macOS host /app might not exist! Let's check if saveImage fails when /app/public doesn't exist.
		t.Logf("note: /app/public/uploads/products mkdir returned: %v", err)
	}

	// 1. Create Category
	cat1Resp := performJSONRequest(r, http.MethodPost, "/admin/api/categories", map[string]interface{}{
		"name":     "Süt & Kahvaltılık",
		"isActive": true,
	}, authHeaders)
	if cat1Resp.Code != http.StatusCreated {
		t.Fatalf("create category failed: %d %s", cat1Resp.Code, cat1Resp.Body.String())
	}
	var cat1 models.Category
	_ = json.Unmarshal(cat1Resp.Body.Bytes(), &cat1)
	if cat1.ID.IsZero() || cat1.Name != "Süt & Kahvaltılık" {
		t.Fatalf("unexpected category created: %+v", cat1)
	}

	// Duplicate category name must return 409 Conflict
	dupCatResp := performJSONRequest(r, http.MethodPost, "/admin/api/categories", map[string]interface{}{
		"name": "Süt & Kahvaltılık",
	}, authHeaders)
	if dupCatResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate category, got %d", dupCatResp.Code)
	}

	// Second Category
	cat2Resp := performJSONRequest(r, http.MethodPost, "/admin/api/categories", map[string]interface{}{
		"name":     "İçecekler",
		"isActive": true,
	}, authHeaders)
	var cat2 models.Category
	_ = json.Unmarshal(cat2Resp.Body.Bytes(), &cat2)

	// List categories
	listCatResp := performJSONRequest(r, http.MethodGet, "/admin/api/categories", nil, authHeaders)
	if listCatResp.Code != http.StatusOK {
		t.Fatalf("list categories failed: %d", listCatResp.Code)
	}

	// Update category name
	updCatResp := performJSONRequest(r, http.MethodPut, "/admin/api/categories/"+cat2.ID.Hex(), map[string]interface{}{
		"name":     "Soğuk İçecekler",
		"isActive": true,
	}, authHeaders)
	if updCatResp.Code != http.StatusOK {
		t.Fatalf("update category failed: %d %s", updCatResp.Code, updCatResp.Body.String())
	}

	// Soft-delete category 2 -> sets isActive=false
	delCatResp := performJSONRequest(r, http.MethodDelete, "/admin/api/categories/"+cat2.ID.Hex(), nil, authHeaders)
	if delCatResp.Code != http.StatusNoContent {
		t.Fatalf("delete category failed: %d", delCatResp.Code)
	}

	// Public /categories only returns active categories (cat1)
	pubCatResp := performJSONRequest(r, http.MethodGet, "/categories", nil, nil)
	var pubCats []models.Category
	_ = json.Unmarshal(pubCatResp.Body.Bytes(), &pubCats)
	if len(pubCats) != 1 || pubCats[0].ID != cat1.ID {
		t.Fatalf("expected 1 active public category, got %+v", pubCats)
	}

	// 2. Create Product via multipart/form-data with image upload
	dummyWebP := []byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x000\x01\x00\x9d\x01*\x01\x00\x01\x00\x02\x004%\xa4\x00\x03p\x00\xfe\xfb\x94\x00\x00")
	createProdResp := performMultipartProductRequest(
		t,
		r,
		http.MethodPost,
		"/admin/api/products",
		adminToken,
		map[string][]string{
			"name":        {"Pınar Tam Yağlı Süt 1L"},
			"price":       {"49.90"},
			"saleEnabled": {"false", "true"},
			"salePrice":   {"39.90"},
			"category_id": {cat1.ID.Hex()},
			"stock":       {"25"},
			"barcode":     {"8690000123456"},
			"brand":       {"Pınar"},
			"description": {"Doğal tam yağlı UHT süt"},
			"isCampaign":  {"true"},
			"isActive":    {"true"},
		},
		"sut.webp",
		dummyWebP,
	)
	if createProdResp.Code != http.StatusCreated {
		t.Fatalf("create product failed: %d %s", createProdResp.Code, createProdResp.Body.String())
	}
	var createdProd models.Product
	_ = json.Unmarshal(createProdResp.Body.Bytes(), &createdProd)
	if createdProd.ID.IsZero() || !createdProd.SaleEnabled || createdProd.SalePrice != 39.90 || !createdProd.IsOnSale {
		t.Fatalf("unexpected created product state: %+v", createdProd)
	}
	if !strings.HasPrefix(createdProd.ImagePath, "uploads/products/") {
		t.Fatalf("expected imagePath under uploads/products/, got %q", createdProd.ImagePath)
	}

	// 3. Get Product By ID
	getProdResp := performJSONRequest(r, http.MethodGet, "/admin/api/products/"+createdProd.ID.Hex(), nil, authHeaders)
	if getProdResp.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/products/:id failed: %d", getProdResp.Code)
	}

	// 4. List & Search Products (by name and by barcode) + Category Filter + Pagination
	searchByName := performJSONRequest(r, http.MethodGet, "/admin/api/products?search=Pınar&page=1&limit=10", nil, authHeaders)
	if searchByName.Code != http.StatusOK {
		t.Fatalf("search product by name failed: %d", searchByName.Code)
	}
	var listPayload struct {
		Data       []models.Product       `json:"data"`
		Pagination map[string]interface{} `json:"pagination"`
	}
	_ = json.Unmarshal(searchByName.Body.Bytes(), &listPayload)
	if len(listPayload.Data) != 1 || listPayload.Data[0].Barcode != "8690000123456" {
		t.Fatalf("expected 1 product matching name search, got %+v", listPayload.Data)
	}

	searchByBarcode := performJSONRequest(r, http.MethodGet, "/admin/api/products?search=8690000123456&page=1&limit=10", nil, authHeaders)
	_ = json.Unmarshal(searchByBarcode.Body.Bytes(), &listPayload)
	if len(listPayload.Data) != 1 {
		t.Fatalf("expected 1 product matching barcode search, got %d", len(listPayload.Data))
	}

	// 5. Update Product Price, SalePrice, Stock, and Barcode (both JSON and Multipart)
	jsonUpdateResp := performJSONRequest(r, http.MethodPut, "/admin/api/products/"+createdProd.ID.Hex(), map[string]interface{}{
		"price":       54.90,
		"saleEnabled": true,
		"salePrice":   44.50,
		"stock":       12,
		"barcode":     "8690000999999",
	}, authHeaders)
	if jsonUpdateResp.Code != http.StatusOK {
		t.Fatalf("JSON update product failed: %d %s", jsonUpdateResp.Code, jsonUpdateResp.Body.String())
	}
	var updatedProd models.Product
	_ = json.Unmarshal(jsonUpdateResp.Body.Bytes(), &updatedProd)
	if updatedProd.Price != 54.90 || updatedProd.SalePrice != 44.50 || updatedProd.Stock != 12 || updatedProd.Barcode != "8690000999999" {
		t.Fatalf("unexpected updated product fields: %+v", updatedProd)
	}

	// Multipart update disabling sale price
	mpUpdateResp := performMultipartProductRequest(
		t,
		r,
		http.MethodPut,
		"/admin/api/products/"+createdProd.ID.Hex(),
		adminToken,
		map[string][]string{
			"name":        {"Pınar Tam Yağlı Süt 1L (Yeni)"},
			"price":       {"54.90"},
			"saleEnabled": {"false"},
			"salePrice":   {"0"},
			"category_id": {cat1.ID.Hex()},
			"stock":       {"30"},
			"brand":       {"Pınar"},
			"barcode":     {"8690000999999"},
			"description": {"Güncellenmiş açıklama"},
			"isActive":    {"true"},
			"isCampaign":  {"false"},
		},
		"",
		nil,
	)
	if mpUpdateResp.Code != http.StatusOK {
		t.Fatalf("Multipart update product failed: %d %s", mpUpdateResp.Code, mpUpdateResp.Body.String())
	}
	_ = json.Unmarshal(mpUpdateResp.Body.Bytes(), &updatedProd)
	if updatedProd.SaleEnabled || updatedProd.SalePrice != 0 || updatedProd.Stock != 30 {
		t.Fatalf("expected saleEnabled=false, salePrice=0, stock=30 after multipart update, got %+v", updatedProd)
	}

	// 6. Delete Product (soft delete)
	delProdResp := performJSONRequest(r, http.MethodDelete, "/admin/api/products/"+createdProd.ID.Hex(), nil, authHeaders)
	if delProdResp.Code != http.StatusOK {
		t.Fatalf("delete product failed: %d %s", delProdResp.Code, delProdResp.Body.String())
	}

	// Verify deleted product is excluded from list
	afterDelList := performJSONRequest(r, http.MethodGet, "/admin/api/products?page=1&limit=10", nil, authHeaders)
	_ = json.Unmarshal(afterDelList.Body.Bytes(), &listPayload)
	if len(listPayload.Data) != 0 {
		t.Fatalf("expected 0 active products after deletion, got %d", len(listPayload.Data))
	}
	_ = filepath.Clean(createdProd.ImagePath)
}

// 3. Admin Order Management Regression Tests (List, Filter, Detail, Status Update, Cancel/Delete with Stock Restore)
func TestAdminOrderManagementWorkflows(t *testing.T) {
	db, r, adminToken := setupFullAdminTestRouter(t)
	authHeaders := map[string]string{"Authorization": "Bearer " + adminToken}

	prodID := primitive.NewObjectID()
	_, err := db.Collection("products").InsertOne(context.Background(), bson.M{
		"_id":         prodID,
		"name":        "Çaykur Tiryaki 1Kg",
		"price":       195.00,
		"saleEnabled": false,
		"salePrice":   0,
		"stock":       10,
		"isActive":    true,
		"isDeleted":   false,
	})
	if err != nil {
		t.Fatalf("seed product failed: %v", err)
	}

	// Create 2 guest orders
	order1Resp := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{"productId": prodID.Hex(), "quantity": 2},
		},
		"customer": map[string]interface{}{
			"title":    "Ev",
			"fullName": "Ahmet Yılmaz",
			"detail":   "Atatürk Mah. Cumhuriyet Cad. No:15 D:4",
			"note":     "Bebek uyuyor, zile basmayın",
			"phone":    "05321112233",
		},
		"paymentMethod": "cash",
	}, nil)
	if order1Resp.Code != http.StatusCreated {
		t.Fatalf("order1 creation failed: %d %s", order1Resp.Code, order1Resp.Body.String())
	}
	var o1 map[string]interface{}
	_ = json.Unmarshal(order1Resp.Body.Bytes(), &o1)
	order1ID := o1["id"].(string)

	order2Resp := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{"productId": prodID.Hex(), "quantity": 3},
		},
		"customer": map[string]interface{}{
			"title":    "İşyeri",
			"fullName": "Ayşe Demir",
			"detail":   "Organize Sanayi Bölgesi 4. Cadde",
			"phone":    "05449998877",
		},
		"paymentMethod": "card",
	}, nil)
	var o2 map[string]interface{}
	_ = json.Unmarshal(order2Resp.Body.Bytes(), &o2)
	order2ID := o2["id"].(string)

	// Stock must now be 10 - 2 - 3 = 5
	var p models.Product
	_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": prodID}).Decode(&p)
	if p.Stock != 5 {
		t.Fatalf("expected stock=5 after 2 orders, got %d", p.Stock)
	}

	// 1. Admin list orders with pagination & filters
	listOrders := performJSONRequest(r, http.MethodGet, "/admin/api/orders?page=1&limit=20", nil, authHeaders)
	if listOrders.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/orders failed: %d", listOrders.Code)
	}
	var ordersPayload struct {
		Data       []map[string]interface{} `json:"data"`
		Pagination map[string]interface{}   `json:"pagination"`
	}
	_ = json.Unmarshal(listOrders.Body.Bytes(), &ordersPayload)
	if len(ordersPayload.Data) != 2 {
		t.Fatalf("expected 2 orders, got %d", len(ordersPayload.Data))
	}

	// Filter by paymentMethod=card
	cardOrders := performJSONRequest(r, http.MethodGet, "/admin/api/orders?paymentMethod=card", nil, authHeaders)
	_ = json.Unmarshal(cardOrders.Body.Bytes(), &ordersPayload)
	if len(ordersPayload.Data) != 1 || ordersPayload.Data[0]["id"].(string) != order2ID {
		t.Fatalf("expected 1 card order (%s), got %+v", order2ID, ordersPayload.Data)
	}

	// 2. Admin get order detail by ID
	detailResp := performJSONRequest(r, http.MethodGet, "/admin/api/orders/"+order1ID, nil, authHeaders)
	if detailResp.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/orders/:id failed: %d", detailResp.Code)
	}
	var detailData map[string]interface{}
	_ = json.Unmarshal(detailResp.Body.Bytes(), &detailData)
	addr, _ := detailData["address"].(map[string]interface{})
	if addr == nil || addr["fullText"] != "Atatürk Mah. Cumhuriyet Cad. No:15 D:4" || addr["note"] != "Bebek uyuyor, zile basmayın" {
		t.Fatalf("expected enriched address in order detail, got %+v", detailData)
	}

	// 3. Update status: pending -> approved -> delivered
	approveResp := performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+order1ID+"/status", map[string]interface{}{
		"status": "approved",
	}, authHeaders)
	if approveResp.Code != http.StatusOK {
		t.Fatalf("update status to approved failed: %d %s", approveResp.Code, approveResp.Body.String())
	}

	deliverResp := performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+order1ID+"/status", map[string]interface{}{
		"status": "delivered",
	}, authHeaders)
	if deliverResp.Code != http.StatusOK {
		t.Fatalf("update status to delivered failed: %d %s", deliverResp.Code, deliverResp.Body.String())
	}

	// Delivered order cannot transition back to pending or cancelled
	invalidTransResp := performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+order1ID+"/status", map[string]interface{}{
		"status": "cancelled",
	}, authHeaders)
	if invalidTransResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when cancelling delivered order via status update, got %d", invalidTransResp.Code)
	}

	// 4. Delete order2 (which is still pending) -> atomically restores 3 units of stock (5 -> 8) and deletes document
	delOrder2 := performJSONRequest(r, http.MethodDelete, "/admin/api/orders/"+order2ID, nil, authHeaders)
	if delOrder2.Code != http.StatusOK {
		t.Fatalf("DELETE /admin/api/orders/:id failed: %d %s", delOrder2.Code, delOrder2.Body.String())
	}
	_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": prodID}).Decode(&p)
	if p.Stock != 8 {
		t.Fatalf("expected stock=8 after deleting order2 (3 units restored), got %d", p.Stock)
	}
}
