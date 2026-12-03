package handlers

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/models"
)

type SegmentRules struct {
	NewCustomerDays   int     `bson:"newCustomerDays" json:"newCustomerDays"`
	RegularMinOrders  int     `bson:"regularMinOrders" json:"regularMinOrders"`
	InactiveDays      int     `bson:"inactiveDays" json:"inactiveDays"`
	HighValueMinSpend float64 `bson:"highValueMinSpend" json:"highValueMinSpend"`
}

type customerOrderAgg struct {
	TotalOrders        int
	CompletedOrders    int
	CancelledOrders    int
	CompletedSpendKurus int64
	LastOrderAt        *time.Time
}

func defaultSegmentRules() SegmentRules {
	return SegmentRules{
		NewCustomerDays:   14,
		RegularMinOrders:  3,
		InactiveDays:      30,
		HighValueMinSpend: 1500.0,
	}
}

func loadSegmentRules(ctx context.Context, db *mongo.Database) SegmentRules {
	rules := defaultSegmentRules()
	if db == nil {
		return rules
	}
	var doc SegmentRules
	if err := db.Collection("segment_rules").FindOne(ctx, bson.M{"_id": "default"}).Decode(&doc); err == nil {
		if doc.NewCustomerDays > 0 {
			rules.NewCustomerDays = doc.NewCustomerDays
		}
		if doc.RegularMinOrders > 0 {
			rules.RegularMinOrders = doc.RegularMinOrders
		}
		if doc.InactiveDays > 0 {
			rules.InactiveDays = doc.InactiveDays
		}
		if doc.HighValueMinSpend > 0 {
			rules.HighValueMinSpend = doc.HighValueMinSpend
		}
	}
	return rules
}

func isCompletedRevenueOrderStatus(status string) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	return s == "delivered" || s == "completed"
}

func loadCustomerOrderStatsMap(ctx context.Context, db *mongo.Database) map[string]customerOrderAgg {
	out := make(map[string]customerOrderAgg)
	if db == nil {
		return out
	}
	cursor, err := db.Collection("orders").Find(ctx, bson.M{"userId": bson.M{"$ne": nil}})
	if err != nil {
		return out
	}
	defer cursor.Close(ctx)

	var orders []models.Order
	if err := cursor.All(ctx, &orders); err != nil {
		return out
	}

	for _, o := range orders {
		if o.UserID == nil {
			continue
		}
		uid := o.UserID.Hex()
		agg := out[uid]
		agg.TotalOrders++
		st := strings.ToLower(strings.TrimSpace(o.Status))
		if st == "cancelled" {
			agg.CancelledOrders++
		} else if isCompletedRevenueOrderStatus(st) {
			agg.CompletedOrders++
			amt := o.TotalPrice
			if amt <= 0 && o.Total > 0 {
				amt = o.Total
			}
			agg.CompletedSpendKurus += toKurusNonNegative(amt)
		}
		if agg.LastOrderAt == nil || o.CreatedAt.After(*agg.LastOrderAt) {
			t := o.CreatedAt
			agg.LastOrderAt = &t
		}
		out[uid] = agg
	}
	return out
}

func computeCustomerSegments(u models.User, agg customerOrderAgg, rules SegmentRules, now time.Time) []string {
	segments := make([]string, 0, 4)

	// New customer: registered within NewCustomerDays OR has <= 1 completed order
	if !u.CreatedAt.IsZero() && now.Sub(u.CreatedAt) <= time.Duration(rules.NewCustomerDays)*24*time.Hour {
		segments = append(segments, "new_customers")
	} else if agg.CompletedOrders <= 1 && agg.TotalOrders <= 1 {
		segments = append(segments, "new_customers")
	}

	// Regular customer: >= RegularMinOrders completed orders
	if agg.CompletedOrders >= rules.RegularMinOrders {
		segments = append(segments, "regular_customers")
	}

	// Inactive customer: last order older than InactiveDays, OR registered > InactiveDays ago with 0 orders
	inactiveCutoff := now.Add(-time.Duration(rules.InactiveDays) * 24 * time.Hour)
	if agg.LastOrderAt != nil {
		if agg.LastOrderAt.Before(inactiveCutoff) {
			segments = append(segments, "inactive_customers")
		}
	} else if !u.CreatedAt.IsZero() && u.CreatedAt.Before(inactiveCutoff) {
		segments = append(segments, "inactive_customers")
	}

	// High-value customer: completed spend >= HighValueMinSpend
	if agg.CompletedSpendKurus >= toKurusNonNegative(rules.HighValueMinSpend) {
		segments = append(segments, "high_value_customers")
	}

	return segments
}
