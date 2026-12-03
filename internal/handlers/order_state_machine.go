package handlers

import (
	"strings"
	"time"

	"backend/internal/models"
)

// All supported delivery statuses (FAZ 03.1 + backward-compatible legacy aliases).
const (
	OrderStatusPending        = "pending"
	OrderStatusConfirmed      = "confirmed"
	OrderStatusPreparing      = "preparing"
	OrderStatusReady          = "ready"
	OrderStatusAssigned       = "assigned"
	OrderStatusOutForDelivery = "out_for_delivery"
	OrderStatusDelivered      = "delivered"
	OrderStatusCancelled      = "cancelled"
	OrderStatusDeliveryFailed = "delivery_failed"

	// Legacy aliases preserved for backward compatibility with existing mobile/admin clients
	OrderStatusApproved   = "approved"
	OrderStatusProcessing = "processing"
	OrderStatusShipped    = "shipped"
)

var validDeliveryStatuses = map[string]struct{}{
	OrderStatusPending:        {},
	OrderStatusConfirmed:      {},
	OrderStatusPreparing:      {},
	OrderStatusReady:          {},
	OrderStatusAssigned:       {},
	OrderStatusOutForDelivery: {},
	OrderStatusDelivered:      {},
	OrderStatusCancelled:      {},
	OrderStatusDeliveryFailed: {},
	OrderStatusApproved:       {},
	OrderStatusProcessing:     {},
	OrderStatusShipped:        {},
}

var deliveryStatusLabelsTR = map[string]string{
	OrderStatusPending:        "Sipariş Alındı",
	OrderStatusConfirmed:      "Sipariş Onaylandı",
	OrderStatusApproved:       "Sipariş Onaylandı",
	OrderStatusPreparing:      "Hazırlanıyor",
	OrderStatusProcessing:     "Hazırlanıyor",
	OrderStatusReady:          "Teslimata Hazır",
	OrderStatusAssigned:       "Kurye Atandı",
	OrderStatusOutForDelivery: "Yola Çıktı",
	OrderStatusShipped:        "Yola Çıktı",
	OrderStatusDelivered:      "Teslim Edildi",
	OrderStatusCancelled:      "İptal Edildi",
	OrderStatusDeliveryFailed: "Teslim Edilemedi",
}

// allowedDeliveryTransitions enforces strict delivery lifecycle transitions while preserving
// backward compatibility for legacy admin flows (e.g. pending -> approved -> delivered).
var allowedDeliveryTransitions = map[string]map[string]bool{
	OrderStatusPending: {
		OrderStatusPending:    true,
		OrderStatusConfirmed:  true,
		OrderStatusApproved:   true,
		OrderStatusPreparing:  true,
		OrderStatusProcessing: true,
		OrderStatusReady:      true,
		OrderStatusCancelled:  true,
	},
	OrderStatusConfirmed: {
		OrderStatusConfirmed:      true,
		OrderStatusPreparing:      true,
		OrderStatusProcessing:     true,
		OrderStatusReady:          true,
		OrderStatusAssigned:       true,
		OrderStatusOutForDelivery: true,
		OrderStatusDelivered:      true,
		OrderStatusCancelled:      true,
	},
	OrderStatusApproved: {
		OrderStatusApproved:       true,
		OrderStatusConfirmed:      true,
		OrderStatusPreparing:      true,
		OrderStatusProcessing:     true,
		OrderStatusReady:          true,
		OrderStatusAssigned:       true,
		OrderStatusOutForDelivery: true,
		OrderStatusShipped:        true,
		OrderStatusDelivered:      true,
		OrderStatusCancelled:      true,
	},
	OrderStatusPreparing: {
		OrderStatusPreparing: true,
		OrderStatusReady:     true,
		OrderStatusAssigned:  true,
		OrderStatusCancelled: true,
	},
	OrderStatusProcessing: {
		OrderStatusProcessing:     true,
		OrderStatusReady:          true,
		OrderStatusAssigned:       true,
		OrderStatusOutForDelivery: true,
		OrderStatusShipped:        true,
		OrderStatusDelivered:      true,
		OrderStatusCancelled:      true,
	},
	OrderStatusReady: {
		OrderStatusReady:     true,
		OrderStatusAssigned:  true,
		OrderStatusCancelled: true,
	},
	OrderStatusAssigned: {
		OrderStatusAssigned:       true,
		OrderStatusReady:          true,
		OrderStatusOutForDelivery: true,
		OrderStatusDeliveryFailed: true,
		OrderStatusCancelled:      true,
	},
	OrderStatusOutForDelivery: {
		OrderStatusOutForDelivery: true,
		OrderStatusDelivered:      true,
		OrderStatusDeliveryFailed: true,
		OrderStatusCancelled:      true,
	},
	OrderStatusShipped: {
		OrderStatusShipped:        true,
		OrderStatusDelivered:      true,
		OrderStatusDeliveryFailed: true,
		OrderStatusCancelled:      true,
	},
	OrderStatusDeliveryFailed: {
		OrderStatusDeliveryFailed: true,
		OrderStatusReady:          true,
		OrderStatusAssigned:       true,
		OrderStatusCancelled:      true,
	},
	OrderStatusDelivered: {
		OrderStatusDelivered: true,
	},
	OrderStatusCancelled: {
		OrderStatusCancelled: true,
	},
}

