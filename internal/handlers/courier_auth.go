package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/crypto/bcrypt"

	"backend/internal/config"
	"backend/internal/models"
)

func extractActorIDFromContext(c *gin.Context) string {
	if val, ok := c.Get("userId"); ok {
		if oid, ok := val.(primitive.ObjectID); ok {
			return oid.Hex()
		}
		if s, ok := val.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	if val, ok := c.Get("claims"); ok {
		if claims, ok := val.(jwt.MapClaims); ok {
			if uid, _ := claims["userId"].(string); uid != "" {
				return uid
			}
			if sub, _ := claims["sub"].(string); sub != "" {
				return sub
			}
		}
	}
	return ""
}

func findCourierByEmailOrPhone(ctx context.Context, db *mongo.Database, identifier string) (*models.Courier, bool, error) {
	trimmed := strings.TrimSpace(identifier)
	if trimmed == "" {
		return nil, false, mongo.ErrNoDocuments
	}

	if strings.Contains(trimmed, "@") {
		var courier models.Courier
		err := db.Collection("couriers").FindOne(ctx, bson.M{"email": strings.ToLower(trimmed)}).Decode(&courier)
		if err != nil {
			return nil, false, err
		}
		return &courier, false, nil
	}

	variants := buildPhoneLookupVariants(trimmed)
	if len(variants) == 0 {
		return nil, true, mongo.ErrNoDocuments
	}
	cur, err := db.Collection("couriers").Find(ctx, bson.M{"phone": bson.M{"$in": variants}})
	if err != nil {
		return nil, true, err
	}
	defer cur.Close(ctx)

	var matches []models.Courier
	if err := cur.All(ctx, &matches); err != nil {
		return nil, true, err
	}
	if len(matches) == 0 {
		return nil, true, mongo.ErrNoDocuments
	}
	if len(matches) > 1 {
		return nil, true, errAmbiguousPhone
	}
	return &matches[0], true, nil
}

func serializeCourierProfile(courier models.Courier, todayDeliveries int64) gin.H {
	activeCount := len(courier.ActiveOrderIDs)
	return gin.H{
		"id":              courier.ID.Hex(),
		"name":            courier.Name,
		"email":           courier.Email,
		"phone":           courier.Phone,
		"role":            "courier",
		"isActive":        courier.IsActive,
		"isOnline":        courier.IsOnline,
		"isAvailable":     courier.IsAvailable,
		"vehicleType":     courier.VehicleType,
		"activeOrderIds":  courier.ActiveOrderIDs,
		"activeOrders":    activeCount,
		"todayDeliveries": todayDeliveries,
		"totalDeliveries": courier.TotalDeliveries,
		"lastLocation":    courier.LastLocation,
		"lastLocationAt":  courier.LastLocationAt,
		"createdAt":       courier.CreatedAt,
		"updatedAt":       courier.UpdatedAt,
	}
}

func countCourierTodayDeliveries(ctx context.Context, db *mongo.Database, courierID primitive.ObjectID) int64 {
	now := time.Now()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	count, err := db.Collection("orders").CountDocuments(ctx, bson.M{
		"courierId":   courierID,
		"status":      OrderStatusDelivered,
		"deliveredAt": bson.M{"$gte": startOfDay},
	})
	if err != nil {
		return 0
	}
	return count
}

func CourierLogin(db *mongo.Database, jwtSecret string, accessTTL, refreshTTL time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı bağlantısı kurulamadı."})
			return
		}
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı servisi kullanılamıyor."})
			return
		}

		var req LoginRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "E-posta/telefon ve şifre zorunludur."})
			return
		}

		identifier := strings.TrimSpace(req.Identifier)
		if identifier == "" {
			identifier = strings.TrimSpace(req.Email)
		}
		if identifier == "" {
			identifier = strings.TrimSpace(req.Phone)
		}
		if identifier == "" || strings.TrimSpace(req.Password) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "E-posta/telefon ve şifre zorunludur."})
			return
		}
		if len([]byte(req.Password)) > MaxBcryptPasswordBytes {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "INVALID_CREDENTIALS", "message": "Giriş bilgileri hatalı."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		courier, byPhone, err := findCourierByEmailOrPhone(ctx, db, identifier)
		if errors.Is(err, errAmbiguousPhone) {
			c.JSON(http.StatusConflict, gin.H{"error": "PHONE_LOGIN_AMBIGUOUS", "message": "Bu telefon numarası birden fazla kurye ile eşleşiyor. Lütfen e-posta ile giriş yapın."})
			return
		}
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "INVALID_CREDENTIALS", "message": "E-posta/telefon veya şifre hatalı."})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
			return
		}

		if byPhone && config.AppEnv.Environment == "production" && !courier.PhoneVerified {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "PHONE_VERIFICATION_REQUIRED",
				"message": "Doğrulanmamış telefon numarası ile canlı ortamda giriş yapılamaz. Lütfen e-posta adresinizle giriş yapın.",
			})
			return
		}

		if !courier.IsActive {
			c.JSON(http.StatusForbidden, gin.H{"error": "COURIER_DISABLED", "message": "Kurye hesabınız aktif değil. Yönetici ile iletişime geçin."})
			return
		}

		if err := bcrypt.CompareHashAndPassword([]byte(courier.PasswordHash), []byte(req.Password)); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "INVALID_CREDENTIALS", "message": "E-posta/telefon veya şifre hatalı."})
			return
		}

		tokens, err := issueTokensWithFamily(ctx, db, courier.ID, courier.Email, "courier", "couriers", "", jwtSecret, accessTTL, refreshTTL)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum oluşturulamadı."})
			return
		}

		todayCount := countCourierTodayDeliveries(ctx, db, courier.ID)
		c.JSON(http.StatusOK, gin.H{
			"accessToken":  tokens.AccessToken,
			"token":        tokens.AccessToken,
			"refreshToken": tokens.RefreshToken,
			"expiresIn":    tokens.ExpiresIn,
			"courier":      serializeCourierProfile(*courier, todayCount),
		})
	}
}

