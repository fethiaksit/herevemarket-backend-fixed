package handlers

import (
	"context"
	"errors"
	"fmt"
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

func isValidOrderStatusTransition(fromStatus, toStatus string) bool {
	return IsValidDeliveryTransition(fromStatus, toStatus)
}

type errOrderDeliveredCannotCancel struct{}

func (errOrderDeliveredCannotCancel) Error() string {
	return "delivered order cannot be cancelled"
}

type errInvalidOrderTransition struct {
	From string
	To   string
}

func (e errInvalidOrderTransition) Error() string {
	return fmt.Sprintf("invalid status transition from %s to %s", e.From, e.To)
}

type adminOrderResponse struct {
	ID               primitive.ObjectID               `json:"id" bson:"_id"`
	OrderCode        string                           `json:"orderCode"`
	UserID           *primitive.ObjectID              `json:"userId,omitempty" bson:"userId"`
	IsGuest          bool                             `json:"isGuest" bson:"isGuest"`
	UserPhone        string                           `json:"userPhone,omitempty"`
	Address          *adminOrderAddress               `json:"address"`
	Items            []models.OrderItem               `json:"items" bson:"items"`
	Subtotal         float64                          `json:"subtotal,omitempty" bson:"subtotal,omitempty"`
	Discount         float64                          `json:"discount,omitempty" bson:"discount,omitempty"`
	Total            float64                          `json:"total,omitempty" bson:"total,omitempty"`
	TotalPrice       float64                          `json:"totalPrice" bson:"totalPrice"`
	Customer         models.OrderCustomer             `json:"customer" bson:"customer"`
	PaymentMethod    string                           `json:"paymentMethod" bson:"paymentMethod"`
	Status           string                           `json:"status" bson:"status"`
	CourierID        *primitive.ObjectID              `json:"courierId,omitempty" bson:"courierId,omitempty"`
	CourierName      string                           `json:"courierName,omitempty" bson:"courierName,omitempty"`
	AssignedAt       *time.Time                       `json:"assignedAt,omitempty" bson:"assignedAt,omitempty"`
	AcceptedAt       *time.Time                       `json:"acceptedAt,omitempty" bson:"acceptedAt,omitempty"`
	OutForDeliveryAt *time.Time                       `json:"outForDeliveryAt,omitempty" bson:"outForDeliveryAt,omitempty"`
	DeliveredAt      *time.Time                       `json:"deliveredAt,omitempty" bson:"deliveredAt,omitempty"`
	FailedAt         *time.Time                       `json:"failedAt,omitempty" bson:"failedAt,omitempty"`
	FailureReason    string                           `json:"failureReason,omitempty" bson:"failureReason,omitempty"`
	FailureNote      string                           `json:"failureNote,omitempty" bson:"failureNote,omitempty"`
	ReturnedToStore  bool                             `json:"returnedToStore,omitempty" bson:"returnedToStore,omitempty"`
	StockRestored    bool                             `json:"stockRestored" bson:"stockRestored"`
	StatusHistory    []models.OrderStatusHistoryEntry `json:"statusHistory,omitempty" bson:"statusHistory,omitempty"`
	CreatedAt        time.Time                        `json:"createdAt" bson:"createdAt"`
	UpdatedAt        *time.Time                       `json:"updatedAt,omitempty" bson:"updatedAt,omitempty"`
	CancelledAt      *time.Time                       `json:"cancelledAt,omitempty" bson:"cancelledAt,omitempty"`
}

type adminOrderAddress struct {
	Title        string   `json:"title,omitempty"`
	Name         string   `json:"name,omitempty"`
	Phone        string   `json:"phone,omitempty"`
	City         string   `json:"city,omitempty"`
	District     string   `json:"district,omitempty"`
	Neighborhood string   `json:"neighborhood,omitempty"`
	FullText     string   `json:"fullText,omitempty"`
	Note         string   `json:"note,omitempty"`
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
}

type userPhoneRecord struct {
	ID    primitive.ObjectID `bson:"_id"`
	Phone string             `bson:"phone"`
}

type adminOrderUserRecord struct {
	ID        primitive.ObjectID `bson:"_id"`
	Name      string             `bson:"name"`
	FullName  string             `bson:"fullName"`
	Phone     string             `bson:"phone"`
	Addresses []models.Address   `bson:"addresses"`
}

// CancelOrderTransactional atomically transitions an order to "cancelled" and restores product stock exactly once.
func CancelOrderTransactional(
	ctx context.Context,
	db *mongo.Database,
	orderID primitive.ObjectID,
	ownerUserID *primitive.ObjectID,
) (models.Order, bool, error) {
	session, err := db.Client().StartSession()
	if err != nil {
		return models.Order{}, false, err
	}
	defer session.EndSession(ctx)

	var finalOrder models.Order
	var stockRestoredNow bool

	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		baseFilter := bson.M{"_id": orderID}
		if ownerUserID != nil {
			baseFilter["userId"] = *ownerUserID
		}

		var current models.Order
		if err := db.Collection("orders").FindOne(sessCtx, baseFilter).Decode(&current); err != nil {
			return nil, err
		}

		currentStatus := strings.ToLower(strings.TrimSpace(current.Status))
		if currentStatus == "delivered" {
			return nil, errOrderDeliveredCannotCancel{}
		}

		// Idempotent return if already cancelled and stock already restored
		if currentStatus == "cancelled" && current.StockRestored {
			finalOrder = current
			stockRestoredNow = false
			return nil, nil
		}

		now := time.Now()
		claimFilter := bson.M{
			"_id":           orderID,
			"status":        bson.M{"$ne": "delivered"},
			"stockRestored": bson.M{"$ne": true},
		}
		if ownerUserID != nil {
			claimFilter["userId"] = *ownerUserID
		}

		actorID := ""
		actorRole := "system"
		if ownerUserID != nil {
			actorID = ownerUserID.Hex()
			actorRole = "customer"
		} else {
			actorRole = "admin"
		}

		update := bson.M{
			"$set": bson.M{
				"status":        OrderStatusCancelled,
				"stockRestored": true,
				"cancelledAt":   now,
				"updatedAt":     now,
			},
			"$push": bson.M{
				"statusHistory": models.OrderStatusHistoryEntry{
					FromStatus: currentStatus,
					ToStatus:   OrderStatusCancelled,
					ActorID:    actorID,
					ActorRole:  actorRole,
					Timestamp:  now,
					Note:       "Sipariş iptal edildi ve stok iade edildi",
				},
			},
		}

		var claimed models.Order
		err := db.Collection("orders").FindOneAndUpdate(
			sessCtx,
			claimFilter,
			update,
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&claimed)
		if err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				// Re-check if another transaction just cancelled it
				var latest models.Order
				if findErr := db.Collection("orders").FindOne(sessCtx, baseFilter).Decode(&latest); findErr != nil {
					return nil, findErr
				}
				if strings.ToLower(strings.TrimSpace(latest.Status)) == "delivered" {
					return nil, errOrderDeliveredCannotCancel{}
				}
				if strings.ToLower(strings.TrimSpace(latest.Status)) == "cancelled" && latest.StockRestored {
					finalOrder = latest
					stockRestoredNow = false
					return nil, nil
				}
			}
			return nil, err
		}

		for _, item := range claimed.Items {
			if item.Quantity <= 0 || item.ProductID.IsZero() {
				continue
			}
			_, err := db.Collection("products").UpdateOne(
				sessCtx,
				bson.M{"_id": item.ProductID},
				bson.M{"$inc": bson.M{"stock": item.Quantity}},
			)
			if err != nil {
				return nil, err
			}
		}

		// Explicit business rule: When a non-delivered order is cancelled, refund its redeemed coupon quota
		// and release the user's slot atomically inside the same transaction.
		if err := refundCouponOnCancel(sessCtx, db, claimed, now); err != nil {
			return nil, err
		}
		if claimed.CouponID != nil && !claimed.CouponID.IsZero() {
			claimed.CouponRefunded = true
		}

		finalOrder = claimed
		stockRestoredNow = true
		return nil, nil
	})

	if err != nil {
		return models.Order{}, false, err
	}
	return finalOrder, stockRestoredNow, nil
}

