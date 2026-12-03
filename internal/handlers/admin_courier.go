package handlers

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/crypto/bcrypt"

	"backend/internal/models"
)

var validVehicleTypes = map[string]string{
	"motosiklet": "Motosiklet",
	"otomobil":   "Otomobil",
	"bisiklet":   "Bisiklet",
	"yaya":       "Yaya",
}

func normalizeVehicleType(raw string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" {
		return "motosiklet", true
	}
	if _, ok := validVehicleTypes[key]; ok {
		return key, true
	}
	return "", false
}

func AdminListCouriers(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		cur, err := db.Collection("couriers").Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		defer cur.Close(ctx)

		var couriers []models.Courier
		if err := cur.All(ctx, &couriers); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}

		now := time.Now()
		startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		totalTodayDeliveries, _ := db.Collection("orders").CountDocuments(ctx, bson.M{
			"status":      OrderStatusDelivered,
			"courierId":   bson.M{"$ne": nil},
			"deliveredAt": bson.M{"$gte": startOfDay},
		})

		var activeCount, availableCount, onDeliveryCount, offlineCount int
		data := make([]gin.H, 0, len(couriers))
		for _, cr := range couriers {
			todayCount := countCourierTodayDeliveries(ctx, db, cr.ID)
			if cr.IsActive {
				activeCount++
			}
			inDelivery := len(cr.ActiveOrderIDs) > 0
			if cr.IsActive && inDelivery {
				onDeliveryCount++
			}
			if cr.IsActive && cr.IsOnline && cr.IsAvailable && !inDelivery {
				availableCount++
			}
			if !cr.IsActive || !cr.IsOnline {
				offlineCount++
			}
			data = append(data, serializeCourierProfile(cr, todayCount))
		}

		c.JSON(http.StatusOK, gin.H{
			"summary": gin.H{
				"total":           len(couriers),
				"active":          activeCount,
				"available":       availableCount,
				"onDelivery":      onDeliveryCount,
				"offline":         offlineCount,
				"todayDeliveries": totalTodayDeliveries,
			},
			"data": data,
		})
	}
}

