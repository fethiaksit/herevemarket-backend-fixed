package handlers

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"backend/internal/models"
)

var validDeliveryFailureReasons = map[string]string{
	"customer_unreachable": "Müşteriye ulaşılamadı",
	"address_not_found":    "Adres bulunamadı",
	"customer_refused":     "Müşteri siparişi kabul etmedi",
	"vehicle_issue":        "Araç arızası",
	"other":                "Diğer",
}

// serializeCourierOrder returns an order payload for the assigned courier.
// SECURITY: DeliveryCode is NEVER included in courier responses.
// For completed/cancelled/failed orders, customer PII (phone, street, apartment) is stripped.
func serializeCourierOrder(order models.Order, includePII bool) gin.H {
	addr := gin.H{
		"city":         order.Customer.City,
		"district":     order.Customer.District,
		"neighborhood": order.Customer.Neighborhood,
	}
	customerName := ""
	customerPhone := ""

	if includePII {
		customerName = order.Customer.FullName
		customerPhone = order.Customer.Phone
		addr["title"] = order.Customer.Title
		addr["street"] = order.Customer.Street
		addr["buildingNo"] = order.Customer.BuildingNo
		addr["floor"] = order.Customer.Floor
		addr["apartmentNo"] = order.Customer.ApartmentNo
		addr["detail"] = order.Customer.Detail
		addr["note"] = order.Customer.Note
		addr["latitude"] = order.Customer.Latitude
		addr["longitude"] = order.Customer.Longitude
	}

	var durationMin *int
	if order.DeliveredAt != nil {
		ref := order.AssignedAt
		if order.OutForDeliveryAt != nil {
			ref = order.OutForDeliveryAt
		}
		if ref != nil {
			mins := int(math.Round(order.DeliveredAt.Sub(*ref).Minutes()))
			if mins < 0 {
				mins = 0
			}
			durationMin = &mins
		}
	}

	return gin.H{
		"id":                      order.ID.Hex(),
		"orderCode":               buildOrderCode(order.ID),
		"status":                  order.Status,
		"statusLabel":             DeliveryStatusLabelTR(order.Status),
		"paymentMethod":           order.PaymentMethod,
		"totalPrice":              order.TotalPrice,
		"items":                   order.Items,
		"itemCount":               len(order.Items),
		"customerName":            customerName,
		"customerPhone":           customerPhone,
		"address":                 addr,
		"assignedAt":              order.AssignedAt,
		"acceptedAt":              order.AcceptedAt,
		"outForDeliveryAt":        order.OutForDeliveryAt,
		"deliveredAt":             order.DeliveredAt,
		"failedAt":                order.FailedAt,
		"failureReason":           order.FailureReason,
		"failureNote":             order.FailureNote,
		"deliveryDurationMinutes": durationMin,
		"createdAt":               order.CreatedAt,
	}
}

func CourierDashboard(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courier := c.MustGet("courier").(models.Courier)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		todayDelivered := countCourierTodayDeliveries(ctx, db, courier.ID)
		activeCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courier.ID,
			"status":    bson.M{"$in": []string{OrderStatusAssigned, OrderStatusOutForDelivery, OrderStatusShipped}},
		})
		pendingAcceptCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courier.ID,
			"status":    OrderStatusAssigned,
		})
		outForDeliveryCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courier.ID,
			"status":    bson.M{"$in": []string{OrderStatusOutForDelivery, OrderStatusShipped}},
		})
		completedCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courier.ID,
			"status":    OrderStatusDelivered,
		})

		var latestOrder gin.H
		var latest models.Order
		err := db.Collection("orders").FindOne(
			ctx,
			bson.M{
				"courierId": courier.ID,
				"status":    bson.M{"$in": []string{OrderStatusAssigned, OrderStatusOutForDelivery, OrderStatusShipped}},
			},
			options.FindOne().SetSort(bson.D{{Key: "assignedAt", Value: -1}, {Key: "createdAt", Value: -1}}),
		).Decode(&latest)
		if err == nil {
			latestOrder = serializeCourierOrder(latest, true)
		}

		c.JSON(http.StatusOK, gin.H{
			"data": gin.H{
				"courier":               serializeCourierProfile(courier, todayDelivered),
				"todayDeliveries":       todayDelivered,
				"activeOrdersCount":     activeCount,
				"pendingTasksCount":     pendingAcceptCount,
				"outForDeliveryCount":   outForDeliveryCount,
				"completedOrdersCount":  completedCount,
				"hasActiveDelivery":     outForDeliveryCount > 0,
				"latestAssignedOrder":   latestOrder,
			},
		})
	}
}

