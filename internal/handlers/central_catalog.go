package handlers

import (
	"context"
	"errors"
	"net/url"
	"time"

	"backend/internal/erp"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type CentralCatalogHandler struct {
	Client *erp.Client
	DB     *mongo.Database
}

func NewCentralCatalogHandler(client *erp.Client, db *mongo.Database) *CentralCatalogHandler {
	return &CentralCatalogHandler{Client: client, DB: db}
}
func centralError(c *gin.Context, err error) {
	if errors.Is(err, erp.ErrNotFound) {
		c.AbortWithStatusJSON(404, gin.H{"error": "product not found"})
		return
	}
	c.AbortWithStatusJSON(503, gin.H{"error": "central catalog unavailable"})
}
func (h *CentralCatalogHandler) List(c *gin.Context)      { h.list(c, false) }
func (h *CentralCatalogHandler) Campaigns(c *gin.Context) { h.list(c, true) }
func (h *CentralCatalogHandler) list(c *gin.Context, campaigns bool) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		c.JSON(400, gin.H{"error": "invalid query"})
		return
	}
	page, err := h.Client.Products(c.Request.Context(), query, campaigns)
	if err != nil {
		centralError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	_, hasPage := c.GetQuery("page")
	_, hasLimit := c.GetQuery("limit")
	if !campaigns && !hasPage && !hasLimit {
		c.JSON(200, page.Data)
		return
	}
	c.JSON(200, page)
}

// ResolveProduct reads only explicitly reviewed migration mappings for old IDs.
// Unmatched favorites/orders are preserved, never guessed or automatically deleted.
func (h *CentralCatalogHandler) ResolveProduct(ctx context.Context, id string) (erp.Product, error) {
	canonical, err := h.CentralProductID(ctx, id)
	if err != nil {
		return erp.Product{}, err
	}
	return h.Client.Product(ctx, canonical)
}

func (h *CentralCatalogHandler) CentralProductID(ctx context.Context, id string) (string, error) {
	if erp.ValidProductID(id) {
		return id, nil
	}
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		return "", erp.ErrNotFound
	}
	if h.DB == nil {
		return "", erp.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cursor, err := h.DB.Collection("central_product_mappings").Find(ctx, bson.M{"mongo_id": id, "reviewed": true}, options.Find().SetLimit(2))
	if err != nil {
		return "", erp.ErrUnavailable
	}
	defer cursor.Close(ctx)
	var rows []struct {
		ERPID string `bson:"erp_id"`
	}
	if err = cursor.All(ctx, &rows); err != nil {
		return "", erp.ErrUnavailable
	}
	if len(rows) != 1 || !erp.ValidProductID(rows[0].ERPID) {
		return "", erp.ErrNotFound
	}
	return rows[0].ERPID, nil
}

func (h *CentralCatalogHandler) Get(c *gin.Context) {
	product, err := h.ResolveProduct(c.Request.Context(), c.Param("id"))
	if err != nil {
		centralError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, product)
}
func (h *CentralCatalogHandler) Categories(c *gin.Context) {
	categories, err := h.Client.Categories(c.Request.Context())
	if err != nil {
		centralError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, categories)
}
