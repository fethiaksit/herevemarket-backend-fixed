package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/config"
	"backend/internal/database"
	"backend/internal/handlers"
	"backend/internal/middleware"
	"backend/internal/models"
)

func setupFAZ03Router(t *testing.T) (*mongo.Database, *gin.Engine, string) {
	t.Helper()
	db, r, adminToken := setupFullAdminTestRouter(t)
	if err := database.EnsureCourierIndexes(db); err != nil {
		t.Fatalf("EnsureCourierIndexes failed: %v", err)
	}
	cfg := config.AppEnv

	r.GET("/delivery-zones", handlers.GetDeliveryZones())
	r.GET("/orders/:id/tracking", handlers.GetOrderTracking(db, cfg.JWTSecret))
	r.POST("/orders/:id/cancel", middleware.UserAuth(cfg.JWTSecret), handlers.CancelOrderHandler(db))

	user := r.Group("/user")
	user.Use(middleware.UserAuth(cfg.JWTSecret))
	{
		user.GET("/orders", handlers.GetMyOrders(db))
		user.GET("/orders/:id/tracking", handlers.GetOrderTracking(db, cfg.JWTSecret))
		user.POST("/addresses", handlers.CreateUserAddress(db))
	}

	admin := r.Group("/admin/api")
	admin.Use(middleware.AdminAuth(cfg.JWTSecret))
	{
		admin.GET("/orders/:id/status-history", handlers.AdminGetOrderStatusHistory(db))
		admin.POST("/orders/:id/assign-courier", handlers.AdminAssignCourier(db))
		admin.POST("/orders/:id/reassign-courier", handlers.AdminReassignCourier(db))
		admin.POST("/orders/:id/delivery-code/override", handlers.AdminOverrideDeliveryCode(db))
		admin.POST("/orders/:id/return-restock", handlers.AdminReturnFailedOrderRestock(db))
		admin.GET("/couriers", handlers.AdminListCouriers(db))
		admin.POST("/couriers", handlers.AdminCreateCourier(db))
		admin.GET("/couriers/:id", handlers.AdminGetCourierByID(db))
		admin.PUT("/couriers/:id", handlers.AdminUpdateCourier(db))
		admin.PATCH("/couriers/:id/status", handlers.AdminUpdateCourierStatus(db))
		admin.GET("/couriers/:id/orders", handlers.AdminGetCourierOrders(db))
		admin.GET("/deliveries", handlers.AdminListActiveDeliveries(db))
	}

	r.POST("/courier/auth/login", handlers.CourierLogin(db, cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL))
	r.POST("/courier/auth/refresh", handlers.CourierRefresh(db, cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL))
	r.POST("/courier/auth/logout", handlers.CourierLogout(db))

	courier := r.Group("/courier")
	courier.Use(middleware.CourierAuth(db, cfg.JWTSecret))
	{
		courier.GET("/me", handlers.CourierGetMe(db))
		courier.PATCH("/availability", handlers.CourierUpdateAvailability(db))
		courier.GET("/dashboard", handlers.CourierDashboard(db))
		courier.GET("/orders", handlers.CourierGetOrders(db))
		courier.GET("/orders/:id", handlers.CourierGetOrderByID(db))
		courier.POST("/orders/:id/accept", handlers.CourierAcceptOrder(db))
		courier.POST("/orders/:id/start", handlers.CourierStartDelivery(db))
		courier.POST("/orders/:id/complete", handlers.CourierCompleteOrder(db))
		courier.POST("/orders/:id/fail", handlers.CourierFailDelivery(db))
		courier.POST("/location", handlers.CourierUpdateLocation(db))
		courier.POST("/push-token", handlers.CourierRegisterPushToken(db))
		courier.DELETE("/push-token", handlers.CourierRemovePushToken(db))
		courier.GET("/history", handlers.CourierGetHistory(db))
	}

	return db, r, adminToken
}

