package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"backend/internal/config"
	"backend/internal/models"
)

var allowedNotificationSegments = map[string]bool{
	"all_opted_in":         true,
	"new_customers":        true,
	"regular_customers":    true,
	"inactive_customers":   true,
	"high_value_customers": true,
	"all_active_users":     true, // allowed ONLY when category == "order" (transactional/operational)
}

var allowedNotificationScreens = map[string]bool{
	"home":      true,
	"campaigns": true,
	"cart":      true,
	"orders":    true,
	"product":   true,
	"category":  true,
}

type RemotePushConfigStatus struct {
	APNsConfigured       bool   `json:"apnsConfigured"`
	FCMConfigured        bool   `json:"fcmConfigured"`
	ExpoPushEndpointSet  bool   `json:"expoPushEndpointSet"`
	RemotePushReady      bool   `json:"remotePushReady"`
	Environment          string `json:"environment"`
	Explanation          string `json:"explanation"`
}

// CheckRemotePushConfigStatus inspects APNs, FCM, and Expo Push configuration honestly.
// It NEVER claims remote push is ready unless credentials/endpoints are genuinely configured.
func CheckRemotePushConfigStatus() RemotePushConfigStatus {
	apns := strings.TrimSpace(os.Getenv("APNS_KEY_ID")) != "" && strings.TrimSpace(os.Getenv("APNS_TEAM_ID")) != ""
	fcm := strings.TrimSpace(os.Getenv("FCM_SERVER_KEY")) != "" || strings.TrimSpace(os.Getenv("FCM_SERVICE_ACCOUNT_JSON")) != ""
	customEndpoint := strings.TrimSpace(os.Getenv("EXPO_PUSH_ENDPOINT")) != ""
	livePushEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("ENABLE_LIVE_PUSH")), "true")

	ready := customEndpoint || (livePushEnabled && (apns || fcm))
	env := config.AppEnv.Environment
	if env == "" {
		env = "development"
	}

	explanation := "APNs (.p8) ve Firebase FCM kimlik bilgileri bu yerel ortamda yapılandırılmadığı için gerçek cihazlara uzak push bildirimi gönderilmez; bildirimler yalnızca izinli müşterilerin uygulama içi bildirim kutusuna kaydedilir."
	if ready {
		explanation = "Uzak push bildirim servisi yapılandırılmış ve aktif durumda."
	}

	return RemotePushConfigStatus{
		APNsConfigured:      apns,
		FCMConfigured:       fcm,
		ExpoPushEndpointSet: customEndpoint,
		RemotePushReady:     ready,
		Environment:         env,
		Explanation:         explanation,
	}
}

func resolveDefaultNotificationPrefs(u models.User) models.UserNotificationPreferences {
	if u.NotificationPreferences != nil {
		return *u.NotificationPreferences
	}
	return models.UserNotificationPreferences{
		OrderUpdates:     true,
		MarketingConsent: false,
	}
}

// GetUserNotificationPreferences returns the authenticated customer's notification preferences.
// GET /user/notification-preferences
func GetUserNotificationPreferences(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /user/notification-preferences"
		defer handlePanic(c, route)

		userIDVal, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, ok := userIDVal.(primitive.ObjectID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var user models.User
		if err := db.Collection("users").FindOne(ctx, bson.M{"_id": uid}).Decode(&user); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "kullanıcı bulunamadı"})
			return
		}

		prefs := resolveDefaultNotificationPrefs(user)
		c.JSON(http.StatusOK, gin.H{
			"data":       prefs,
			"pushConfig": CheckRemotePushConfigStatus(),
		})
	}
}