func CourierGetOrders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		statusFilter := strings.ToLower(strings.TrimSpace(c.Query("status")))
		filter := bson.M{
			"courierId": courierID,
			"status":    bson.M{"$in": []string{OrderStatusAssigned, OrderStatusOutForDelivery, OrderStatusShipped}},
		}
		if statusFilter != "" {
			if statusFilter == OrderStatusAssigned || statusFilter == OrderStatusOutForDelivery || statusFilter == OrderStatusDelivered || statusFilter == OrderStatusDeliveryFailed {
				filter["status"] = statusFilter
			}
		}

		cur, err := db.Collection("orders").Find(
			ctx,
			filter,
			options.Find().SetSort(bson.D{{Key: "assignedAt", Value: -1}, {Key: "createdAt", Value: -1}}),
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		defer cur.Close(ctx)

		var orders []models.Order
		if err := cur.All(ctx, &orders); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}

		items := make([]gin.H, 0, len(orders))
		for _, o := range orders {
			items = append(items, serializeCourierOrder(o, IsActiveDeliveryStatus(o.Status)))
		}

		c.JSON(http.StatusOK, gin.H{"data": items})
	}
}

func CourierGetOrderByID(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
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

		if order.CourierID == nil || *order.CourierID != courierID {
			c.JSON(http.StatusForbidden, gin.H{"error": "FORBIDDEN", "message": "Bu siparişe erişim yetkiniz bulunmamaktadır."})
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": serializeCourierOrder(order, IsActiveDeliveryStatus(order.Status))})
	}
}

func CourierAcceptOrder(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		courierName := c.GetString("courierName")
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID", "message": "Geçersiz sipariş kimliği."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now()
		var updated models.Order
		err = db.Collection("orders").FindOneAndUpdate(
			ctx,
			bson.M{
				"_id":       orderID,
				"courierId": courierID,
				"status":    OrderStatusAssigned,
			},
			bson.M{
				"$set": bson.M{
					"acceptedAt": now,
					"updatedAt":  now,
				},
				"$push": bson.M{
					"statusHistory": NewStatusHistoryEntry(OrderStatusAssigned, OrderStatusAssigned, courierID.Hex(), "courier", courierName, "Kurye siparişi kabul etti"),
				},
			},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)

		if err != nil {
			if err == mongo.ErrNoDocuments {
				var existing models.Order
				if findErr := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); findErr == nil {
					if existing.CourierID == nil || *existing.CourierID != courierID {
						c.JSON(http.StatusForbidden, gin.H{"error": "FORBIDDEN", "message": "Bu sipariş size atanmamış."})
						return
					}
					c.JSON(http.StatusConflict, gin.H{"error": "INVALID_STATUS_TRANSITION", "message": "Bu sipariş şu anda kabul edilemez durumda."})
					return
				}
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND", "message": "Sipariş bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message": "Sipariş kabul edildi.",
			"data":    serializeCourierOrder(updated, true),
		})
	}
}

func CourierStartDelivery(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		courierName := c.GetString("courierName")
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID", "message": "Geçersiz sipariş kimliği."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now()
		var updated models.Order
		err = db.Collection("orders").FindOneAndUpdate(
			ctx,
			bson.M{
				"_id":       orderID,
				"courierId": courierID,
				"status":    OrderStatusAssigned,
			},
			bson.M{
				"$set": bson.M{
					"status":           OrderStatusOutForDelivery,
					"outForDeliveryAt": now,
					"updatedAt":        now,
				},
				"$push": bson.M{
					"statusHistory": NewStatusHistoryEntry(OrderStatusAssigned, OrderStatusOutForDelivery, courierID.Hex(), "courier", courierName, "Kurye teslimata çıktı"),
				},
			},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)

		if err != nil {
			if err == mongo.ErrNoDocuments {
				var existing models.Order
				if findErr := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); findErr == nil {
					if existing.CourierID == nil || *existing.CourierID != courierID {
						c.JSON(http.StatusForbidden, gin.H{"error": "FORBIDDEN", "message": "Bu sipariş size atanmamış."})
						return
					}
					c.JSON(http.StatusConflict, gin.H{"error": "INVALID_STATUS_TRANSITION", "message": "Sipariş teslimata çıkarılamaz durumda."})
					return
				}
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND", "message": "Sipariş bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message": "Teslimat başlatıldı.",
			"data":    serializeCourierOrder(updated, true),
		})
	}
}

