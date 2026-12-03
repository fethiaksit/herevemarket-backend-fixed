package handlers

import (
	"context"
	"fmt"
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

var allowedCampaignTypes = map[string]bool{
	models.CampaignTypePercentage:       true,
	models.CampaignTypeFixedAmount:      true,
	models.CampaignTypeProductDiscount:  true,
	models.CampaignTypeCategoryDiscount: true,
	models.CampaignTypeMultiProduct:     true,
	models.CampaignTypeCartThreshold:    true,
	models.CampaignTypeFreeDelivery:     true,
	models.CampaignTypeHappyHour:        true,
}

var allowedDiscountTypes = map[string]bool{
	models.DiscountTypePercentage:   true,
	models.DiscountTypeFixedAmount:  true,
	models.DiscountTypeFreeDelivery: true,
}

type campaignInput struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Type              string   `json:"type"`
	DiscountType      string   `json:"discountType"`
	DiscountValue     float64  `json:"discountValue"`
	MinCartAmount     float64  `json:"minCartAmount"`
	MaxDiscountAmount float64  `json:"maxDiscountAmount"`
	MinQuantity       int      `json:"minQuantity"`
	ProductIDs        []string `json:"productIds"`
	CategoryIDs       []string `json:"categoryIds"`
	StartHour         string   `json:"startHour"`
	EndHour           string   `json:"endHour"`
	Priority          int      `json:"priority"`
	Stackable         bool     `json:"stackable"`
	StartsAt          string   `json:"startsAt"`
	EndsAt            string   `json:"endsAt"`
	IsActive          *bool    `json:"isActive"`
}

func validateAndBuildCampaign(in campaignInput) (models.Campaign, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return models.Campaign{}, fmt.Errorf("kampanya adı zorunludur")
	}
	cType := strings.ToLower(strings.TrimSpace(in.Type))
	if !allowedCampaignTypes[cType] {
		return models.Campaign{}, fmt.Errorf("geçersiz kampanya türü: %s", in.Type)
	}
	dType := strings.ToLower(strings.TrimSpace(in.DiscountType))
	if dType == "" {
		switch cType {
		case models.CampaignTypeFreeDelivery:
			dType = models.DiscountTypeFreeDelivery
		case models.CampaignTypeFixedAmount:
			dType = models.DiscountTypeFixedAmount
		default:
			dType = models.DiscountTypePercentage
		}
	}
	if !allowedDiscountTypes[dType] {
		return models.Campaign{}, fmt.Errorf("geçersiz indirim türü: %s", dType)
	}
	if cType == models.CampaignTypeFreeDelivery {
		dType = models.DiscountTypeFreeDelivery
	}
	if dType == models.DiscountTypePercentage {
		if in.DiscountValue <= 0 || in.DiscountValue > 95 {
			return models.Campaign{}, fmt.Errorf("yüzdelik indirim 0 ile 95 arasında olmalıdır")
		}
	} else if dType == models.DiscountTypeFixedAmount {
		if in.DiscountValue <= 0 {
			return models.Campaign{}, fmt.Errorf("sabit indirim tutarı 0'dan büyük olmalıdır")
		}
	}
	if in.MinCartAmount < 0 || in.MaxDiscountAmount < 0 || in.MinQuantity < 0 {
		return models.Campaign{}, fmt.Errorf("negatif tutar veya adet girilemez")
	}

	startsAt, err := parseOptionalTime(in.StartsAt)
	if err != nil {
		return models.Campaign{}, fmt.Errorf("başlangıç tarihi geçersiz")
	}
	endsAt, err := parseOptionalTime(in.EndsAt)
	if err != nil {
		return models.Campaign{}, fmt.Errorf("bitiş tarihi geçersiz")
	}
	if startsAt != nil && endsAt != nil && endsAt.Before(*startsAt) {
		return models.Campaign{}, fmt.Errorf("bitiş tarihi başlangıç tarihinden önce olamaz")
	}

	startHour := strings.TrimSpace(in.StartHour)
	endHour := strings.TrimSpace(in.EndHour)
	if cType == models.CampaignTypeHappyHour || startHour != "" || endHour != "" {
		if _, ok := parseHHMMMinutes(startHour); !ok {
			return models.Campaign{}, fmt.Errorf("başlangıç saati HH:MM formatında olmalıdır (örn: 18:00)")
		}
		if _, ok := parseHHMMMinutes(endHour); !ok {
			return models.Campaign{}, fmt.Errorf("bitiş saati HH:MM formatında olmalıdır (örn: 22:00)")
		}
	}

	cleanSlice := func(arr []string) []string {
		out := make([]string, 0, len(arr))
		seen := make(map[string]bool)
		for _, v := range arr {
			t := strings.TrimSpace(v)
			if t != "" && !seen[t] {
				seen[t] = true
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

	return models.Campaign{
		ID:                primitive.NewObjectID(),
		Name:              name,
		Description:       strings.TrimSpace(in.Description),
		Type:              cType,
		DiscountType:      dType,
		DiscountValue:     in.DiscountValue,
		MinCartAmount:     in.MinCartAmount,
		MaxDiscountAmount: in.MaxDiscountAmount,
		MinQuantity:       in.MinQuantity,
		ProductIDs:        cleanSlice(in.ProductIDs),
		CategoryIDs:       cleanSlice(in.CategoryIDs),
		StartHour:         startHour,
		EndHour:           endHour,
		Priority:          in.Priority,
		Stackable:         in.Stackable,
		StartsAt:          startsAt,
		EndsAt:            endsAt,
		IsActive:          isActive,
		CreatedAt:         now,
		UpdatedAt:         now,
	}, nil
}

// GetPublicCampaigns returns currently active campaigns and pricing conflict rules.
// GET /campaigns
func GetPublicCampaigns(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /campaigns"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		active, err := fetchActiveCampaigns(ctx, db, time.Now().UTC())
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"data":           active,
			"total":          len(active),
			"conflictPolicy": PricingConflictPolicy,
		})
	}
}