func TestFAZ03_PhoneLoginSecurity_CollisionAndProdUnverifiedGuard(t *testing.T) {
	db, r, _ := setupFAZ03Router(t)

	// 1. Register user1 with phone
	w1 := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     "Kullanıcı Bir",
		"email":    "u1@test.local",
		"password": "StrongPassword2026!",
		"phone":    "0532 777 88 99",
	}, nil)
	if w1.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w1.Code, w1.Body.String())
	}

	// 2. Duplicate phone registration rejected with 409 PHONE_EXISTS
	wDup := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     "Kullanıcı İki",
		"email":    "u2@test.local",
		"password": "StrongPassword2026!",
		"phone":    "+905327778899",
	}, nil)
	if wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate phone registration, got %d: %s", wDup.Code, wDup.Body.String())
	}

	// 3. Production environment blocks unverified phone login with 403
	origEnv := config.AppEnv.Environment
	config.AppEnv.Environment = "production"
	wProdBlocked := performJSONRequest(r, http.MethodPost, "/auth/login", map[string]interface{}{
		"phone":    "05327778899",
		"password": "StrongPassword2026!",
	}, nil)
	if wProdBlocked.Code != http.StatusForbidden {
		config.AppEnv.Environment = origEnv
		t.Fatalf("expected 403 for unverified phone login in production, got %d: %s", wProdBlocked.Code, wProdBlocked.Body.String())
	}
	// Mark verified -> now allowed even in production
	_, _ = db.Collection("users").UpdateOne(context.Background(), bson.M{"email": "u1@test.local"}, bson.M{"$set": bson.M{"phoneVerified": true}})
	wProdOK := performJSONRequest(r, http.MethodPost, "/auth/login", map[string]interface{}{
		"phone":    "05327778899",
		"password": "StrongPassword2026!",
	}, nil)
	config.AppEnv.Environment = origEnv
	if wProdOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for verified phone login in production, got %d: %s", wProdOK.Code, wProdOK.Body.String())
	}

	// 4. Legacy collision across collections triggers 409 PHONE_LOGIN_AMBIGUOUS
	_, _ = db.Collection("customers").InsertOne(context.Background(), models.Customer{
		ID:        primitive.NewObjectID(),
		FirstName: "Legacy",
		LastName:  "Dup",
		Email:     "legacy.dup@test.local",
		Phone:     "05327778899",
		IsActive:  true,
		Role:      "customer",
	})
	wAmb := performJSONRequest(r, http.MethodPost, "/auth/login", map[string]interface{}{
		"phone":    "05327778899",
		"password": "StrongPassword2026!",
	}, nil)
	if wAmb.Code != http.StatusConflict {
		t.Fatalf("expected 409 for ambiguous phone login, got %d: %s", wAmb.Code, wAmb.Body.String())
	}
}