type deliveryCompleteErr struct {
	Status  int
	Code    string
	Message string
}

func (e deliveryCompleteErr) Error() string { return e.Message }

// CourierCompleteOrder atomically validates the 6-digit single-use delivery verification code
// and transitions the order to `delivered` inside a MongoDB transaction.
func CourierCompleteOrder(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		courierName := c.GetString("courierName")
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID", "message": "Geçersiz sipariş kimliği."})
			return
		}

		var req struct {
			DeliveryCode string `json:"deliveryCode"`
			Code         string `json:"code"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "6 haneli teslimat kodu gereklidir."})
			return
		}
		candidate := strings.TrimSpace(req.DeliveryCode)
		if candidate == "" {
			candidate = strings.TrimSpace(req.Code)
		}
		if len(candidate) != 6 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_DELIVERY_CODE", "message": "Teslimat doğrulama kodu 6 haneli sayı olmalıdır."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		session, err := db.Client().StartSession()
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı oturumu başlatılamadı."})
			return
		}
		defer session.EndSession(ctx)

		var completedOrder models.Order
		_, txErr := session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
			var order models.Order
			if err := db.Collection("orders").FindOne(sessCtx, bson.M{"_id": orderID}).Decode(&order); err != nil {
				if err == mongo.ErrNoDocuments {
					return nil, deliveryCompleteErr{Status: http.StatusNotFound, Code: "ORDER_NOT_FOUND", Message: "Sipariş bulunamadı."}
				}
				return nil, err
			}

			if order.CourierID == nil || *order.CourierID != courierID {
				return nil, deliveryCompleteErr{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "Bu sipariş size atanmamış."}
			}

			if order.Status == OrderStatusDelivered {
				return nil, deliveryCompleteErr{Status: http.StatusConflict, Code: "ALREADY_DELIVERED", Message: "Bu sipariş zaten teslim edilmiş."}
			}
			if order.Status != OrderStatusOutForDelivery && order.Status != OrderStatusShipped {
				return nil, deliveryCompleteErr{Status: http.StatusConflict, Code: "INVALID_STATUS_TRANSITION", Message: "Teslimatı tamamlamak için siparişin 'Yola Çıktı' durumunda olması gerekir."}
			}

			if order.DeliveryCode == nil || order.DeliveryCode.CodeHash == "" {
				return nil, deliveryCompleteErr{Status: http.StatusConflict, Code: "DELIVERY_CODE_MISSING", Message: "Bu sipariş için teslimat kodu bulunamadı. Yönetici ile iletişime geçin."}
			}

			now := time.Now()
			if order.DeliveryCode.UsedAt != nil {
				return nil, deliveryCompleteErr{Status: http.StatusConflict, Code: "DELIVERY_CODE_USED", Message: "Teslimat kodu daha önce kullanılmış."}
			}
			if !order.DeliveryCode.ExpiresAt.IsZero() && now.After(order.DeliveryCode.ExpiresAt) {
				return nil, deliveryCompleteErr{Status: http.StatusGone, Code: "DELIVERY_CODE_EXPIRED", Message: "Teslimat doğrulama kodunun süresi dolmuş. Yönetici onayı gereklidir."}
			}
			if order.DeliveryCode.LockedUntil != nil && now.Before(*order.DeliveryCode.LockedUntil) {
				return nil, deliveryCompleteErr{Status: http.StatusTooManyRequests, Code: "DELIVERY_CODE_LOCKED", Message: "Çok fazla hatalı kod denemesi yapıldı. Lütfen daha sonra tekrar deneyin veya yöneticiyle iletişime geçin."}
			}
			if order.DeliveryCode.FailedAttempts >= DeliveryCodeMaxAttempts {
				return nil, deliveryCompleteErr{Status: http.StatusTooManyRequests, Code: "DELIVERY_CODE_LOCKED", Message: "Maksimum yanlış deneme sınırına ulaşıldı. Yönetici onayı gereklidir."}
			}

			if !VerifyDeliveryCode(order.ID.Hex(), order.DeliveryCode, candidate) {
				// Record failed attempt outside rollback by committing the failure count
				newAttempts := order.DeliveryCode.FailedAttempts + 1
				setFail := bson.M{
					"deliveryCode.failedAttempts": newAttempts,
					"updatedAt":                   now,
				}
				if newAttempts >= DeliveryCodeMaxAttempts {
					lockUntil := now.Add(DeliveryCodeLockDuration)
					setFail["deliveryCode.lockedUntil"] = lockUntil
				}
				_, _ = db.Collection("orders").UpdateOne(sessCtx, bson.M{"_id": orderID}, bson.M{"$set": setFail})
				return "WRONG_CODE", nil
			}

			// Atomic conditional transition: ensures single-use code + single completion under concurrency
			var after models.Order
			err := db.Collection("orders").FindOneAndUpdate(
				sessCtx,
				bson.M{
					"_id":                 orderID,
					"courierId":           courierID,
					"status":              bson.M{"$in": []string{OrderStatusOutForDelivery, OrderStatusShipped}},
					"deliveryCode.usedAt": nil,
				},
				bson.M{
					"$set": bson.M{
						"status":              OrderStatusDelivered,
						"deliveredAt":         now,
						"deliveryCode.usedAt": now,
						"updatedAt":           now,
					},
					"$push": bson.M{
						"statusHistory": NewStatusHistoryEntry(order.Status, OrderStatusDelivered, courierID.Hex(), "courier", courierName, "Teslimat doğrulama kodu ile tamamlandı"),
					},
				},
				options.FindOneAndUpdate().SetReturnDocument(options.After),
			).Decode(&after)
			if err != nil {
				if err == mongo.ErrNoDocuments {
					return nil, deliveryCompleteErr{Status: http.StatusConflict, Code: "CONCURRENT_DELIVERY", Message: "Sipariş zaten teslim edilmiş veya durumu değişmiş."}
				}
				return nil, err
			}

			_, err = db.Collection("couriers").UpdateByID(sessCtx, courierID, bson.M{
				"$pull": bson.M{"activeOrderIds": orderID},
				"$inc":  bson.M{"totalDeliveries": 1},
				"$set":  bson.M{"updatedAt": now},
			})
			if err != nil {
				return nil, err
			}

			completedOrder = after
			return "OK", nil
		})

		if txErr != nil {
			var compErr deliveryCompleteErr
			if errors.As(txErr, &compErr) {
				c.JSON(compErr.Status, gin.H{"error": compErr.Code, "message": compErr.Message})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "DELIVERY_COMPLETE_FAILED", "message": "Teslimat tamamlanamadı."})
			return
		}

		if completedOrder.ID.IsZero() {
			// Transaction committed failed attempt counter
			c.JSON(http.StatusBadRequest, gin.H{
				"error":   "INVALID_DELIVERY_CODE",
				"message": "Teslimat doğrulama kodu hatalı. Lütfen müşteriden kodu kontrol edip tekrar deneyin.",
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message": "Teslimat başarıyla tamamlandı.",
			"data":    serializeCourierOrder(completedOrder, false),
		})
	}
}

func CourierFailDelivery(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		courierName := c.GetString("courierName")
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID", "message": "Geçersiz sipariş kimliği."})
			return
		}

		var req struct {
			Reason string `json:"reason" binding:"required"`
			Note   string `json:"note"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Sorun nedeni seçilmelidir."})
			return
		}

		reasonKey := strings.ToLower(strings.TrimSpace(req.Reason))
		reasonLabel, valid := validDeliveryFailureReasons[reasonKey]
		if !valid {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_REASON", "message": "Geçersiz teslimat sorunu nedeni."})
			return
		}
		note := strings.TrimSpace(req.Note)
		if len(note) > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Açıklama en fazla 500 karakter olabilir."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var existing models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND", "message": "Sipariş bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if existing.CourierID == nil || *existing.CourierID != courierID {
			c.JSON(http.StatusForbidden, gin.H{"error": "FORBIDDEN", "message": "Bu sipariş size atanmamış."})
			return
		}
		if existing.Status != OrderStatusAssigned && existing.Status != OrderStatusOutForDelivery && existing.Status != OrderStatusShipped {
			c.JSON(http.StatusConflict, gin.H{"error": "INVALID_STATUS_TRANSITION", "message": "Bu sipariş için teslimat sorunu bildirilemez."})
			return
		}

		now := time.Now()
		historyNote := reasonLabel
		if note != "" {
			historyNote += " — " + note
		}

		var updated models.Order
		err = db.Collection("orders").FindOneAndUpdate(
			ctx,
			bson.M{"_id": orderID, "courierId": courierID, "status": existing.Status},
			bson.M{
				"$set": bson.M{
					"status":        OrderStatusDeliveryFailed,
					"failedAt":      now,
					"failureReason": reasonKey,
					"failureNote":   note,
					"updatedAt":     now,
				},
				"$push": bson.M{
					"statusHistory": NewStatusHistoryEntry(existing.Status, OrderStatusDeliveryFailed, courierID.Hex(), "courier", courierName, historyNote),
				},
			},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "CONFLICT", "message": "Sipariş durumu güncellenemedi."})
			return
		}

		_, _ = db.Collection("couriers").UpdateByID(ctx, courierID, bson.M{
			"$pull": bson.M{"activeOrderIds": orderID},
			"$set":  bson.M{"updatedAt": now},
		})

		c.JSON(http.StatusOK, gin.H{
			"message": "Teslimat sorunu kaydedildi. Yönetici iade veya yeniden atama işlemi yapabilir.",
			"data":    serializeCourierOrder(updated, false),
		})
	}
}