func CourierRefresh(db *mongo.Database, jwtSecret string, accessTTL, refreshTTL time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı bağlantısı kurulamadı."})
			return
		}

		var body struct {
			RefreshToken string `json:"refreshToken"`
		}
		_ = c.ShouldBindJSON(&body)
		plain := strings.TrimSpace(body.RefreshToken)
		if plain == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "AUTH_REQUIRED", "message": "Oturum yenileme anahtarı zorunludur."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now()
		hash := hashToken(plain)

		var consumed models.RefreshToken
		err := db.Collection("refresh_tokens").FindOneAndUpdate(
			ctx,
			bson.M{
				"tokenHash":        hash,
				"sourceCollection": "couriers",
				"revoked":          false,
				"expiresAt":        bson.M{"$gt": now},
			},
			bson.M{
				"$set": bson.M{
					"revoked":      true,
					"revokedAt":    now,
					"revokeReason": "rotated",
				},
			},
		).Decode(&consumed)

		if err != nil {
			if err == mongo.ErrNoDocuments {
				var existing models.RefreshToken
				if findErr := db.Collection("refresh_tokens").FindOne(ctx, bson.M{"tokenHash": hash}).Decode(&existing); findErr == nil && existing.Revoked {
					revokeFilter := bson.M{"userId": existing.UserID}
					if existing.FamilyID != "" {
						revokeFilter = bson.M{"$or": []bson.M{{"userId": existing.UserID}, {"familyId": existing.FamilyID}}}
					}
					_, _ = db.Collection("refresh_tokens").UpdateMany(ctx, revokeFilter, bson.M{
						"$set": bson.M{"revoked": true, "revokedAt": now, "revokeReason": "reuse_detected"},
					})
					c.JSON(http.StatusUnauthorized, gin.H{"error": "TOKEN_REUSE_DETECTED", "message": "Oturum anahtarı daha önce kullanılmış. Güvenliğiniz için oturum kapatıldı."})
					return
				}
				c.JSON(http.StatusUnauthorized, gin.H{"error": "TOKEN_INVALID", "message": "Geçersiz veya süresi dolmuş oturum anahtarı."})
				return
			}
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası."})
			return
		}

		var courier models.Courier
		if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": consumed.UserID}).Decode(&courier); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "COURIER_NOT_FOUND", "message": "Kurye hesabı bulunamadı."})
			return
		}
		if !courier.IsActive {
			c.JSON(http.StatusForbidden, gin.H{"error": "COURIER_DISABLED", "message": "Kurye hesabınız pasifleştirilmiştir."})
			return
		}

		tokens, err := issueTokensWithFamily(ctx, db, courier.ID, courier.Email, "courier", "couriers", consumed.FamilyID, jwtSecret, accessTTL, refreshTTL)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum yenilenemedi."})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"accessToken":  tokens.AccessToken,
			"token":        tokens.AccessToken,
			"refreshToken": tokens.RefreshToken,
			"expiresIn":    tokens.ExpiresIn,
		})
	}
}

