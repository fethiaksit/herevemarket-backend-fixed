package middleware

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/models"
)

// CourierAuth strictly enforces HS256 JWT authentication with role=="courier" AND
// verifies the courier account is still active in MongoDB so deactivated couriers are
// immediately blocked even if their access token has not expired yet.
func CourierAuth(db *mongo.Database, secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if raw == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing token", "message": "Kurye oturumu gereklidir."})
			return
		}

		parts := strings.SplitN(raw, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid token", "message": "Geçersiz oturum anahtarı."})
			return
		}

		claims, err := ParseAndValidateHS256Token(strings.TrimSpace(parts[1]), secret)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "Oturum süreniz doldu veya geçersiz."})
			return
		}

		role, _ := claims["role"].(string)
		if role != "courier" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "Bu alana yalnızca kurye hesapları erişebilir."})
			return
		}

		courierID, err := ExtractUserIDFromClaims(claims)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "Geçersiz kurye kimliği."})
			return
		}

		if db == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı bağlantısı kurulamadı."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()

		var courier models.Courier
		if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": courierID}).Decode(&courier); err != nil {
			if err == mongo.ErrNoDocuments {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "COURIER_NOT_FOUND", "message": "Kurye hesabı bulunamadı."})
				return
			}
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası."})
			return
		}

		if !courier.IsActive {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "COURIER_DISABLED", "message": "Kurye hesabınız pasifleştirilmiştir."})
			return
		}

		c.Set("courierId", courier.ID)
		c.Set("courierName", courier.Name)
		c.Set("courier", courier)
		c.Set("userId", courier.ID)
		c.Set("userRole", "courier")
		c.Set("claims", claims)
		c.Next()
	}
}
