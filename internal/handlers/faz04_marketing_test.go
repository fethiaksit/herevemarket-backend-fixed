package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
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
)

func setupFAZ04Router(t *testing.T) (*mongo.Database, *gin.Engine, string) {
	t.Helper()
	db, r, adminToken := setupFAZ03Router(t)
	if err := database.EnsureMarketingIndexes(db); err != nil {
		t.Fatalf("EnsureMarketingIndexes failed: %v", err)
	}
	cfg := config.AppEnv

	r.GET("/sliders", handlers.GetPublicSliders(db))
	r.GET("/campaigns", handlers.GetPublicCampaigns(db))
	r.POST("/pricing/preview", handlers.PreviewCartPricing(db, cfg.JWTSecret))
	r.POST("/coupons/validate", handlers.ValidatePublicCoupon(db, cfg.JWTSecret))

	user := r.Group("/user-faz04")
	user.Use(middleware.UserAuth(cfg.JWTSecret))
	{
		user.GET("/notification-preferences", handlers.GetUserNotificationPreferences(db))
		user.PUT("/notification-preferences", handlers.UpdateUserNotificationPreferences(db))
		user.POST("/push-token", handlers.RegisterCustomerPushToken(db))
		user.DELETE("/push-token", handlers.RemoveCustomerPushToken(db))
		user.GET("/notifications", handlers.GetCustomerInboxNotifications(db))
	}

	admin := r.Group("/admin/api")
	admin.Use(middleware.AdminAuth(cfg.JWTSecret))
	{
		admin.GET("/sliders", handlers.AdminListSliders(db))
		admin.POST("/sliders", handlers.AdminCreateSlider(db))
		admin.PUT("/sliders/:id", handlers.AdminUpdateSlider(db))
		admin.PATCH("/sliders/:id/status", handlers.AdminToggleSliderStatus(db))
		admin.PATCH("/sliders/reorder", handlers.AdminReorderSliders(db))
		admin.DELETE("/sliders/:id", handlers.AdminDeleteSlider(db))

		admin.GET("/campaigns", handlers.AdminListCampaigns(db))
		admin.POST("/campaigns", handlers.AdminCreateCampaign(db))
		admin.PUT("/campaigns/:id", handlers.AdminUpdateCampaign(db))
		admin.PATCH("/campaigns/:id/status", handlers.AdminToggleCampaignStatus(db))
		admin.DELETE("/campaigns/:id", handlers.AdminDeleteCampaign(db))

		admin.GET("/notifications/push-status", handlers.AdminGetPushConfigStatus())
		admin.GET("/notifications", handlers.AdminListNotifications(db))
		admin.POST("/notifications", handlers.AdminCreateNotification(db))
		admin.DELETE("/notifications/:id", handlers.AdminDeleteNotification(db))

		admin.GET("/coupons", handlers.AdminListCoupons(db))
		admin.POST("/coupons", handlers.AdminCreateCoupon(db))
		admin.PUT("/coupons/:id", handlers.AdminUpdateCoupon(db))
		admin.PATCH("/coupons/:id/status", handlers.AdminToggleCouponStatus(db))
		admin.DELETE("/coupons/:id", handlers.AdminDeleteCoupon(db))

		admin.GET("/customers/segment-rules", handlers.AdminGetSegmentRules(db))
		admin.PUT("/customers/segment-rules", handlers.AdminUpdateSegmentRules(db))
		admin.GET("/customers", handlers.AdminListCustomers(db))
		admin.GET("/customers/:id", handlers.AdminGetCustomerByID(db))
		admin.PATCH("/customers/:id/status", handlers.AdminUpdateCustomerStatus(db))

		admin.GET("/reports/sales", handlers.AdminGetSalesReport(db))
		admin.GET("/reports/sales/export.csv", handlers.AdminExportSalesCSV(db))
	}

	return db, r, adminToken
}

