package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"backend/internal/models"
)

var couponCodeRegex = regexp.MustCompile(`^[A-Z0-9_-]{3,32}$`)

type couponLimitError struct {
	Code    string
	Message string
}

func (e couponLimitError) Error() string {
	return e.Message
}

func normalizeCouponCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

func init() {
	couponPreviewHook = func(ctx context.Context, db *mongo.Database, code string, userID *primitive.ObjectID, pricing cartPricingResult, now time.Time) (int64, map[string]interface{}, error) {
		disc, coupon, err := evaluateCouponEligibility(ctx, db, code, userID, "", pricing, now)
		if err != nil {
			return 0, nil, err
		}
		return disc, map[string]interface{}{
			"id":             coupon.ID.Hex(),
			"code":           coupon.Code,
			"title":          coupon.Title,
			"discountType":   coupon.DiscountType,
			"discountValue":  coupon.DiscountValue,
			"discountAmount": fromKurus(disc),
		}, nil
	}
}

func buildCouponUserScope(userID *primitive.ObjectID, customerPhone string) string {
	if userID != nil && !userID.IsZero() {
		return "user:" + userID.Hex()
	}
	digits := make([]rune, 0, len(customerPhone))
	for _, r := range customerPhone {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	if len(digits) >= 10 {
		return "guest:" + string(digits[len(digits)-10:])
	}
	return "guest:anonymous"
}

func couponMatchesLine(coupon models.Coupon, product models.Product) bool {
	if len(coupon.ProductIDs) == 0 && len(coupon.CategoryIDs) == 0 {
		return true
	}
	pid := product.ID.Hex()
	for _, t := range coupon.ProductIDs {
		if strings.EqualFold(strings.TrimSpace(t), pid) {
			return true
		}
	}
	for _, cat := range coupon.CategoryIDs {
		cNorm := strings.ToLower(strings.TrimSpace(cat))
		if cNorm == "" {
			continue
		}
		for _, pCat := range product.Category {
			if strings.ToLower(strings.TrimSpace(pCat)) == cNorm {
				return true
			}
		}
	}
	return false
}

// evaluateCouponEligibility validates all business rules for a coupon against the post-campaign cart.
func evaluateCouponEligibility(
	ctx context.Context,
	db *mongo.Database,
	rawCode string,
	userID *primitive.ObjectID,
	customerPhone string,
	pricing cartPricingResult,
	now time.Time,
) (int64, models.Coupon, error) {
	code := normalizeCouponCode(rawCode)
	if !couponCodeRegex.MatchString(code) {
		return 0, models.Coupon{}, validationError{Message: "geçersiz kupon kodu"}
	}

	var coupon models.Coupon
	err := db.Collection("coupons").FindOne(ctx, bson.M{"code": code}).Decode(&coupon)
	if err == mongo.ErrNoDocuments {
		return 0, models.Coupon{}, validationError{Message: "kupon kodu bulunamadı"}
	}
	if err != nil {
		return 0, models.Coupon{}, err
	}

	if !coupon.IsActive {
		return 0, models.Coupon{}, validationError{Message: "bu kupon aktif değil"}
	}
	utcNow := now.UTC()
	if coupon.StartsAt != nil && utcNow.Before(coupon.StartsAt.UTC()) {
		return 0, models.Coupon{}, validationError{Message: "bu kuponun geçerlilik tarihi henüz başlamadı"}
	}
	if coupon.EndsAt != nil && utcNow.After(coupon.EndsAt.UTC()) {
		return 0, models.Coupon{}, validationError{Message: "bu kuponun süresi dolmuş"}
	}
	if coupon.TotalUsageLimit > 0 && coupon.UsedCount >= coupon.TotalUsageLimit {
		return 0, models.Coupon{}, couponLimitError{
			Code:    "COUPON_USAGE_LIMIT_REACHED",
			Message: "bu kuponun toplam kullanım sınırı dolmuştur",
		}
	}

	if coupon.FirstOrderOnly {
		if userID == nil || userID.IsZero() {
			return 0, models.Coupon{}, validationError{Message: "ilk sipariş kuponu için üye girişi yapılmalıdır"}
		}
		priorOrders, cErr := db.Collection("orders").CountDocuments(ctx, bson.M{
			"userId": *userID,
			"status": bson.M{"$ne": "cancelled"},
		})
		if cErr != nil {
			return 0, models.Coupon{}, cErr
		}
		if priorOrders > 0 {
			return 0, models.Coupon{}, validationError{Message: "bu kupon yalnızca ilk siparişte geçerlidir"}
		}
	}

	userScope := buildCouponUserScope(userID, customerPhone)
	if coupon.PerUserLimit > 0 && userScope != "guest:anonymous" {
		userUsed, uErr := db.Collection("coupon_redemptions").CountDocuments(ctx, bson.M{
			"couponId":  coupon.ID,
			"userScope": userScope,
			"status":    "redeemed",
		})
		if uErr != nil {
			return 0, models.Coupon{}, uErr
		}
		if int(userUsed) >= coupon.PerUserLimit {
			return 0, models.Coupon{}, couponLimitError{
				Code:    "COUPON_USER_LIMIT_REACHED",
				Message: "bu kupon için kullanıcı başına kullanım sınırına ulaştınız",
			}
		}
	}

	if coupon.MinCartAmount > 0 && pricing.FinalTotalKurus < toKurusNonNegative(coupon.MinCartAmount) {
		return 0, models.Coupon{}, validationError{
			Message: fmt.Sprintf("bu kupon için minimum sepet tutarı %.2f TL olmalıdır", coupon.MinCartAmount),
		}
	}

	eligibleKurus := pricing.FinalTotalKurus
	if len(coupon.ProductIDs) > 0 || len(coupon.CategoryIDs) > 0 {
		var scopedLineSum int64
		for _, l := range pricing.Lines {
			if couponMatchesLine(coupon, l.Product) {
				scopedLineSum += l.LineTotalKurus
			}
		}
		if scopedLineSum <= 0 {
			return 0, models.Coupon{}, validationError{Message: "sepetinizde bu kuponun geçerli olduğu ürün bulunmuyor"}
		}
		if scopedLineSum < eligibleKurus {
			eligibleKurus = scopedLineSum
		}
	}

	discKurus := computeDiscountKurus(eligibleKurus, coupon.DiscountType, coupon.DiscountValue, coupon.MaxDiscountAmount)
	if discKurus > pricing.FinalTotalKurus {
		discKurus = pricing.FinalTotalKurus
	}
	if discKurus <= 0 {
		return 0, models.Coupon{}, validationError{Message: "kupon indirimi uygulanamadı"}
	}

	return discKurus, coupon, nil
}

// redeemCouponInTransaction atomically claims total & per-user coupon quota inside an active MongoDB transaction.
func redeemCouponInTransaction(
	sessCtx mongo.SessionContext,
	db *mongo.Database,
	rawCode string,
	orderID primitive.ObjectID,
	userID *primitive.ObjectID,
	customerPhone string,
	pricing cartPricingResult,
	now time.Time,
) (int64, *models.Coupon, error) {
	discKurus, coupon, err := evaluateCouponEligibility(sessCtx, db, rawCode, userID, customerPhone, pricing, now)
	if err != nil {
		return 0, nil, err
	}

	userScope := buildCouponUserScope(userID, customerPhone)
	slotKey := ""
	if coupon.PerUserLimit > 0 && userScope != "guest:anonymous" {
		usedNow, uErr := db.Collection("coupon_redemptions").CountDocuments(sessCtx, bson.M{
			"couponId":  coupon.ID,
			"userScope": userScope,
			"status":    "redeemed",
		})
		if uErr != nil {
			return 0, nil, uErr
		}
		if int(usedNow) >= coupon.PerUserLimit {
			return 0, nil, couponLimitError{
				Code:    "COUPON_USER_LIMIT_REACHED",
				Message: "bu kupon için kullanıcı başına kullanım sınırına ulaştınız",
			}
		}
		slotKey = fmt.Sprintf("%s:%s:%d", coupon.ID.Hex(), userScope, usedNow+1)
	}

	// Atomic conditional increment on coupons collection prevents concurrent oversubscription
	claimFilter := bson.M{
		"_id":      coupon.ID,
		"isActive": true,
	}
	if coupon.TotalUsageLimit > 0 {
		claimFilter["usedCount"] = bson.M{"$lt": coupon.TotalUsageLimit}
	}

	updRes, updErr := db.Collection("coupons").UpdateOne(
		sessCtx,
		claimFilter,
		bson.M{
			"$inc": bson.M{"usedCount": 1},
			"$set": bson.M{"updatedAt": now.UTC()},
		},
	)
	if updErr != nil {
		if mongo.IsDuplicateKeyError(updErr) || strings.Contains(updErr.Error(), "WriteConflict") {
			return 0, nil, couponLimitError{
				Code:    "COUPON_USAGE_LIMIT_REACHED",
				Message: "kupon kullanım sınırı eşzamanlı işlem nedeniyle doldu",
			}
		}
		return 0, nil, updErr
	}
	if updRes.MatchedCount == 0 {
		return 0, nil, couponLimitError{
			Code:    "COUPON_USAGE_LIMIT_REACHED",
			Message: "bu kuponun toplam kullanım sınırı dolmuştur",
		}
	}

	redemption := models.CouponRedemption{
		ID:             primitive.NewObjectID(),
		CouponID:       coupon.ID,
		CouponCode:     coupon.Code,
		OrderID:        orderID,
		UserID:         userID,
		UserScope:      userScope,
		SlotKey:        slotKey,
		DiscountAmount: fromKurus(discKurus),
		Status:         "redeemed",
		RedeemedAt:     now.UTC(),
	}

	if _, insErr := db.Collection("coupon_redemptions").InsertOne(sessCtx, redemption); insErr != nil {
		if mongo.IsDuplicateKeyError(insErr) {
			return 0, nil, couponLimitError{
				Code:    "COUPON_USER_LIMIT_REACHED",
				Message: "bu kupon için kullanıcı başına kullanım sınırına ulaştınız",
			}
		}
		return 0, nil, insErr
	}

	return discKurus, &coupon, nil
}

// refundCouponOnCancel atomically restores coupon quota and releases the per-user slot when a non-delivered order is cancelled.
func refundCouponOnCancel(sessCtx mongo.SessionContext, db *mongo.Database, order models.Order, now time.Time) error {
	if order.CouponID == nil || order.CouponID.IsZero() || order.CouponRefunded {
		return nil
	}

	res, err := db.Collection("coupon_redemptions").UpdateOne(
		sessCtx,
		bson.M{
			"orderId": order.ID,
			"status":  "redeemed",
		},
		bson.M{
			"$set": bson.M{
				"status":     "refunded",
				"refundedAt": now.UTC(),
			},
			"$unset": bson.M{
				"slotKey": "",
			},
		},
	)
	if err != nil {
		return err
	}

	if res.ModifiedCount > 0 {
		_, err = db.Collection("coupons").UpdateOne(
			sessCtx,
			bson.M{
				"_id":       *order.CouponID,
				"usedCount": bson.M{"$gt": 0},
			},
			bson.M{
				"$inc": bson.M{"usedCount": -1},
				"$set": bson.M{"updatedAt": now.UTC()},
			},
		)
		if err != nil {
			return err
		}
		_, _ = db.Collection("orders").UpdateOne(
			sessCtx,
			bson.M{"_id": order.ID},
			bson.M{"$set": bson.M{"couponRefunded": true}},
		)
	}
	return nil
}

// ValidatePublicCoupon validates a coupon code against the current cart items without consuming quota.
// POST /coupons/validate
func ValidatePublicCoupon(db *mongo.Database, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /coupons/validate"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		var body struct {
			Code  string                   `json:"code"`
			Items []createOrderItemRequest `json:"items"`
			Phone string                   `json:"phone"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz istek gövdesi"})
			return
		}

		aggregated, err := aggregateOrderItems(body.Items)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		userID, _ := userIDFromHeader(c.GetHeader("Authorization"), jwtSecret)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		inputs := make([]pricedLineInput, 0, len(aggregated))
		for _, item := range aggregated {
			pid, pErr := primitive.ObjectIDFromHex(item.ProductID)
			if pErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz productId"})
				return
			}
			var raw bson.M
			if fErr := db.Collection("products").FindOne(ctx, bson.M{
				"_id":       pid,
				"isDeleted": bson.M{"$ne": true},
				"isActive":  bson.M{"$ne": false},
			}).Decode(&raw); fErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "ürün bulunamadı"})
				return
			}
			prod, dErr := normalizeProductDocument(raw)
			if dErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
				return
			}
			inputs = append(inputs, pricedLineInput{Product: prod, Quantity: item.Quantity})
		}

		now := time.Now().UTC()
		activeCampaigns, _ := fetchActiveCampaigns(ctx, db, now)
		pricing := evaluateCartPricing(inputs, activeCampaigns, now)

		discKurus, coupon, cErr := evaluateCouponEligibility(ctx, db, body.Code, userID, body.Phone, pricing, now)
		if cErr != nil {
			var limErr couponLimitError
			if errors.As(cErr, &limErr) {
				c.JSON(http.StatusConflict, gin.H{"valid": false, "code": limErr.Code, "error": limErr.Message, "message": limErr.Message})
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"valid": false, "code": "INVALID_COUPON", "error": cErr.Error(), "message": cErr.Error()})
			return
		}

		finalKurus := pricing.FinalTotalKurus - discKurus
		if finalKurus < 0 {
			finalKurus = 0
		}

		c.JSON(http.StatusOK, gin.H{
			"valid":            true,
			"code":             coupon.Code,
			"title":            coupon.Title,
			"discountType":     coupon.DiscountType,
			"discountValue":    coupon.DiscountValue,
			"couponDiscount":   fromKurus(discKurus),
			"subtotal":         fromKurus(pricing.SubtotalKurus),
			"campaignDiscount": fromKurus(pricing.CampaignDiscountKurus),
			"total":            fromKurus(finalKurus),
		})
	}
}

type couponInput struct {
	Code              string   `json:"code"`
	Title             string   `json:"title"`
	Description       string   `json:"description"`
	DiscountType      string   `json:"discountType"`
	DiscountValue     float64  `json:"discountValue"`
	MinCartAmount     float64  `json:"minCartAmount"`
	MaxDiscountAmount float64  `json:"maxDiscountAmount"`
	TotalUsageLimit   int      `json:"totalUsageLimit"`
	PerUserLimit      int      `json:"perUserLimit"`
	FirstOrderOnly    bool     `json:"firstOrderOnly"`
	ProductIDs        []string `json:"productIds"`
	CategoryIDs       []string `json:"categoryIds"`
	StartsAt          string   `json:"startsAt"`
	EndsAt            string   `json:"endsAt"`
	IsActive          *bool    `json:"isActive"`
}

func validateAndBuildCoupon(in couponInput) (models.Coupon, error) {
	code := normalizeCouponCode(in.Code)
	if !couponCodeRegex.MatchString(code) {
		return models.Coupon{}, fmt.Errorf("kupon kodu 3-32 karakter arası büyük harf, rakam, tire veya alt çizgi olmalıdır")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = code
	}
	dType := strings.ToLower(strings.TrimSpace(in.DiscountType))
	if dType != models.DiscountTypePercentage && dType != models.DiscountTypeFixedAmount {
		return models.Coupon{}, fmt.Errorf("indirim türü percentage veya fixed_amount olmalıdır")
	}
	if dType == models.DiscountTypePercentage && (in.DiscountValue <= 0 || in.DiscountValue > 95) {
		return models.Coupon{}, fmt.Errorf("yüzdelik kupon indirimi 0 ile 95 arasında olmalıdır")
	}
	if dType == models.DiscountTypeFixedAmount && in.DiscountValue <= 0 {
		return models.Coupon{}, fmt.Errorf("sabit kupon indirimi 0'dan büyük olmalıdır")
	}
	if in.MinCartAmount < 0 || in.MaxDiscountAmount < 0 || in.TotalUsageLimit < 0 || in.PerUserLimit < 0 {
		return models.Coupon{}, fmt.Errorf("negatif limit veya tutar girilemez")
	}

	startsAt, err := parseOptionalTime(in.StartsAt)
	if err != nil {
		return models.Coupon{}, fmt.Errorf("başlangıç tarihi geçersiz")
	}
	endsAt, err := parseOptionalTime(in.EndsAt)
	if err != nil {
		return models.Coupon{}, fmt.Errorf("bitiş tarihi geçersiz")
	}
	if startsAt != nil && endsAt != nil && endsAt.Before(*startsAt) {
		return models.Coupon{}, fmt.Errorf("bitiş tarihi başlangıç tarihinden önce olamaz")
	}

	cleanSlice := func(arr []string) []string {
		out := make([]string, 0, len(arr))
		for _, v := range arr {
			if t := strings.TrimSpace(v); t != "" {
				out = append(out, t)
			}
		}
		return out
	}

	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}
	now := time.Now().UTC()

	return models.Coupon{
		ID:                primitive.NewObjectID(),
		Code:              code,
		Title:             title,
		Description:       strings.TrimSpace(in.Description),
		DiscountType:      dType,
		DiscountValue:     in.DiscountValue,
		MinCartAmount:     in.MinCartAmount,
		MaxDiscountAmount: in.MaxDiscountAmount,
		TotalUsageLimit:   in.TotalUsageLimit,
		PerUserLimit:      in.PerUserLimit,
		FirstOrderOnly:    in.FirstOrderOnly,
		ProductIDs:        cleanSlice(in.ProductIDs),
		CategoryIDs:       cleanSlice(in.CategoryIDs),
		StartsAt:          startsAt,
		EndsAt:            endsAt,
		IsActive:          isActive,
		CreatedAt:         now,
		UpdatedAt:         now,
	}, nil
}

// AdminListCoupons returns all coupons for the Admin Panel.
func AdminListCoupons(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/coupons"
		defer handlePanic(c, route)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}})
		cursor, err := db.Collection("coupons").Find(ctx, bson.M{}, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		coupons := make([]models.Coupon, 0)
		if err := cursor.All(ctx, &coupons); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": coupons, "total": len(coupons)})
	}
}

// AdminCreateCoupon creates a new discount coupon.
func AdminCreateCoupon(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /admin/api/coupons"
		defer handlePanic(c, route)

		var in couponInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz JSON gövdesi"})
			return
		}
		coupon, err := validateAndBuildCoupon(in)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		if _, err := db.Collection("coupons").InsertOne(ctx, coupon); err != nil {
			if mongo.IsDuplicateKeyError(err) {
				c.JSON(http.StatusConflict, gin.H{"error": "bu kupon kodu zaten mevcut"})
				return
			}
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		c.JSON(http.StatusCreated, gin.H{"data": coupon, "message": "kupon oluşturuldu"})
	}
}

// AdminUpdateCoupon updates an existing coupon definition (preserving usedCount).
func AdminUpdateCoupon(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PUT /admin/api/coupons/:id"
		defer handlePanic(c, route)

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz kupon ID"})
			return
		}

		var in couponInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz JSON gövdesi"})
			return
		}
		coupon, err := validateAndBuildCoupon(in)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		setFields := bson.M{
			"code":              coupon.Code,
			"title":             coupon.Title,
			"description":       coupon.Description,
			"discountType":      coupon.DiscountType,
			"discountValue":     coupon.DiscountValue,
			"minCartAmount":     coupon.MinCartAmount,
			"maxDiscountAmount": coupon.MaxDiscountAmount,
			"totalUsageLimit":   coupon.TotalUsageLimit,
			"perUserLimit":      coupon.PerUserLimit,
			"firstOrderOnly":    coupon.FirstOrderOnly,
			"productIds":        coupon.ProductIDs,
			"categoryIds":       coupon.CategoryIDs,
			"isActive":          coupon.IsActive,
			"updatedAt":         time.Now().UTC(),
		}
		unsetFields := bson.M{}
		if coupon.StartsAt != nil {
			setFields["startsAt"] = *coupon.StartsAt
		} else {
			unsetFields["startsAt"] = ""
		}
		if coupon.EndsAt != nil {
			setFields["endsAt"] = *coupon.EndsAt
		} else {
			unsetFields["endsAt"] = ""
		}

		upd := bson.M{"$set": setFields}
		if len(unsetFields) > 0 {
			upd["$unset"] = unsetFields
		}

		var updated models.Coupon
		err = db.Collection("coupons").FindOneAndUpdate(
			ctx,
			bson.M{"_id": id},
			upd,
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "kupon bulunamadı"})
			return
		}
		if err != nil {
			if mongo.IsDuplicateKeyError(err) {
				c.JSON(http.StatusConflict, gin.H{"error": "bu kupon kodu zaten mevcut"})
				return
			}
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": updated, "message": "kupon güncellendi"})
	}
}

// AdminToggleCouponStatus enables or disables a coupon.
func AdminToggleCouponStatus(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz kupon ID"})
			return
		}
		var body struct {
			IsActive bool `json:"isActive"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz istek gövdesi"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var updated models.Coupon
		err = db.Collection("coupons").FindOneAndUpdate(
			ctx,
			bson.M{"_id": id},
			bson.M{"$set": bson.M{"isActive": body.IsActive, "updatedAt": time.Now().UTC()}},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "kupon bulunamadı"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": updated})
	}
}

// AdminDeleteCoupon deletes a coupon.
func AdminDeleteCoupon(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz kupon ID"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		res, err := db.Collection("coupons").DeleteOne(ctx, bson.M{"_id": id})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if res.DeletedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "kupon bulunamadı"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "kupon silindi", "id": id.Hex()})
	}
}
