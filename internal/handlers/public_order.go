package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"backend/internal/middleware"
	"backend/internal/models"
)

const (
	maxOrderItemQuantity    = 50
	idempotencyLockDuration = 30 * time.Second
	idempotencyTTLDuration  = 24 * time.Hour
)

/* =========================
   REQUEST DTOs
========================= */

type createOrderItemRequest struct {
	ProductID string   `json:"productId"`
	Name      string   `json:"name"`
	Price     *float64 `json:"price"`
	Quantity  int      `json:"quantity"`
}

type createOrderCustomerRequest struct {
	Title        string   `json:"title"`
	Detail       string   `json:"detail"`
	Note         string   `json:"note"`
	Phone        string   `json:"phone"`
	FullName     string   `json:"fullName"`
	Email        string   `json:"email"`
	City         string   `json:"city"`
	District     string   `json:"district"`
	Neighborhood string   `json:"neighborhood"`
	Street       string   `json:"street"`
	BuildingNo   string   `json:"buildingNo"`
	Floor        string   `json:"floor"`
	ApartmentNo  string   `json:"apartmentNo"`
	Latitude     *float64 `json:"latitude"`
	Longitude    *float64 `json:"longitude"`
}

type createOrderPaymentMethodRequest struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (p *createOrderPaymentMethodRequest) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}

	if strings.HasPrefix(trimmed, "\"") {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}

		p.ID = strings.TrimSpace(value)
		p.Label = strings.TrimSpace(value)
		return nil
	}

	type paymentMethodAlias createOrderPaymentMethodRequest
	var parsed paymentMethodAlias
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}

	p.ID = strings.TrimSpace(parsed.ID)
	p.Label = strings.TrimSpace(parsed.Label)
	return nil
}

type createOrderRequest struct {
	Items          []createOrderItemRequest         `json:"items"`
	TotalPrice     float64                          `json:"totalPrice"`
	Customer       *createOrderCustomerRequest      `json:"customer"`
	GuestInfo      *createOrderCustomerRequest      `json:"guestInfo"`
	Address        *createOrderCustomerRequest      `json:"address"`
	PaymentMethod  *createOrderPaymentMethodRequest `json:"paymentMethod"`
	IdempotencyKey string                           `json:"idempotencyKey"`
	CouponCode     string                           `json:"couponCode"`
}

var forbiddenCardFields = []string{
	"cardNumber",
	"card_number",
	"cvv",
	"cvc",
	"expiry",
	"expiryDate",
	"expiry_date",
	"pan",
	"cardDetails",
	"card_details",
}

func containsForbiddenCardFields(value interface{}) (string, bool) {
	switch typed := value.(type) {
	case map[string]interface{}:
		for k, v := range typed {
			for _, forbidden := range forbiddenCardFields {
				if strings.EqualFold(strings.TrimSpace(k), forbidden) {
					return k, true
				}
			}
			if foundKey, ok := containsForbiddenCardFields(v); ok {
				return foundKey, true
			}
		}
	case []interface{}:
		for _, elem := range typed {
			if foundKey, ok := containsForbiddenCardFields(elem); ok {
				return foundKey, true
			}
		}
	}
	return "", false
}

func toKurus(amount float64) (int64, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
		return 0, errors.New("invalid product price")
	}
	kurus := int64(math.Round(amount * 100))
	if kurus <= 0 {
		return 0, errors.New("invalid product price")
	}
	return kurus, nil
}

func fromKurus(kurus int64) float64 {
	return math.Round(float64(kurus)) / 100.0
}

/* =========================
   CREATE ORDER
========================= */