func AdminCreateCourier(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Name        string `json:"name" binding:"required"`
			Email       string `json:"email" binding:"required"`
			Phone       string `json:"phone" binding:"required"`
			Password    string `json:"password" binding:"required"`
			VehicleType string `json:"vehicleType"`
			IsActive    *bool  `json:"isActive"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Ad soyad, e-posta, telefon ve şifre zorunludur."})
			return
		}

		name := strings.TrimSpace(req.Name)
		email := strings.ToLower(strings.TrimSpace(req.Email))
		phone := strings.TrimSpace(req.Phone)
		if len(name) < 2 || !strings.Contains(email, "@") || len(extractDigitsOnly(phone)) < 10 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçerli ad soyad, e-posta ve telefon numarası giriniz."})
			return
		}

		if errCode, errMsg, ok := ValidateNewPassword(req.Password); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": errCode, "message": errMsg})
			return
		}

		vehicleType, ok := normalizeVehicleType(req.VehicleType)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_VEHICLE_TYPE", "message": "Araç tipi motosiklet, otomobil, bisiklet veya yaya olmalıdır."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		// Check unique email and phone in couriers collection
		if cnt, _ := db.Collection("couriers").CountDocuments(ctx, bson.M{"email": email}); cnt > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta adresi ile kayıtlı kurye zaten mevcut."})
			return
		}
		if variants := buildPhoneLookupVariants(phone); len(variants) > 0 {
			if cnt, _ := db.Collection("couriers").CountDocuments(ctx, bson.M{"phone": bson.M{"$in": variants}}); cnt > 0 {
				c.JSON(http.StatusConflict, gin.H{"error": "PHONE_EXISTS", "message": "Bu telefon numarası ile kayıtlı kurye zaten mevcut."})
				return
			}
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "password hash failed"})
			return
		}

		isActive := true
		if req.IsActive != nil {
			isActive = *req.IsActive
		}
		now := time.Now()
		courier := models.Courier{
			ID:              primitive.NewObjectID(),
			Name:            name,
			Email:           email,
			Phone:           phone,
			PasswordHash:    string(hash),
			Role:            "courier",
			IsActive:        isActive,
			IsOnline:        false,
			IsAvailable:     false,
			VehicleType:     vehicleType,
			ActiveOrderIDs:  []primitive.ObjectID{},
			TotalDeliveries: 0,
			PushTokens:      []models.CourierPushToken{},
			CreatedAt:       now,
			UpdatedAt:       now,
		}

		if _, err := db.Collection("couriers").InsertOne(ctx, courier); err != nil {
			if mongo.IsDuplicateKeyError(err) {
				c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta ile kayıtlı kurye zaten var."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		c.JSON(http.StatusCreated, gin.H{
			"message": "Kurye hesabı oluşturuldu.",
			"data":    serializeCourierProfile(courier, 0),
		})
	}
}

func AdminGetCourierByID(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var courier models.Courier
		if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": id}).Decode(&courier); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "COURIER_NOT_FOUND"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		todayCount := countCourierTodayDeliveries(ctx, db, courier.ID)
		c.JSON(http.StatusOK, gin.H{"data": serializeCourierProfile(courier, todayCount)})
	}
}

func AdminUpdateCourier(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		var req struct {
			Name        *string `json:"name"`
			Email       *string `json:"email"`
			Phone       *string `json:"phone"`
			VehicleType *string `json:"vehicleType"`
			Password    *string `json:"password"`
			IsActive    *bool   `json:"isActive"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		setFields := bson.M{"updatedAt": time.Now()}
		if req.Name != nil {
			trimmed := strings.TrimSpace(*req.Name)
			if len(trimmed) < 2 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçerli ad soyad giriniz."})
				return
			}
			setFields["name"] = trimmed
		}
		if req.Email != nil {
			email := strings.ToLower(strings.TrimSpace(*req.Email))
			if !strings.Contains(email, "@") {
				c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçerli e-posta giriniz."})
				return
			}
			if cnt, _ := db.Collection("couriers").CountDocuments(ctx, bson.M{"_id": bson.M{"$ne": id}, "email": email}); cnt > 0 {
				c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta başka bir kuryede kullanılıyor."})
				return
			}
			setFields["email"] = email
		}
		if req.Phone != nil {
			phone := strings.TrimSpace(*req.Phone)
			if len(extractDigitsOnly(phone)) < 10 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçerli telefon giriniz."})
				return
			}
			if variants := buildPhoneLookupVariants(phone); len(variants) > 0 {
				if cnt, _ := db.Collection("couriers").CountDocuments(ctx, bson.M{"_id": bson.M{"$ne": id}, "phone": bson.M{"$in": variants}}); cnt > 0 {
					c.JSON(http.StatusConflict, gin.H{"error": "PHONE_EXISTS", "message": "Bu telefon başka bir kuryede kullanılıyor."})
					return
				}
			}
			setFields["phone"] = phone
		}
		if req.VehicleType != nil {
			vt, ok := normalizeVehicleType(*req.VehicleType)
			if !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_VEHICLE_TYPE", "message": "Geçersiz araç tipi."})
				return
			}
			setFields["vehicleType"] = vt
		}
		revokeSessions := false
		if req.Password != nil && strings.TrimSpace(*req.Password) != "" {
			if errCode, errMsg, ok := ValidateNewPassword(*req.Password); !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": errCode, "message": errMsg})
				return
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(*req.Password), bcrypt.DefaultCost)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "password hash failed"})
				return
			}
			setFields["passwordHash"] = string(hash)
			revokeSessions = true
		}
		if req.IsActive != nil {
			setFields["isActive"] = *req.IsActive
			if !*req.IsActive {
				setFields["isOnline"] = false
				setFields["isAvailable"] = false
				revokeSessions = true
			}
		}

		res, err := db.Collection("couriers").UpdateByID(ctx, id, bson.M{"$set": setFields})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if res.MatchedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "COURIER_NOT_FOUND"})
			return
		}

		if revokeSessions {
			_, _ = db.Collection("refresh_tokens").UpdateMany(ctx, bson.M{"userId": id}, bson.M{
				"$set": bson.M{"revoked": true, "revokedAt": time.Now(), "revokeReason": "admin_courier_update"},
			})
		}

		var updated models.Courier
		_ = db.Collection("couriers").FindOne(ctx, bson.M{"_id": id}).Decode(&updated)
		c.JSON(http.StatusOK, gin.H{
			"message": "Kurye bilgileri güncellendi.",
			"data":    serializeCourierProfile(updated, countCourierTodayDeliveries(ctx, db, id)),
		})
	}
}

