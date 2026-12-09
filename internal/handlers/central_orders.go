package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"backend/internal/erp"
	"backend/internal/models"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type CentralOrderHandler struct {
	Client  *erp.Client
	DB      *mongo.Database
	Catalog *CentralCatalogHandler
}

func NewCentralOrderHandler(client *erp.Client, db *mongo.Database) *CentralOrderHandler {
	return &CentralOrderHandler{Client: client, DB: db, Catalog: NewCentralCatalogHandler(client, db)}
}
func centralOrderError(c *gin.Context, err error) {
	var rejected *erp.APIError
	if errors.As(err, &rejected) {
		message := "Sipariş doğrulanamadı."
		switch rejected.Code {
		case "INSUFFICIENT_STOCK":
			message = "Stok yetersiz. Sepetinizi güncelleyin."
		case "PRICE_CHANGED":
			message = "Ürün fiyatları değişti. Sepetinizi güncelleyin."
		case "IDEMPOTENCY_CONFLICT":
			message = "Sipariş anahtarı farklı bir istek için kullanıldı."
		case "INVALID_TRANSITION":
			message = "Sipariş durumu bu işleme uygun değil."
		}
		c.AbortWithStatusJSON(rejected.Status, gin.H{"success": false, "error": message, "message": message, "code": rejected.Code})
		return
	}
	if errors.Is(err, erp.ErrNotFound) {
		c.AbortWithStatusJSON(404, gin.H{"success": false, "error": "Kayıt bulunamadı."})
		return
	}
	c.AbortWithStatusJSON(503, gin.H{"success": false, "error": "Sipariş merkezi sistemde doğrulanamadı. Aynı bilgilerle tekrar deneyin."})
}

var orderPhonePattern = regexp.MustCompile(`(?m)Telefon:\s*([+0-9 ()-]+)`)