func CancelOrderHandler(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /orders/:id/cancel"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			respondWithError(c, http.StatusBadRequest, route, "invalid id")
			return
		}

		userIDVal, exists := c.Get("userId")
		if !exists {
			respondWithError(c, http.StatusUnauthorized, route, "unauthorized")
			return
		}
		userID, ok := userIDVal.(primitive.ObjectID)
		if !ok {
			respondWithError(c, http.StatusUnauthorized, route, "unauthorized")
			return
		}

		role, _ := c.Get("userRole")
		var ownerFilter *primitive.ObjectID
		if role != "admin" {
			ownerFilter = &userID
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		order, restored, err := CancelOrderTransactional(ctx, db, orderID, ownerFilter)
		if err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				respondWithError(c, http.StatusNotFound, route, "order not found")
				return
			}
			var deliveredErr errOrderDeliveredCannotCancel
			if errors.As(err, &deliveredErr) {
				respondOrderErrorWithCode(c, http.StatusConflict, "ORDER_ALREADY_DELIVERED", deliveredErr.Error())
				return
			}
			if isDatabaseUnavailableError(err) {
				respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
				return
			}
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message":       "order cancelled",
			"orderId":       order.ID.Hex(),
			"status":        order.Status,
			"stockRestored": order.StockRestored,
			"restoredNow":   restored,
			"data":          order,
		})
	}
}