// UpdateUserNotificationPreferences updates transactional order notification vs. commercial marketing consent.
// PUT /user/notification-preferences
func UpdateUserNotificationPreferences(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PUT /user/notification-preferences"
		defer handlePanic(c, route)

		userIDVal, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, ok := userIDVal.(primitive.ObjectID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		var body struct {
			OrderUpdates     *bool `json:"orderUpdates"`
			MarketingConsent *bool `json:"marketingConsent"`
			SMSConsent       *bool `json:"smsConsent"`
			EmailConsent     *bool `json:"emailConsent"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz tercih verisi"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var user models.User
		if err := db.Collection("users").FindOne(ctx, bson.M{"_id": uid}).Decode(&user); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "kullanıcı bulunamadı"})
			return
		}

		prefs := resolveDefaultNotificationPrefs(user)
		if body.OrderUpdates != nil {
			prefs.OrderUpdates = *body.OrderUpdates
		}
		if body.MarketingConsent != nil {
			prefs.MarketingConsent = *body.MarketingConsent
		}
		if body.SMSConsent != nil {
			prefs.SMSConsent = *body.SMSConsent
		}
		if body.EmailConsent != nil {
			prefs.EmailConsent = *body.EmailConsent
		}
		now := time.Now().UTC()
		prefs.ConsentUpdatedAt = &now

		_, err := db.Collection("users").UpdateOne(
			ctx,
			bson.M{"_id": uid},
			bson.M{"$set": bson.M{"notificationPreferences": prefs, "updatedAt": now}},
		)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": prefs, "message": "bildirim tercihleri güncellendi"})
	}
}

// RegisterCustomerPushToken registers an Expo push token for a customer account (compatible with courier_push).
// POST /user/push-token
func RegisterCustomerPushToken(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /user/push-token"
		defer handlePanic(c, route)

		userIDVal, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, ok := userIDVal.(primitive.ObjectID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		var body struct {
			Token    string `json:"token"`
			Platform string `json:"platform"`
			DeviceID string `json:"deviceId"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz istek gövdesi"})
			return
		}
		token := strings.TrimSpace(body.Token)
		if !IsValidExpoPushToken(token) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz Expo push token formatı"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now().UTC()
		_, _ = db.Collection("users").UpdateOne(ctx, bson.M{"_id": uid}, bson.M{"$pull": bson.M{"pushTokens": bson.M{"token": token}}})
		_, err := db.Collection("users").UpdateOne(
			ctx,
			bson.M{"_id": uid},
			bson.M{
				"$push": bson.M{
					"pushTokens": bson.M{
						"$each": []models.UserPushToken{{
							Token:     token,
							Platform:  strings.ToLower(strings.TrimSpace(body.Platform)),
							DeviceID:  strings.TrimSpace(body.DeviceID),
							UpdatedAt: now,
						}},
						"$slice": -5,
					},
				},
			},
		)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "push token kaydedildi", "pushConfig": CheckRemotePushConfigStatus()})
	}
}

// RemoveCustomerPushToken unregisters a customer's push token on logout.
// DELETE /user/push-token
func RemoveCustomerPushToken(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		userIDVal, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, ok := userIDVal.(primitive.ObjectID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		var body struct {
			Token string `json:"token"`
		}
		_ = c.ShouldBindJSON(&body)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		if strings.TrimSpace(body.Token) != "" {
			_, _ = db.Collection("users").UpdateOne(ctx, bson.M{"_id": uid}, bson.M{"$pull": bson.M{"pushTokens": bson.M{"token": strings.TrimSpace(body.Token)}}})
		}
		c.JSON(http.StatusOK, gin.H{"message": "push token silindi"})
	}
}

