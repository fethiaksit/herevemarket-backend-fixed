package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// CourierLastLocation captures the most recent validated GPS reading of a courier.
type CourierLastLocation struct {
	Latitude   float64   `bson:"latitude" json:"latitude"`
	Longitude  float64   `bson:"longitude" json:"longitude"`
	Accuracy   float64   `bson:"accuracy,omitempty" json:"accuracy,omitempty"`
	Heading    float64   `bson:"heading,omitempty" json:"heading,omitempty"`
	Speed      float64   `bson:"speed,omitempty" json:"speed,omitempty"`
	RecordedAt time.Time `bson:"recordedAt" json:"recordedAt"`
	ReceivedAt time.Time `bson:"receivedAt" json:"receivedAt"`
}

// CourierPushToken stores an Expo push token bound to a courier device.
type CourierPushToken struct {
	Token     string    `bson:"token" json:"token"`
	Platform  string    `bson:"platform,omitempty" json:"platform,omitempty"`
	DeviceID  string    `bson:"deviceId,omitempty" json:"deviceId,omitempty"`
	UpdatedAt time.Time `bson:"updatedAt" json:"updatedAt"`
}

// Courier represents a delivery courier account managed exclusively by administrators.
type Courier struct {
	ID              primitive.ObjectID   `bson:"_id,omitempty" json:"id"`
	Name            string               `bson:"name" json:"name"`
	Phone           string               `bson:"phone" json:"phone"`
	PhoneVerified   bool                 `bson:"phoneVerified,omitempty" json:"phoneVerified,omitempty"`
	Email           string               `bson:"email" json:"email"`
	PasswordHash    string               `bson:"passwordHash" json:"-"`
	Role            string               `bson:"role" json:"role"`
	IsActive        bool                 `bson:"isActive" json:"isActive"`
	IsOnline        bool                 `bson:"isOnline" json:"isOnline"`
	IsAvailable     bool                 `bson:"isAvailable" json:"isAvailable"`
	VehicleType     string               `bson:"vehicleType" json:"vehicleType"`
	ActiveOrderIDs  []primitive.ObjectID `bson:"activeOrderIds,omitempty" json:"activeOrderIds,omitempty"`
	TotalDeliveries int                  `bson:"totalDeliveries" json:"totalDeliveries"`
	LastLocation    *CourierLastLocation `bson:"lastLocation,omitempty" json:"lastLocation,omitempty"`
	LastLocationAt  *time.Time           `bson:"lastLocationAt,omitempty" json:"lastLocationAt,omitempty"`
	PushTokens      []CourierPushToken   `bson:"pushTokens,omitempty" json:"-"`
	CreatedAt       time.Time            `bson:"createdAt" json:"createdAt"`
	UpdatedAt       time.Time            `bson:"updatedAt" json:"updatedAt"`
}

// CourierLocationHistory stores short-lived historical GPS pings (TTL-expired automatically in MongoDB).
type CourierLocationHistory struct {
	ID         primitive.ObjectID  `bson:"_id,omitempty" json:"id"`
	CourierID  primitive.ObjectID  `bson:"courierId" json:"courierId"`
	OrderID    *primitive.ObjectID `bson:"orderId,omitempty" json:"orderId,omitempty"`
	Latitude   float64             `bson:"latitude" json:"latitude"`
	Longitude  float64             `bson:"longitude" json:"longitude"`
	Accuracy   float64             `bson:"accuracy,omitempty" json:"accuracy,omitempty"`
	Heading    float64             `bson:"heading,omitempty" json:"heading,omitempty"`
	Speed      float64             `bson:"speed,omitempty" json:"speed,omitempty"`
	RecordedAt time.Time           `bson:"recordedAt" json:"recordedAt"`
	ReceivedAt time.Time           `bson:"receivedAt" json:"receivedAt"`
	ExpiresAt  time.Time           `bson:"expiresAt" json:"expiresAt"`
}

// NotificationEvent prevents duplicate push dispatches for the same delivery event.
type NotificationEvent struct {
	ID        primitive.ObjectID `bson:"_id,omitempty"`
	EventKey  string             `bson:"eventKey"`
	CourierID primitive.ObjectID `bson:"courierId"`
	OrderID   primitive.ObjectID `bson:"orderId"`
	EventType string             `bson:"eventType"`
	SentAt    time.Time          `bson:"sentAt"`
	ExpiresAt time.Time          `bson:"expiresAt"`
}