func TestFAZ03_CourierRoleIsolationAndDeactivationLockout(t *testing.T) {
	_, r, adminToken := setupFAZ03Router(t)
	adminHeaders := map[string]string{"Authorization": "Bearer " + adminToken}

	// 1. Admin creates courier
	cResp := performJSONRequest(r, http.MethodPost, "/admin/api/couriers", map[string]interface{}{
		"name":        "Mert Kurye",
		"email":       "mert.kurye@test.local",
		"phone":       "0533 222 11 00",
		"password":    "CourierPass2026!",
		"vehicleType": "motosiklet",
	}, adminHeaders)
	if cResp.Code != http.StatusCreated {
		t.Fatalf("create courier failed: %d %s", cResp.Code, cResp.Body.String())
	}
	var cData struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(cResp.Body.Bytes(), &cData)
	courierID := cData.Data.ID

	// 2. Courier logs in
	loginResp := performJSONRequest(r, http.MethodPost, "/courier/auth/login", map[string]interface{}{
		"phone":    "05332221100",
		"password": "CourierPass2026!",
	}, nil)
	if loginResp.Code != http.StatusOK {
		t.Fatalf("courier login failed: %d %s", loginResp.Code, loginResp.Body.String())
	}
	var loginBody map[string]interface{}
	_ = json.Unmarshal(loginResp.Body.Bytes(), &loginBody)
	cToken := loginBody["accessToken"].(string)
	cRefresh := loginBody["refreshToken"].(string)
	cHeaders := map[string]string{"Authorization": "Bearer " + cToken}

	// 3. Courier CANNOT access admin or customer endpoints
	if w := performJSONRequest(r, http.MethodGet, "/admin/api/couriers", nil, cHeaders); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when courier accesses admin API, got %d", w.Code)
	}
	if w := performJSONRequest(r, http.MethodGet, "/user/orders", nil, cHeaders); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when courier accesses customer API, got %d", w.Code)
	}

	// 4. Customer CANNOT access courier endpoints
	custReg := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     "Normal Müşteri",
		"email":    "cust.iso@test.local",
		"password": "CustomerPass2026!",
		"role":     "courier", // Must be ignored!
	}, nil)
	var custBody map[string]interface{}
	_ = json.Unmarshal(custReg.Body.Bytes(), &custBody)
	custToken := custBody["accessToken"].(string)
	if w := performJSONRequest(r, http.MethodGet, "/courier/me", nil, map[string]string{"Authorization": "Bearer " + custToken}); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when customer accesses courier API, got %d", w.Code)
	}

	// 5. Refresh rotation & reuse detection
	ref1 := performJSONRequest(r, http.MethodPost, "/courier/auth/refresh", map[string]interface{}{"refreshToken": cRefresh}, nil)
	if ref1.Code != http.StatusOK {
		t.Fatalf("courier refresh failed: %d %s", ref1.Code, ref1.Body.String())
	}
	var ref1Body map[string]interface{}
	_ = json.Unmarshal(ref1.Body.Bytes(), &ref1Body)
	cToken2 := ref1Body["accessToken"].(string)
	cRefresh2 := ref1Body["refreshToken"].(string)

	// Reusing old refresh token triggers TOKEN_REUSE_DETECTED and revokes family
	refReuse := performJSONRequest(r, http.MethodPost, "/courier/auth/refresh", map[string]interface{}{"refreshToken": cRefresh}, nil)
	if refReuse.Code != http.StatusUnauthorized || !strings.Contains(refReuse.Body.String(), "TOKEN_REUSE_DETECTED") {
		t.Fatalf("expected TOKEN_REUSE_DETECTED on courier refresh reuse, got %d %s", refReuse.Code, refReuse.Body.String())
	}
	if w := performJSONRequest(r, http.MethodPost, "/courier/auth/refresh", map[string]interface{}{"refreshToken": cRefresh2}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected rotated family token revoked after reuse attack, got %d", w.Code)
	}

	// 6. Deactivate courier -> existing unexpired access token is IMMEDIATELY rejected (403)
	deact := performJSONRequest(r, http.MethodPatch, "/admin/api/couriers/"+courierID+"/status", map[string]interface{}{"isActive": false}, adminHeaders)
	if deact.Code != http.StatusOK {
		t.Fatalf("deactivate courier failed: %d %s", deact.Code, deact.Body.String())
	}
	if w := performJSONRequest(r, http.MethodGet, "/courier/me", nil, map[string]string{"Authorization": "Bearer " + cToken2}); w.Code != http.StatusForbidden {
		t.Fatalf("expected immediate 403 for deactivated courier token, got %d %s", w.Code, w.Body.String())
	}
}