func (h *CentralOrderHandler) Create(jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
		if !erp.ValidOrderKey(key) {
			c.JSON(400, gin.H{"error": "Geçerli Idempotency-Key gereklidir."})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		var req struct {
			Source string `json:"source"`
			Items  []struct {
				ProductID string      `json:"productId"`
				Quantity  json.Number `json:"quantity"`
			} `json:"items"`
			Customer      erp.OrderCustomer                `json:"customer"`
			PaymentMethod *createOrderPaymentMethodRequest `json:"paymentMethod"`
			TotalPrice    json.Number                      `json:"totalPrice"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || len(req.Items) < 1 || len(req.Items) > 100 || req.PaymentMethod == nil || (req.PaymentMethod.ID != "cash" && req.PaymentMethod.ID != "card") || strings.TrimSpace(req.Customer.Title) == "" || strings.TrimSpace(req.Customer.Detail) == "" {
			c.JSON(400, gin.H{"error": "Sipariş bilgileri doğrulanamadı."})
			return
		}
		source := strings.ToUpper(strings.TrimSpace(req.Source))
		headerSource := strings.ToUpper(strings.TrimSpace(c.GetHeader("X-Order-Source")))
		if source == "" {
			source = headerSource
		}
		if source == "" {
			source = "MOBILE"
		}
		if (source != "WEB" && source != "MOBILE") || (headerSource != "" && headerSource != source) {
			c.JSON(400, gin.H{"error": "Geçersiz sipariş kaynağı."})
			return
		}
		userID, err := userIDFromHeader(c.GetHeader("Authorization"), jwtSecret)
		if err != nil || (userID != nil && userID.IsZero()) {
			c.JSON(401, gin.H{"error": "unauthorized"})
			return
		}
		hash := sha256.Sum256([]byte(key))
		principal := "guest:" + hex.EncodeToString(hash[:])
		userIDString := ""
		if userID != nil {
			userIDString = userID.Hex()
			principal = "user:" + userIDString
		}
		if req.Customer.Phone == "" {
			if match := orderPhonePattern.FindStringSubmatch(req.Customer.Detail); len(match) == 2 {
				req.Customer.Phone = strings.TrimSpace(match[1])
			}
		}
		if userID == nil {
			digits := regexp.MustCompile(`\D`).ReplaceAllString(req.Customer.Phone, "")
			if len(digits) < 10 || len(digits) > 15 {
				c.JSON(400, gin.H{"error": "Geçerli telefon numarası gereklidir."})
				return
			}
		}
		upstream := erp.CreateOrderRequest{Principal: principal, Source: source, LegacyOrderID: primitive.NewObjectID().Hex(), UserID: userIDString, Customer: req.Customer, PaymentMethod: req.PaymentMethod.ID, Items: make([]erp.OrderRequestItem, 0, len(req.Items))}
		if req.TotalPrice.String() != "" {
			v := req.TotalPrice.String()
			upstream.ExpectedTotal = &v
		}
		for _, item := range req.Items {
			if !erp.ValidQuantity(item.Quantity.String()) {
				c.JSON(400, gin.H{"error": "Ürün miktarı doğrulanamadı."})
				return
			}
			id, err := h.Catalog.CentralProductID(c.Request.Context(), strings.TrimSpace(item.ProductID))
			if err != nil {
				centralOrderError(c, err)
				return
			}
			upstream.Items = append(upstream.Items, erp.OrderRequestItem{ProductID: json.Number(id), Quantity: item.Quantity.String()})
		}
		order, err := h.Client.CreateOrder(c.Request.Context(), upstream, key)
		if err != nil {
			centralOrderError(c, err)
			return
		}
		// PostgreSQL + outbox is already committed. Mongo unavailability must not turn
		// a durable order into a retry with a new identity or a compensating stock write.
		projectionPending := h.ProjectOrder(c.Request.Context(), order) != nil
		c.Header("Cache-Control", "no-store")
		c.JSON(201, gin.H{"orderId": order.LegacyOrderID, "id": order.LegacyOrderID, "erpOrderId": order.ID, "message": "order created", "status": order.Status, "paymentStatus": order.PaymentStatus, "projectionPending": projectionPending, "summary": gin.H{"total": json.Number(order.TotalAmount)}})
	}
}

func orderProjection(order erp.OrderSnapshot) (bson.M, error) {
	if err := erp.ValidateOrderSnapshot(order); err != nil {
		return nil, err
	}
	items := make([]models.OrderItem, 0, len(order.Items))
	for _, item := range order.Items {
		price, err := strconv.ParseFloat(item.UnitPrice, 64)
		if err != nil {
			return nil, erp.ErrInvalidData
		}
		items = append(items, models.OrderItem{ERPProductID: item.ProductID, ERPQuantity: item.Quantity, Name: item.ProductName, Price: price})
	}
	total, err := strconv.ParseFloat(order.TotalAmount, 64)
	if err != nil {
		return nil, erp.ErrInvalidData
	}
	var userID interface{} = nil
	if order.UserID != "" {
		id, err := primitive.ObjectIDFromHex(order.UserID)
		if err != nil {
			return nil, erp.ErrInvalidData
		}
		userID = id
	}
	status := order.Status
	if status == "confirmed" {
		status = "approved"
	}
	return bson.M{"erpOrderId": order.ID, "erpVersion": order.Version, "erpStatus": order.Status, "source": order.Source, "paymentStatus": order.PaymentStatus, "userId": userID, "items": items, "totalPrice": total, "customer": order.Customer, "paymentMethod": order.PaymentMethod, "status": status, "createdAt": order.CreatedAt, "updatedAt": order.UpdatedAt}, nil
}
func (h *CentralOrderHandler) ProjectOrder(ctx context.Context, order erp.OrderSnapshot) error {
	if h.DB == nil {
		return erp.ErrUnavailable
	}
	update, err := orderProjection(order)
	if err != nil {
		return err
	}
	id, err := primitive.ObjectIDFromHex(order.LegacyOrderID)
	if err != nil {
		return erp.ErrInvalidData
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = h.DB.Collection("orders").UpdateOne(ctx, bson.M{"_id": id, "erpOrderId": order.ID, "erpVersion": bson.M{"$lt": order.Version}}, bson.M{"$set": update}, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		var current struct {
			ERPOrderID string `bson:"erpOrderId"`
			Version    int64  `bson:"erpVersion"`
		}
		if readErr := h.DB.Collection("orders").FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(bson.M{"erpOrderId": 1, "erpVersion": 1})).Decode(&current); readErr != nil {
			return readErr
		}
		if current.ERPOrderID == order.ID && current.Version >= order.Version {
			return nil
		}
		return erp.ErrInvalidData
	}
	return err
}
func (h *CentralOrderHandler) SyncOutbox(ctx context.Context) error {
	events, err := h.Client.PendingOrderEvents(ctx)
	if err != nil {
		return err
	}
	var firstError error
	for _, event := range events {
		if err = h.ProjectOrder(ctx, event.Payload); err != nil {
			if firstError == nil {
				firstError = err
			}
			continue
		}
		if err = h.Client.AckOrderEvent(ctx, event.ID); err != nil && firstError == nil {
			firstError = err
		}
	}
	return firstError
}
func (h *CentralOrderHandler) RunOutbox(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var lastLog time.Time
	sync := func() {
		if err := h.SyncOutbox(ctx); err != nil && time.Since(lastLog) > time.Minute {
			log.Print("central order projection pending; retrying durable outbox")
			lastLog = time.Now()
		}
	}
	sync()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}
