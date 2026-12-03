package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Address represents a single address entry for a user (backwards-compatible with legacy records).
type Address struct {
	ID           string   `bson:"id" json:"id"`
	Title        string   `bson:"title" json:"title"`
	Detail       string   `bson:"detail" json:"detail"`
	Note         string   `bson:"note,omitempty" json:"note,omitempty"`
	IsDefault    bool     `bson:"isDefault" json:"isDefault"`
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

// User represents the application user account in the `users` collection.
type User struct {
	ID           primitive.ObjectID   `bson:"_id,omitempty" json:"id"`
	Email        string               `bson:"email" json:"email"`
	PasswordHash string               `bson:"passwordHash" json:"-"`
	Name         string               `bson:"name" json:"name"`
	Phone         string               `bson:"phone,omitempty" json:"phone,omitempty"`
	PhoneVerified bool                 `bson:"phoneVerified,omitempty" json:"phoneVerified,omitempty"`
	Role          string               `bson:"role,omitempty" json:"role,omitempty"`
	IsActive     *bool                `bson:"isActive,omitempty" json:"isActive,omitempty"`
	Addresses    []Address            `bson:"addresses" json:"addresses"`
	Favorites    []primitive.ObjectID `bson:"favorites,omitempty" json:"favorites,omitempty"`
	CreatedAt    time.Time            `bson:"createdAt" json:"createdAt"`
	UpdatedAt    time.Time            `bson:"updatedAt" json:"updatedAt"`
}
