package handlers

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/models"
)

type addressRequest struct {
	Title              string   `json:"title" binding:"required"`
	Detail             string   `json:"detail"`
	AddressLine        string   `json:"addressLine"`
	Note               string   `json:"note"`
	AddressDescription string   `json:"addressDescription"`
	IsDefault          bool     `json:"isDefault"`
	City               string   `json:"city"`
	District           string   `json:"district"`
	Neighborhood       string   `json:"neighborhood"`
	Street             string   `json:"street"`
	BuildingNo         string   `json:"buildingNo"`
	Floor              string   `json:"floor"`
	ApartmentNo        string   `json:"apartmentNo"`
	Latitude           *float64 `json:"latitude"`
	Longitude          *float64 `json:"longitude"`
}

type favoriteRequest struct {
	ProductID string `json:"productId" binding:"required"`
}

type updateMeRequest struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

func GetMe(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		addresses := account.Addresses
		if addresses == nil {
			addresses = []models.Address{}
		}

		c.JSON(http.StatusOK, gin.H{
			"id":        account.ID.Hex(),
			"email":     account.Email,
			"name":      account.Name,
			"firstName": account.FirstName,
			"lastName":  account.LastName,
			"phone":     account.Phone,
			"role":      account.Role,
			"addresses": addresses,
			"createdAt": account.CreatedAt,
			"updatedAt": account.UpdatedAt,
		})
	}
}

func UpdateMe(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		var req updateMeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}

		name := strings.TrimSpace(req.Name)
		phone := strings.TrimSpace(req.Phone)
		if name == "" || len(name) > 100 || len(phone) > 32 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body", "message": "Geçerli bir ad soyad giriniz."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		updatedAt := time.Now()
		updateFields := bson.M{
			"name":      name,
			"phone":     phone,
			"updatedAt": updatedAt,
		}
		if account.Collection == "customers" {
			parts := strings.Fields(name)
			if len(parts) > 1 {
				updateFields["firstName"] = parts[0]
				updateFields["lastName"] = strings.Join(parts[1:], " ")
			} else {
				updateFields["firstName"] = name
			}
		}

		if _, err := db.Collection(account.Collection).UpdateByID(ctx, userID, bson.M{"$set": updateFields}); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		addresses := account.Addresses
		if addresses == nil {
			addresses = []models.Address{}
		}

		c.JSON(http.StatusOK, gin.H{
			"id":        account.ID.Hex(),
			"email":     account.Email,
			"name":      name,
			"phone":     phone,
			"role":      account.Role,
			"addresses": addresses,
			"updatedAt": updatedAt,
		})
	}
}

func GetUserAddresses(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		addresses := account.Addresses
		if addresses == nil {
			addresses = []models.Address{}
		}

		c.JSON(http.StatusOK, gin.H{"addresses": addresses})
	}
}

