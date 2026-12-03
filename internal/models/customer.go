package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Customer represents an account in the legacy/admin `customers` collection.
type Customer struct {
	ID           primitive.ObjectID   `bson:"_id,omitempty" json:"id"`
	FirstName    string               `bson:"firstName" json:"firstName"`
	LastName     string               `bson:"lastName" json:"lastName"`
	Name         string               `bson:"name,omitempty" json:"name,omitempty"`
	Email        string               `bson:"email" json:"email"`
	Phone         string               `bson:"phone,omitempty" json:"phone,omitempty"`
	PhoneVerified bool                 `bson:"phoneVerified,omitempty" json:"phoneVerified,omitempty"`
	PasswordHash  string               `bson:"passwordHash" json:"-"`
	IsActive     bool                 `bson:"isActive" json:"isActive"`
	Role         string               `bson:"role" json:"role"`
	Addresses    []Address            `bson:"addresses,omitempty" json:"addresses,omitempty"`
	Favorites    []primitive.ObjectID `bson:"favorites,omitempty" json:"favorites,omitempty"`
	CreatedAt    time.Time            `bson:"createdAt" json:"createdAt"`
	UpdatedAt    time.Time            `bson:"updatedAt" json:"updatedAt"`
}
