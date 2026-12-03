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

const (
	CampaignTypePercentage       = "percentage"
	CampaignTypeFixedAmount      = "fixed_amount"
	CampaignTypeProductDiscount  = "product_discount"
	CampaignTypeCategoryDiscount = "category_discount"
	CampaignTypeMultiProduct     = "multi_product"
	CampaignTypeCartThreshold    = "cart_threshold"
	CampaignTypeFreeDelivery     = "free_delivery"
	CampaignTypeHappyHour        = "happy_hour"

	DiscountTypePercentage   = "percentage"
	DiscountTypeFixedAmount  = "fixed_amount"
	DiscountTypeFreeDelivery = "free_delivery"
)

// Campaign defines a marketing discount or delivery promotion evaluated strictly server-side.
type Campaign struct {
	ID                primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Name              string             `bson:"name" json:"name"`
	Description       string             `bson:"description,omitempty" json:"description,omitempty"`
	Type              string             `bson:"type" json:"type"`
	DiscountType      string             `bson:"discountType" json:"discountType"`
	DiscountValue     float64            `bson:"discountValue" json:"discountValue"`
	MinCartAmount     float64            `bson:"minCartAmount,omitempty" json:"minCartAmount,omitempty"`
	MaxDiscountAmount float64            `bson:"maxDiscountAmount,omitempty" json:"maxDiscountAmount,omitempty"`
	MinQuantity       int                `bson:"minQuantity,omitempty" json:"minQuantity,omitempty"`
	ProductIDs        []string           `bson:"productIds,omitempty" json:"productIds,omitempty"`
	CategoryIDs       []string           `bson:"categoryIds,omitempty" json:"categoryIds,omitempty"`
	StartHour         string             `bson:"startHour,omitempty" json:"startHour,omitempty"`
	EndHour           string             `bson:"endHour,omitempty" json:"endHour,omitempty"`
	Priority          int                `bson:"priority" json:"priority"`
	Stackable         bool               `bson:"stackable" json:"stackable"`
	StartsAt          *time.Time         `bson:"startsAt,omitempty" json:"startsAt,omitempty"`
	EndsAt            *time.Time         `bson:"endsAt,omitempty" json:"endsAt,omitempty"`
	IsActive          bool               `bson:"isActive" json:"isActive"`
	UsageCount        int64              `bson:"usageCount,omitempty" json:"usageCount"`
	CreatedAt         time.Time          `bson:"createdAt" json:"createdAt"`
	UpdatedAt         time.Time          `bson:"updatedAt" json:"updatedAt"`
}

// AppliedCampaignRecord stores immutable campaign pricing snapshot on an order.
type AppliedCampaignRecord struct {
	CampaignID     string  `bson:"campaignId" json:"campaignId"`
	Name           string  `bson:"name" json:"name"`
	Type           string  `bson:"type" json:"type"`
	Scope          string  `bson:"scope" json:"scope"` // "item" | "cart" | "delivery"
	DiscountAmount float64 `bson:"discountAmount" json:"discountAmount"`
	FreeDelivery   bool    `bson:"freeDelivery,omitempty" json:"freeDelivery,omitempty"`
}