func insertTestProductFAZ04(t *testing.T, db *mongo.Database, name string, price float64, stock int, category string) primitive.ObjectID {
	t.Helper()
	pid := primitive.NewObjectID()
	_, err := db.Collection("products").InsertOne(context.Background(), bson.M{
		"_id":         pid,
		"name":        name,
		"price":       price,
		"saleEnabled": false,
		"salePrice":   0,
		"stock":       stock,
		"inStock":     true,
		"isActive":    true,
		"category":    []string{category},
		"createdAt":   time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("insertTestProductFAZ04 failed: %v", err)
	}
	return pid
}

func registerCustomerFAZ04(t *testing.T, r *gin.Engine, name, email, phone string) string {
	t.Helper()
	w := performJSONRequest(r, http.MethodPost, "/auth/register", map[string]interface{}{
		"name":     name,
		"email":    email,
		"password": "StrongPass2026!",
		"phone":    phone,
	}, nil)
	if w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("register customer failed: %d %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	tok, _ := resp["accessToken"].(string)
	if tok == "" {
		tok, _ = resp["token"].(string)
	}
	if tok == "" {
		t.Fatalf("missing customer token: %v", resp)
	}
	return tok
}

// 1 & 2. Slider creation, reordering, and publication start/end window filtering
func TestFAZ04_Sliders_CreationReorderAndScheduleWindow(t *testing.T) {
	_, r, adminToken := setupFAZ04Router(t)
	adminHdr := map[string]string{"Authorization": "Bearer " + adminToken}

	now := time.Now().UTC()
	past := now.Add(-2 * time.Hour).Format(time.RFC3339)
	future := now.Add(2 * time.Hour).Format(time.RFC3339)
	farFuture := now.Add(5 * time.Hour).Format(time.RFC3339)

	// Slider A: active now (sortOrder 2)
	wA := performJSONRequest(r, http.MethodPost, "/admin/api/sliders", map[string]interface{}{
		"title":      "Aktif Slider A",
		"imagePath":  "uploads/sliders/slider9.png",
		"targetType": "campaign",
		"sortOrder":  2,
		"isActive":   true,
	}, adminHdr)
	if wA.Code != http.StatusCreated {
		t.Fatalf("create slider A failed: %d %s", wA.Code, wA.Body.String())
	}
	var resA struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wA.Body.Bytes(), &resA)

	// Slider B: active now (sortOrder 1)
	wB := performJSONRequest(r, http.MethodPost, "/admin/api/sliders", map[string]interface{}{
		"title":      "Aktif Slider B",
		"imagePath":  "uploads/sliders/slider7.png",
		"targetType": "category",
		"targetId":   "İçecek",
		"sortOrder":  1,
		"isActive":   true,
	}, adminHdr)
	var resB struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wB.Body.Bytes(), &resB)

	// Slider C: future scheduled (must NOT appear in GET /sliders yet)
	wC := performJSONRequest(r, http.MethodPost, "/admin/api/sliders", map[string]interface{}{
		"title":     "Gelecek Slider C",
		"imagePath": "uploads/sliders/slider4.png",
		"startsAt":  future,
		"endsAt":    farFuture,
		"isActive":  true,
	}, adminHdr)
	if wC.Code != http.StatusCreated {
		t.Fatalf("create future slider failed: %d %s", wC.Code, wC.Body.String())
	}

	// Slider D: expired (must NOT appear in GET /sliders)
	wD := performJSONRequest(r, http.MethodPost, "/admin/api/sliders", map[string]interface{}{
		"title":     "Süresi Dolmuş Slider D",
		"imagePath": "uploads/sliders/slider5.png",
		"startsAt":  now.Add(-6 * time.Hour).Format(time.RFC3339),
		"endsAt":    past,
		"isActive":  true,
	}, adminHdr)
	if wD.Code != http.StatusCreated {
		t.Fatalf("create expired slider failed: %d %s", wD.Code, wD.Body.String())
	}

	// Public GET /sliders -> only B then A
	wPub1 := performJSONRequest(r, http.MethodGet, "/sliders", nil, nil)
	if wPub1.Code != http.StatusOK {
		t.Fatalf("GET /sliders failed: %d", wPub1.Code)
	}
	var pub1 struct {
		Data []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wPub1.Body.Bytes(), &pub1)
	if len(pub1.Data) != 2 || pub1.Data[0].ID != resB.Data.ID || pub1.Data[1].ID != resA.Data.ID {
		t.Fatalf("expected [B, A] in public sliders, got %+v", pub1.Data)
	}

	// Reorder -> A first, B second
	wReord := performJSONRequest(r, http.MethodPatch, "/admin/api/sliders/reorder", map[string]interface{}{
		"orderedIds": []string{resA.Data.ID, resB.Data.ID},
	}, adminHdr)
	if wReord.Code != http.StatusOK {
		t.Fatalf("reorder failed: %d %s", wReord.Code, wReord.Body.String())
	}

	wPub2 := performJSONRequest(r, http.MethodGet, "/sliders", nil, nil)
	var pub2 struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wPub2.Body.Bytes(), &pub2)
	if len(pub2.Data) != 2 || pub2.Data[0].ID != resA.Data.ID || pub2.Data[1].ID != resB.Data.ID {
		t.Fatalf("expected reordered [A, B], got %+v", pub2.Data)
	}
}