func AdminGetOrders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, "GET /admin/api/orders", "database unavailable")
			return
		}

		page, limit, err := parsePaginationParams(c.Query("page"), c.Query("limit"))
		if err != nil {
			respondWithError(c, http.StatusBadRequest, "GET /admin/api/orders", err.Error())
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		filter, err := buildAdminOrdersFilter(ctx, db, c)
		if err != nil {
			respondWithError(c, http.StatusBadRequest, "GET /admin/api/orders", err.Error())
			return
		}

		total, err := db.Collection("orders").CountDocuments(ctx, filter)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, "GET /admin/api/orders", "db error")
			return
		}

		opts := options.Find().
			SetSort(bson.D{{Key: "createdAt", Value: -1}}).
			SetSkip((page - 1) * limit).
			SetLimit(limit)

		cursor, err := db.Collection("orders").Find(ctx, filter, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, "GET /admin/api/orders", "db error")
			return
		}
		defer cursor.Close(ctx)

		orders := make([]adminOrderResponse, 0)
		if err := cursor.All(ctx, &orders); err != nil {
			respondWithError(c, http.StatusInternalServerError, "GET /admin/api/orders", "decode error")
			return
		}

		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)

		totalPages := int64(0)
		if total > 0 {
			totalPages = int64(math.Ceil(float64(total) / float64(limit)))
		}

		c.JSON(http.StatusOK, gin.H{
			"data": orders,
			"pagination": gin.H{
				"page":       page,
				"limit":      limit,
				"total":      total,
				"totalPages": totalPages,
			},
		})
	}
}

func AdminGetOrderByID(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, "GET /admin/api/orders/:id", "database unavailable")
			return
		}

		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			respondWithError(c, http.StatusBadRequest, "GET /admin/api/orders/:id", "invalid id")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var order adminOrderResponse
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&order); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				respondWithError(c, http.StatusNotFound, "GET /admin/api/orders/:id", "order not found")
				return
			}
			respondWithError(c, http.StatusInternalServerError, "GET /admin/api/orders/:id", "db error")
			return
		}

		orders := []adminOrderResponse{order}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)
		c.JSON(http.StatusOK, orders[0])
	}
}