func AdminUpdateCourierStatus(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		var req struct {
			IsActive bool `json:"isActive"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now()
		setFields := bson.M{"isActive": req.IsActive, "updatedAt": now}
		if !req.IsActive {
			setFields["isOnline"] = false
			setFields["isAvailable"] = false
		}
		res, err := db.Collection("couriers").UpdateByID(ctx, id, bson.M{"$set": setFields})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if res.MatchedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "COURIER_NOT_FOUND"})
			return
		}

		if !req.IsActive {
			// Immediately revoke all refresh tokens and remove push tokens for deactivated courier
			_, _ = db.Collection("refresh_tokens").UpdateMany(ctx, bson.M{"userId": id}, bson.M{
				"$set": bson.M{"revoked": true, "revokedAt": now, "revokeReason": "courier_deactivated"},
			})
			_, _ = db.Collection("couriers").UpdateByID(ctx, id, bson.M{"$set": bson.M{"pushTokens": []models.CourierPushToken{}}})
		}

		var updated models.Courier
		_ = db.Collection("couriers").FindOne(ctx, bson.M{"_id": id}).Decode(&updated)
		c.JSON(http.StatusOK, gin.H{
			"message": "Kurye durumu güncellendi.",
			"data":    serializeCourierProfile(updated, countCourierTodayDeliveries(ctx, db, id)),
		})
	}
}

func AdminGetCourierOrders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		cur, err := db.Collection("orders").Find(
			ctx,
			bson.M{"courierId": id},
			options.Find().SetSort(bson.D{{Key: "assignedAt", Value: -1}, {Key: "createdAt", Value: -1}}).SetLimit(50),
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		defer cur.Close(ctx)

		var orders []adminOrderResponse
		if err := cur.All(ctx, &orders); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)
		c.JSON(http.StatusOK, gin.H{"data": orders})
	}
}

// AdminAssignCourier atomically assigns an eligible unassigned order to an active courier.
// Concurrency safety: conditional filter requires `courierId == nil` so two concurrent admins
// can NEVER assign the same order to two different couriers.
func AdminAssignCourier(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID", "message": "Geçersiz sipariş kimliği."})
			return
		}
		var req struct {
			CourierID string `json:"courierId" binding:"required"`
			Note      string `json:"note"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Kurye seçilmelidir."})
			return
		}
		courierID, err := primitive.ObjectIDFromHex(strings.TrimSpace(req.CourierID))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_COURIER_ID", "message": "Geçersiz kurye kimliği."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		var courier models.Courier
		if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": courierID}).Decode(&courier); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "COURIER_NOT_FOUND", "message": "Kurye bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if !courier.IsActive {
			c.JSON(http.StatusConflict, gin.H{"error": "COURIER_INACTIVE", "message": "Pasif kuryeye sipariş atanamaz."})
			return
		}

		var existing models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND", "message": "Sipariş bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if existing.CourierID != nil && existing.Status != OrderStatusDeliveryFailed {
			c.JSON(http.StatusConflict, gin.H{"error": "ORDER_ALREADY_ASSIGNED", "message": "Bu siparişe zaten kurye atanmış. Değiştirmek için yeniden atama kullanın."})
			return
		}
		if !CanAssignCourierToStatus(existing.Status) {
			c.JSON(http.StatusConflict, gin.H{"error": "ORDER_NOT_ASSIGNABLE", "message": "Sipariş kurye atamasına uygun durumda değil (Önce onaylayın veya hazırlayın)."})
			return
		}

		now := time.Now()
		actorID := extractActorIDFromContext(c)
		note := strings.TrimSpace(req.Note)
		if note == "" {
			note = "Kurye atandı: " + courier.Name
		}

		eligibleStatuses := []string{
			OrderStatusConfirmed, OrderStatusApproved, OrderStatusPreparing,
			OrderStatusProcessing, OrderStatusReady, OrderStatusDeliveryFailed,
		}
		condFilter := bson.M{
			"_id":    orderID,
			"status": bson.M{"$in": eligibleStatuses},
		}
		if existing.Status != OrderStatusDeliveryFailed {
			condFilter["courierId"] = nil
		}

		var updated adminOrderResponse
		err = db.Collection("orders").FindOneAndUpdate(
			ctx,
			condFilter,
			bson.M{
				"$set": bson.M{
					"courierId":   courier.ID,
					"courierName": courier.Name,
					"status":      OrderStatusAssigned,
					"assignedAt":  now,
					"acceptedAt":  nil,
					"updatedAt":   now,
				},
				"$push": bson.M{
					"statusHistory": NewStatusHistoryEntry(existing.Status, OrderStatusAssigned, actorID, "admin", "", note),
				},
			},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)

		if err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusConflict, gin.H{"error": "CONCURRENT_ASSIGNMENT", "message": "Sipariş eşzamanlı olarak başka bir kuryeye atanmış veya durumu değişmiş."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		_, _ = db.Collection("couriers").UpdateByID(ctx, courier.ID, bson.M{
			"$addToSet": bson.M{"activeOrderIds": orderID},
			"$set":      bson.M{"updatedAt": now},
		})

		DispatchCourierPushNotification(
			ctx, db, courier.ID, orderID, PushEventOrderAssigned,
			orderID.Hex()+":"+courier.ID.Hex()+":assigned:"+now.Format("200601021504"),
			"Yeni Teslimat Görevi",
			"Sipariş #"+buildOrderCode(orderID)+" size atandı.",
		)

		orders := []adminOrderResponse{updated}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)

		c.JSON(http.StatusOK, gin.H{
			"message": "Kurye başarıyla atandı.",
			"data":    orders[0],
		})
	}
}