func CourierLogout(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			RefreshToken string `json:"refreshToken"`
			PushToken    string `json:"pushToken"`
		}
		_ = c.ShouldBindJSON(&body)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var courierID primitive.ObjectID
		if plain := strings.TrimSpace(body.RefreshToken); plain != "" {
			hash := hashToken(plain)
			var rt models.RefreshToken
			if err := db.Collection("refresh_tokens").FindOneAndUpdate(
				ctx,
				bson.M{"tokenHash": hash},
				bson.M{"$set": bson.M{"revoked": true, "revokedAt": time.Now(), "revokeReason": "logout"}},
			).Decode(&rt); err == nil {
				courierID = rt.UserID
			}
		}

		if pt := strings.TrimSpace(body.PushToken); pt != "" {
			filter := bson.M{"pushTokens.token": pt}
			if !courierID.IsZero() {
				filter = bson.M{"_id": courierID}
			}
			_, _ = db.Collection("couriers").UpdateMany(ctx, filter, bson.M{
				"$pull": bson.M{"pushTokens": bson.M{"token": pt}},
			})
		}

		c.JSON(http.StatusOK, gin.H{"message": "Çıkış yapıldı."})
	}
}

func CourierGetMe(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierVal, _ := c.Get("courier")
		courier, ok := courierVal.(models.Courier)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		todayCount := countCourierTodayDeliveries(ctx, db, courier.ID)
		c.JSON(http.StatusOK, gin.H{"data": serializeCourierProfile(courier, todayCount)})
	}
}

func CourierUpdateAvailability(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		var req struct {
			IsOnline    *bool `json:"isOnline"`
			IsAvailable *bool `json:"isAvailable"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçersiz müsaitlik verisi."})
			return
		}

		setFields := bson.M{"updatedAt": time.Now()}
		if req.IsOnline != nil {
			setFields["isOnline"] = *req.IsOnline
			if !*req.IsOnline && req.IsAvailable == nil {
				setFields["isAvailable"] = false
			}
		}
		if req.IsAvailable != nil {
			setFields["isAvailable"] = *req.IsAvailable
			if *req.IsAvailable && req.IsOnline == nil {
				setFields["isOnline"] = true
			}
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		_, err := db.Collection("couriers").UpdateByID(ctx, courierID, bson.M{"$set": setFields})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		var updated models.Courier
		if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": courierID}).Decode(&updated); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		todayCount := countCourierTodayDeliveries(ctx, db, courierID)
		c.JSON(http.StatusOK, gin.H{
			"message": "Müsaitlik durumu güncellendi.",
			"data":    serializeCourierProfile(updated, todayCount),
		})
	}
}

func CourierRegisterPushToken(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		var req struct {
			Token    string `json:"token" binding:"required"`
			Platform string `json:"platform"`
			DeviceID string `json:"deviceId"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || !IsValidExpoPushToken(req.Token) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_PUSH_TOKEN", "message": "Geçerli bir Expo push token gereklidir."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		tokenStr := strings.TrimSpace(req.Token)
		// Ensure this device token is not attached to any other courier account
		_, _ = db.Collection("couriers").UpdateMany(ctx, bson.M{"_id": bson.M{"$ne": courierID}}, bson.M{
			"$pull": bson.M{"pushTokens": bson.M{"token": tokenStr}},
		})
		// Replace existing entry for this courier if already registered
		_, _ = db.Collection("couriers").UpdateByID(ctx, courierID, bson.M{
			"$pull": bson.M{"pushTokens": bson.M{"token": tokenStr}},
		})
		_, err := db.Collection("couriers").UpdateByID(ctx, courierID, bson.M{
			"$push": bson.M{
				"pushTokens": models.CourierPushToken{
					Token:     tokenStr,
					Platform:  strings.TrimSpace(req.Platform),
					DeviceID:  strings.TrimSpace(req.DeviceID),
					UpdatedAt: time.Now(),
				},
			},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Bildirim cihazı kaydedildi."})
	}
}

func CourierRemovePushToken(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		var req struct {
			Token string `json:"token" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		_, _ = db.Collection("couriers").UpdateByID(ctx, courierID, bson.M{
			"$pull": bson.M{"pushTokens": bson.M{"token": strings.TrimSpace(req.Token)}},
		})
		c.JSON(http.StatusOK, gin.H{"message": "Bildirim cihazı kaldırıldı."})
	}
}
