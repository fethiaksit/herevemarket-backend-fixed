package handlers

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"backend/internal/models"
)

// adminCustomerSafeDTO strictly excludes passwordHash, tokens, pushTokens, and detailed address pins.
type adminCustomerSafeDTO struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Email            string     `json:"email"`
	Phone            string     `json:"phone"`
	CreatedAt        time.Time  `json:"createdAt"`
	TotalOrders      int        `json:"totalOrders"`
	CompletedOrders  int        `json:"completedOrders"`
	CancelledOrders  int        `json:"cancelledOrders"`
	CompletedSpend   float64    `json:"completedSpend"`
	LastOrderAt      *time.Time `json:"lastOrderAt"`
	IsActive         bool       `json:"isActive"`
	MarketingConsent bool       `json:"marketingConsent"`
	OrderUpdates     bool       `json:"orderUpdates"`
	Segments         []string   `json:"segments"`
}

func isUserActiveFlag(u models.User) bool {
	if u.IsActive == nil {
		return true
	}
	return *u.IsActive
}

func buildAdminCustomerSafeDTO(u models.User, agg customerOrderAgg, rules SegmentRules, now time.Time) adminCustomerSafeDTO {
	prefs := resolveDefaultNotificationPrefs(u)
	return adminCustomerSafeDTO{
		ID:               u.ID.Hex(),
		Name:             strings.TrimSpace(u.Name),
		Email:            strings.TrimSpace(u.Email),
		Phone:            strings.TrimSpace(u.Phone),
		CreatedAt:        u.CreatedAt,
		TotalOrders:      agg.TotalOrders,
		CompletedOrders:  agg.CompletedOrders,
		CancelledOrders:  agg.CancelledOrders,
		CompletedSpend:   fromKurus(agg.CompletedSpendKurus),
		LastOrderAt:      agg.LastOrderAt,
		IsActive:         isUserActiveFlag(u),
		MarketingConsent: prefs.MarketingConsent,
		OrderUpdates:     prefs.OrderUpdates,
		Segments:         computeCustomerSegments(u, agg, rules, now),
	}
}