func IsValidDeliveryStatus(status string) bool {
	_, ok := validDeliveryStatuses[strings.ToLower(strings.TrimSpace(status))]
	return ok
}

func IsValidDeliveryTransition(fromStatus, toStatus string) bool {
	from := strings.ToLower(strings.TrimSpace(fromStatus))
	to := strings.ToLower(strings.TrimSpace(toStatus))
	if from == "" {
		from = OrderStatusPending
	}
	allowed, ok := allowedDeliveryTransitions[from]
	if !ok {
		return false
	}
	return allowed[to]
}

// CanAssignCourierToStatus returns true if an order in `status` is eligible for initial courier assignment.
func CanAssignCourierToStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case OrderStatusConfirmed, OrderStatusApproved, OrderStatusPreparing, OrderStatusProcessing, OrderStatusReady, OrderStatusDeliveryFailed:
		return true
	default:
		return false
	}
}

// CanReassignCourierFromStatus returns true if an order can be reassigned to a different courier.
func CanReassignCourierFromStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case OrderStatusConfirmed, OrderStatusApproved, OrderStatusPreparing, OrderStatusProcessing, OrderStatusReady, OrderStatusAssigned, OrderStatusOutForDelivery, OrderStatusDeliveryFailed:
		return true
	default:
		return false
	}
}

// IsActiveDeliveryStatus returns true while live courier tracking is permitted for the customer.
func IsActiveDeliveryStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case OrderStatusAssigned, OrderStatusOutForDelivery, OrderStatusShipped:
		return true
	default:
		return false
	}
}

func DeliveryStatusLabelTR(status string) string {
	if label, ok := deliveryStatusLabelsTR[strings.ToLower(strings.TrimSpace(status))]; ok {
		return label
	}
	return status
}

func NewStatusHistoryEntry(fromStatus, toStatus, actorID, actorRole, actorName, note string) models.OrderStatusHistoryEntry {
	return models.OrderStatusHistoryEntry{
		FromStatus: strings.ToLower(strings.TrimSpace(fromStatus)),
		ToStatus:   strings.ToLower(strings.TrimSpace(toStatus)),
		ActorID:    strings.TrimSpace(actorID),
		ActorRole:  strings.TrimSpace(actorRole),
		ActorName:  strings.TrimSpace(actorName),
		Timestamp:  time.Now(),
		Note:       strings.TrimSpace(note),
	}
}
