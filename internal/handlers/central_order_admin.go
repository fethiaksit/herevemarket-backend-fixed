package handlers

import (
	"backend/internal/erp"
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"time"
)

func (h *CentralOrderHandler) adminOrderID(c *gin.Context) (string, bool) {
	id, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(400, gin.H{"error": "invalid order id"})
		return "", false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var row struct {
		ERPOrderID string `bson:"erpOrderId"`
	}
	err = h.DB.Collection("orders").FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(bson.M{"erpOrderId": 1})).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		centralOrderError(c, erp.ErrNotFound)
		return "", false
	}
	if err != nil {
		centralOrderError(c, erp.ErrUnavailable)
		return "", false
	}
	return row.ERPOrderID, true
}
func (h *CentralOrderHandler) AdminStatus(c *gin.Context) {
	id, ok := h.adminOrderID(c)
	if !ok {
		return
	}
	if id == "" {
		AdminUpdateOrderStatus(h.DB)(c)
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "invalid status"})
		return
	}
	order, err := h.Client.SetOrderStatus(c.Request.Context(), id, req.Status)
	if err != nil {
		centralOrderError(c, err)
		return
	}
	pending := h.ProjectOrder(c.Request.Context(), order) != nil
	c.JSON(200, gin.H{"message": "status updated", "projectionPending": pending, "data": gin.H{"id": order.LegacyOrderID, "status": order.Status, "paymentStatus": order.PaymentStatus}})
}
func (h *CentralOrderHandler) AdminCollect(c *gin.Context) {
	id, ok := h.adminOrderID(c)
	if !ok {
		return
	}
	if id == "" {
		c.JSON(409, gin.H{"error": "Geçmiş sipariş için otomatik ERP tahsilatı yapılamaz."})
		return
	}
	order, err := h.Client.CollectOrder(c.Request.Context(), id)
	if err != nil {
		centralOrderError(c, err)
		return
	}
	pending := h.ProjectOrder(c.Request.Context(), order) != nil
	c.JSON(200, gin.H{"message": "collection recorded", "projectionPending": pending, "paymentStatus": order.PaymentStatus})
}
func (h *CentralOrderHandler) AdminDelete(c *gin.Context) {
	id, ok := h.adminOrderID(c)
	if !ok {
		return
	}
	if id != "" {
		c.JSON(409, gin.H{"error": "Merkezi sipariş silinemez. Uygunsa iptal işlemini kullanın."})
		return
	}
	DeleteOrder(h.DB)(c)
}
