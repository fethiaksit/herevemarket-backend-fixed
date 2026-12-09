package database

import (
	"context"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"time"
)

func EnsureCentralOrderIndexes(db *mongo.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := db.Collection("orders").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "erpOrderId", Value: 1}}, Options: options.Index().SetName("central_erp_order_unique").SetUnique(true).SetPartialFilterExpression(bson.M{"erpOrderId": bson.M{"$type": "string"}})})
	if err != nil {
		return err
	}
	_, err = db.Collection("central_product_mappings").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "mongo_id", Value: 1}}, Options: options.Index().SetName("reviewed_legacy_product_unique").SetUnique(true).SetPartialFilterExpression(bson.M{"reviewed": true})},
		{Keys: bson.D{{Key: "erp_id", Value: 1}}, Options: options.Index().SetName("central_product_lookup")},
	})
	return err
}
