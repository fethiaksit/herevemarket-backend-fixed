package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/config"
	"backend/internal/models"
)

const (
	PushEventOrderAssigned   = "order_assigned"
	PushEventOrderReassigned = "order_reassigned"
	PushEventOrderCancelled  = "order_cancelled"
	PushEventOrderReady      = "order_ready"
	PushEventNoteUpdated     = "order_note_updated"
)

func IsValidExpoPushToken(token string) bool {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) < 16 || len(trimmed) > 256 {
		return false
	}
	return strings.HasPrefix(trimmed, "ExponentPushToken[") || strings.HasPrefix(trimmed, "ExpoPushToken[")
}

// DispatchCourierPushNotification deduplicates delivery events and dispatches sanitized
// (ZERO PII: no address, phone, or delivery code) Expo push messages to registered courier devices.
func DispatchCourierPushNotification(
	ctx context.Context,
	db *mongo.Database,
	courierID primitive.ObjectID,
	orderID primitive.ObjectID,
	eventType string,
	dedupKey string,
	title string,
	body string,
) {
	if db == nil || courierID.IsZero() || orderID.IsZero() {
		return
	}

	now := time.Now()
	if strings.TrimSpace(dedupKey) == "" {
		dedupKey = fmt.Sprintf("%s:%s:%s:%d", orderID.Hex(), courierID.Hex(), eventType, now.Unix()/30)
	}

	// Deduplication guard: unique eventKey prevents duplicate notifications for the same event
	_, err := db.Collection("notification_events").InsertOne(ctx, models.NotificationEvent{
		EventKey:  dedupKey,
		CourierID: courierID,
		OrderID:   orderID,
		EventType: eventType,
		SentAt:    now,
		ExpiresAt: now.Add(24 * time.Hour),
	})
	if err != nil {
		// Already dispatched (duplicate key) or transient DB error -> skip safely
		return
	}

	var courier models.Courier
	if err := db.Collection("couriers").FindOne(ctx, bson.M{"_id": courierID, "isActive": true}).Decode(&courier); err != nil {
		return
	}
	if len(courier.PushTokens) == 0 {
		return
	}

	// Skip live external Expo HTTP calls during local/test runs unless explicitly configured
	endpoint := strings.TrimSpace(os.Getenv("EXPO_PUSH_ENDPOINT"))
	if endpoint == "" {
		if config.AppEnv.Environment == "test" || config.AppEnv.Environment == "development" {
			return
		}
		endpoint = "https://exp.host/--/api/v2/push/send"
	}

	orderCode := buildOrderCode(orderID)
	messages := make([]map[string]interface{}, 0, len(courier.PushTokens))
	sentTokens := make([]string, 0, len(courier.PushTokens))
	for _, pt := range courier.PushTokens {
		if !IsValidExpoPushToken(pt.Token) {
			continue
		}
		sentTokens = append(sentTokens, pt.Token)
		messages = append(messages, map[string]interface{}{
			"to":       pt.Token,
			"title":    title,
			"body":     body,
			"sound":    "default",
			"priority": "high",
			"data": map[string]interface{}{
				"orderId":   orderID.Hex(),
				"orderCode": orderCode,
				"eventType": eventType,
			},
		})
	}
	if len(messages) == 0 {
		return
	}

	payloadBytes, err := json.Marshal(messages)
	if err != nil {
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	var expoResp struct {
		Data []struct {
			Status  string `json:"status"`
			Details struct {
				Error string `json:"error"`
			} `json:"details"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&expoResp); err != nil {
		return
	}

	// Clean up DeviceNotRegistered / invalid push tokens automatically
	invalidTokens := make([]string, 0)
	for i, ticket := range expoResp.Data {
		if i < len(sentTokens) && ticket.Status == "error" &&
			(ticket.Details.Error == "DeviceNotRegistered" || ticket.Details.Error == "InvalidCredentials") {
			invalidTokens = append(invalidTokens, sentTokens[i])
		}
	}
	if len(invalidTokens) > 0 {
		_, _ = db.Collection("couriers").UpdateOne(
			ctx,
			bson.M{"_id": courierID},
			bson.M{"$pull": bson.M{"pushTokens": bson.M{"token": bson.M{"$in": invalidTokens}}}},
		)
	}
}