func CreateOrder(db *mongo.Database, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /orders"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		rawBody, readErr := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if readErr != nil {
			respondOrderErrorWithCode(c, http.StatusBadRequest, "INVALID_BODY", "Unable to read request body")
			return
		}

		// 1. Inspect raw JSON for forbidden raw card data before processing
		var rawJSON map[string]interface{}
		if err := json.Unmarshal(rawBody, &rawJSON); err != nil {
			respondOrderErrorWithCode(c, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON format or missing required fields")
			return
		}
		if badField, hasCardField := containsForbiddenCardFields(rawJSON); hasCardField {
			respondOrderErrorWithCode(
				c,
				http.StatusBadRequest,
				"INSECURE_CARD_PAYLOAD",
				fmt.Sprintf("Raw payment card field %q is not accepted. Only cash or door POS card payment is supported.", badField),
			)
			return
		}

		var req createOrderRequest
		if err := json.Unmarshal(rawBody, &req); err != nil {
			respondOrderErrorWithCode(c, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON format or missing required fields")
			return
		}

		// Normalize customer info from customer, guestInfo, or address
		normalizeOrderCustomer(&req)

		if validationErr := validateCreateOrderRequest(req); validationErr != nil {
			respondOrderErrorWithCode(c, http.StatusBadRequest, "VALIDATION_ERROR", validationErr.Error())
			return
		}

		userID, err := userIDFromHeader(c.GetHeader("Authorization"), jwtSecret)
		if err != nil {
			log.Println("[ORDER] [ERROR] token validation failed:", err)
			respondOrderErrorWithCode(c, http.StatusUnauthorized, "UNAUTHORIZED", "unauthorized")
			return
		}

		aggregatedItems, err := aggregateOrderItems(req.Items)
		if err != nil {
			respondOrderErrorWithCode(c, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}

		idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
		if idempotencyKey == "" {
			idempotencyKey = strings.TrimSpace(c.GetHeader("X-Idempotency-Key"))
		}
		if idempotencyKey == "" {
			idempotencyKey = strings.TrimSpace(req.IdempotencyKey)
		}
		if len(idempotencyKey) > 128 {
			respondOrderErrorWithCode(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Idempotency-Key cannot exceed 128 characters")
			return
		}

		idempotencyScope := buildIdempotencyScope(userID, req.Customer)
		requestHash := computeOrderRequestHash(idempotencyScope, aggregatedItems, req.PaymentMethod.ID, req.Customer, req.CouponCode)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		// 2. Pre-claim or replay persistent idempotency key
		if idempotencyKey != "" {
			replayed, handled := claimOrReplayIdempotency(ctx, c, db, idempotencyScope, idempotencyKey, requestHash)
			if handled {
				return
			}
			_ = replayed
		}

		session, err := db.Client().StartSession()
		if err != nil {
			if idempotencyKey != "" {
				releasePendingIdempotency(ctx, db, idempotencyScope, idempotencyKey)
			}
			respondOrderErrorWithCode(c, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "database unavailable")
			return
		}
		defer session.EndSession(ctx)

		var createdOrder models.Order
		var responsePayload gin.H

		_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
			now := time.Now()
			activeCampaigns, campErr := fetchActiveCampaigns(sessCtx, db, now)
			if campErr != nil {
				return nil, campErr
			}

			pricedInputs := make([]pricedLineInput, 0, len(aggregatedItems))
			for _, reqItem := range aggregatedItems {
				productID, err := primitive.ObjectIDFromHex(reqItem.ProductID)
				if err != nil {
					return nil, validationError{Message: "invalid productId"}
				}

				var rawProduct bson.M
				err = db.Collection("products").FindOne(
					sessCtx,
					bson.M{
						"_id":       productID,
						"isDeleted": bson.M{"$ne": true},
					},
				).Decode(&rawProduct)
				if err == mongo.ErrNoDocuments {
					return nil, productNotFoundError{ProductID: productID}
				}
				if err != nil {
					return nil, err
				}

				if isActiveVal, exists := rawProduct["isActive"]; exists && !parseLooseBool(isActiveVal) {
					return nil, productNotFoundError{ProductID: productID}
				}

				product, err := normalizeProductDocument(rawProduct)
				if err != nil {
					return nil, err
				}

				baseKurus, err := toKurus(product.Price)
				if err != nil {
					return nil, validationError{Message: "invalid product price in catalog"}
				}
				if product.SaleEnabled {
					saleKurus, err := toKurus(product.SalePrice)
					if err != nil || saleKurus >= baseKurus {
						return nil, validationError{Message: "invalid campaign price for product"}
					}
				}

				if product.Stock < reqItem.Quantity {
					return nil, outOfStockError{
						ProductID: productID,
						Available: product.Stock,
						Requested: reqItem.Quantity,
					}
				}

				// Conditional atomic stock deduction inside the transaction
				filter := bson.M{
					"_id":       productID,
					"isDeleted": bson.M{"$ne": true},
					"isActive":  bson.M{"$ne": false},
					"stock":     bson.M{"$gte": reqItem.Quantity},
				}
				update := bson.M{"$inc": bson.M{"stock": -reqItem.Quantity}}

				res, err := db.Collection("products").UpdateOne(sessCtx, filter, update)
				if err != nil {
					return nil, err
				}
				if res.MatchedCount == 0 {
					return nil, outOfStockError{
						ProductID: productID,
						Available: product.Stock,
						Requested: reqItem.Quantity,
					}
				}

				pricedInputs = append(pricedInputs, pricedLineInput{
					Product:  product,
					Quantity: reqItem.Quantity,
				})
			}

			pricing := evaluateCartPricing(pricedInputs, activeCampaigns, now)
			resolvedItems := make([]models.OrderItem, 0, len(pricing.Lines))
			for _, line := range pricing.Lines {
				unitPriceFloat := fromKurus(line.FinalUnitKurus)
				lineTotalFloat := fromKurus(line.LineTotalKurus)
				resolvedItems = append(resolvedItems, models.OrderItem{
					ProductID:      line.Product.ID,
					Name:           strings.TrimSpace(line.Product.Name),
					Price:          unitPriceFloat,
					UnitPrice:      unitPriceFloat,
					TotalLinePrice: lineTotalFloat,
					Quantity:       line.Quantity,
				})
			}

			subtotalKurus := pricing.SubtotalKurus
			discountKurus := pricing.TotalDiscountKurus
			campaignDiscountKurus := pricing.CampaignDiscountKurus
			totalKurus := pricing.FinalTotalKurus

			// Increment usageCount for any applied campaigns inside the same transaction
			for _, applied := range pricing.AppliedCampaigns {
				if cid, cidErr := primitive.ObjectIDFromHex(applied.CampaignID); cidErr == nil {
					_, _ = db.Collection("campaigns").UpdateOne(
						sessCtx,
						bson.M{"_id": cid},
						bson.M{"$inc": bson.M{"usageCount": 1}},
					)
				}
			}

			newOrderID := primitive.NewObjectID()

			var appliedCouponID *primitive.ObjectID
			var appliedCouponCode string
			var couponDiscountKurus int64
			if strings.TrimSpace(req.CouponCode) != "" {
				cDisc, redeemedCoupon, cErr := redeemCouponInTransaction(
					sessCtx,
					db,
					req.CouponCode,
					newOrderID,
					userID,
					req.Customer.Phone,
					pricing,
					now,
				)
				if cErr != nil {
					return nil, cErr
				}
				couponDiscountKurus = cDisc
				cid := redeemedCoupon.ID
				appliedCouponID = &cid
				appliedCouponCode = redeemedCoupon.Code
				discountKurus += couponDiscountKurus
				totalKurus -= couponDiscountKurus
				if totalKurus < 0 {
					totalKurus = 0
				}
			}

			// Generate single-use 6-digit delivery verification code (encrypted at rest, never logged)
			deliveryCodeObj, dcErr := GenerateDeliveryCode(newOrderID.Hex(), jwtSecret, now)
			if dcErr != nil {
				return nil, dcErr
			}

			var guestTrackPlain, guestTrackHash string
			if userID == nil {
				guestTrackPlain, guestTrackHash, err = GenerateGuestTrackingToken()
				if err != nil {
					return nil, err
				}
			}

			actorID := ""
			actorRole := "guest"
			if userID != nil {
				actorID = userID.Hex()
				actorRole = "customer"
			}

			createdOrder = models.Order{
				ID:                     newOrderID,
				UserID:                 userID,
				IsGuest:                userID == nil,
				IdempotencyKey:         idempotencyKey,
				IdempotencyScope:       idempotencyScope,
				RequestHash:            requestHash,
				GuestTrackingTokenHash: guestTrackHash,
				Items:                  resolvedItems,
				Subtotal:               fromKurus(subtotalKurus),
				Discount:               fromKurus(discountKurus),
				CampaignDiscount:       fromKurus(campaignDiscountKurus),
				CouponID:               appliedCouponID,
				CouponCode:             appliedCouponCode,
				CouponDiscount:         fromKurus(couponDiscountKurus),
				DeliveryFee:            fromKurus(pricing.DeliveryFeeKurus),
				FreeDelivery:           pricing.FreeDelivery,
				AppliedCampaigns:       pricing.AppliedCampaigns,
				Total:                  fromKurus(totalKurus),
				TotalPrice:             fromKurus(totalKurus),
				Customer: models.OrderCustomer{
					Title:        strings.TrimSpace(req.Customer.Title),
					Detail:       strings.TrimSpace(req.Customer.Detail),
					Note:         strings.TrimSpace(req.Customer.Note),
					Phone:        strings.TrimSpace(req.Customer.Phone),
					FullName:     strings.TrimSpace(req.Customer.FullName),
					Email:        strings.TrimSpace(req.Customer.Email),
					City:         strings.TrimSpace(req.Customer.City),
					District:     strings.TrimSpace(req.Customer.District),
					Neighborhood: strings.TrimSpace(req.Customer.Neighborhood),
					Street:       strings.TrimSpace(req.Customer.Street),
					BuildingNo:   strings.TrimSpace(req.Customer.BuildingNo),
					Floor:        strings.TrimSpace(req.Customer.Floor),
					ApartmentNo:  strings.TrimSpace(req.Customer.ApartmentNo),
					Latitude:     req.Customer.Latitude,
					Longitude:    req.Customer.Longitude,
				},
				PaymentMethod: req.PaymentMethod.ID,
				Status:        OrderStatusPending,
				StockRestored: false,
				StatusHistory: []models.OrderStatusHistoryEntry{
					{
						FromStatus: "",
						ToStatus:   OrderStatusPending,
						ActorID:    actorID,
						ActorRole:  actorRole,
						ActorName:  strings.TrimSpace(req.Customer.FullName),
						Timestamp:  now,
						Note:       "Sipariş oluşturuldu",
					},
				},
				DeliveryCode: deliveryCodeObj,
				CreatedAt:    now,
			}

			if _, err := db.Collection("orders").InsertOne(sessCtx, createdOrder); err != nil {
				return nil, err
			}

			responsePayload = buildCreateOrderResponse(createdOrder, false)
			if guestTrackPlain != "" {
				responsePayload["guestTrackingToken"] = guestTrackPlain
			}

			if idempotencyKey != "" {
				_, err = db.Collection("idempotency_keys").UpdateOne(
					sessCtx,
					bson.M{"scope": idempotencyScope, "key": idempotencyKey},
					bson.M{
						"$set": bson.M{
							"status":         "completed",
							"orderId":        createdOrder.ID,
							"responseStatus": http.StatusCreated,
							"responseBody":   map[string]interface{}(responsePayload),
							"updatedAt":      now,
						},
					},
				)
				if err != nil {
					return nil, err
				}
			}

			return nil, nil
		})

		if err != nil {
			if idempotencyKey != "" {
				// Check if a concurrent worker or retry committed the order
				if mongo.IsDuplicateKeyError(err) {
					if replayed := tryReplayCompletedOrder(ctx, c, db, idempotencyScope, idempotencyKey, requestHash); replayed {
						return
					}
				}
				releasePendingIdempotency(ctx, db, idempotencyScope, idempotencyKey)
			}

			var stockErr outOfStockError
			if errors.As(err, &stockErr) {
				respondOrderErrorWithCode(c, http.StatusBadRequest, "OUT_OF_STOCK", "Stok yetersiz")
				return
			}
			var notFoundErr productNotFoundError
			if errors.As(err, &notFoundErr) {
				respondOrderErrorWithCode(c, http.StatusBadRequest, "PRODUCT_NOT_FOUND", "Ürün bulunamadı")
				return
			}
			var valErr validationError
			if errors.As(err, &valErr) {
				respondOrderErrorWithCode(c, http.StatusBadRequest, "VALIDATION_ERROR", valErr.Message)
				return
			}
			var cupLimErr couponLimitError
			if errors.As(err, &cupLimErr) {
				respondOrderErrorWithCode(c, http.StatusConflict, cupLimErr.Code, cupLimErr.Message)
				return
			}
			if isDatabaseUnavailableError(err) {
				respondOrderErrorWithCode(c, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "database unavailable")
				return
			}
			respondOrderErrorWithCode(c, http.StatusInternalServerError, "ORDER_CREATE_FAILED", "db error")
			return
		}

		if userID != nil {
			log.Println("[ORDER] [INFO] order created for user:", userID.Hex())
		} else {
			log.Println("[ORDER] [INFO] guest order created:", createdOrder.ID.Hex())
		}

		c.JSON(http.StatusCreated, responsePayload)
	}
}