// AdminListCampaigns returns all campaigns for the Admin Panel.
func AdminListCampaigns(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/campaigns"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		opts := options.Find().SetSort(bson.D{{Key: "priority", Value: -1}, {Key: "createdAt", Value: -1}})
		cursor, err := db.Collection("campaigns").Find(ctx, bson.M{}, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		list := make([]models.Campaign, 0)
		if err := cursor.All(ctx, &list); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		now := time.Now().UTC()
		items := make([]gin.H, 0, len(list))
		for _, camp := range list {
			state := "active"
			if !camp.IsActive {
				state = "inactive"
			} else if camp.StartsAt != nil && camp.StartsAt.After(now) {
				state = "scheduled"
			} else if camp.EndsAt != nil && camp.EndsAt.Before(now) {
				state = "expired"
			} else if !isCampaignActiveAt(camp, now) {
				state = "outside_hours"
			}
			items = append(items, gin.H{
				"id":                camp.ID.Hex(),
				"name":              camp.Name,
				"description":       camp.Description,
				"type":              camp.Type,
				"discountType":      camp.DiscountType,
				"discountValue":     camp.DiscountValue,
				"minCartAmount":     camp.MinCartAmount,
				"maxDiscountAmount": camp.MaxDiscountAmount,
				"minQuantity":       camp.MinQuantity,
				"productIds":        camp.ProductIDs,
				"categoryIds":       camp.CategoryIDs,
				"startHour":         camp.StartHour,
				"endHour":           camp.EndHour,
				"priority":          camp.Priority,
				"stackable":         camp.Stackable,
				"startsAt":          camp.StartsAt,
				"endsAt":            camp.EndsAt,
				"isActive":          camp.IsActive,
				"usageCount":        camp.UsageCount,
				"scheduleState":     state,
				"createdAt":         camp.CreatedAt,
				"updatedAt":         camp.UpdatedAt,
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"data":           items,
			"total":          len(items),
			"conflictPolicy": PricingConflictPolicy,
		})
	}
}

// AdminCreateCampaign creates a new campaign.
func AdminCreateCampaign(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /admin/api/campaigns"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		var in campaignInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz JSON gövdesi"})
			return
		}

		camp, err := validateAndBuildCampaign(in)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		if _, err := db.Collection("campaigns").InsertOne(ctx, camp); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"data": camp, "message": "kampanya oluşturuldu"})
	}
}

