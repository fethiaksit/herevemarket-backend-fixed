package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

const (
	SliderTargetNone     = "none"
	SliderTargetProduct  = "product"
	SliderTargetCategory = "category"
	SliderTargetCampaign = "campaign"
)

// Slider represents a dynamic home screen slider / banner managed from the Admin Panel.
type Slider struct {
	ID          primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Title       string             `bson:"title" json:"title"`
	Subtitle    string             `bson:"subtitle,omitempty" json:"subtitle,omitempty"`
	ImagePath   string             `bson:"imagePath" json:"imagePath"`
	ImageURL    string             `bson:"imageUrl,omitempty" json:"imageUrl,omitempty"`
	ImageWidth  int                `bson:"imageWidth,omitempty" json:"imageWidth,omitempty"`
	ImageHeight int                `bson:"imageHeight,omitempty" json:"imageHeight,omitempty"`
	AspectRatio float64            `bson:"aspectRatio,omitempty" json:"aspectRatio,omitempty"`
	TargetType  string             `bson:"targetType" json:"targetType"`
	TargetID    string             `bson:"targetId,omitempty" json:"targetId,omitempty"`
	TargetLabel string             `bson:"targetLabel,omitempty" json:"targetLabel,omitempty"`
	SortOrder   int                `bson:"sortOrder" json:"sortOrder"`
	IsActive    bool               `bson:"isActive" json:"isActive"`
	StartsAt    *time.Time         `bson:"startsAt,omitempty" json:"startsAt,omitempty"`
	EndsAt      *time.Time         `bson:"endsAt,omitempty" json:"endsAt,omitempty"`
	CreatedAt   time.Time          `bson:"createdAt" json:"createdAt"`
	UpdatedAt   time.Time          `bson:"updatedAt" json:"updatedAt"`
}