func buildCreateOrderResponse(order models.Order, idempotentReplay bool) gin.H {
	itemCount := 0
	for _, item := range order.Items {
		itemCount += item.Quantity
	}
	resp := gin.H{
		"id":            order.ID.Hex(),
		"orderId":       order.ID.Hex(),
		"status":        order.Status,
		"totalPrice":    order.TotalPrice,
		"paymentMethod": order.PaymentMethod,
		"items":         order.Items,
		"customer":      order.Customer,
		"createdAt":     order.CreatedAt,
		"summary": gin.H{
			"subtotal":         order.Subtotal,
			"discount":         order.Discount,
			"campaignDiscount": order.CampaignDiscount,
			"couponCode":       order.CouponCode,
			"couponDiscount":   order.CouponDiscount,
			"deliveryFee":      order.DeliveryFee,
			"freeDelivery":     order.FreeDelivery,
			"appliedCampaigns": order.AppliedCampaigns,
			"total":            order.Total,
			"itemCount":        itemCount,
			"isGuest":          order.IsGuest,
		},
		"message": "order created",
	}
	if idempotentReplay {
		resp["idempotentReplay"] = true
	}
	return resp
}

func claimOrReplayIdempotency(
	ctx context.Context,
	c *gin.Context,
	db *mongo.Database,
	scope string,
	key string,
	requestHash string,
) (bool, bool) {
	now := time.Now()
	newRec := models.IdempotencyRecord{
		ID:          primitive.NewObjectID(),
		Key:         key,
		Scope:       scope,
		RequestHash: requestHash,
		Status:      "pending",
		LockedUntil: now.Add(idempotencyLockDuration),
		CreatedAt:   now,
		UpdatedAt:   now,
		ExpiresAt:   now.Add(idempotencyTTLDuration),
	}

	_, err := db.Collection("idempotency_keys").InsertOne(ctx, newRec)
	if err == nil {
		return false, false
	}

	if !mongo.IsDuplicateKeyError(err) {
		respondOrderErrorWithCode(c, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "database unavailable")
		return false, true
	}

	var existing models.IdempotencyRecord
	findErr := db.Collection("idempotency_keys").FindOne(ctx, bson.M{"scope": scope, "key": key}).Decode(&existing)
	if findErr != nil {
		respondOrderErrorWithCode(c, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "database unavailable")
		return false, true
	}

	if existing.RequestHash != requestHash {
		respondOrderErrorWithCode(
			c,
			http.StatusConflict,
			"IDEMPOTENCY_CONFLICT",
			"Idempotency-Key was already used with a different order payload",
		)
		return false, true
	}

	if existing.Status == "completed" && len(existing.ResponseBody) > 0 {
		savedPayload := make(map[string]interface{}, len(existing.ResponseBody)+1)
		for k, v := range existing.ResponseBody {
			savedPayload[k] = v
		}
		savedPayload["idempotentReplay"] = true
		status := existing.ResponseStatus
		if status == 0 {
			status = http.StatusCreated
		}
		c.JSON(status, savedPayload)
		return true, true
	}

	// Check if an order document already exists for this scope+key (crash recovery)
	if replayed := tryReplayCompletedOrder(ctx, c, db, scope, key, requestHash); replayed {
		return true, true
	}

	// If pending and lock is still active, reject concurrent duplicate
	if existing.Status == "pending" && existing.LockedUntil.After(now) {
		respondOrderErrorWithCode(
			c,
			http.StatusConflict,
			"IDEMPOTENCY_IN_PROGRESS",
			"An order with this Idempotency-Key is currently being processed",
		)
		return false, true
	}

	// Stale pending record (process crashed before completion): atomically take over the lock
	res := db.Collection("idempotency_keys").FindOneAndUpdate(
		ctx,
		bson.M{
			"_id":         existing.ID,
			"requestHash": requestHash,
			"status":      "pending",
			"lockedUntil": bson.M{"$lte": now},
		},
		bson.M{
			"$set": bson.M{
				"lockedUntil": now.Add(idempotencyLockDuration),
				"updatedAt":   now,
			},
		},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	)
	if res.Err() != nil {
		if replayed := tryReplayCompletedOrder(ctx, c, db, scope, key, requestHash); replayed {
			return true, true
		}
		respondOrderErrorWithCode(
			c,
			http.StatusConflict,
			"IDEMPOTENCY_IN_PROGRESS",
			"An order with this Idempotency-Key is currently being processed",
		)
		return false, true
	}

	return false, false
}

