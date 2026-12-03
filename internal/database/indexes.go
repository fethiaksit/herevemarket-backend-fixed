package database

import (
	"context"
	"log"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func EnsureProductIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	indexes := db.Collection("products").Indexes()

	for _, indexName := range []string{"barcode_unique"} {
		_, _ = indexes.DropOne(ctx, indexName)
	}

	barcodeIndex := mongo.IndexModel{
		Keys: bson.D{{Key: "barcode", Value: 1}},
		Options: options.Index().
			SetName("barcode_index").
			SetPartialFilterExpression(bson.M{
				"barcode": bson.M{
					"$exists": true,
				},
			}),
	}

	searchTextIndex := mongo.IndexModel{
		Keys: bson.D{
			{Key: "name", Value: "text"},
			{Key: "brand", Value: "text"},
			{Key: "description", Value: "text"},
		},
		Options: options.Index().SetName("product_search_text"),
	}

	if _, err := indexes.CreateOne(ctx, barcodeIndex); err != nil {
		log.Println("EnsureProductIndexes: barcode index warning:", err)
		return err
	}

	if _, err := indexes.CreateOne(ctx, searchTextIndex); err != nil {
		log.Println("EnsureProductIndexes: search text index warning:", err)
		return err
	}
	return nil
}

func EnsureUserIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	emailIndex := mongo.IndexModel{
		Keys: bson.D{{Key: "email", Value: 1}},
		Options: options.Index().
			SetName("email_unique").
			SetUnique(true),
	}

	if _, err := db.Collection("users").Indexes().CreateOne(ctx, emailIndex); err != nil {
		log.Println("EnsureUserIndexes: users email index warning:", err)
		return err
	}

	if _, err := db.Collection("customers").Indexes().CreateOne(ctx, emailIndex); err != nil {
		log.Println("EnsureUserIndexes: customers email index warning:", err)
	}

	return nil
}

func EnsureOrderIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	indexes := db.Collection("orders").Indexes()

	models := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "userId", Value: 1}},
			Options: options.Index().SetName("userId_index"),
		},
		{
			Keys:    bson.D{{Key: "status", Value: 1}, {Key: "createdAt", Value: -1}},
			Options: options.Index().SetName("status_createdAt_index"),
		},
		{
			Keys:    bson.D{{Key: "createdAt", Value: -1}},
			Options: options.Index().SetName("createdAt_desc_index"),
		},
		{
			Keys: bson.D{{Key: "idempotencyScope", Value: 1}, {Key: "idempotencyKey", Value: 1}},
			Options: options.Index().
				SetName("order_idempotency_unique").
				SetUnique(true).
				SetPartialFilterExpression(bson.M{
					"idempotencyKey":   bson.M{"$type": "string"},
					"idempotencyScope": bson.M{"$type": "string"},
				}),
		},
	}

	for _, m := range models {
		if _, err := indexes.CreateOne(ctx, m); err != nil {
			log.Println("EnsureOrderIndexes warning:", err)
			return err
		}
	}
	return nil
}

func EnsureRefreshTokenIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	indexes := db.Collection("refresh_tokens").Indexes()

	models := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tokenHash", Value: 1}},
			Options: options.Index().SetName("tokenHash_unique").SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "userId", Value: 1}},
			Options: options.Index().SetName("userId_index"),
		},
		{
			Keys:    bson.D{{Key: "familyId", Value: 1}},
			Options: options.Index().SetName("familyId_index"),
		},
		{
			Keys:    bson.D{{Key: "expiresAt", Value: 1}},
			Options: options.Index().SetName("expiresAt_ttl").SetExpireAfterSeconds(0),
		},
	}

	for _, m := range models {
		if _, err := indexes.CreateOne(ctx, m); err != nil {
			log.Println("EnsureRefreshTokenIndexes warning:", err)
			return err
		}
	}
	return nil
}

func EnsureIdempotencyIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	indexes := db.Collection("idempotency_keys").Indexes()

	models := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "key", Value: 1}, {Key: "scope", Value: 1}},
			Options: options.Index().SetName("key_scope_unique").SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "expiresAt", Value: 1}},
			Options: options.Index().SetName("idempotency_expiresAt_ttl").SetExpireAfterSeconds(0),
		},
	}

	for _, m := range models {
		if _, err := indexes.CreateOne(ctx, m); err != nil {
			log.Println("EnsureIdempotencyIndexes warning:", err)
			return err
		}
	}
	return nil
}

func EnsureCourierIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	courierModels := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "email", Value: 1}},
			Options: options.Index().SetName("courier_email_unique").SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "phone", Value: 1}},
			Options: options.Index().SetName("courier_phone_index"),
		},
		{
			Keys:    bson.D{{Key: "isActive", Value: 1}, {Key: "isOnline", Value: 1}, {Key: "isAvailable", Value: 1}},
			Options: options.Index().SetName("courier_availability_index"),
		},
	}
	for _, m := range courierModels {
		if _, err := db.Collection("couriers").Indexes().CreateOne(ctx, m); err != nil {
			log.Println("EnsureCourierIndexes warning:", err)
			return err
		}
	}

	// Order courier assignment lookup index
	_, _ = db.Collection("orders").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "courierId", Value: 1}, {Key: "status", Value: 1}, {Key: "createdAt", Value: -1}},
		Options: options.Index().SetName("order_courier_status_index"),
	})

	// Short-lived courier location history TTL index (automatically purges old pings)
	locModels := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "courierId", Value: 1}, {Key: "recordedAt", Value: -1}},
			Options: options.Index().SetName("courier_loc_recordedAt_index"),
		},
		{
			Keys:    bson.D{{Key: "expiresAt", Value: 1}},
			Options: options.Index().SetName("courier_loc_expiresAt_ttl").SetExpireAfterSeconds(0),
		},
	}
	for _, m := range locModels {
		if _, err := db.Collection("courier_locations").Indexes().CreateOne(ctx, m); err != nil {
			log.Println("EnsureCourierIndexes location warning:", err)
			return err
		}
	}

	// Notification deduplication TTL index
	notifModels := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "eventKey", Value: 1}},
			Options: options.Index().SetName("notif_eventKey_unique").SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "expiresAt", Value: 1}},
			Options: options.Index().SetName("notif_expiresAt_ttl").SetExpireAfterSeconds(0),
		},
	}
	for _, m := range notifModels {
		if _, err := db.Collection("notification_events").Indexes().CreateOne(ctx, m); err != nil {
			log.Println("EnsureCourierIndexes notif warning:", err)
			return err
		}
	}

	return nil
}

func EnsureMarketingIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sliderIdx := mongo.IndexModel{
		Keys:    bson.D{{Key: "isActive", Value: 1}, {Key: "sortOrder", Value: 1}},
		Options: options.Index().SetName("slider_active_sort_index"),
	}
	if _, err := db.Collection("sliders").Indexes().CreateOne(ctx, sliderIdx); err != nil {
		log.Println("EnsureMarketingIndexes slider warning:", err)
		return err
	}

	campIdx := mongo.IndexModel{
		Keys:    bson.D{{Key: "isActive", Value: 1}, {Key: "priority", Value: -1}},
		Options: options.Index().SetName("campaign_active_priority_index"),
	}
	if _, err := db.Collection("campaigns").Indexes().CreateOne(ctx, campIdx); err != nil {
		log.Println("EnsureMarketingIndexes campaign warning:", err)
		return err
	}

	_, _ = db.Collection("marketing_notifications").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "status", Value: 1}, {Key: "scheduledAt", Value: 1}},
		Options: options.Index().SetName("marketing_notif_schedule_index"),
	})
	_, _ = db.Collection("customer_notifications").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "userId", Value: 1}, {Key: "createdAt", Value: -1}},
		Options: options.Index().SetName("customer_notif_user_created_index"),
	})

	if _, err := db.Collection("coupons").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "code", Value: 1}},
		Options: options.Index().SetName("coupon_code_unique").SetUnique(true),
	}); err != nil {
		log.Println("EnsureMarketingIndexes coupon warning:", err)
		return err
	}
	_, _ = db.Collection("coupon_redemptions").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "orderId", Value: 1}},
		Options: options.Index().SetName("coupon_redemption_order_unique").SetUnique(true),
	})
	_, _ = db.Collection("coupon_redemptions").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "slotKey", Value: 1}},
		Options: options.Index().
			SetName("coupon_redemption_active_slot_unique").
			SetUnique(true).
			SetPartialFilterExpression(bson.M{
				"slotKey": bson.M{"$type": "string"},
				"status":  "redeemed",
			}),
	})
	return nil
}