func CreateUserAddress(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		var req addressRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}

		title := strings.TrimSpace(req.Title)
		detail := firstNonEmpty(req.Detail, req.AddressLine)
		note := firstNonEmpty(req.Note, req.AddressDescription)
		if title == "" || detail == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Adres başlığı ve detayı zorunludur."})
			return
		}

		if coordErr, ok := ValidateCoordinates(req.Latitude, req.Longitude); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": coordErr})
			return
		}

		if zoneErr, ok := ValidateDeliveryZone(req.City, req.District, LoadDeliveryZonePolicyFromEnv()); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "DELIVERY_ZONE_UNSUPPORTED", "message": zoneErr})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		addresses := account.Addresses
		if addresses == nil {
			addresses = []models.Address{}
		}

		isDefault := req.IsDefault || len(addresses) == 0
		if isDefault {
			for i := range addresses {
				addresses[i].IsDefault = false
			}
		}

		addressID, err := newAddressID()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "address id generation failed"})
			return
		}

		address := models.Address{
			ID:           addressID,
			Title:        title,
			Detail:       detail,
			Note:         note,
			IsDefault:    isDefault,
			City:         strings.TrimSpace(req.City),
			District:     strings.TrimSpace(req.District),
			Neighborhood: strings.TrimSpace(req.Neighborhood),
			Street:       strings.TrimSpace(req.Street),
			BuildingNo:   strings.TrimSpace(req.BuildingNo),
			Floor:        strings.TrimSpace(req.Floor),
			ApartmentNo:  strings.TrimSpace(req.ApartmentNo),
			Latitude:     req.Latitude,
			Longitude:    req.Longitude,
		}

		addresses = append(addresses, address)

		_, err = db.Collection(account.Collection).UpdateByID(ctx, userID, bson.M{
			"$set": bson.M{
				"addresses": addresses,
				"updatedAt": time.Now(),
			},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		// Return both top-level Address fields (for mobile addresses.ts) and nested `address` (for legacy clients)
		c.JSON(http.StatusCreated, gin.H{
			"id":           address.ID,
			"title":        address.Title,
			"detail":       address.Detail,
			"note":         address.Note,
			"isDefault":    address.IsDefault,
			"city":         address.City,
			"district":     address.District,
			"neighborhood": address.Neighborhood,
			"street":       address.Street,
			"buildingNo":   address.BuildingNo,
			"floor":        address.Floor,
			"apartmentNo":  address.ApartmentNo,
			"latitude":     address.Latitude,
			"longitude":    address.Longitude,
			"address":      address,
		})
	}
}

func newAddressID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}

	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		buf[0:4],
		buf[4:6],
		buf[6:8],
		buf[8:10],
		buf[10:16],
	), nil
}

func UpdateUserAddress(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		var req addressRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}

		addressID := strings.TrimSpace(c.Param("id"))
		if addressID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address id"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		index := -1
		for i, addr := range account.Addresses {
			if addr.ID == addressID {
				index = i
				break
			}
		}
		if index == -1 {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}

		title := strings.TrimSpace(req.Title)
		detail := firstNonEmpty(req.Detail, req.AddressLine)
		note := firstNonEmpty(req.Note, req.AddressDescription)
		if title == "" || detail == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Adres başlığı ve detayı zorunludur."})
			return
		}
		if coordErr, ok := ValidateCoordinates(req.Latitude, req.Longitude); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": coordErr})
			return
		}
		if zoneErr, ok := ValidateDeliveryZone(req.City, req.District, LoadDeliveryZonePolicyFromEnv()); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "DELIVERY_ZONE_UNSUPPORTED", "message": zoneErr})
			return
		}

		if req.IsDefault {
			for i := range account.Addresses {
				account.Addresses[i].IsDefault = false
			}
		}

		account.Addresses[index].Title = title
		account.Addresses[index].Detail = detail
		account.Addresses[index].Note = note
		account.Addresses[index].IsDefault = req.IsDefault
		account.Addresses[index].City = strings.TrimSpace(req.City)
		account.Addresses[index].District = strings.TrimSpace(req.District)
		account.Addresses[index].Neighborhood = strings.TrimSpace(req.Neighborhood)
		account.Addresses[index].Street = strings.TrimSpace(req.Street)
		account.Addresses[index].BuildingNo = strings.TrimSpace(req.BuildingNo)
		account.Addresses[index].Floor = strings.TrimSpace(req.Floor)
		account.Addresses[index].ApartmentNo = strings.TrimSpace(req.ApartmentNo)
		account.Addresses[index].Latitude = req.Latitude
		account.Addresses[index].Longitude = req.Longitude

		_, err = db.Collection(account.Collection).UpdateByID(ctx, userID, bson.M{
			"$set": bson.M{
				"addresses": account.Addresses,
				"updatedAt": time.Now(),
			},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		updated := account.Addresses[index]
		c.JSON(http.StatusOK, gin.H{
			"id":           updated.ID,
			"title":        updated.Title,
			"detail":       updated.Detail,
			"note":         updated.Note,
			"isDefault":    updated.IsDefault,
			"city":         updated.City,
			"district":     updated.District,
			"neighborhood": updated.Neighborhood,
			"street":       updated.Street,
			"buildingNo":   updated.BuildingNo,
			"floor":        updated.Floor,
			"apartmentNo":  updated.ApartmentNo,
			"latitude":     updated.Latitude,
			"longitude":    updated.Longitude,
			"address":      updated,
		})
	}
}

