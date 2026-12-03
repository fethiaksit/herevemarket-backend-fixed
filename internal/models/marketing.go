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

const (
	NotificationCategoryOrder     = "order"
	NotificationCategoryMarketing = "marketing"

	NotificationSendImmediate = "immediate"
	NotificationSendScheduled = "scheduled"

	NotificationStatusScheduled          = "scheduled"
	NotificationStatusDispatched         = "dispatched"
	NotificationStatusPartial            = "partially_dispatched"
	NotificationStatusPushNotConfigured  = "in_app_only_push_unconfigured"
	NotificationStatusNoEligibleAudience = "no_eligible_recipients"
	NotificationStatusFailed             = "failed"
)

// MarketingNotification represents an admin-created broadcast or scheduled notification in the Notification Center.
type MarketingNotification struct {
	ID                    primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Title                 string             `bson:"title" json:"title"`
	Body                  string             `bson:"body" json:"body"`
	ImageURL              string             `bson:"imageUrl,omitempty" json:"imageUrl,omitempty"`
	Category              string             `bson:"category" json:"category"` // "marketing" | "order"
	TargetSegment         string             `bson:"targetSegment" json:"targetSegment"`
	TargetScreen          string             `bson:"targetScreen" json:"targetScreen"`
	TargetID              string             `bson:"targetId,omitempty" json:"targetId,omitempty"`
	SendMode              string             `bson:"sendMode" json:"sendMode"` // "immediate" | "scheduled"
	ScheduledAt           *time.Time         `bson:"scheduledAt,omitempty" json:"scheduledAt,omitempty"`
	SentAt                *time.Time         `bson:"sentAt,omitempty" json:"sentAt,omitempty"`
	Status                string             `bson:"status" json:"status"`
	RemotePushConfigured  bool               `bson:"remotePushConfigured" json:"remotePushConfigured"`
	EligibleUserCount     int                `bson:"eligibleUserCount" json:"eligibleUserCount"`
	InAppDeliveredCount   int                `bson:"inAppDeliveredCount" json:"inAppDeliveredCount"`
	RegisteredDeviceCount int                `bson:"registeredDeviceCount" json:"registeredDeviceCount"`
	PushDeliveredCount    int                `bson:"pushDeliveredCount" json:"pushDeliveredCount"`
	PushFailedCount       int                `bson:"pushFailedCount" json:"pushFailedCount"`
	StatusNote            string             `bson:"statusNote,omitempty" json:"statusNote,omitempty"`
	CreatedBy             string             `bson:"createdBy,omitempty" json:"createdBy,omitempty"`
	CreatedAt             time.Time          `bson:"createdAt" json:"createdAt"`
	UpdatedAt             time.Time          `bson:"updatedAt" json:"updatedAt"`
}

// CustomerInboxNotification represents an individual notification entry delivered to an eligible customer's in-app inbox.
type CustomerInboxNotification struct {
	ID             primitive.ObjectID  `bson:"_id,omitempty" json:"id"`
	UserID         primitive.ObjectID  `bson:"userId" json:"userId"`
	BroadcastID    *primitive.ObjectID `bson:"broadcastId,omitempty" json:"broadcastId,omitempty"`
	OrderID        *primitive.ObjectID `bson:"orderId,omitempty" json:"orderId,omitempty"`
	Category       string              `bson:"category" json:"category"` // "order" | "marketing"
	Title          string              `bson:"title" json:"title"`
	Body           string              `bson:"body" json:"body"`
	ImageURL       string              `bson:"imageUrl,omitempty" json:"imageUrl,omitempty"`
	TargetScreen   string              `bson:"targetScreen,omitempty" json:"targetScreen,omitempty"`
	TargetID       string              `bson:"targetId,omitempty" json:"targetId,omitempty"`
	IsRead         bool                `bson:"isRead" json:"isRead"`
	CreatedAt      time.Time           `bson:"createdAt" json:"createdAt"`
}

// Coupon defines a promotional discount code enforced atomically in MongoDB transactions.
type Coupon struct {
	ID                primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Code              string             `bson:"code" json:"code"`
	Title             string             `bson:"title" json:"title"`
	Description       string             `bson:"description,omitempty" json:"description,omitempty"`
	DiscountType      string             `bson:"discountType" json:"discountType"` // "percentage" | "fixed_amount"
	DiscountValue     float64            `bson:"discountValue" json:"discountValue"`
	MinCartAmount     float64            `bson:"minCartAmount,omitempty" json:"minCartAmount,omitempty"`
	MaxDiscountAmount float64            `bson:"maxDiscountAmount,omitempty" json:"maxDiscountAmount,omitempty"`
	TotalUsageLimit   int                `bson:"totalUsageLimit,omitempty" json:"totalUsageLimit"` // 0 = unlimited
	UsedCount         int                `bson:"usedCount" json:"usedCount"`
	PerUserLimit      int                `bson:"perUserLimit,omitempty" json:"perUserLimit"` // 0 = unlimited
	FirstOrderOnly    bool               `bson:"firstOrderOnly" json:"firstOrderOnly"`
	ProductIDs        []string           `bson:"productIds,omitempty" json:"productIds,omitempty"`
	CategoryIDs       []string           `bson:"categoryIds,omitempty" json:"categoryIds,omitempty"`
	StartsAt          *time.Time         `bson:"startsAt,omitempty" json:"startsAt,omitempty"`
	EndsAt            *time.Time         `bson:"endsAt,omitempty" json:"endsAt,omitempty"`
	IsActive          bool               `bson:"isActive" json:"isActive"`
	CreatedAt         time.Time          `bson:"createdAt" json:"createdAt"`
	UpdatedAt         time.Time          `bson:"updatedAt" json:"updatedAt"`
}

// CouponRedemption tracks each order's coupon consumption and supports atomic refund on order cancellation.
type CouponRedemption struct {
	ID             primitive.ObjectID  `bson:"_id,omitempty" json:"id"`
	CouponID       primitive.ObjectID  `bson:"couponId" json:"couponId"`
	CouponCode     string              `bson:"couponCode" json:"couponCode"`
	OrderID        primitive.ObjectID  `bson:"orderId" json:"orderId"`
	UserID         *primitive.ObjectID `bson:"userId,omitempty" json:"userId,omitempty"`
	UserScope      string              `bson:"userScope" json:"userScope"`
	SlotKey        string              `bson:"slotKey,omitempty" json:"-"`
	DiscountAmount float64             `bson:"discountAmount" json:"discountAmount"`
	Status         string              `bson:"status" json:"status"` // "redeemed" | "refunded"
	RedeemedAt     time.Time           `bson:"redeemedAt" json:"redeemedAt"`
	RefundedAt     *time.Time          `bson:"refundedAt,omitempty" json:"refundedAt,omitempty"`
}