func AdminUpdateOrderStatus(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PUT /admin/api/orders/:id/status"
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		orderID, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			respondWithError(c, http.StatusBadRequest, route, "invalid id")
			return
		}

		var payload struct {
			Status string `json:"status"`
			Note   string `json:"note"`
		}
		if err := c.ShouldBindJSON(&payload); err != nil {
			respondWithError(c, http.StatusBadRequest, route, "invalid payload")
			return
		}

		status := strings.ToLower(strings.TrimSpace(payload.Status))
		if !IsValidDeliveryStatus(status) {
			respondWithError(c, http.StatusBadRequest, route, "invalid status")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		if status == OrderStatusCancelled {
			_, _, cancelErr := CancelOrderTransactional(ctx, db, orderID, nil)
			if cancelErr != nil {
				if errors.Is(cancelErr, mongo.ErrNoDocuments) {
					respondWithError(c, http.StatusNotFound, route, "order not found")
					return
				}
				var deliveredErr errOrderDeliveredCannotCancel
				if errors.As(cancelErr, &deliveredErr) {
					respondOrderErrorWithCode(c, http.StatusConflict, "ORDER_ALREADY_DELIVERED", deliveredErr.Error())
					return
				}
				respondWithError(c, http.StatusInternalServerError, route, "db error")
				return
			}
		} else {
			var existing models.Order
			if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&existing); err != nil {
				if errors.Is(err, mongo.ErrNoDocuments) {
					respondWithError(c, http.StatusNotFound, route, "order not found")
					return
				}
				respondWithError(c, http.StatusInternalServerError, route, "db error")
				return
			}

			if !isValidOrderStatusTransition(existing.Status, status) {
				respondOrderErrorWithCode(
					c,
					http.StatusConflict,
					"INVALID_STATUS_TRANSITION",
					fmt.Sprintf("cannot transition order from %s to %s", existing.Status, status),
				)
				return
			}

			now := time.Now()
			setFields := bson.M{"status": status, "updatedAt": now}
			if status == OrderStatusDelivered && existing.DeliveredAt == nil {
				setFields["deliveredAt"] = now
			}
			if (status == OrderStatusOutForDelivery || status == OrderStatusShipped) && existing.OutForDeliveryAt == nil {
				setFields["outForDeliveryAt"] = now
			}

			actorID := extractActorIDFromContext(c)
			note := strings.TrimSpace(payload.Note)
			if note == "" {
				note = "Yönetici durum güncellemesi: " + DeliveryStatusLabelTR(status)
			}

			update := bson.M{
				"$set": setFields,
				"$push": bson.M{
					"statusHistory": models.OrderStatusHistoryEntry{
						FromStatus: existing.Status,
						ToStatus:   status,
						ActorID:    actorID,
						ActorRole:  "admin",
						Timestamp:  now,
						Note:       note,
					},
				},
			}
			res, err := db.Collection("orders").UpdateOne(ctx, bson.M{"_id": orderID}, update)
			if err != nil {
				respondWithError(c, http.StatusInternalServerError, route, "db error")
				return
			}
			if res.MatchedCount == 0 {
				respondWithError(c, http.StatusNotFound, route, "order not found")
				return
			}
		}

		var order adminOrderResponse
		if err := db.Collection("orders").FindOne(ctx, bson.M{"_id": orderID}).Decode(&order); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		orders := []adminOrderResponse{order}
		attachUserPhones(ctx, db, orders)
		attachAddresses(ctx, db, orders)
		enrichAdminOrders(orders)
		c.JSON(http.StatusOK, gin.H{"message": "status updated", "data": orders[0]})
	}
}

func attachAddresses(ctx context.Context, db *mongo.Database, orders []adminOrderResponse) {
	if len(orders) == 0 {
		return
	}

	userMap := loadAdminOrderUsers(ctx, db, orders)
	for i := range orders {
		orders[i].Address = buildAdminOrderAddress(orders[i], userMap)
	}
}

func loadAdminOrderUsers(ctx context.Context, db *mongo.Database, orders []adminOrderResponse) map[primitive.ObjectID]adminOrderUserRecord {
	userIDSet := map[primitive.ObjectID]struct{}{}
	userIDs := make([]primitive.ObjectID, 0, len(orders))
	for _, order := range orders {
		if order.UserID == nil {
			continue
		}
		if _, exists := userIDSet[*order.UserID]; exists {
			continue
		}
		userIDSet[*order.UserID] = struct{}{}
		userIDs = append(userIDs, *order.UserID)
	}

	if len(userIDs) == 0 {
		return map[primitive.ObjectID]adminOrderUserRecord{}
	}

	userMap := make(map[primitive.ObjectID]adminOrderUserRecord, len(userIDs))
	for _, collName := range []string{"users", "customers"} {
		cursor, err := db.Collection(collName).Find(
			ctx,
			bson.M{"_id": bson.M{"$in": userIDs}},
			options.Find().SetProjection(bson.M{"name": 1, "fullName": 1, "phone": 1, "addresses": 1}),
		)
		if err != nil {
			continue
		}
		var records []adminOrderUserRecord
		if err := cursor.All(ctx, &records); err == nil {
			for _, rec := range records {
				if rec.Name == "" && rec.FullName != "" {
					rec.Name = rec.FullName
				}
				if _, exists := userMap[rec.ID]; !exists {
					userMap[rec.ID] = rec
				}
			}
		}
		cursor.Close(ctx)
	}

	return userMap
}