func tryReplayCompletedOrder(
	ctx context.Context,
	c *gin.Context,
	db *mongo.Database,
	scope string,
	key string,
	requestHash string,
) bool {
	var existingOrder models.Order
	err := db.Collection("orders").FindOne(ctx, bson.M{
		"idempotencyScope": scope,
		"idempotencyKey":   key,
	}).Decode(&existingOrder)
	if err != nil {
		return false
	}

	if existingOrder.RequestHash != "" && existingOrder.RequestHash != requestHash {
		respondOrderErrorWithCode(
			c,
			http.StatusConflict,
			"IDEMPOTENCY_CONFLICT",
			"Idempotency-Key was already used with a different order payload",
		)
		return true
	}

	payload := buildCreateOrderResponse(existingOrder, true)
	_, _ = db.Collection("idempotency_keys").UpdateOne(
		ctx,
		bson.M{"scope": scope, "key": key},
		bson.M{
			"$set": bson.M{
				"status":         "completed",
				"orderId":        existingOrder.ID,
				"responseStatus": http.StatusCreated,
				"responseBody":   map[string]interface{}(payload),
				"updatedAt":      time.Now(),
			},
		},
	)
	c.JSON(http.StatusCreated, payload)
	return true
}

func releasePendingIdempotency(ctx context.Context, db *mongo.Database, scope, key string) {
	if key == "" {
		return
	}
	_, _ = db.Collection("idempotency_keys").DeleteOne(ctx, bson.M{
		"scope":  scope,
		"key":    key,
		"status": "pending",
	})
}