// 3, 4 & 5. Campaign schedule window, conflict priority resolution, and client price manipulation protection
func TestFAZ04_Campaigns_ScheduleConflictsAndPriceManipulationGuard(t *testing.T) {
	db, r, adminToken := setupFAZ04Router(t)
	adminHdr := map[string]string{"Authorization": "Bearer " + adminToken}

	pid := insertTestProductFAZ04(t, db, "Organik Zeytinyağı 1L", 400.00, 30, "Temel Gıda")
	custToken := registerCustomerFAZ04(t, r, "Müşteri Kampanya", "camp@test.local", "05351110011")
	custHdr := map[string]string{"Authorization": "Bearer " + custToken}

	now := time.Now().UTC()

	// Expired 50% campaign -> must be ignored
	performJSONRequest(r, http.MethodPost, "/admin/api/campaigns", map[string]interface{}{
		"name":          "Eski %50 Kampanya",
		"type":          "product_discount",
		"discountType":  "percentage",
		"discountValue": 50,
		"productIds":    []string{pid.Hex()},
		"priority":      100,
		"startsAt":      now.Add(-10 * time.Hour).Format(time.RFC3339),
		"endsAt":        now.Add(-1 * time.Hour).Format(time.RFC3339),
		"isActive":      true,
	}, adminHdr)

	// Overlapping active campaign #1: priority 10, 10% off (40 TL)
	performJSONRequest(r, http.MethodPost, "/admin/api/campaigns", map[string]interface{}{
		"name":          "Düşük Öncelik %10",
		"type":          "category_discount",
		"discountType":  "percentage",
		"discountValue": 10,
		"categoryIds":   []string{"Temel Gıda"},
		"priority":      10,
		"isActive":      true,
	}, adminHdr)

	// Overlapping active campaign #2: priority 25, 20% off (80 TL) -> MUST WIN (unit price = 320.00 TL)
	performJSONRequest(r, http.MethodPost, "/admin/api/campaigns", map[string]interface{}{
		"name":          "Yüksek Öncelik %20",
		"type":          "product_discount",
		"discountType":  "percentage",
		"discountValue": 20,
		"productIds":    []string{pid.Hex()},
		"priority":      25,
		"isActive":      true,
	}, adminHdr)

	// Verify GET /products/:id enriches effectivePrice=320 and discountPercent=20
	wProd := performJSONRequest(r, http.MethodGet, "/products/"+pid.Hex(), nil, nil)
	if wProd.Code != http.StatusOK {
		t.Fatalf("GET /products/:id failed: %d", wProd.Code)
	}
	var prodResp map[string]interface{}
	_ = json.Unmarshal(wProd.Body.Bytes(), &prodResp)
	if prodResp["effectivePrice"] != float64(320) || prodResp["discountPercent"] != float64(20) {
		t.Fatalf("expected effectivePrice=320 & discountPercent=20, got %v", prodResp)
	}

	// Price Manipulation Attack: Client sends price=0.01 and totalPrice=0.01!
	// Backend MUST ignore client values and charge authoritative 320.00 TL.
	wOrder := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{"productId": pid.Hex(), "name": "Sahte Fiyat", "price": 0.01, "quantity": 1},
		},
		"totalPrice":    0.01,
		"paymentMethod": map[string]interface{}{"id": "cash", "label": "Nakit"},
		"customer": map[string]interface{}{
			"title":    "Ev",
			"detail":   "Moda Cad. No:10 Kadıköy",
			"city":     "İstanbul",
			"district": "Kadıköy",
		},
	}, custHdr)
	if wOrder.Code != http.StatusCreated {
		t.Fatalf("order create failed: %d %s", wOrder.Code, wOrder.Body.String())
	}
	var orderData map[string]interface{}
	_ = json.Unmarshal(wOrder.Body.Bytes(), &orderData)
	if orderData["totalPrice"] != float64(320) {
		t.Fatalf("PRICE MANIPULATION BREACH: expected authoritative 320.00, got %v", orderData["totalPrice"])
	}
}