// AdminUpdateCampaign updates an existing campaign.
func AdminUpdateCampaign(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PUT /admin/api/campaigns/:id"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz kampanya ID"})
			return
		}

		var in campaignInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz JSON gövdesi"})
			return
		}

		camp, err := validateAndBuildCampaign(in)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		setFields := bson.M{
			"name":              camp.Name,
			"description":       camp.Description,
			"type":              camp.Type,
			"discountType":      camp.DiscountType,
			"discountValue":     camp.DiscountValue,
			"minCartAmount":     camp.MinCartAmount,
			"maxDiscountAmount": camp.MaxDiscountAmount,
			"minQuantity":       camp.MinQuantity,
			"productIds":        camp.ProductIDs,
			"categoryIds":       camp.CategoryIDs,
			"startHour":         camp.StartHour,
			"endHour":           camp.EndHour,
			"priority":          camp.Priority,
			"stackable":         camp.Stackable,
			"isActive":          camp.IsActive,
			"updatedAt":         time.Now().UTC(),
		}
		unsetFields := bson.M{}
		if camp.StartsAt != nil {
			setFields["startsAt"] = *camp.StartsAt
		} else {
			unsetFields["startsAt"] = ""
		}
		if camp.EndsAt != nil {
			setFields["endsAt"] = *camp.EndsAt
		} else {
			unsetFields["endsAt"] = ""
		}

		updateDoc := bson.M{"$set": setFields}
		if len(unsetFields) > 0 {
			updateDoc["$unset"] = unsetFields
		}

		var updated models.Campaign
		err = db.Collection("campaigns").FindOneAndUpdate(
			ctx,
			bson.M{"_id": id},
			updateDoc,
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "kampanya bulunamadı"})
			return
		}
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": updated, "message": "kampanya güncellendi"})
	}
}

// AdminToggleCampaignStatus enables or disables a campaign.
func AdminToggleCampaignStatus(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PATCH /admin/api/campaigns/:id/status"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz kampanya ID"})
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

		var updated models.Campaign
		err = db.Collection("campaigns").FindOneAndUpdate(
			ctx,
			bson.M{"_id": id},
			bson.M{"$set": bson.M{"isActive": body.IsActive, "updatedAt": time.Now().UTC()}},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "kampanya bulunamadı"})
			return
		}
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": updated})
	}
}

// AdminDeleteCampaign removes a campaign definition.
func AdminDeleteCampaign(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "DELETE /admin/api/campaigns/:id"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz kampanya ID"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		res, err := db.Collection("campaigns").DeleteOne(ctx, bson.M{"_id": id})
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		if res.DeletedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "kampanya bulunamadı"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "kampanya silindi", "id": id.Hex()})
	}
}

// PreviewCartPricing computes authoritative kuruş-level cart pricing (campaigns + optional coupon in FAZ 04.4)
// without deducting stock or persisting an order.
// POST /pricing/preview
func PreviewCartPricing(db *mongo.Database, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /pricing/preview"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		var body struct {
			Items      []createOrderItemRequest `json:"items"`
			CouponCode string                   `json:"couponCode"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz sepet önizleme isteği"})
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
			pid, err := primitive.ObjectIDFromHex(item.ProductID)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz productId"})
				return
			}
			var raw bson.M
			err = db.Collection("products").FindOne(ctx, bson.M{
				"_id":       pid,
				"isDeleted": bson.M{"$ne": true},
				"isActive":  bson.M{"$ne": false},
			}).Decode(&raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "ürün bulunamadı: " + item.ProductID})
				return
			}
			product, decErr := normalizeProductDocument(raw)
			if decErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
				return
			}
			inputs = append(inputs, pricedLineInput{Product: product, Quantity: item.Quantity})
		}

		now := time.Now().UTC()
		activeCampaigns, err := fetchActiveCampaigns(ctx, db, now)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		pricing := evaluateCartPricing(inputs, activeCampaigns, now)
		couponDiscKurus := int64(0)
		var couponMeta gin.H
		if strings.TrimSpace(body.CouponCode) != "" {
			cd, meta, cErr := previewCouponForCart(ctx, db, strings.TrimSpace(body.CouponCode), userID, pricing, now)
			if cErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    "INVALID_COUPON",
					"error":   cErr.Error(),
					"message": cErr.Error(),
				})
				return
			}
			couponDiscKurus = cd
			couponMeta = meta
		}

		finalKurus := pricing.FinalTotalKurus - couponDiscKurus
		if finalKurus < 0 {
			finalKurus = 0
		}

		c.JSON(http.StatusOK, gin.H{
			"subtotal":         fromKurus(pricing.SubtotalKurus),
			"saleDiscount":     fromKurus(pricing.SaleDiscountKurus),
			"campaignDiscount": fromKurus(pricing.CampaignDiscountKurus),
			"couponDiscount":   fromKurus(couponDiscKurus),
			"discount":         fromKurus(pricing.TotalDiscountKurus + couponDiscKurus),
			"deliveryFee":      fromKurus(pricing.DeliveryFeeKurus),
			"freeDelivery":     pricing.FreeDelivery,
			"total":            fromKurus(finalKurus),
			"appliedCampaigns": pricing.AppliedCampaigns,
			"appliedCoupon":    couponMeta,
			"conflictPolicy":   PricingConflictPolicy,
		})
	}
}