func buildIdempotencyScope(userID *primitive.ObjectID, customer *createOrderCustomerRequest) string {
	if userID != nil && !userID.IsZero() {
		return "user:" + userID.Hex()
	}
	guestIdentifier := "anonymous"
	if customer != nil {
		if phone := strings.TrimSpace(customer.Phone); phone != "" {
			guestIdentifier = strings.ToLower(phone)
		} else if title := strings.TrimSpace(customer.Title); title != "" {
			guestIdentifier = strings.ToLower(title)
		}
	}
	return "guest:" + guestIdentifier
}

func computeOrderRequestHash(
	scope string,
	items []createOrderItemRequest,
	paymentMethodID string,
	customer *createOrderCustomerRequest,
	couponCode string,
) string {
	type canonicalItem struct {
		ProductID string `json:"productId"`
		Quantity  int    `json:"quantity"`
	}
	canonItems := make([]canonicalItem, 0, len(items))
	for _, it := range items {
		canonItems = append(canonItems, canonicalItem{
			ProductID: strings.TrimSpace(it.ProductID),
			Quantity:  it.Quantity,
		})
	}
	sort.Slice(canonItems, func(i, j int) bool {
		return canonItems[i].ProductID < canonItems[j].ProductID
	})

	var title, detail, note, phone string
	if customer != nil {
		title = strings.TrimSpace(customer.Title)
		detail = strings.TrimSpace(customer.Detail)
		note = strings.TrimSpace(customer.Note)
		phone = strings.TrimSpace(customer.Phone)
	}

	payload := struct {
		Scope         string          `json:"scope"`
		PaymentMethod string          `json:"paymentMethod"`
		CouponCode    string          `json:"couponCode,omitempty"`
		Title         string          `json:"title"`
		Detail        string          `json:"detail"`
		Note          string          `json:"note"`
		Phone         string          `json:"phone"`
		Items         []canonicalItem `json:"items"`
	}{
		Scope:         scope,
		PaymentMethod: strings.TrimSpace(paymentMethodID),
		CouponCode:    normalizeCouponCode(couponCode),
		Title:         title,
		Detail:        detail,
		Note:          note,
		Phone:         phone,
		Items:         canonItems,
	}

	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func normalizeOrderCustomer(req *createOrderRequest) {
	if req.Customer == nil && req.GuestInfo != nil {
		req.Customer = req.GuestInfo
	}
	if req.Customer == nil && req.Address != nil {
		req.Customer = req.Address
	}
	if req.Customer != nil {
		if strings.TrimSpace(req.Customer.Title) == "" && strings.TrimSpace(req.Customer.FullName) != "" {
			req.Customer.Title = strings.TrimSpace(req.Customer.FullName)
		}
		if strings.TrimSpace(req.Customer.Detail) == "" && req.Address != nil && strings.TrimSpace(req.Address.Detail) != "" {
			req.Customer.Detail = strings.TrimSpace(req.Address.Detail)
		}
	}
}

func aggregateOrderItems(items []createOrderItemRequest) ([]createOrderItemRequest, error) {
	if len(items) == 0 {
		return nil, errors.New("items array must not be empty")
	}

	order := make([]string, 0, len(items))
	byID := make(map[string]createOrderItemRequest, len(items))

	for _, item := range items {
		pid := strings.TrimSpace(item.ProductID)
		if pid == "" {
			return nil, errors.New("productId is required for each item")
		}
		if _, err := primitive.ObjectIDFromHex(pid); err != nil {
			return nil, errors.New("invalid productId")
		}
		if item.Quantity <= 0 {
			return nil, errors.New("quantity must be greater than zero for each item")
		}
		if item.Quantity > maxOrderItemQuantity {
			return nil, fmt.Errorf("quantity cannot exceed %d per item", maxOrderItemQuantity)
		}

		if existing, exists := byID[pid]; exists {
			newQty := existing.Quantity + item.Quantity
			if newQty > maxOrderItemQuantity {
				return nil, fmt.Errorf("quantity cannot exceed %d per item", maxOrderItemQuantity)
			}
			existing.Quantity = newQty
			byID[pid] = existing
		} else {
			item.ProductID = pid
			byID[pid] = item
			order = append(order, pid)
		}
	}

	result := make([]createOrderItemRequest, 0, len(order))
	for _, pid := range order {
		result = append(result, byID[pid])
	}
	return result, nil
}

func validateCreateOrderRequest(req createOrderRequest) error {
	if len(req.Items) == 0 {
		return errors.New("items array must not be empty")
	}

	for _, item := range req.Items {
		if strings.TrimSpace(item.ProductID) == "" {
			return errors.New("productId is required for each item")
		}
		if item.Quantity <= 0 {
			return errors.New("quantity must be greater than zero for each item")
		}
		if item.Quantity > maxOrderItemQuantity {
			return fmt.Errorf("quantity cannot exceed %d per item", maxOrderItemQuantity)
		}
		if item.Price != nil && (math.IsNaN(*item.Price) || math.IsInf(*item.Price, 0) || *item.Price < 0) {
			return errors.New("invalid item price")
		}
	}

	if req.PaymentMethod == nil {
		return errors.New("paymentMethod is required")
	}
	pmID := strings.TrimSpace(req.PaymentMethod.ID)
	if pmID == "" {
		return errors.New("paymentMethod id is required")
	}
	if pmID != "cash" && pmID != "card" {
		return errors.New("invalid payment method: must be 'cash' or 'card'")
	}

	if req.Customer == nil {
		return errors.New("customer is required")
	}
	if strings.TrimSpace(req.Customer.Title) == "" {
		return errors.New("customer title is required")
	}
	if strings.TrimSpace(req.Customer.Detail) == "" {
		return errors.New("customer detail is required")
	}
	if coordErr, ok := ValidateCoordinates(req.Customer.Latitude, req.Customer.Longitude); !ok {
		return errors.New(coordErr)
	}
	if zoneErr, ok := ValidateDeliveryZone(req.Customer.City, req.Customer.District, LoadDeliveryZonePolicyFromEnv()); !ok {
		return errors.New(zoneErr)
	}

	return nil
}

func respondOrderError(c *gin.Context, status int, message string) {
	respondOrderErrorWithCode(c, status, "", message)
}

func respondOrderErrorWithCode(c *gin.Context, status int, code string, message string) {
	payload := gin.H{
		"success": false,
		"error":   message,
		"message": message,
	}
	if code != "" {
		payload["code"] = code
	}
	c.AbortWithStatusJSON(status, payload)
}

func userIDFromHeader(header, secret string) (*primitive.ObjectID, error) {
	raw := strings.TrimSpace(header)
	if raw == "" {
		return nil, nil
	}

	parts := strings.SplitN(raw, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return nil, errors.New("invalid token format")
	}

	claims, err := middleware.ParseAndValidateHS256Token(strings.TrimSpace(parts[1]), secret)
	if err != nil {
		return nil, err
	}

	if tokenUse, _ := claims["tokenUse"].(string); tokenUse == "refresh" {
		return nil, errors.New("refresh token cannot be used as access token")
	}

	userID, err := middleware.ExtractUserIDFromClaims(claims)
	if err != nil {
		return nil, errors.New("invalid userId")
	}

	return &userID, nil
}

type outOfStockError struct {
	ProductID primitive.ObjectID
	Available int
	Requested int
}

func (e outOfStockError) Error() string {
	return "product out of stock"
}

type productNotFoundError struct {
	ProductID primitive.ObjectID
}

func (e productNotFoundError) Error() string {
	return "product not found"
}

type validationError struct {
	Message string
}

func (e validationError) Error() string {
	return e.Message
}