func AdminReassignCourier(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		var req struct {
			CourierID string `json:"courierId" binding:"required"`
			Note      string `json:"note"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Yeni kurye seçilmelidir."})
			return
		}
		newCourierID, err := primitive.ObjectIDFromHex(strings.TrimSpace(req.CourierID))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_COURIER_ID"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		var newCourier models.Courier
		if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": newCourierID, "isActive": true}).Decode(&newCourier); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusConflict, gin.H{"error": "COURIER_UNAVAILABLE", "message": "Seçilen kurye aktif değil veya bulunamadı."})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		var existing models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if !CanReassignCourierFromStatus(existing.Status) {
			c.JSON(http.StatusConflict, gin.H{"error": "ORDER_NOT_REASSIGNABLE", "message": "Tamamlanmış veya iptal edilmiş siparişte kurye değiştirilemez."})
			return
		}

		oldCourierID := existing.CourierID
		now := time.Now()
		actorID := extractActorIDFromContext(c)
		note := strings.TrimSpace(req.Note)
		if note == "" {
			note = "Kurye yeniden atandı: " + newCourier.Name
		}

		var updated adminOrderResponse
		err = db.Collection("orders").FindOneAndUpdate(
			ctx,
			bson.M{"_id": orderID, "status": existing.Status},
			bson.M{
				"$set": bson.M{
					"courierId":        newCourier.ID,
					"courierName":      newCourier.Name,
					"status":           OrderStatusAssigned,
					"assignedAt":       now,
					"acceptedAt":       nil,
					"outForDeliveryAt": nil,
					"updatedAt":        now,
				},
				"$push": bson.M{
					"statusHistory": NewStatusHistoryEntry(existing.Status, OrderStatusAssigned, actorID, "admin", "", note),
				},
			},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "CONFLICT", "message": "Kurye yeniden atanamadı."})
			return
		}

		if oldCourierID != nil && *oldCourierID != newCourier.ID {
			_, _ = db.Collection("couriers").UpdateByID(ctx, *oldCourierID, bson.M{
				"$pull": bson.M{"activeOrderIds": orderID},
				"$set":  bson.M{"updatedAt": now},
			})
			DispatchCourierPushNotification(
				ctx, db, *oldCourierID, orderID, PushEventOrderReassigned,
				orderID.Hex()+":"+oldCourierID.Hex()+":removed:"+now.Format("20060102150405"),
				"Sipariş Ataması Değişti",
				"Sipariş #"+buildOrderCode(orderID)+" başka bir kuryeye aktarıldı.",
			)
		}

		_, _ = db.Collection("couriers").UpdateByID(ctx, newCourier.ID, bson.M{
			"$addToSet": bson.M{"activeOrderIds": orderID},
			"$set":      bson.M{"updatedAt": now},
		})
		DispatchCourierPushNotification(
			ctx, db, newCourier.ID, orderID, PushEventOrderAssigned,
			orderID.Hex()+":"+newCourier.ID.Hex()+":reassigned:"+now.Format("20060102150405"),
			"Yeni Teslimat Görevi",
			"Sipariş #"+buildOrderCode(orderID)+" size atandı.",
		)

		orders := []adminOrderResponse{updated}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)
		c.JSON(http.StatusOK, gin.H{
			"message": "Kurye değiştirildi.",
			"data":    orders[0],
		})
	}
}

func AdminGetOrderStatusHistory(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var order models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&order); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		history := order.StatusHistory
		if history == nil {
			history = []models.OrderStatusHistoryEntry{}
		}
		c.JSON(http.StatusOK, gin.H{
			"orderId":   order.ID.Hex(),
			"orderCode": buildOrderCode(order.ID),
			"status":    order.Status,
			"data":      history,
		})
	}
}

// AdminOverrideDeliveryCode allows an authorized administrator to complete a delivery with an
// explicit reason recorded in the immutable audit trail (for edge cases like expired/locked code).
func AdminOverrideDeliveryCode(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		var req struct {
			Reason string `json:"reason" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || len(strings.TrimSpace(req.Reason)) < 5 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "En az 5 karakterlik gerekçe zorunludur."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var existing models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if existing.Status == OrderStatusDelivered || existing.Status == OrderStatusCancelled {
			c.JSON(http.StatusConflict, gin.H{"error": "INVALID_STATUS_TRANSITION", "message": "Bu sipariş zaten sonlanmış."})
			return
		}

		now := time.Now()
		actorID := extractActorIDFromContext(c)
		reason := strings.TrimSpace(req.Reason)

		var updated adminOrderResponse
		err = db.Collection("orders").FindOneAndUpdate(
			ctx,
			bson.M{"_id": orderID, "status": existing.Status},
			bson.M{
				"$set": bson.M{
					"status":                      OrderStatusDelivered,
					"deliveredAt":                 now,
					"deliveryCode.usedAt":         now,
					"deliveryCode.overriddenBy":   actorID,
					"deliveryCode.overrideReason": reason,
					"deliveryCode.overriddenAt":   now,
					"updatedAt":                   now,
				},
				"$push": bson.M{
					"statusHistory": NewStatusHistoryEntry(existing.Status, OrderStatusDelivered, actorID, "admin", "", "Yönetici kod istisnası ile teslim edildi: "+reason),
				},
			},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "CONFLICT"})
			return
		}

		if existing.CourierID != nil {
			_, _ = db.Collection("couriers").UpdateByID(ctx, *existing.CourierID, bson.M{
				"$pull": bson.M{"activeOrderIds": orderID},
				"$inc":  bson.M{"totalDeliveries": 1},
				"$set":  bson.M{"updatedAt": now},
			})
		}

		orders := []adminOrderResponse{updated}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)
		c.JSON(http.StatusOK, gin.H{
			"message": "Yönetici gerekçeli onayı ile teslimat tamamlandı.",
			"data":    orders[0],
		})
	}
}