func buildAdminOrderAddress(order adminOrderResponse, userMap map[primitive.ObjectID]adminOrderUserRecord) *adminOrderAddress {
	var user adminOrderUserRecord
	if order.UserID != nil {
		user = userMap[*order.UserID]
	}

	if order.Customer.Title != "" || order.Customer.Detail != "" || order.Customer.Note != "" {
		return &adminOrderAddress{
			Title:        order.Customer.Title,
			Name:         firstNonEmpty(order.Customer.FullName, user.Name),
			Phone:        firstNonEmpty(order.Customer.Phone, order.UserPhone, user.Phone),
			City:         order.Customer.City,
			District:     order.Customer.District,
			Neighborhood: order.Customer.Neighborhood,
			FullText:     order.Customer.Detail,
			Note:         order.Customer.Note,
			Latitude:     order.Customer.Latitude,
			Longitude:    order.Customer.Longitude,
		}
	}

	for _, addr := range user.Addresses {
		if addr.Detail == "" && addr.Title == "" && addr.Note == "" {
			continue
		}
		return &adminOrderAddress{
			Title:        addr.Title,
			Name:         user.Name,
			Phone:        firstNonEmpty(order.UserPhone, user.Phone),
			City:         addr.City,
			District:     addr.District,
			Neighborhood: addr.Neighborhood,
			FullText:     addr.Detail,
			Note:         addr.Note,
			Latitude:     addr.Latitude,
			Longitude:    addr.Longitude,
		}
	}

	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func buildAdminOrdersFilter(ctx context.Context, db *mongo.Database, c *gin.Context) (bson.M, error) {
	filter := bson.M{}

	status := strings.ToLower(strings.TrimSpace(c.Query("status")))
	if status != "" {
		if !IsValidDeliveryStatus(status) {
			return nil, errors.New("invalid status filter")
		}
		filter["status"] = status
	}

	paymentMethod := strings.ToLower(strings.TrimSpace(c.Query("paymentMethod")))
	if paymentMethod != "" {
		if paymentMethod != "cash" && paymentMethod != "card" {
			return nil, errors.New("invalid paymentMethod filter")
		}
		filter["paymentMethod"] = paymentMethod
	}

	search := strings.TrimSpace(c.Query("search"))
	if search != "" {
		orderIDExpr := bson.M{"$expr": bson.M{"$regexMatch": bson.M{
			"input":   bson.M{"$toString": "$_id"},
			"regex":   fmt.Sprintf("%s$", strings.ToLower(search)),
			"options": "i",
		}}}

		userIDs, err := findUserIDsByPhone(ctx, db, search)
		if err != nil {
			return nil, errors.New("search failed")
		}

		orFilters := bson.A{orderIDExpr}
		if len(userIDs) > 0 {
			orFilters = append(orFilters, bson.M{"userId": bson.M{"$in": userIDs}})
		}
		filter["$or"] = orFilters
	}

	return filter, nil
}

func findUserIDsByPhone(ctx context.Context, db *mongo.Database, search string) ([]primitive.ObjectID, error) {
	seen := map[primitive.ObjectID]struct{}{}
	ids := make([]primitive.ObjectID, 0)

	for _, collName := range []string{"users", "customers"} {
		cursor, err := db.Collection(collName).Find(ctx, bson.M{
			"phone": bson.M{"$regex": primitive.Regex{Pattern: search, Options: "i"}},
		}, options.Find().SetProjection(bson.M{"_id": 1}))
		if err != nil {
			return nil, err
		}
		var records []struct {
			ID primitive.ObjectID `bson:"_id"`
		}
		if err := cursor.All(ctx, &records); err != nil {
			cursor.Close(ctx)
			return nil, err
		}
		cursor.Close(ctx)
		for _, rec := range records {
			if _, ok := seen[rec.ID]; !ok {
				seen[rec.ID] = struct{}{}
				ids = append(ids, rec.ID)
			}
		}
	}
	return ids, nil
}

func buildOrderCode(id primitive.ObjectID) string {
	hexID := id.Hex()
	if len(hexID) <= 8 {
		return strings.ToUpper(hexID)
	}
	return strings.ToUpper(hexID[len(hexID)-8:])
}

func enrichAdminOrders(orders []adminOrderResponse) {
	for i := range orders {
		orders[i].OrderCode = buildOrderCode(orders[i].ID)
		if orders[i].UserPhone == "" && orders[i].Customer.Phone != "" {
			orders[i].UserPhone = orders[i].Customer.Phone
		}
	}
}

func attachUserPhones(ctx context.Context, db *mongo.Database, orders []adminOrderResponse) {
	if len(orders) == 0 {
		return
	}

	userIDSet := map[primitive.ObjectID]struct{}{}
	userIDs := make([]primitive.ObjectID, 0, len(orders))
	for _, order := range orders {
		if order.UserID == nil {
			continue
		}
		if _, exists := userIDSet[*order.UserID]; exists {
			continue
		}
		userIDSet[*order.UserID] = struct{}{}
		userIDs = append(userIDs, *order.UserID)
	}

	if len(userIDs) == 0 {
		return
	}

	phoneByUserID := make(map[primitive.ObjectID]string, len(userIDs))
	for _, collName := range []string{"users", "customers"} {
		userCursor, err := db.Collection(collName).Find(
			ctx,
			bson.M{"_id": bson.M{"$in": userIDs}},
			options.Find().SetProjection(bson.M{"phone": 1}),
		)
		if err != nil {
			continue
		}
		var users []userPhoneRecord
		if err := userCursor.All(ctx, &users); err == nil {
			for _, user := range users {
				if _, exists := phoneByUserID[user.ID]; !exists && user.Phone != "" {
					phoneByUserID[user.ID] = user.Phone
				}
			}
		}
		userCursor.Close(ctx)
	}

	for i := range orders {
		if orders[i].UserID == nil {
			continue
		}
		orders[i].UserPhone = phoneByUserID[*orders[i].UserID]
	}
}

func GetMyOrders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, "GET /user/orders", "database unavailable")
			return
		}

		userIDValue, exists := c.Get("userId")
		if !exists {
			respondWithError(c, http.StatusUnauthorized, "GET /user/orders", "unauthorized")
			return
		}

		userID, ok := userIDValue.(primitive.ObjectID)
		if !ok {
			respondWithError(c, http.StatusUnauthorized, "GET /user/orders", "unauthorized")
			return
		}

		page, limit, err := parsePaginationParams(c.Query("page"), c.Query("limit"))
		if err != nil {
			respondWithError(c, http.StatusBadRequest, "GET /user/orders", err.Error())
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		filter := bson.M{"userId": userID}
		total, err := db.Collection("orders").CountDocuments(ctx, filter)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, "GET /user/orders", "db error")
			return
		}

		opts := options.Find().
			SetSort(bson.D{{Key: "createdAt", Value: -1}}).
			SetSkip((page - 1) * limit).
			SetLimit(limit)

		cursor, err := db.Collection("orders").Find(ctx, filter, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, "GET /user/orders", "db error")
			return
		}
		defer cursor.Close(ctx)

		orders := make([]models.Order, 0)
		if err := cursor.All(ctx, &orders); err != nil {
			respondWithError(c, http.StatusInternalServerError, "GET /user/orders", "decode error")
			return
		}

		totalPages := int64(0)
		if total > 0 {
			totalPages = int64(math.Ceil(float64(total) / float64(limit)))
		}

		c.JSON(http.StatusOK, gin.H{
			"data": orders,
			"pagination": gin.H{
				"page":       page,
				"limit":      limit,
				"total":      total,
				"totalPages": totalPages,
			},
		})
	}
}