// CourierUpdateLocation ingests validated GPS readings for the JWT-authenticated courier.
// SECURITY: Never trusts client-supplied courierId; rejects out-of-range coords, implausible speed,
// future timestamps, and prevents stale offline pings from overwriting newer live locations.
func CourierUpdateLocation(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courier := c.MustGet("courier").(models.Courier)
		courierID := courier.ID

		var req struct {
			Latitude   *float64 `json:"latitude" binding:"required"`
			Longitude  *float64 `json:"longitude" binding:"required"`
			Accuracy   float64  `json:"accuracy"`
			Heading    float64  `json:"heading"`
			Speed      float64  `json:"speed"`
			RecordedAt string   `json:"recordedAt"`
			OrderID    string   `json:"orderId"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Enlem ve boylam zorunludur."})
			return
		}

		if errMsg, ok := ValidateCoordinates(req.Latitude, req.Longitude); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_COORDINATES", "message": errMsg})
			return
		}
		if req.Accuracy < 0 || req.Accuracy > 2000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ACCURACY", "message": "Konum doğruluk değeri geçersiz."})
			return
		}
		if req.Speed < 0 || req.Speed > 85 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "IMPLAUSIBLE_SPEED", "message": "Konum hız değeri geçersiz."})
			return
		}

		now := time.Now().UTC()
		recordedAt := now
		if strings.TrimSpace(req.RecordedAt) != "" {
			parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(req.RecordedAt))
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_TIMESTAMP", "message": "Geçersiz recordedAt zaman biçimi (RFC3339)."})
				return
			}
			recordedAt = parsed.UTC()
		}

		// Reject future timestamps (>2 minutes ahead) and ancient timestamps (>24 hours old)
		if recordedAt.After(now.Add(2 * time.Minute)) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "FUTURE_TIMESTAMP", "message": "Gelecek tarihli konum verisi kabul edilmez."})
			return
		}
		if now.Sub(recordedAt) > 24*time.Hour {
			c.JSON(http.StatusBadRequest, gin.H{"error": "STALE_LOCATION", "message": "Çok eski konum verisi reddedildi."})
			return
		}

		var orderOID *primitive.ObjectID
		if oidHex := strings.TrimSpace(req.OrderID); oidHex != "" {
			if oid, err := primitive.ObjectIDFromHex(oidHex); err == nil {
				orderOID = &oid
			}
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		// Store in short-lived TTL location history (7 days retention)
		_, _ = db.Collection("courier_locations").InsertOne(ctx, models.CourierLocationHistory{
			CourierID:  courierID,
			OrderID:    orderOID,
			Latitude:   *req.Latitude,
			Longitude:  *req.Longitude,
			Accuracy:   req.Accuracy,
			Heading:    req.Heading,
			Speed:      req.Speed,
			RecordedAt: recordedAt,
			ReceivedAt: now,
			ExpiresAt:  now.Add(7 * 24 * time.Hour),
		})

		// Only update live `lastLocation` if ping is recent (<= 5 min) AND newer than current lastLocation
		isFresh := now.Sub(recordedAt) <= 5*time.Minute
		isNewer := courier.LastLocation == nil || recordedAt.After(courier.LastLocation.RecordedAt)
		updatedLive := false

		if isFresh && isNewer {
			lastLoc := models.CourierLastLocation{
				Latitude:   *req.Latitude,
				Longitude:  *req.Longitude,
				Accuracy:   req.Accuracy,
				Heading:    req.Heading,
				Speed:      req.Speed,
				RecordedAt: recordedAt,
				ReceivedAt: now,
			}
			_, err := db.Collection("couriers").UpdateByID(ctx, courierID, bson.M{
				"$set": bson.M{
					"lastLocation":   lastLoc,
					"lastLocationAt": recordedAt,
					"updatedAt":      now,
				},
			})
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
				return
			}
			updatedLive = true
		}

		c.JSON(http.StatusOK, gin.H{
			"ok":          true,
			"updatedLive": updatedLive,
			"recordedAt":  recordedAt,
			"receivedAt":  now,
		})
	}
}

func CourierGetHistory(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		courierID := c.MustGet("courierId").(primitive.ObjectID)
		rangeParam := strings.ToLower(strings.TrimSpace(c.Query("range")))
		now := time.Now()
		startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		startOfWeek := startOfToday.AddDate(0, 0, -6)
		startOfMonth := startOfToday.AddDate(0, 0, -29)

		var since time.Time
		switch rangeParam {
		case "today":
			since = startOfToday
		case "week":
			since = startOfWeek
		case "month":
			since = startOfMonth
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		filter := bson.M{
			"courierId": courierID,
			"status":    bson.M{"$in": []string{OrderStatusDelivered, OrderStatusDeliveryFailed}},
		}
		if !since.IsZero() {
			filter["$or"] = []bson.M{
				{"deliveredAt": bson.M{"$gte": since}},
				{"failedAt": bson.M{"$gte": since}},
				{"updatedAt": bson.M{"$gte": since}},
			}
		}

		cur, err := db.Collection("orders").Find(
			ctx,
			filter,
			options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}, {Key: "createdAt", Value: -1}}).SetLimit(100),
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		defer cur.Close(ctx)

		var orders []models.Order
		if err := cur.All(ctx, &orders); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}

		todayCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courierID, "status": OrderStatusDelivered, "deliveredAt": bson.M{"$gte": startOfToday},
		})
		weekCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courierID, "status": OrderStatusDelivered, "deliveredAt": bson.M{"$gte": startOfWeek},
		})
		monthCount, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courierID, "status": OrderStatusDelivered, "deliveredAt": bson.M{"$gte": startOfMonth},
		})
		deliveredTotal, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courierID, "status": OrderStatusDelivered,
		})
		failedTotal, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"courierId": courierID, "status": OrderStatusDeliveryFailed,
		})

		// Strip unnecessary customer PII from completed/failed history items
		items := make([]gin.H, 0, len(orders))
		for _, o := range orders {
			items = append(items, serializeCourierOrder(o, false))
		}

		c.JSON(http.StatusOK, gin.H{
			"summary": gin.H{
				"today":     todayCount,
				"week":      weekCount,
				"month":     monthCount,
				"delivered": deliveredTotal,
				"failed":    failedTotal,
			},
			"data": items,
		})
	}
}
