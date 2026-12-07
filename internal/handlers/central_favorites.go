package handlers

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"backend/internal/erp"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type centralMapping struct {
	MongoID string `bson:"mongo_id"`
	ERPID   string `bson:"erp_id"`
}

func centralUserID(c *gin.Context) (primitive.ObjectID, bool) {
	v, ok := c.Get("userId")
	id, typed := v.(primitive.ObjectID)
	if !ok || !typed || id.IsZero() {
		c.AbortWithStatusJSON(401, gin.H{"error": "unauthorized"})
		return id, false
	}
	return id, true
}
func (h *CentralCatalogHandler) Favorites(c *gin.Context) {
	userID, ok := centralUserID(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	var user struct {
		Favorites []primitive.ObjectID `bson:"favorites"`
		Central   []string             `bson:"centralFavorites"`
	}
	if err := h.DB.Collection("users").FindOne(ctx, bson.M{"_id": userID}, options.FindOne().SetProjection(bson.M{"favorites": 1, "centralFavorites": 1})).Decode(&user); err != nil {
		if err == mongo.ErrNoDocuments {
			c.JSON(404, gin.H{"error": "user not found"})
		} else {
			centralError(c, erp.ErrUnavailable)
		}
		return
	}
	legacy := make([]string, 0, len(user.Favorites))
	for _, id := range user.Favorites {
		legacy = append(legacy, id.Hex())
	}
	mapped := map[string]string{}
	ambiguous := map[string]bool{}
	if len(legacy) > 0 {
		cursor, err := h.DB.Collection("central_product_mappings").Find(ctx, bson.M{"mongo_id": bson.M{"$in": legacy}, "reviewed": true})
		if err != nil {
			centralError(c, erp.ErrUnavailable)
			return
		}
		defer cursor.Close(ctx)
		var rows []centralMapping
		if err = cursor.All(ctx, &rows); err != nil {
			centralError(c, erp.ErrUnavailable)
			return
		}
		for _, row := range rows {
			if _, exists := mapped[row.MongoID]; exists {
				ambiguous[row.MongoID] = true
			}
			mapped[row.MongoID] = row.ERPID
		}
	}
	ids := []string{}
	seen := map[string]bool{}
	unmapped := 0
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range legacy {
		if mapped[id] == "" || ambiguous[id] {
			unmapped++
		} else {
			add(mapped[id])
		}
	}
	for _, id := range user.Central {
		add(id)
	}
	productsByID := map[string]erp.Product{}
	for start := 0; start < len(ids); start += 100 {
		end := start + 100
		if end > len(ids) {
			end = len(ids)
		}
		page, err := h.Client.Products(ctx, url.Values{"ids": {strings.Join(ids[start:end], ",")}, "limit": {"100"}}, false)
		if err != nil {
			centralError(c, err)
			return
		}
		for _, p := range page.Data {
			productsByID[p.ID] = p
		}
	}
	products := make([]erp.Product, 0, len(ids))
	unavailable := 0
	for _, id := range ids {
		if p, exists := productsByID[id]; exists {
			products = append(products, p)
		} else {
			unavailable++
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"data": products, "unmappedCount": unmapped, "unavailableCount": unavailable})
}
func (h *CentralCatalogHandler) AddFavorite(c *gin.Context) {
	userID, ok := centralUserID(c)
	if !ok {
		return
	}
	var req favoriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "invalid productId"})
		return
	}
	product, err := h.ResolveProduct(c.Request.Context(), strings.TrimSpace(req.ProductID))
	if err != nil {
		centralError(c, err)
		return
	}
	result, err := h.DB.Collection("users").UpdateByID(c.Request.Context(), userID, bson.M{"$addToSet": bson.M{"centralFavorites": product.ID}, "$set": bson.M{"updatedAt": time.Now()}})
	if err != nil {
		centralError(c, erp.ErrUnavailable)
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(404, gin.H{"error": "user not found"})
		return
	}
	c.JSON(200, gin.H{"message": "favorite updated"})
}
func (h *CentralCatalogHandler) DeleteFavorite(c *gin.Context) {
	userID, ok := centralUserID(c)
	if !ok {
		return
	}
	raw := strings.TrimSpace(c.Param("productId"))
	centralID := raw
	legacyIDs := []primitive.ObjectID{}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if oldID, err := primitive.ObjectIDFromHex(raw); err == nil {
		legacyIDs = append(legacyIDs, oldID)
		cursor, err := h.DB.Collection("central_product_mappings").Find(ctx, bson.M{"mongo_id": raw, "reviewed": true}, options.Find().SetLimit(2))
		if err != nil {
			centralError(c, erp.ErrUnavailable)
			return
		}
		defer cursor.Close(ctx)
		var rows []centralMapping
		if err = cursor.All(ctx, &rows); err != nil {
			centralError(c, erp.ErrUnavailable)
			return
		}
		centralID = ""
		if len(rows) == 1 {
			centralID = rows[0].ERPID
		}
	} else {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != raw {
			centralError(c, erp.ErrNotFound)
			return
		}
	}
	if centralID != "" {
		cursor, err := h.DB.Collection("central_product_mappings").Find(ctx, bson.M{"erp_id": centralID, "reviewed": true})
		if err != nil {
			centralError(c, erp.ErrUnavailable)
			return
		}
		defer cursor.Close(ctx)
		var rows []centralMapping
		if err = cursor.All(ctx, &rows); err != nil {
			centralError(c, erp.ErrUnavailable)
			return
		}
		for _, row := range rows {
			if id, err := primitive.ObjectIDFromHex(row.MongoID); err == nil {
				legacyIDs = append(legacyIDs, id)
			}
		}
	}
	pull := bson.M{"favorites": bson.M{"$in": legacyIDs}}
	if centralID != "" {
		pull["centralFavorites"] = centralID
	}
	result, err := h.DB.Collection("users").UpdateByID(ctx, userID, bson.M{"$pull": pull, "$set": bson.M{"updatedAt": time.Now()}})
	if err != nil {
		centralError(c, erp.ErrUnavailable)
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(404, gin.H{"error": "user not found"})
		return
	}
	c.JSON(200, gin.H{"message": "favorite updated"})
}

// Prevent the secondary catalog from being edited while ERP owns product data.
func CentralCatalogOwnership() gin.HandlerFunc {
	return func(c *gin.Context) {
		if (strings.HasPrefix(c.FullPath(), "/admin/api/products") || strings.HasPrefix(c.FullPath(), "/admin/api/categories")) && c.Request.Method != "GET" {
			c.AbortWithStatusJSON(409, gin.H{"error": "Katalog ZeytinERP üzerinden yönetilir."})
			return
		}
		c.Next()
	}
}