// AdminListCustomers lists non-admin customer accounts with search, segment/consent/status filtering, and pagination.
// GET /admin/api/customers
func AdminListCustomers(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/customers"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		page, limit, err := parsePaginationParams(c.Query("page"), c.Query("limit"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz sayfalama parametreleri"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()

		filter := bson.M{"role": bson.M{"$ne": "admin"}}
		if q := strings.TrimSpace(c.Query("q")); q != "" {
			escaped := regexp.QuoteMeta(q)
			filter["$or"] = []bson.M{
				{"name": bson.M{"$regex": escaped, "$options": "i"}},
				{"email": bson.M{"$regex": escaped, "$options": "i"}},
				{"phone": bson.M{"$regex": escaped, "$options": "i"}},
			}
		}

		statusFilter := strings.ToLower(strings.TrimSpace(c.Query("status")))
		if statusFilter == "active" {
			filter["isActive"] = bson.M{"$ne": false}
		} else if statusFilter == "inactive" {
			filter["isActive"] = false
		}

		consentFilter := strings.ToLower(strings.TrimSpace(c.Query("marketingConsent")))
		if consentFilter == "true" {
			filter["notificationPreferences.marketingConsent"] = true
		} else if consentFilter == "false" {
			filter["notificationPreferences.marketingConsent"] = bson.M{"$ne": true}
		}

		cursor, err := db.Collection("users").Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		var users []models.User
		if err := cursor.All(ctx, &users); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		rules := loadSegmentRules(ctx, db)
		statsMap := loadCustomerOrderStatsMap(ctx, db)
		now := time.Now().UTC()
		segmentFilter := strings.ToLower(strings.TrimSpace(c.Query("segment")))

		allDtos := make([]adminCustomerSafeDTO, 0, len(users))
		segmentCounts := map[string]int{
			"new_customers":        0,
			"regular_customers":    0,
			"inactive_customers":   0,
			"high_value_customers": 0,
		}

		for _, u := range users {
			dto := buildAdminCustomerSafeDTO(u, statsMap[u.ID.Hex()], rules, now)
			for _, seg := range dto.Segments {
				segmentCounts[seg]++
			}
			if segmentFilter != "" {
				matched := false
				for _, seg := range dto.Segments {
					if seg == segmentFilter {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
			allDtos = append(allDtos, dto)
		}

		sort.SliceStable(allDtos, func(i, j int) bool {
			return allDtos[i].CreatedAt.After(allDtos[j].CreatedAt)
		})

		total := int64(len(allDtos))
		start := int((page - 1) * limit)
		if start > len(allDtos) {
			start = len(allDtos)
		}
		end := start + int(limit)
		if end > len(allDtos) {
			end = len(allDtos)
		}
		paged := allDtos[start:end]

		totalPages := int64(0)
		if total > 0 && limit > 0 {
			totalPages = int64(math.Ceil(float64(total) / float64(limit)))
		}

		c.JSON(http.StatusOK, gin.H{
			"data":          paged,
			"segmentCounts": segmentCounts,
			"segmentRules":  rules,
			"pagination": gin.H{
				"page":       page,
				"limit":      limit,
				"total":      total,
				"totalPages": totalPages,
			},
		})
	}
}

// AdminGetCustomerByID returns safe customer profile details and order history.
// GET /admin/api/customers/:id
func AdminGetCustomerByID(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/customers/:id"
		defer handlePanic(c, route)

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz müşteri ID"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 6*time.Second)
		defer cancel()

		var user models.User
		err = db.Collection("users").FindOne(ctx, bson.M{"_id": id, "role": bson.M{"$ne": "admin"}}).Decode(&user)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "müşteri bulunamadı"})
			return
		}
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		rules := loadSegmentRules(ctx, db)
		statsMap := loadCustomerOrderStatsMap(ctx, db)
		dto := buildAdminCustomerSafeDTO(user, statsMap[user.ID.Hex()], rules, time.Now().UTC())

		opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(50)
		cursor, err := db.Collection("orders").Find(ctx, bson.M{"userId": id}, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		var rawOrders []models.Order
		if err := cursor.All(ctx, &rawOrders); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		safeOrders := make([]gin.H, 0, len(rawOrders))
		for _, o := range rawOrders {
			safeOrders = append(safeOrders, gin.H{
				"id":               o.ID.Hex(),
				"orderCode":        buildOrderCode(o.ID),
				"status":           o.Status,
				"subtotal":         o.Subtotal,
				"discount":         o.Discount,
				"campaignDiscount": o.CampaignDiscount,
				"couponCode":       o.CouponCode,
				"couponDiscount":   o.CouponDiscount,
				"totalPrice":       o.TotalPrice,
				"paymentMethod":    o.PaymentMethod,
				"itemCount":        len(o.Items),
				"items":            o.Items,
				"createdAt":        o.CreatedAt,
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"data":   dto,
			"orders": safeOrders,
		})
	}
}

// AdminUpdateCustomerStatus activates or suspends a customer account.
// PATCH /admin/api/customers/:id/status
func AdminUpdateCustomerStatus(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz müşteri ID"})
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

		res, err := db.Collection("users").UpdateOne(
			ctx,
			bson.M{"_id": id, "role": bson.M{"$ne": "admin"}},
			bson.M{"$set": bson.M{"isActive": body.IsActive, "updatedAt": time.Now().UTC()}},
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		if res.MatchedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "müşteri bulunamadı"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "müşteri hesap durumu güncellendi", "isActive": body.IsActive})
	}
}

// AdminGetSegmentRules returns configurable customer group criteria.
// GET /admin/api/customers/segment-rules
func AdminGetSegmentRules(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		c.JSON(http.StatusOK, gin.H{"data": loadSegmentRules(ctx, db)})
	}
}

// AdminUpdateSegmentRules updates configurable customer group criteria.
// PUT /admin/api/customers/segment-rules
func AdminUpdateSegmentRules(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in SegmentRules
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz grup kriterleri"})
			return
		}
		if in.NewCustomerDays <= 0 || in.RegularMinOrders <= 0 || in.InactiveDays <= 0 || in.HighValueMinSpend <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "tüm grup eşik değerleri 0'dan büyük olmalıdır"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		_, err := db.Collection("segment_rules").UpdateOne(
			ctx,
			bson.M{"_id": "default"},
			bson.M{"$set": bson.M{
				"newCustomerDays":   in.NewCustomerDays,
				"regularMinOrders":  in.RegularMinOrders,
				"inactiveDays":      in.InactiveDays,
				"highValueMinSpend": in.HighValueMinSpend,
				"updatedAt":         time.Now().UTC(),
			}},
			options.Update().SetUpsert(true),
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": in, "message": "müşteri grup kriterleri güncellendi"})
	}
}
