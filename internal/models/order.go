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

// OrderStatusHistoryEntry records an immutable audit entry for every order status change.
type OrderStatusHistoryEntry struct {
	FromStatus string    `bson:"fromStatus" json:"fromStatus"`
	ToStatus   string    `bson:"toStatus" json:"toStatus"`
	ActorID    string    `bson:"actorId,omitempty" json:"actorId,omitempty"`
	ActorRole  string    `bson:"actorRole" json:"actorRole"`
	ActorName  string    `bson:"actorName,omitempty" json:"actorName,omitempty"`
	Timestamp  time.Time `bson:"timestamp" json:"timestamp"`
	Note       string    `bson:"note,omitempty" json:"note,omitempty"`
}

// OrderDeliveryCode stores a single-use, brute-force-protected 6-digit delivery confirmation code.
// It is NEVER serialized directly into general order or courier responses (`json:"-"`).
type OrderDeliveryCode struct {
	CodeHash       string     `bson:"codeHash" json:"-"`
	EncryptedCode  string     `bson:"encryptedCode" json:"-"`
	CreatedAt      time.Time  `bson:"createdAt" json:"-"`
	ExpiresAt      time.Time  `bson:"expiresAt" json:"-"`
	UsedAt         *time.Time `bson:"usedAt,omitempty" json:"-"`
	FailedAttempts int        `bson:"failedAttempts" json:"-"`
	LockedUntil    *time.Time `bson:"lockedUntil,omitempty" json:"-"`
	OverriddenBy   string     `bson:"overriddenBy,omitempty" json:"-"`
	OverrideReason string     `bson:"overrideReason,omitempty" json:"-"`
	OverriddenAt   *time.Time `bson:"overriddenAt,omitempty" json:"-"`
}

// Order defines the persisted order document (backwards-compatible with legacy BSON and extended FAZ 03 delivery fields).
type Order struct {
	ID                     primitive.ObjectID        `bson:"_id,omitempty" json:"id"`
	UserID                 *primitive.ObjectID       `bson:"userId" json:"userId"`
	IsGuest                bool                      `bson:"isGuest" json:"isGuest"`
	IdempotencyKey         string                    `bson:"idempotencyKey,omitempty" json:"idempotencyKey,omitempty"`
	IdempotencyScope       string                    `bson:"idempotencyScope,omitempty" json:"-"`
	RequestHash            string                    `bson:"requestHash,omitempty" json:"-"`
	GuestTrackingTokenHash string                    `bson:"guestTrackingTokenHash,omitempty" json:"-"`
	Items                  []OrderItem               `bson:"items" json:"items"`
	Subtotal               float64                   `bson:"subtotal,omitempty" json:"subtotal"`
	Discount               float64                   `bson:"discount,omitempty" json:"discount"`
	CampaignDiscount       float64                   `bson:"campaignDiscount,omitempty" json:"campaignDiscount,omitempty"`
	CouponID               *primitive.ObjectID       `bson:"couponId,omitempty" json:"couponId,omitempty"`
	CouponCode             string                    `bson:"couponCode,omitempty" json:"couponCode,omitempty"`
	CouponDiscount         float64                   `bson:"couponDiscount,omitempty" json:"couponDiscount,omitempty"`
	CouponRefunded         bool                      `bson:"couponRefunded,omitempty" json:"couponRefunded,omitempty"`
	DeliveryFee            float64                   `bson:"deliveryFee,omitempty" json:"deliveryFee,omitempty"`
	FreeDelivery           bool                      `bson:"freeDelivery,omitempty" json:"freeDelivery,omitempty"`
	AppliedCampaigns       []AppliedCampaignRecord   `bson:"appliedCampaigns,omitempty" json:"appliedCampaigns,omitempty"`
	TotalPrice             float64                   `bson:"totalPrice" json:"totalPrice"`
	Total                  float64                   `bson:"total,omitempty" json:"total"`
	Customer               OrderCustomer             `bson:"customer" json:"customer"`
	PaymentMethod          string                    `bson:"paymentMethod" json:"paymentMethod"`
	Status                 string                    `bson:"status" json:"status"`
	CourierID              *primitive.ObjectID       `bson:"courierId,omitempty" json:"courierId,omitempty"`
	CourierName            string                    `bson:"courierName,omitempty" json:"courierName,omitempty"`
	AssignedAt             *time.Time                `bson:"assignedAt,omitempty" json:"assignedAt,omitempty"`
	AcceptedAt             *time.Time                `bson:"acceptedAt,omitempty" json:"acceptedAt,omitempty"`
	OutForDeliveryAt       *time.Time                `bson:"outForDeliveryAt,omitempty" json:"outForDeliveryAt,omitempty"`
	DeliveredAt            *time.Time                `bson:"deliveredAt,omitempty" json:"deliveredAt,omitempty"`
	FailedAt               *time.Time                `bson:"failedAt,omitempty" json:"failedAt,omitempty"`
	FailureReason          string                    `bson:"failureReason,omitempty" json:"failureReason,omitempty"`
	FailureNote            string                    `bson:"failureNote,omitempty" json:"failureNote,omitempty"`
	ReturnedToStore        bool                      `bson:"returnedToStore,omitempty" json:"returnedToStore,omitempty"`
	StockRestored          bool                      `bson:"stockRestored,omitempty" json:"stockRestored,omitempty"`
	StatusHistory          []OrderStatusHistoryEntry `bson:"statusHistory,omitempty" json:"statusHistory,omitempty"`
	DeliveryCode           *OrderDeliveryCode        `bson:"deliveryCode,omitempty" json:"-"`
	CancelledAt            *time.Time                `bson:"cancelledAt,omitempty" json:"cancelledAt,omitempty"`
	CreatedAt              time.Time                 `bson:"createdAt" json:"createdAt"`
	UpdatedAt              *time.Time                `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`
}
