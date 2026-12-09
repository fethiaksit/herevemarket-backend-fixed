package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/erp"
	"github.com/gin-gonic/gin"
)

func TestCentralCatalogOutageDoesNotReadMongoOrReturnFakeProducts(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		fmt.Fprint(w, `{"error":"PRIVATE-DB-INFO"}`)
	}))
	defer upstream.Close()
	client, err := erp.NewClient(erp.Config{BaseURL: upstream.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	h := NewCentralCatalogHandler(client, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/products", h.List)
	r.GET("/products/:id", h.Get)
	for _, path := range []string{"/products", "/products/1"} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest("GET", path, nil))
		if res.Code != 503 || strings.Contains(res.Body.String(), "PRIVATE") {
			t.Errorf("unsafe response %d %s", res.Code, res.Body.String())
		}
	}
}

func TestCentralCatalogKeepsLegacyListAndPaginationShapes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[],"pagination":{"page":1,"limit":20,"total":0,"totalPages":0}}`)
	}))
	defer upstream.Close()
	client, _ := erp.NewClient(erp.Config{BaseURL: upstream.URL, Token: strings.Repeat("s", 32), AllowLocalHTTP: true})
	h := NewCentralCatalogHandler(client, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/products", h.List)
	for _, test := range []struct{ path, prefix string }{{"/products", "["}, {"/products?page=1", "{"}} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest("GET", test.path, nil))
		if res.Code != 200 || !strings.HasPrefix(res.Body.String(), test.prefix) {
			t.Errorf("shape changed: %d %s", res.Code, res.Body.String())
		}
	}
}

func TestCentralCatalogOwnershipRejectsSecondaryProductWrites(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	admin := r.Group("/admin/api")
	admin.Use(CentralCatalogOwnership())
	admin.POST("/products", func(c *gin.Context) { t.Error("secondary Mongo catalog mutation executed"); c.Status(201) })
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest("POST", "/admin/api/products", nil))
	if res.Code != 409 {
		t.Fatalf("expected ERP ownership rejection, got %d", res.Code)
	}
}
