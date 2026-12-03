package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

type Product struct {
	ID          primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Name        string             `bson:"name" json:"name"`
	Price       float64            `bson:"price" json:"price"`
	SaleEnabled        bool               `bson:"saleEnabled" json:"saleEnabled"`
	SalePrice          float64            `bson:"salePrice" json:"salePrice"`
	IsOnSale           bool               `bson:"-" json:"isOnSale"`
	EffectivePrice     float64            `bson:"-" json:"effectivePrice,omitempty"`
	DiscountPercent    int                `bson:"-" json:"discountPercent,omitempty"`
	ActiveCampaignID   string             `bson:"-" json:"activeCampaignId,omitempty"`
	ActiveCampaignName string             `bson:"-" json:"activeCampaignName,omitempty"`
	Category    StringList         `bson:"category" json:"category"`
	Description string             `bson:"description,omitempty" json:"description,omitempty"`
	Barcode     string             `bson:"barcode,omitempty" json:"barcode,omitempty"`
	Brand       string             `bson:"brand,omitempty" json:"brand,omitempty"`
	ImagePath   string             `bson:"imagePath,omitempty" json:"imagePath,omitempty"`
	OriginalImagePath   string     `bson:"originalImagePath,omitempty" json:"originalImagePath,omitempty"`
	AIImageCandidatePath string    `bson:"aiImageCandidatePath,omitempty" json:"aiImageCandidatePath,omitempty"`
	AIImageDetailPath    string    `bson:"aiImageDetailPath,omitempty" json:"aiImageDetailPath,omitempty"`
	AIImageStatus        string    `bson:"aiImageStatus,omitempty" json:"aiImageStatus,omitempty"`
	AIImageMode          string    `bson:"aiImageMode,omitempty" json:"aiImageMode,omitempty"`
	AIImagePrompt        string    `bson:"aiImagePrompt,omitempty" json:"aiImagePrompt,omitempty"`
	AIImageCostUSD       float64   `bson:"aiImageCostUSD,omitempty" json:"aiImageCostUSD,omitempty"`
	AIImageUpdatedAt     *time.Time `bson:"aiImageUpdatedAt,omitempty" json:"aiImageUpdatedAt,omitempty"`
	Stock       int                `bson:"stock" json:"stock"`
	InStock     bool               `bson:"-" json:"inStock"`
	IsActive    bool               `bson:"isActive" json:"isActive"`
	IsCampaign  bool               `bson:"isCampaign" json:"isCampaign"`
	IsDeleted   bool               `bson:"isDeleted" json:"isDeleted,omitempty"`
	DeletedAt   *time.Time         `bson:"deletedAt,omitempty" json:"deletedAt,omitempty"`
	CreatedAt   time.Time          `bson:"createdAt" json:"createdAt"`
}