func TestFAZ03_FullDeliveryLifecycle_Concurrency_Code_Location_Tracking(t *testing.T) {
	db, r, adminToken := setupFAZ03Router(t)
	adminHeaders := map[string]string{"Authorization": "Bearer " + adminToken}

	// Seed product
	prodID := primitive.NewObjectID()
	_, _ = db.Collection("products").InsertOne(context.Background(), models.Product{
		ID: prodID, Name: "Süt 1L", Price: 50, Stock: 10, InStock: true, IsActive: true, CreatedAt: time.Now(),
	})

	// Create 2 couriers
	createCourier := func(name, email, phone string) (string, string) {
		w := performJSONRequest(r, http.MethodPost, "/admin/api/couriers", map[string]interface{}{
			"name": name, "email": email, "phone": phone, "password": "CourierPass2026!", "vehicleType": "motosiklet",
		}, adminHeaders)
		if w.Code != http.StatusCreated {
			t.Fatalf("create courier %s failed: %d %s", name, w.Code, w.Body.String())
		}
		var out struct{ Data struct{ ID string } }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		lw := performJSONRequest(r, http.MethodPost, "/courier/auth/login", map[string]interface{}{
			"email": email, "password": "CourierPass2026!",
		}, nil)
		var lb map[string]interface{}
		_ = json.Unmarshal(lw.Body.Bytes(), &lb)
		return out.Data.ID, lb["accessToken"].(string)
	}
	courier1ID, courier1Token := createCourier("Kurye A", "ka@test.local", "05310000001")
	courier2ID, courier2Token := createCourier("Kurye B", "kb@test.local", "05310000002")
	c1Headers := map[string]string{"Authorization": "Bearer " + courier1Token}
	c2Headers := map[string]string{"Authorization": "Bearer " + courier2Token}

	// Create 2 customers
	regCust := func(email, phone string) string {
		w := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
			"name": "Müşteri", "email": email, "phone": phone, "password": "CustomerPass2026!",
		}, nil)
		var b map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		return b["accessToken"].(string)
	}
	cust1Token := regCust("c1@test.local", "05320000001")
	cust2Token := regCust("c2@test.local", "05320000002")
	cust1Headers := map[string]string{"Authorization": "Bearer " + cust1Token}
	cust2Headers := map[string]string{"Authorization": "Bearer " + cust2Token}

	// Customer 1 creates order
	lat, lng := 40.9876, 29.0281
	orderResp := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items":         []map[string]interface{}{{"productId": prodID.Hex(), "quantity": 2}},
		"paymentMethod": "card",
		"customer": map[string]interface{}{
			"title": "Ev", "fullName": "Müşteri 1", "phone": "05320000001",
			"city": "İstanbul", "district": "Kadıköy", "neighborhood": "Moda",
			"detail": "Moda Cad. No:10", "latitude": lat, "longitude": lng,
		},
	}, cust1Headers)
	if orderResp.Code != http.StatusCreated {
		t.Fatalf("order create failed: %d %s", orderResp.Code, orderResp.Body.String())
	}
	var ob map[string]interface{}
	_ = json.Unmarshal(orderResp.Body.Bytes(), &ob)
	orderID := ob["id"].(string)

	// Invalid status transition: pending -> delivered directly must fail with 409
	if w := performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+orderID+"/status", map[string]interface{}{"status": "delivered"}, adminHeaders); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for pending -> delivered, got %d", w.Code)
	}

	// Valid transitions: pending -> confirmed -> preparing -> ready
	for _, st := range []string{"confirmed", "preparing", "ready"} {
		if w := performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+orderID+"/status", map[string]interface{}{"status": st}, adminHeaders); w.Code != http.StatusOK {
			t.Fatalf("transition to %s failed: %d %s", st, w.Code, w.Body.String())
		}
	}

	// Concurrent courier assignment race: 2 goroutines try to assign courier1 & courier2 simultaneously
	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes[0] = performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+orderID+"/assign-courier", map[string]interface{}{"courierId": courier1ID}, adminHeaders).Code
	}()
	go func() {
		defer wg.Done()
		codes[1] = performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+orderID+"/assign-courier", map[string]interface{}{"courierId": courier2ID}, adminHeaders).Code
	}()
	wg.Wait()
	okCount := 0
	conflictCount := 0
	for _, code := range codes {
		if code == http.StatusOK {
			okCount++
		} else if code == http.StatusConflict {
			conflictCount++
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("expected exactly 1 assign 200 and 1 conflict 409, got %v", codes)
	}

	// Ensure courier1 owns it (if courier2 won race, reassign to courier1)
	winnerHeaders := c1Headers
	loserHeaders := c2Headers
	if codes[1] == http.StatusOK {
		winnerHeaders = c2Headers
		loserHeaders = c1Headers
	}

	// Loser courier CANNOT view or start the order (403)
	if w := performJSONRequest(r, http.MethodGet, "/courier/orders/"+orderID, nil, loserHeaders); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unassigned courier order access, got %d", w.Code)
	}

	// Winner courier sees order WITHOUT deliveryCode ever leaked
	cOrderResp := performJSONRequest(r, http.MethodGet, "/courier/orders/"+orderID, nil, winnerHeaders)
	if cOrderResp.Code != http.StatusOK {
		t.Fatalf("courier get order failed: %d", cOrderResp.Code)
	}
	if strings.Contains(cOrderResp.Body.String(), "deliveryCode") || strings.Contains(cOrderResp.Body.String(), "codeHash") {
		t.Fatalf("SECURITY VIOLATION: deliveryCode leaked in courier API: %s", cOrderResp.Body.String())
	}

	// Accept & start delivery
	if w := performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/accept", nil, winnerHeaders); w.Code != http.StatusOK {
		t.Fatalf("courier accept failed: %d %s", w.Code, w.Body.String())
	}
	if w := performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/start", nil, winnerHeaders); w.Code != http.StatusOK {
		t.Fatalf("courier start failed: %d %s", w.Code, w.Body.String())
	}

	// Location validation: reject bad coords, implausible speed, future timestamp
	if w := performJSONRequest(r, http.MethodPost, "/courier/location", map[string]interface{}{"latitude": 99.0, "longitude": 29.0}, winnerHeaders); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid lat, got %d", w.Code)
	}
	if w := performJSONRequest(r, http.MethodPost, "/courier/location", map[string]interface{}{"latitude": 40.99, "longitude": 29.03, "speed": 120.0}, winnerHeaders); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for implausible speed, got %d", w.Code)
	}
	if w := performJSONRequest(r, http.MethodPost, "/courier/location", map[string]interface{}{"latitude": 40.99, "longitude": 29.03, "recordedAt": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339)}, winnerHeaders); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for future timestamp, got %d", w.Code)
	}

	// Valid live location update
	if w := performJSONRequest(r, http.MethodPost, "/courier/location", map[string]interface{}{
		"latitude": 40.9901, "longitude": 29.0291, "accuracy": 12.0, "speed": 8.5,
		"recordedAt": time.Now().UTC().Format(time.RFC3339),
	}, winnerHeaders); w.Code != http.StatusOK {
		t.Fatalf("valid location failed: %d %s", w.Code, w.Body.String())
	}

	// Stale offline location (10 min old) must NOT overwrite live location
	staleResp := performJSONRequest(r, http.MethodPost, "/courier/location", map[string]interface{}{
		"latitude": 40.1111, "longitude": 28.1111, "accuracy": 15.0,
		"recordedAt": time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339),
	}, winnerHeaders)
	if staleResp.Code != http.StatusOK || !strings.Contains(staleResp.Body.String(), `"updatedLive":false`) {
		t.Fatalf("stale location should not overwrite live location: %s", staleResp.Body.String())
	}

	// Customer 2 CANNOT track Customer 1's order (403)
	if w := performJSONRequest(r, http.MethodGet, "/user/orders/"+orderID+"/tracking", nil, cust2Headers); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-customer tracking, got %d", w.Code)
	}

	// Customer 1 sees live tracking, fresh courier location (40.9901), and 6-digit delivery code
	trackResp := performJSONRequest(r, http.MethodGet, "/user/orders/"+orderID+"/tracking", nil, cust1Headers)
	if trackResp.Code != http.StatusOK {
		t.Fatalf("customer tracking failed: %d %s", trackResp.Code, trackResp.Body.String())
	}
	var trackBody struct {
		Data struct {
			LiveTrackingActive bool   `json:"liveTrackingActive"`
			DeliveryCode       string `json:"deliveryCode"`
			CourierLocation    *struct {
				Latitude  float64 `json:"latitude"`
				Longitude float64 `json:"longitude"`
			} `json:"courierLocation"`
		} `json:"data"`
	}
	_ = json.Unmarshal(trackResp.Body.Bytes(), &trackBody)
	if !trackBody.Data.LiveTrackingActive || len(trackBody.Data.DeliveryCode) != 6 || trackBody.Data.CourierLocation == nil || trackBody.Data.CourierLocation.Latitude != 40.9901 {
		t.Fatalf("unexpected tracking payload: %s", trackResp.Body.String())
	}
	validCode := trackBody.Data.DeliveryCode

	// Wrong delivery code rejected with 400
	wrongCode := "000000"
	if wrongCode == validCode {
		wrongCode = "999999"
	}
	if w := performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/complete", map[string]interface{}{"deliveryCode": wrongCode}, winnerHeaders); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on wrong delivery code, got %d %s", w.Code, w.Body.String())
	}

	// Concurrent completion race with valid code: exactly 1 succeeds (200), 1 gets 409
	compCodes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		compCodes[0] = performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/complete", map[string]interface{}{"deliveryCode": validCode}, winnerHeaders).Code
	}()
	go func() {
		defer wg.Done()
		compCodes[1] = performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/complete", map[string]interface{}{"deliveryCode": validCode}, winnerHeaders).Code
	}()
	wg.Wait()
	compOK, compConflict := 0, 0
	for _, code := range compCodes {
		if code == http.StatusOK {
			compOK++
		} else if code == http.StatusConflict {
			compConflict++
		}
	}
	if compOK != 1 || compConflict != 1 {
		t.Fatalf("expected 1 concurrent completion 200 and 1 conflict 409, got %v", compCodes)
	}

	// After delivered: customer tracking MUST close live location & hide delivery code
	trackAfter := performJSONRequest(r, http.MethodGet, "/user/orders/"+orderID+"/tracking", nil, cust1Headers)
	_ = json.Unmarshal(trackAfter.Body.Bytes(), &trackBody)
	if trackBody.Data.LiveTrackingActive || trackBody.Data.CourierLocation != nil || trackBody.Data.DeliveryCode != "" {
		t.Fatalf("expected live tracking closed after delivered, got %s", trackAfter.Body.String())
	}

	// Courier history strips customer PII (phone must not appear)
	histResp := performJSONRequest(r, http.MethodGet, "/courier/history?range=today", nil, winnerHeaders)
	if histResp.Code != http.StatusOK || strings.Contains(histResp.Body.String(), "05320000001") {
		t.Fatalf("courier history leaked PII or failed: %d %s", histResp.Code, histResp.Body.String())
	}
}

