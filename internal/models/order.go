package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// OrderItem represents a single product entry within an order.
type OrderItem struct {
	ProductID    primitive.ObjectID `bson:"productId,omitempty" json:"productId,omitempty"`
	ERPProductID string             `bson:"erpProductId,omitempty" json:"erpProductId,omitempty"`
	ERPQuantity  string             `bson:"erpQuantity,omitempty" json:"-"`
	Name         string             `bson:"name" json:"name"`
	Price        float64            `bson:"price" json:"price"`
	Quantity     int                `bson:"quantity" json:"quantity"`
}

// Old BSON ObjectIDs remain untouched. New order items expose the central
// numeric string ID without trying to coerce it into a Mongo ObjectID.
func (item OrderItem) MarshalJSON() ([]byte, error) {
	id := item.ERPProductID
	var quantity interface{} = item.Quantity
	if id == "" {
		id = item.ProductID.Hex()
	} else if item.ERPQuantity != "" {
		quantity = json.Number(item.ERPQuantity)
	}
	return json.Marshal(struct {
		ProductID string      `json:"productId"`
		Name      string      `json:"name"`
		Price     float64     `json:"price"`
		Quantity  interface{} `json:"quantity"`
	}{id, item.Name, item.Price, quantity})
}

// OrderCustomer captures lightweight customer contact details for an order.
type OrderCustomer struct {
	Title    string `bson:"title" json:"title"`
	Detail   string `bson:"detail" json:"detail"`
	Note     string `bson:"note,omitempty" json:"note,omitempty"`
	FullName string `bson:"fullName,omitempty" json:"fullName,omitempty"`
	Phone    string `bson:"phone,omitempty" json:"phone,omitempty"`
	Email    string `bson:"email,omitempty" json:"email,omitempty"`
}

// Order defines the persisted order document.
type Order struct {
	ERPOrderID    string              `bson:"erpOrderId,omitempty" json:"erpOrderId,omitempty"`
	ERPVersion    int64               `bson:"erpVersion,omitempty" json:"erpVersion,omitempty"`
	Source        string              `bson:"source,omitempty" json:"source,omitempty"`
	PaymentStatus string              `bson:"paymentStatus,omitempty" json:"paymentStatus,omitempty"`
	ID            primitive.ObjectID  `bson:"_id,omitempty" json:"id"`
	UserID        *primitive.ObjectID `bson:"userId" json:"userId"`
	Items         []OrderItem         `bson:"items" json:"items"`
	TotalPrice    float64             `bson:"totalPrice" json:"totalPrice"`
	Customer      OrderCustomer       `bson:"customer" json:"customer"`
	PaymentMethod string              `bson:"paymentMethod" json:"paymentMethod"`
	Status        string              `bson:"status" json:"status"`
	CreatedAt     time.Time           `bson:"createdAt" json:"createdAt"`
	UpdatedAt     *time.Time          `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`
}