func DeleteUserAddress(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		addressID := strings.TrimSpace(c.Param("id"))
		if addressID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address id"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		updated := make([]models.Address, 0, len(account.Addresses))
		found := false
		for _, addr := range account.Addresses {
			if addr.ID == addressID {
				found = true
				continue
			}
			updated = append(updated, addr)
		}
		if !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}

		_, err = db.Collection(account.Collection).UpdateByID(ctx, userID, bson.M{
			"$set": bson.M{
				"addresses": updated,
				"updatedAt": time.Now(),
			},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "address deleted", "success": true})
	}
}

func loadOrderedFavorites(ctx context.Context, db *mongo.Database, favoriteIDs []primitive.ObjectID) ([]models.Product, error) {
	if len(favoriteIDs) == 0 {
		return []models.Product{}, nil
	}

	cursor, err := db.Collection("products").Find(ctx, bson.M{
		"_id":       bson.M{"$in": favoriteIDs},
		"isDeleted": bson.M{"$ne": true},
		"isActive":  bson.M{"$ne": false},
	})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	products, err := decodeProducts(ctx, cursor)
	if err != nil {
		return nil, err
	}

	productByID := make(map[primitive.ObjectID]models.Product, len(products))
	for _, product := range products {
		productByID[product.ID] = product
	}

	ordered := make([]models.Product, 0, len(products))
	for _, favoriteID := range favoriteIDs {
		if product, exists := productByID[favoriteID]; exists {
			ordered = append(ordered, product)
		}
	}
	return ordered, nil
}

func GetUserFavorites(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		ordered, err := loadOrderedFavorites(ctx, db, account.Favorites)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": ordered})
	}
}

func AddUserFavorite(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		var req favoriteRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}

		productID, err := primitive.ObjectIDFromHex(strings.TrimSpace(req.ProductID))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid productId"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		if err := db.Collection("products").FindOne(ctx, bson.M{
			"_id":       productID,
			"isDeleted": bson.M{"$ne": true},
			"isActive":  bson.M{"$ne": false},
		}).Err(); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		_, err = db.Collection(account.Collection).UpdateByID(ctx, userID, bson.M{
			"$addToSet": bson.M{"favorites": productID},
			"$set":      bson.M{"updatedAt": time.Now()},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		updatedAccount, _ := findAccountByID(ctx, db, userID)
		var favIDs []primitive.ObjectID
		if updatedAccount != nil {
			favIDs = updatedAccount.Favorites
		}
		ordered, _ := loadOrderedFavorites(ctx, db, favIDs)

		c.JSON(http.StatusOK, gin.H{"message": "favorite updated", "data": ordered})
	}
}

func DeleteUserFavorite(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}
		userIDValue, ok := c.Get("userId")
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID := userIDValue.(primitive.ObjectID)

		productID, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("productId")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid productId"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		account, err := findAccountByID(ctx, db, userID)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE"})
			return
		}

		_, err = db.Collection(account.Collection).UpdateByID(ctx, userID, bson.M{
			"$pull": bson.M{"favorites": productID},
			"$set":  bson.M{"updatedAt": time.Now()},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
			return
		}

		updatedAccount, _ := findAccountByID(ctx, db, userID)
		var favIDs []primitive.ObjectID
		if updatedAccount != nil {
			favIDs = updatedAccount.Favorites
		}
		ordered, _ := loadOrderedFavorites(ctx, db, favIDs)

		c.JSON(http.StatusOK, gin.H{"message": "favorite updated", "data": ordered})
	}
}