// 6, 7, 8, 9 & 10. Invalid coupon, expired coupon, usage limit, concurrent race limit, and cancellation coupon refund
func TestFAZ04_Coupons_ValidationConcurrencyRaceAndCancelRefund(t *testing.T) {
	db, r, adminToken := setupFAZ04Router(t)
	adminHdr := map[string]string{"Authorization": "Bearer " + adminToken}

	pid := insertTestProductFAZ04(t, db, "Tereyağı 500g", 300.00, 100, "Süt & Kahvaltılık")
	now := time.Now().UTC()

	// Create expired coupon EXPIRED50
	performJSONRequest(r, http.MethodPost, "/admin/api/coupons", map[string]interface{}{
		"code":          "EXPIRED50",
		"title":         "Süresi Dolmuş",
		"discountType":  "fixed_amount",
		"discountValue": 50,
		"endsAt":        now.Add(-1 * time.Hour).Format(time.RFC3339),
		"isActive":      true,
	}, adminHdr)

	// Create limited coupon RACE2 (totalUsageLimit = 2, perUserLimit = 1, 50 TL off)
	wCup := performJSONRequest(r, http.MethodPost, "/admin/api/coupons", map[string]interface{}{
		"code":            "RACE2",
		"title":           "2 Kişilik Kupon",
		"discountType":    "fixed_amount",
		"discountValue":   50,
		"minCartAmount":   200,
		"totalUsageLimit": 2,
		"perUserLimit":    1,
		"isActive":        true,
	}, adminHdr)
	if wCup.Code != http.StatusCreated {
		t.Fatalf("create RACE2 coupon failed: %d %s", wCup.Code, wCup.Body.String())
	}

	// Invalid coupon -> 400
	wInv := performJSONRequest(r, http.MethodPost, "/coupons/validate", map[string]interface{}{
		"code":  "YOKBOYLEKUPON",
		"items": []map[string]interface{}{{"productId": pid.Hex(), "quantity": 1}},
	}, nil)
	if wInv.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid coupon, got %d", wInv.Code)
	}

	// Expired coupon -> 400
	wExp := performJSONRequest(r, http.MethodPost, "/coupons/validate", map[string]interface{}{
		"code":  "EXPIRED50",
		"items": []map[string]interface{}{{"productId": pid.Hex(), "quantity": 1}},
	}, nil)
	if wExp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for expired coupon, got %d", wExp.Code)
	}

	// Register 8 distinct customers and fire 8 concurrent order requests using RACE2 (totalUsageLimit = 2)
	const workers = 8
	tokens := make([]string, workers)
	for i := 0; i < workers; i++ {
		tokens[i] = registerCustomerFAZ04(
			t,
			r,
			fmt.Sprintf("Yarışçı %d", i),
			fmt.Sprintf("racer%d@test.local", i),
			fmt.Sprintf("053610000%02d", i),
		)
	}

	var successCount int32
	var limitRejectedCount int32
	var winnerOrderID string
	var winnerToken string
	var mu sync.Mutex
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			w := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
				"items":         []map[string]interface{}{{"productId": pid.Hex(), "quantity": 1}},
				"paymentMethod": map[string]interface{}{"id": "cash", "label": "Nakit"},
				"couponCode":    "RACE2",
				"customer": map[string]interface{}{
					"title":    "Ev",
					"detail":   "Caferağa Mah. Moda Cad. No:12 Kadıköy",
					"city":     "İstanbul",
					"district": "Kadıköy",
				},
			}, map[string]string{"Authorization": "Bearer " + tokens[idx]})

			if w.Code == http.StatusCreated {
				atomic.AddInt32(&successCount, 1)
				var resp map[string]interface{}
				_ = json.Unmarshal(w.Body.Bytes(), &resp)
				mu.Lock()
				if winnerOrderID == "" {
					winnerOrderID, _ = resp["id"].(string)
					winnerToken = tokens[idx]
				}
				mu.Unlock()
			} else if w.Code == http.StatusConflict {
				atomic.AddInt32(&limitRejectedCount, 1)
			} else {
				t.Errorf("unexpected status code in concurrent coupon test: %d %s", w.Code, w.Body.String())
			}
		}(i)
	}
	wg.Wait()

	if successCount != 2 || limitRejectedCount != int32(workers-2) {
		t.Fatalf("CONCURRENCY QUOTA BREACH: expected 2 successes & %d rejections, got success=%d rejected=%d", workers-2, successCount, limitRejectedCount)
	}

	// Cancel one winner's order -> coupon quota MUST be refunded (usedCount: 2 -> 1) & winner's per-user slot released!
	wCancel := performJSONRequest(
		r,
		http.MethodPost,
		"/orders/"+winnerOrderID+"/cancel",
		nil,
		map[string]string{"Authorization": "Bearer " + winnerToken},
	)
	if wCancel.Code != http.StatusOK {
		t.Fatalf("cancel order failed: %d %s", wCancel.Code, wCancel.Body.String())
	}

	// Winner can now redeem RACE2 again cleanly!
	wReuse := performJSONRequest(r, http.MethodPost, "/orders", map[string]interface{}{
		"items":         []map[string]interface{}{{"productId": pid.Hex(), "quantity": 1}},
		"paymentMethod": map[string]interface{}{"id": "cash", "label": "Nakit"},
		"couponCode":    "RACE2",
		"customer": map[string]interface{}{
			"title":    "Ev",
			"detail":   "Caferağa Mah. Moda Cad. No:12 Kadıköy",
			"city":     "İstanbul",
			"district": "Kadıköy",
		},
	}, map[string]string{"Authorization": "Bearer " + winnerToken})
	if wReuse.Code != http.StatusCreated {
		t.Fatalf("expected winner to reuse refunded coupon after order cancel, got %d %s", wReuse.Code, wReuse.Body.String())
	}
}