// AdminReturnFailedOrderRestock lets an admin explicitly return a `delivery_failed` order's items
// to store inventory (atomically restoring stock exactly once) and transition the order to cancelled.
func AdminReturnFailedOrderRestock(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_ID"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		var existing models.Order
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "ORDER_NOT_FOUND"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if existing.Status != OrderStatusDeliveryFailed {
			c.JSON(http.StatusConflict, gin.H{"error": "INVALID_STATUS", "message": "Yalnızca 'Teslim Edilemedi' durumundaki siparişler mağaza iadesi ile stoğa geri alınabilir."})
			return
		}

		order, restored, err := CancelOrderTransactional(ctx, db, orderID, nil)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "RESTOCK_FAILED", "message": "Stok iadesi tamamlanamadı."})
			return
		}
		_, _ = db.Collection("orders").UpdateByID(ctx, orderID, bson.M{"$set": bson.M{"returnedToStore": true}})

		c.JSON(http.StatusOK, gin.H{
			"message":         "Ürünler mağazaya iade alındı ve stok güncellendi.",
			"orderId":         order.ID.Hex(),
			"status":          order.Status,
			"returnedToStore": true,
			"stockRestored":   order.StockRestored,
			"restoredNow":     restored,
		})
	}
}

// AdminListActiveDeliveries returns active & recent delivery assignments with courier live location timestamps.
func AdminListActiveDeliveries(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		statusFilter := strings.ToLower(strings.TrimSpace(c.Query("status")))
		filter := bson.M{
			"status": bson.M{"$in": []string{
				OrderStatusReady, OrderStatusAssigned, OrderStatusOutForDelivery,
				OrderStatusShipped, OrderStatusDeliveryFailed, OrderStatusDelivered,
			}},
		}
		if statusFilter != "" && IsValidDeliveryStatus(statusFilter) {
			filter["status"] = statusFilter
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

		var orders []adminOrderResponse
		if err := cur.All(ctx, &orders); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)

		// Load courier lastLocationAt map
		courierIDs := make([]primitive.ObjectID, 0)
		seen := map[primitive.ObjectID]struct{}{}
		for _, o := range orders {
			if o.CourierID != nil {
				if _, ok := seen[*o.CourierID]; !ok {
					seen[*o.CourierID] = struct{}{}
					courierIDs = append(courierIDs, *o.CourierID)
				}
			}
		}
		courierMap := map[primitive.ObjectID]models.Courier{}
		if len(courierIDs) > 0 {
			cCur, err := db.Collection("couriers").Find(ctx, bson.M{"_id": bson.M{"$in": courierIDs}})
			if err == nil {
				var cs []models.Courier
				if cCur.All(ctx, &cs) == nil {
					for _, cr := range cs {
						courierMap[cr.ID] = cr
					}
				}
				cCur.Close(ctx)
			}
		}

		now := time.Now()
		rows := make([]gin.H, 0, len(orders))
		for _, o := range orders {
			var lastLocAt *time.Time
			var lastLoc *models.CourierLastLocation
			courierName := o.CourierName
			if o.CourierID != nil {
				if cr, ok := courierMap[*o.CourierID]; ok {
					if courierName == "" {
						courierName = cr.Name
					}
					lastLocAt = cr.LastLocationAt
					lastLoc = cr.LastLocation
				}
			}

			var durationMin *int
			if o.AssignedAt != nil {
				end := now
				if o.DeliveredAt != nil {
					end = *o.DeliveredAt
				} else if o.FailedAt != nil {
					end = *o.FailedAt
				}
				mins := int(math.Round(end.Sub(*o.AssignedAt).Minutes()))
				if mins < 0 {
					mins = 0
				}
				durationMin = &mins
			}

			rows = append(rows, gin.H{
				"id":                      o.ID.Hex(),
				"orderCode":               o.OrderCode,
				"customerName":            firstNonEmpty(o.Customer.FullName, o.UserPhone),
				"customerPhone":           o.UserPhone,
				"courierId":               o.CourierID,
				"courierName":             courierName,
				"address":                 o.Address,
				"status":                  o.Status,
				"statusLabel":             DeliveryStatusLabelTR(o.Status),
				"assignedAt":              o.AssignedAt,
				"outForDeliveryAt":        o.OutForDeliveryAt,
				"deliveredAt":             o.DeliveredAt,
				"failedAt":                o.FailedAt,
				"failureReason":           o.FailureReason,
				"lastLocationAt":          lastLocAt,
				"lastLocation":            lastLoc,
				"deliveryDurationMinutes": durationMin,
				"createdAt":               o.CreatedAt,
			})
		}

		c.JSON(http.StatusOK, gin.H{"data": rows})
	}
}
