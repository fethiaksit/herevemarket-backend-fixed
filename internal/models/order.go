package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// OrderItem represents a single product entry within an order.
type OrderItem struct {
	ProductID      primitive.ObjectID `bson:"productId" json:"productId"`
	Name           string             `bson:"name" json:"name"`
	Price          float64            `bson:"price" json:"price"`
	UnitPrice      float64            `bson:"unitPrice,omitempty" json:"unitPrice,omitempty"`
	TotalLinePrice float64            `bson:"totalLinePrice,omitempty" json:"totalLinePrice,omitempty"`
	Quantity       int                `bson:"quantity" json:"quantity"`
}

// OrderCustomer captures customer contact and delivery address details for an order.
type OrderCustomer struct {
	Title        string   `bson:"title" json:"title"`
	Detail       string   `bson:"detail" json:"detail"`
	Note         string   `bson:"note,omitempty" json:"note,omitempty"`
	FullName     string   `bson:"fullName,omitempty" json:"fullName,omitempty"`
	Phone        string   `bson:"phone,omitempty" json:"phone,omitempty"`
	Email        string   `bson:"email,omitempty" json:"email,omitempty"`
	City         string   `bson:"city,omitempty" json:"city,omitempty"`
	District     string   `bson:"district,omitempty" json:"district,omitempty"`
	Neighborhood string   `bson:"neighborhood,omitempty" json:"neighborhood,omitempty"`
	Street       string   `bson:"street,omitempty" json:"street,omitempty"`
	BuildingNo   string   `bson:"buildingNo,omitempty" json:"buildingNo,omitempty"`
	Floor        string   `bson:"floor,omitempty" json:"floor,omitempty"`
	ApartmentNo  string   `bson:"apartmentNo,omitempty" json:"apartmentNo,omitempty"`
	Latitude     *float64 `bson:"latitude,omitempty" json:"latitude,omitempty"`
	Longitude    *float64 `bson:"longitude,omitempty" json:"longitude,omitempty"`
}

// Order defines the persisted order document (compatible with legacy BSON and extended security fields).
type Order struct {
	ID               primitive.ObjectID  `bson:"_id,omitempty" json:"id"`
	UserID           *primitive.ObjectID `bson:"userId" json:"userId"`
	IsGuest          bool                `bson:"isGuest" json:"isGuest"`
	IdempotencyKey   string              `bson:"idempotencyKey,omitempty" json:"idempotencyKey,omitempty"`
	IdempotencyScope string              `bson:"idempotencyScope,omitempty" json:"-"`
	RequestHash      string              `bson:"requestHash,omitempty" json:"-"`
	Items            []OrderItem         `bson:"items" json:"items"`
	Subtotal         float64             `bson:"subtotal,omitempty" json:"subtotal"`
	Discount         float64             `bson:"discount,omitempty" json:"discount"`
	TotalPrice       float64             `bson:"totalPrice" json:"totalPrice"`
	Total            float64             `bson:"total,omitempty" json:"total"`
	Customer         OrderCustomer       `bson:"customer" json:"customer"`
	PaymentMethod    string              `bson:"paymentMethod" json:"paymentMethod"`
	Status           string              `bson:"status" json:"status"`
	StockRestored    bool                `bson:"stockRestored,omitempty" json:"stockRestored,omitempty"`
	CancelledAt      *time.Time          `bson:"cancelledAt,omitempty" json:"cancelledAt,omitempty"`
	CreatedAt        time.Time           `bson:"createdAt" json:"createdAt"`
	UpdatedAt        *time.Time          `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`
}
