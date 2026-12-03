package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ExtractUserIDFromClaims consistently extracts the user's ObjectID from either `userId` or `sub`.
func ExtractUserIDFromClaims(claims map[string]interface{}) (primitive.ObjectID, error) {
	var rawID string
	if uid, ok := claims["userId"].(string); ok && strings.TrimSpace(uid) != "" {
		rawID = strings.TrimSpace(uid)
	} else if sub, ok := claims["sub"].(string); ok && strings.TrimSpace(sub) != "" {
		rawID = strings.TrimSpace(sub)
	}
	if rawID == "" {
		return primitive.NilObjectID, http.ErrNoCookie
	}
	return primitive.ObjectIDFromHex(rawID)
}

// UserAuth validates user JWT tokens (requiring HS256) and injects userId and userRole into context.
func UserAuth(secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if raw == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing token", "message": "Giriş yapmanız gerekmektedir."})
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

		userID, err := ExtractUserIDFromClaims(claims)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "Geçersiz kullanıcı kimliği."})
			return
		}

		role, _ := claims["role"].(string)
		if role == "" {
			role = "customer"
		}
		if role == "courier" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "Kurye hesapları müşteri uç noktalarına erişemez."})
			return
		}

		c.Set("userId", userID)
		c.Set("userRole", role)
		c.Set("claims", claims)
		c.Next()
	}
}
