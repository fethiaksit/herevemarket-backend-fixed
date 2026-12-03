package handlers

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/middleware"
	"backend/internal/models"
)

// GetOrderTracking returns delivery timeline, 6-digit delivery code (for active orders only),
// and live courier location (STRICTLY while order is in active delivery status).
// Authorization:
// - Authenticated member owning the order (`Authorization: Bearer <userJWT>`), OR
// - Guest holding the high-entropy per-order `X-Tracking-Token` returned at checkout.
// Knowing only orderCode + phone is NEVER sufficient to view tracking or delivery code.
func GetOrderTracking(db *mongo.Database, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID", "message": "Geçersiz sipariş kimliği."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var order models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&order); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND", "message": "Sipariş bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		authorized := false

		// 1. Check authenticated user context (from UserAuth middleware) or Bearer token
		if uidVal, exists := c.Get("userId"); exists {
			if uid, ok := uidVal.(primitive.ObjectID); ok {
				role, _ := c.Get("userRole")
				if role == "admin" || (order.UserID != nil && *order.UserID == uid) {
					authorized = true
				}
			}
		} else if authHeader := strings.TrimSpace(c.GetHeader("Authorization")); authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				if claims, parseErr := middleware.ParseAndValidateHS256Token(strings.TrimSpace(parts[1]), jwtSecret); parseErr == nil {
					role, _ := claims["role"].(string)
					if role != "courier" {
						if uid, idErr := middleware.ExtractUserIDFromClaims(claims); idErr == nil {
							if role == "admin" || (order.UserID != nil && *order.UserID == uid) {
								authorized = true
							}
						}
					}
				}
			}
		}

		// 2. Guest high-entropy tracking token (only for guest orders)
		if !authorized && order.IsGuest && order.GuestTrackingTokenHash != "" {
			guestTok := strings.TrimSpace(c.GetHeader("X-Tracking-Token"))
			if guestTok == "" {
				guestTok = strings.TrimSpace(c.Query("trackingToken"))
			}
			if guestTok != "" {
				actualHash := HashGuestTrackingToken(guestTok)
				if subtle.ConstantTimeCompare([]byte(actualHash), []byte(order.GuestTrackingTokenHash)) == 1 {
					authorized = true
				}
			}
		}

		if !authorized {
			c.JSON(http.StatusForbidden, gin.H{"error": "FORBIDDEN", "message": "Bu siparişin takip bilgilerine erişim yetkiniz yok."})
			return
		}

		// Live courier location is ONLY exposed while order is in active delivery (`assigned` / `out_for_delivery`)
		liveTrackingActive := IsActiveDeliveryStatus(order.Status)
		var courierInfo gin.H
		var courierLoc gin.H
		if liveTrackingActive && order.CourierID != nil {
			var courier models.Courier
			if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": *order.CourierID}).Decode(&courier); err == nil {
				courierInfo = gin.H{
					"name":        courier.Name,
					"vehicleType": courier.VehicleType,
				}
				if courier.LastLocation != nil {
					ageSec := int(time.Since(courier.LastLocation.RecordedAt).Seconds())
					if ageSec < 0 {
						ageSec = 0
					}
					courierLoc = gin.H{
						"latitude":   courier.LastLocation.Latitude,
						"longitude":  courier.LastLocation.Longitude,
						"accuracy":   courier.LastLocation.Accuracy,
						"heading":    courier.LastLocation.Heading,
						"speed":      courier.LastLocation.Speed,
						"recordedAt": courier.LastLocation.RecordedAt,
						"receivedAt": courier.LastLocation.ReceivedAt,
						"ageSeconds": ageSec,
						"isStale":    ageSec > 120,
					}
				}
			}
		}

		// Decrypt 6-digit delivery code ONLY while order is active (not delivered / not cancelled)
		var deliveryCode string
		var deliveryCodeExpiresAt *time.Time
		if order.Status != OrderStatusDelivered && order.Status != OrderStatusCancelled && order.DeliveryCode != nil && order.DeliveryCode.UsedAt == nil {
			if code, decErr := DecryptDeliveryCode(order.DeliveryCode, jwtSecret); decErr == nil {
				deliveryCode = code
				exp := order.DeliveryCode.ExpiresAt
				deliveryCodeExpiresAt = &exp
			}
		}

		history := order.StatusHistory
		if history == nil {
			history = []models.OrderStatusHistoryEntry{}
		}

		c.JSON(http.StatusOK, gin.H{
			"data": gin.H{
				"orderId":               order.ID.Hex(),
				"orderCode":             buildOrderCode(order.ID),
				"status":                order.Status,
				"statusLabel":           DeliveryStatusLabelTR(order.Status),
				"liveTrackingActive":    liveTrackingActive,
				"deliveryCode":          deliveryCode,
				"deliveryCodeExpiresAt": deliveryCodeExpiresAt,
				"courier":               courierInfo,
				"courierLocation":       courierLoc,
				"deliveryAddress": gin.H{
					"title":        order.Customer.Title,
					"city":         order.Customer.City,
					"district":     order.Customer.District,
					"neighborhood": order.Customer.Neighborhood,
					"detail":       order.Customer.Detail,
					"latitude":     order.Customer.Latitude,
					"longitude":    order.Customer.Longitude,
				},
				"statusHistory":    history,
				"assignedAt":       order.AssignedAt,
				"outForDeliveryAt": order.OutForDeliveryAt,
				"deliveredAt":      order.DeliveredAt,
				"createdAt":        order.CreatedAt,
			},
		})
	}
}