func TestFAZ03_BruteForceLock_ExpiredCode_Reassign_FailRestock_And_Push(t *testing.T) {
	db, r, adminToken := setupFAZ03Router(t)
	adminHeaders := map[string]string{"Authorization": "Bearer " + adminToken}

	prodID := primitive.NewObjectID()
	_, _ = db.Collection("products").InsertOne(context.Background(), models.Product{
		ID: prodID, Name: "Zeytinyağı", Price: 300, Stock: 10, InStock: true, IsActive: true, CreatedAt: time.Now(),
	})

	createCourier := func(name, email, phone string) (string, string, string) {
		w := performJSONRequest(r, http.MethodPost, "/admin/api/couriers", map[string]interface{}{
			"name": name, "email": email, "phone": phone, "password": "CourierPass2026!", "vehicleType": "bisiklet",
		}, adminHeaders)
		var out struct{ Data struct{ ID string } }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		lw := performJSONRequest(r, http.MethodPost, "/courier/auth/login", map[string]interface{}{
			"email": email, "password": "CourierPass2026!",
		}, nil)
		var lb map[string]interface{}
		_ = json.Unmarshal(lw.Body.Bytes(), &lb)
		return out.Data.ID, lb["accessToken"].(string), lb["refreshToken"].(string)
	}
	c1ID, c1Tok, c1Ref := createCourier("Kurye 1", "k1@test.local", "05340000001")
	c2ID, c2Tok, _ := createCourier("Kurye 2", "k2@test.local", "05340000002")
	c1H := map[string]string{"Authorization": "Bearer " + c1Tok}
	c2H := map[string]string{"Authorization": "Bearer " + c2Tok}

	// Push token validation & logout cleanup
	if w := performJSONRequest(r, http.MethodPost, "/courier/push-token", map[string]interface{}{"token": "invalid-token"}, c1H); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid push token, got %d", w.Code)
	}
	validPush := "ExponentPushToken[faz03testtoken123456]"
	if w := performJSONRequest(r, http.MethodPost, "/courier/push-token", map[string]interface{}{"token": validPush, "platform": "ios"}, c1H); w.Code != http.StatusOK {
		t.Fatalf("valid push token registration failed: %d", w.Code)
	}

	// Guest order returns guestTrackingToken; tracking without token is 403, with token is 200
	gResp := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items":         []map[string]interface{}{{"productId": prodID.Hex(), "quantity": 3}},
		"paymentMethod": "cash",
		"customer":      map[string]interface{}{"title": "Ev", "fullName": "Misafir", "phone": "05390000000", "detail": "Test Sk. No:1"},
	}, nil)
	var gb map[string]interface{}
	_ = json.Unmarshal(gResp.Body.Bytes(), &gb)
	orderID := gb["id"].(string)
	guestTrackTok := gb["guestTrackingToken"].(string)
	if guestTrackTok == "" {
		t.Fatalf("expected guestTrackingToken on guest order")
	}
	if w := performJSONRequest(r, http.MethodGet, "/orders/"+orderID+"/tracking", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on guest tracking without token, got %d", w.Code)
	}
	if w := performJSONRequest(r, http.MethodGet, "/orders/"+orderID+"/tracking", nil, map[string]string{"X-Tracking-Token": guestTrackTok}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on guest tracking with valid token, got %d", w.Code)
	}

	// Confirm, ready, assign to c1, then reassign to c2 -> c1 immediately loses access
	_ = performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+orderID+"/status", map[string]interface{}{"status": "confirmed"}, adminHeaders)
	_ = performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+orderID+"/assign-courier", map[string]interface{}{"courierId": c1ID}, adminHeaders)
	_ = performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+orderID+"/reassign-courier", map[string]interface{}{"courierId": c2ID}, adminHeaders)
	if w := performJSONRequest(r, http.MethodGet, "/courier/orders/"+orderID, nil, c1H); w.Code != http.StatusForbidden {
		t.Fatalf("expected old courier 403 after reassignment, got %d", w.Code)
	}
	_ = performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/start", nil, c2H)

	// Brute-force protection: 5 wrong codes -> 6th attempt returns 429 DELIVERY_CODE_LOCKED
	for i := 0; i < 5; i++ {
		w := performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/complete", map[string]interface{}{"deliveryCode": "111111"}, c2H)
		if w.Code != http.StatusBadRequest {
			// In unlikely 1-in-900000 chance code was 111111, skip
			t.Fatalf("attempt %d expected 400, got %d %s", i+1, w.Code, w.Body.String())
		}
	}
	wLocked := performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/complete", map[string]interface{}{"deliveryCode": "111111"}, c2H)
	if wLocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 DELIVERY_CODE_LOCKED after 5 failures, got %d %s", wLocked.Code, wLocked.Body.String())
	}

	// Delivery failed -> does NOT auto-restore stock; admin return-restock restores 3 units atomically (7 -> 10)
	if w := performJSONRequest(r, http.MethodPost, "/courier/orders/"+orderID+"/fail", map[string]interface{}{"reason": "customer_unreachable", "note": "Telefon açılmadı"}, c2H); w.Code != http.StatusOK {
		t.Fatalf("courier fail delivery failed: %d %s", w.Code, w.Body.String())
	}
	var p models.Product
	_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": prodID}).Decode(&p)
	if p.Stock != 7 {
		t.Fatalf("expected stock still 7 before admin return-restock, got %d", p.Stock)
	}
	if w := performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+orderID+"/return-restock", nil, adminHeaders); w.Code != http.StatusOK {
		t.Fatalf("admin return-restock failed: %d %s", w.Code, w.Body.String())
	}
	_ = db.Collection("products").FindOne(context.Background(), bson.M{"_id": prodID}).Decode(&p)
	if p.Stock != 10 {
		t.Fatalf("expected stock restored to 10 after admin return-restock, got %d", p.Stock)
	}

	// Expired code check + Admin audited override on a second order
	g2Resp := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items":         []map[string]interface{}{{"productId": prodID.Hex(), "quantity": 1}},
		"paymentMethod": "cash",
		"customer":      map[string]interface{}{"title": "Ev", "fullName": "Misafir 2", "phone": "05390000001", "detail": "Test Sk. No:2"},
	}, nil)
	var gb2 map[string]interface{}
	_ = json.Unmarshal(g2Resp.Body.Bytes(), &gb2)
	o2ID := gb2["id"].(string)
	o2OID, _ := primitive.ObjectIDFromHex(o2ID)
	_ = performJSONRequest(r, http.MethodPut, "/admin/api/orders/"+o2ID+"/status", map[string]interface{}{"status": "confirmed"}, adminHeaders)
	_ = performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+o2ID+"/assign-courier", map[string]interface{}{"courierId": c2ID}, adminHeaders)
	_ = performJSONRequest(r, http.MethodPost, "/courier/orders/"+o2ID+"/start", nil, c2H)
	_, _ = db.Collection("orders").UpdateByID(context.Background(), o2OID, bson.M{"$set": bson.M{"deliveryCode.expiresAt": time.Now().Add(-time.Minute)}})
	if w := performJSONRequest(r, http.MethodPost, "/courier/orders/"+o2ID+"/complete", map[string]interface{}{"deliveryCode": "123456"}, c2H); w.Code != http.StatusGone {
		t.Fatalf("expected 410 DELIVERY_CODE_EXPIRED, got %d %s", w.Code, w.Body.String())
	}
	if w := performJSONRequest(r, http.MethodPost, "/admin/api/orders/"+o2ID+"/delivery-code/override", map[string]interface{}{"reason": "Müşteri telefonu kapandı, sözlü teyit alındı"}, adminHeaders); w.Code != http.StatusOK {
		t.Fatalf("admin delivery-code override failed: %d %s", w.Code, w.Body.String())
	}

	// Logout removes push token from courier
	_ = performJSONRequest(r, http.MethodPost, "/courier/auth/logout", map[string]interface{}{"refreshToken": c1Ref, "pushToken": validPush}, nil)
	var c1Doc models.Courier
	c1OID, _ := primitive.ObjectIDFromHex(c1ID)
	_ = db.Collection("couriers").FindOne(context.Background(), bson.M{"_id": c1OID}).Decode(&c1Doc)
	if len(c1Doc.PushTokens) != 0 {
		t.Fatalf("expected push token removed on courier logout, got %+v", c1Doc.PushTokens)
	}
}