// 11, 12, 13 & 14. Notification consent isolation, unauthorized customer access guard, honest report math, & legacy order compatibility
func TestFAZ04_NotificationsCustomersReportsAndLegacyOrders(t *testing.T) {
	db, r, adminToken := setupFAZ04Router(t)
	adminHdr := map[string]string{"Authorization": "Bearer " + adminToken}

	pid := insertTestProductFAZ04(t, db, "Kaşar Peyniri 400g", 250.00, 50, "Süt & Kahvaltılık")

	optedTok := registerCustomerFAZ04(t, r, "İzinli Müşteri", "opted@test.local", "05371112233")
	nonOptedTok := registerCustomerFAZ04(t, r, "İzinsiz Müşteri", "noopt@test.local", "05374445566")

	// Opt-in ONLY the first customer to marketingConsent
	wPref := performJSONRequest(
		r,
		http.MethodPut,
		"/user-faz04/notification-preferences",
		map[string]interface{}{"marketingConsent": true, "orderUpdates": true},
		map[string]string{"Authorization": "Bearer " + optedTok},
	)
	if wPref.Code != http.StatusOK {
		t.Fatalf("update prefs failed: %d %s", wPref.Code, wPref.Body.String())
	}

	// Send marketing broadcast -> MUST only deliver to opted@test.local AND honestly report push unconfigured!
	wNotif := performJSONRequest(r, http.MethodPost, "/admin/api/notifications", map[string]interface{}{
		"title":         "Hafta Sonu İndirimi",
		"body":          "Süt ürünlerinde %20 fırsat!",
		"category":      "marketing",
		"targetSegment": "all_opted_in",
		"targetScreen":  "campaigns",
		"sendMode":      "immediate",
	}, adminHdr)
	if wNotif.Code != http.StatusCreated {
		t.Fatalf("create notification failed: %d %s", wNotif.Code, wNotif.Body.String())
	}
	var notifResp struct {
		Data struct {
			Status              string `json:"status"`
			EligibleUserCount   int    `json:"eligibleUserCount"`
			InAppDeliveredCount int    `json:"inAppDeliveredCount"`
			PushDeliveredCount  int    `json:"pushDeliveredCount"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wNotif.Body.Bytes(), &notifResp)
	if notifResp.Data.EligibleUserCount != 1 || notifResp.Data.InAppDeliveredCount != 1 {
		t.Fatalf("expected exactly 1 opted-in recipient, got %+v", notifResp.Data)
	}
	if notifResp.Data.Status != "in_app_only_push_unconfigured" || notifResp.Data.PushDeliveredCount != 0 {
		t.Fatalf("expected honest in_app_only_push_unconfigured with 0 fake push deliveries, got %+v", notifResp.Data)
	}

	// Verify non-opted customer inbox is empty while opted customer inbox has 1 item
	wInboxNoOpt := performJSONRequest(r, http.MethodGet, "/user-faz04/notifications", nil, map[string]string{"Authorization": "Bearer " + nonOptedTok})
	var noOptInbox struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(wInboxNoOpt.Body.Bytes(), &noOptInbox)
	if noOptInbox.Total != 0 {
		t.Fatalf("CONSENT BREACH: non-opted user received marketing notification! total=%d", noOptInbox.Total)
	}

	// 12. Unauthorized access to customer data -> 401/403, and Admin response leaks ZERO passwordHash
	wUnauth := performJSONRequest(r, http.MethodGet, "/admin/api/customers", nil, map[string]string{"Authorization": "Bearer " + optedTok})
	if wUnauth.Code != http.StatusForbidden && wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("SECURITY BREACH: customer token accessed /admin/api/customers: %d", wUnauth.Code)
	}
	wCusts := performJSONRequest(r, http.MethodGet, "/admin/api/customers", nil, adminHdr)
	if wCusts.Code != http.StatusOK || strings.Contains(wCusts.Body.String(), "passwordHash") {
		t.Fatalf("admin customers failed or leaked passwordHash: %d %s", wCusts.Code, wCusts.Body.String())
	}

	// 13 & 14. Insert legacy order (delivered, 250 TL, missing new FAZ 04 fields) + cancelled order (500 TL) -> verify report math!
	_, err := db.Collection("orders").InsertMany(context.Background(), []interface{}{
		bson.M{
			"_id":           primitive.NewObjectID(),
			"isGuest":       true,
			"items":         []bson.M{{"productId": pid, "name": "Kaşar Peyniri 400g", "price": 250.00, "quantity": 1}},
			"totalPrice":    250.00,
			"customer":      bson.M{"title": "Eski Müşteri", "detail": "Kadıköy"},
			"paymentMethod": "cash",
			"status":        "delivered",
			"createdAt":     time.Now().UTC(),
		},
		bson.M{
			"_id":           primitive.NewObjectID(),
			"isGuest":       true,
			"items":         []bson.M{{"productId": pid, "name": "Kaşar Peyniri 400g", "price": 250.00, "quantity": 2}},
			"totalPrice":    500.00,
			"customer":      bson.M{"title": "İptal Müşteri", "detail": "Kadıköy"},
			"paymentMethod": "cash",
			"status":        "cancelled",
			"createdAt":     time.Now().UTC(),
		},
	})
	if err != nil {
		t.Fatalf("insert legacy/cancelled orders failed: %v", err)
	}

	wRep := performJSONRequest(r, http.MethodGet, "/admin/api/reports/sales?granularity=daily", nil, adminHdr)
	if wRep.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/reports/sales failed: %d %s", wRep.Code, wRep.Body.String())
	}
	var rep struct {
		ProfitabilityAvailable bool                   `json:"profitabilityAvailable"`
		Summary                map[string]interface{} `json:"summary"`
	}
	_ = json.Unmarshal(wRep.Body.Bytes(), &rep)
	if rep.ProfitabilityAvailable {
		t.Fatalf("expected profitabilityAvailable=false when cost data does not exist")
	}
	if rep.Summary["completedOrderAmount"] != float64(250) || rep.Summary["cancelledOrderAmount"] != float64(500) {
		t.Fatalf("expected completedOrderAmount=250 & cancelledOrderAmount=500 (excluded from revenue), got %+v", rep.Summary)
	}

	wCSV := performJSONRequest(r, http.MethodGet, "/admin/api/reports/sales/export.csv", nil, adminHdr)
	if wCSV.Code != http.StatusOK || !strings.Contains(wCSV.Body.String(), "Donem_Satis") {
		t.Fatalf("CSV export failed: %d", wCSV.Code)
	}
}
