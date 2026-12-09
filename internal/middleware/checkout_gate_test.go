package middleware

import (
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"testing"
)

func TestCheckoutPauseStopsNewWritesWithoutStoppingAdminOrCatalog(t *testing.T) {
	for _, paused := range []bool{true, false} {
		r := gin.New()
		writes := 0
		r.POST("/orders", CheckoutGate(paused), func(c *gin.Context) { writes++; c.Status(201) })
		r.GET("/products", func(c *gin.Context) { c.Status(200) })
		r.POST("/admin/collect", func(c *gin.Context) { c.Status(200) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/orders", nil))
		if paused {
			if w.Code != 503 || writes != 0 {
				t.Fatal("paused checkout reached writer")
			}
		} else if w.Code != 201 || writes != 1 {
			t.Fatal("enabled checkout failed")
		}
		for _, route := range []struct{ method, path string }{{"GET", "/products"}, {"POST", "/admin/collect"}} {
			w = httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(route.method, route.path, nil))
			if w.Code != 200 {
				t.Fatal("pause affected fulfillment/catalog")
			}
		}
	}
}