// GetCustomerInboxNotifications lists the authenticated customer's notifications.
// GET /user/notifications
func GetCustomerInboxNotifications(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /user/notifications"
		defer handlePanic(c, route)

		userIDVal, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, ok := userIDVal.(primitive.ObjectID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		// Trigger any due scheduled notifications first
		processDueScheduledNotifications(ctx, db)

		opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(50)
		cursor, err := db.Collection("customer_notifications").Find(ctx, bson.M{"userId": uid}, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		items := make([]models.CustomerInboxNotification, 0)
		if err := cursor.All(ctx, &items); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": items, "total": len(items)})
	}
}

// resolveEligibleNotificationUsers filters customer accounts by segment AND strict KVKK/İYS consent rules.
func resolveEligibleNotificationUsers(ctx context.Context, db *mongo.Database, category, segment string) ([]models.User, error) {
	filter := bson.M{
		"role":     bson.M{"$ne": "admin"},
		"isActive": bson.M{"$ne": false},
	}

	if category == models.NotificationCategoryMarketing {
		// STRICT LEGAL GUARD: Commercial marketing notifications ONLY go to users with explicit marketingConsent == true
		filter["notificationPreferences.marketingConsent"] = true
	} else {
		// Transactional order notifications respect orderUpdates != false (default true)
		filter["$or"] = []bson.M{
			{"notificationPreferences": bson.M{"$exists": false}},
			{"notificationPreferences.orderUpdates": bson.M{"$ne": false}},
		}
	}

	cursor, err := db.Collection("users").Find(ctx, filter)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var users []models.User
	if err := cursor.All(ctx, &users); err != nil {
		return nil, err
	}

	if segment == "" || segment == "all_opted_in" || segment == "all_active_users" {
		return users, nil
	}

	// Segment filtering using live customer order metrics (aligned with FAZ 04.5 segment rules)
	rules := loadSegmentRules(ctx, db)
	statsMap := loadCustomerOrderStatsMap(ctx, db)
	now := time.Now().UTC()

	filtered := make([]models.User, 0, len(users))
	for _, u := range users {
		st := statsMap[u.ID.Hex()]
		segments := computeCustomerSegments(u, st, rules, now)
		for _, seg := range segments {
			if seg == segment {
				filtered = append(filtered, u)
				break
			}
		}
	}
	return filtered, nil
}

// executeNotificationBroadcast dispatches a notification to eligible users' in-app inbox and, ONLY if
// APNs/FCM/Expo Push is genuinely configured, sends remote push messages without faking success.
func executeNotificationBroadcast(ctx context.Context, db *mongo.Database, notif models.MarketingNotification) models.MarketingNotification {
	now := time.Now().UTC()
	pushCfg := CheckRemotePushConfigStatus()
	notif.RemotePushConfigured = pushCfg.RemotePushReady

	users, err := resolveEligibleNotificationUsers(ctx, db, notif.Category, notif.TargetSegment)
	if err != nil {
		notif.Status = models.NotificationStatusFailed
		notif.StatusNote = "Hedef müşteri listesi sorgulanamadı"
		notif.UpdatedAt = now
		return notif
	}

	notif.EligibleUserCount = len(users)
	if len(users) == 0 {
		notif.Status = models.NotificationStatusNoEligibleAudience
		notif.SentAt = &now
		notif.UpdatedAt = now
		if notif.Category == models.NotificationCategoryMarketing {
			notif.StatusNote = "Bu grupta ticari ileti (pazarlama) izni açık olan aktif müşteri bulunamadı."
		} else {
			notif.StatusNote = "Hedef kriterlere uyan aktif müşteri bulunamadı."
		}
		return notif
	}

	// 1. Deliver to in-app inbox for all eligible users
	inboxDocs := make([]interface{}, 0, len(users))
	pushMessages := make([]map[string]interface{}, 0)
	tokenOwners := make([]struct {
		UserID primitive.ObjectID
		Token  string
	}, 0)

	for _, u := range users {
		bID := notif.ID
		inboxDocs = append(inboxDocs, models.CustomerInboxNotification{
			ID:           primitive.NewObjectID(),
			UserID:       u.ID,
			BroadcastID:  &bID,
			Category:     notif.Category,
			Title:        notif.Title,
			Body:         notif.Body,
			ImageURL:     notif.ImageURL,
			TargetScreen: notif.TargetScreen,
			TargetID:     notif.TargetID,
			IsRead:       false,
			CreatedAt:    now,
		})
		for _, pt := range u.PushTokens {
			if IsValidExpoPushToken(pt.Token) {
				tokenOwners = append(tokenOwners, struct {
					UserID primitive.ObjectID
					Token  string
				}{UserID: u.ID, Token: pt.Token})
				pushMessages = append(pushMessages, map[string]interface{}{
					"to":       pt.Token,
					"title":    notif.Title,
					"body":     notif.Body,
					"sound":    "default",
					"priority": "default",
					"data": map[string]interface{}{
						"category":     notif.Category,
						"targetScreen": notif.TargetScreen,
						"targetId":     notif.TargetID,
						"broadcastId":  notif.ID.Hex(),
					},
				})
			}
		}
	}

	if len(inboxDocs) > 0 {
		_, _ = db.Collection("customer_notifications").InsertMany(ctx, inboxDocs)
		notif.InAppDeliveredCount = len(inboxDocs)
	}
	notif.RegisteredDeviceCount = len(pushMessages)
	notif.SentAt = &now
	notif.UpdatedAt = now

	// 2. Honest Remote Push Dispatch Check
	if !pushCfg.RemotePushReady {
		notif.Status = models.NotificationStatusPushNotConfigured
		notif.PushDeliveredCount = 0
		notif.PushFailedCount = 0
		notif.StatusNote = fmt.Sprintf(
			"Uygulama içi bildirim %d izinli müşteriye iletildi. APNs/FCM uzak push servisi yapılandırılmadığı için uzak push gönderimi yapılmadı.",
			notif.InAppDeliveredCount,
		)
		return notif
	}

	if len(pushMessages) == 0 {
		notif.Status = models.NotificationStatusDispatched
		notif.StatusNote = fmt.Sprintf(
			"Uygulama içi bildirim %d izinli müşteriye iletildi (kayıtlı uzak push token'ı bulunan cihaz yok).",
			notif.InAppDeliveredCount,
		)
		return notif
	}

	endpoint := strings.TrimSpace(os.Getenv("EXPO_PUSH_ENDPOINT"))
	if endpoint == "" {
		endpoint = "https://exp.host/--/api/v2/push/send"
	}

	payloadBytes, _ := json.Marshal(pushMessages)
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if reqErr != nil {
		notif.Status = models.NotificationStatusFailed
		notif.PushFailedCount = len(pushMessages)
		notif.StatusNote = "Push HTTP isteği oluşturulamadı"
		return notif
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, httpErr := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if httpErr != nil {
		notif.Status = models.NotificationStatusFailed
		notif.PushFailedCount = len(pushMessages)
		notif.StatusNote = "Push servisine ulaşılamadı: " + httpErr.Error()
		return notif
	}
	defer resp.Body.Close()

	var expoResp struct {
		Data []struct {
			Status  string `json:"status"`
			Details struct {
				Error string `json:"error"`
			} `json:"details"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&expoResp); err != nil {
		notif.Status = models.NotificationStatusFailed
		notif.PushFailedCount = len(pushMessages)
		notif.StatusNote = "Push servis yanıtı okunamadı"
		return notif
	}

	okCount := 0
	failCount := 0
	for i, ticket := range expoResp.Data {
		if ticket.Status == "ok" {
			okCount++
		} else {
			failCount++
			if i < len(tokenOwners) && (ticket.Details.Error == "DeviceNotRegistered" || ticket.Details.Error == "InvalidCredentials") {
				_, _ = db.Collection("users").UpdateOne(
					ctx,
					bson.M{"_id": tokenOwners[i].UserID},
					bson.M{"$pull": bson.M{"pushTokens": bson.M{"token": tokenOwners[i].Token}}},
				)
			}
		}
	}

	notif.PushDeliveredCount = okCount
	notif.PushFailedCount = failCount
	if failCount == 0 && okCount > 0 {
		notif.Status = models.NotificationStatusDispatched
		notif.StatusNote = fmt.Sprintf("%d cihaza uzak push ve %d uygulama içi bildirim iletildi.", okCount, notif.InAppDeliveredCount)
	} else if okCount > 0 {
		notif.Status = models.NotificationStatusPartial
		notif.StatusNote = fmt.Sprintf("%d başarılı, %d başarısız push gönderimi.", okCount, failCount)
	} else {
		notif.Status = models.NotificationStatusFailed
		notif.StatusNote = fmt.Sprintf("Uzak push gönderimi başarısız oldu (%d hata).", failCount)
	}

	return notif
}

func processDueScheduledNotifications(ctx context.Context, db *mongo.Database) {
	if db == nil {
		return
	}
	now := time.Now().UTC()
	for {
		var due models.MarketingNotification
		err := db.Collection("marketing_notifications").FindOneAndUpdate(
			ctx,
			bson.M{
				"status":      models.NotificationStatusScheduled,
				"scheduledAt": bson.M{"$lte": now},
			},
			bson.M{"$set": bson.M{"status": "processing", "updatedAt": now}},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&due)
		if err != nil {
			break
		}
		dispatched := executeNotificationBroadcast(ctx, db, due)
		_, _ = db.Collection("marketing_notifications").ReplaceOne(ctx, bson.M{"_id": due.ID}, dispatched)
	}
}

// StartScheduledNotificationWorker runs a lightweight background ticker for scheduled marketing notifications.
func StartScheduledNotificationWorker(db *mongo.Database) {
	if db == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			processDueScheduledNotifications(ctx, db)
			cancel()
		}
	}()
}

// AdminGetPushConfigStatus returns honest APNs/FCM push readiness to the Admin Panel.
// GET /admin/api/notifications/push-status
func AdminGetPushConfigStatus() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, CheckRemotePushConfigStatus())
	}
}

// AdminListNotifications returns notification broadcast history & scheduled queue.
// GET /admin/api/notifications
func AdminListNotifications(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/notifications"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()

		processDueScheduledNotifications(ctx, db)

		opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(100)
		cursor, err := db.Collection("marketing_notifications").Find(ctx, bson.M{}, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		list := make([]models.MarketingNotification, 0)
		if err := cursor.All(ctx, &list); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"data":       list,
			"total":      len(list),
			"pushConfig": CheckRemotePushConfigStatus(),
		})
	}
}

// AdminCreateNotification creates and immediately dispatches or schedules a notification.
// POST /admin/api/notifications
func AdminCreateNotification(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /admin/api/notifications"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		var in struct {
			Title         string `json:"title"`
			Body          string `json:"body"`
			ImageURL      string `json:"imageUrl"`
			Category      string `json:"category"`
			TargetSegment string `json:"targetSegment"`
			TargetScreen  string `json:"targetScreen"`
			TargetID      string `json:"targetId"`
			SendMode      string `json:"sendMode"`
			ScheduledAt   string `json:"scheduledAt"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz JSON gövdesi"})
			return
		}

		title := strings.TrimSpace(in.Title)
		body := strings.TrimSpace(in.Body)
		if title == "" || body == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bildirim başlığı ve açıklaması zorunludur"})
			return
		}

		category := strings.ToLower(strings.TrimSpace(in.Category))
		if category == "" {
			category = models.NotificationCategoryMarketing
		}
		if category != models.NotificationCategoryMarketing && category != models.NotificationCategoryOrder {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz bildirim kategorisi (marketing veya order olmalı)"})
			return
		}

		segment := strings.ToLower(strings.TrimSpace(in.TargetSegment))
		if segment == "" {
			segment = "all_opted_in"
		}
		if !allowedNotificationSegments[segment] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz hedef müşteri grubu: " + segment})
			return
		}
		if category == models.NotificationCategoryMarketing && segment == "all_active_users" {
			// Enforce consent: marketing can never bypass opt-in
			segment = "all_opted_in"
		}

		screen := strings.ToLower(strings.TrimSpace(in.TargetScreen))
		if screen == "" {
			screen = "home"
		}
		if !allowedNotificationScreens[screen] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz yönlendirme ekranı: " + screen})
			return
		}

		sendMode := strings.ToLower(strings.TrimSpace(in.SendMode))
		if sendMode == "" {
			sendMode = models.NotificationSendImmediate
		}
		if sendMode != models.NotificationSendImmediate && sendMode != models.NotificationSendScheduled {
			c.JSON(http.StatusBadRequest, gin.H{"error": "gönderim modu immediate veya scheduled olmalıdır"})
			return
		}

		var scheduledAt *time.Time
		now := time.Now().UTC()
		if sendMode == models.NotificationSendScheduled {
			parsed, err := parseOptionalTime(in.ScheduledAt)
			if err != nil || parsed == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "zamanlanmış gönderim için geçerli bir tarih zorunludur"})
				return
			}
			if parsed.Before(now.Add(-1 * time.Minute)) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "zamanlanmış gönderim tarihi geçmişte olamaz"})
				return
			}
			scheduledAt = parsed
		}

		notif := models.MarketingNotification{
			ID:                   primitive.NewObjectID(),
			Title:                title,
			Body:                 body,
			ImageURL:             strings.TrimSpace(in.ImageURL),
			Category:             category,
			TargetSegment:        segment,
			TargetScreen:         screen,
			TargetID:             strings.TrimSpace(in.TargetID),
			SendMode:             sendMode,
			ScheduledAt:          scheduledAt,
			Status:               models.NotificationStatusScheduled,
			RemotePushConfigured: CheckRemotePushConfigStatus().RemotePushReady,
			CreatedAt:            now,
			UpdatedAt:            now,
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()

		if sendMode == models.NotificationSendImmediate {
			notif = executeNotificationBroadcast(ctx, db, notif)
		} else {
			notif.StatusNote = "Belirtilen tarihte otomatik gönderilmek üzere zamanlandı."
		}

		if _, err := db.Collection("marketing_notifications").InsertOne(ctx, notif); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusCreated, gin.H{
			"data":       notif,
			"pushConfig": CheckRemotePushConfigStatus(),
		})
	}
}

// AdminDeleteNotification deletes a scheduled or historical notification record.
func AdminDeleteNotification(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "DELETE /admin/api/notifications/:id"
		defer handlePanic(c, route)

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz bildirim ID"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		res, err := db.Collection("marketing_notifications").DeleteOne(ctx, bson.M{"_id": id})
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		if res.DeletedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "bildirim bulunamadı"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "bildirim silindi", "id": id.Hex()})
	}
}
