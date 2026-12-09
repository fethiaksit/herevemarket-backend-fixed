package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/erp"
	"backend/internal/models"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestCentralFavoritesPreserveLegacyDataAndUseERPPrices(t *testing.T) {
	db := securityTestDB(t)
	ctx := context.Background()
	userID, oldID, unmatched := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	_, err := db.Collection("users").InsertOne(ctx, bson.M{"_id": userID, "passwordHash": "PRESERVE-HASH", "addresses": bson.A{bson.M{"id": "address", "title": "Home", "detail": "Preserve"}}, "favorites": bson.A{oldID, unmatched}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Collection("central_product_mappings").InsertOne(ctx, bson.M{"mongo_id": oldID.Hex(), "erp_id": "7", "reviewed": true})
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"id":"7","name":"Central","sale_price":"10.20","price":"10.20","stock":"3","is_active":true,"is_online_active":true}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/store/products" {
			if r.URL.Query().Get("ids") != "7" {
				t.Error("favorites not batched")
			}
			fmt.Fprintf(w, `{"data":[%s],"pagination":{"page":1,"limit":100,"total":1,"totalPages":1}}`, raw)
		} else {
			fmt.Fprint(w, raw)
		}
	}))
	defer upstream.Close()
	client, _ := erp.NewClient(erp.Config{BaseURL: upstream.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	h := NewCentralCatalogHandler(client, db)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userId", userID); c.Next() })
	r.GET("/favorites", h.Favorites)
	r.POST("/favorites", h.AddFavorite)
	r.DELETE("/favorites/:productId", h.DeleteFavorite)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest("GET", "/favorites", nil))
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"price":10.20`) || !strings.Contains(res.Body.String(), `"unmappedCount":1`) {
		t.Fatalf("favorites failed: %d %s", res.Code, res.Body.String())
	}
	req := httptest.NewRequest("POST", "/favorites", strings.NewReader(`{"productId":"7"}`))
	req.Header.Set("Content-Type", "application/json")
	res = httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("add failed: %d", res.Code)
	}
	var user models.User
	if err = db.Collection("users").FindOne(ctx, bson.M{"_id": userID}).Decode(&user); err != nil {
		t.Fatal(err)
	}
	if user.PasswordHash != "PRESERVE-HASH" || len(user.Addresses) != 1 || len(user.Favorites) != 2 {
		t.Fatal("legacy user data changed")
	}
	var stored bson.M
	_ = db.Collection("users").FindOne(ctx, bson.M{"_id": userID}).Decode(&stored)
	if ids, ok := stored["centralFavorites"].(bson.A); !ok || len(ids) != 1 || ids[0] != "7" {
		t.Fatalf("central string ID not persisted: %v", stored["centralFavorites"])
	}
	res = httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest("DELETE", "/favorites/7", nil))
	if res.Code != 200 {
		t.Fatalf("delete failed: %d", res.Code)
	}
	_ = db.Collection("users").FindOne(ctx, bson.M{"_id": userID}).Decode(&user)
	if len(user.Favorites) != 1 || user.Favorites[0] != unmatched || user.PasswordHash != "PRESERVE-HASH" {
		t.Error("delete removed unrelated legacy data")
	}
}
