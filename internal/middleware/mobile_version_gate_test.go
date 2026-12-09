package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMobileVersionGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/orders", MobileVersionGate("1.0.1"), func(c *gin.Context) {
		c.JSON(http.StatusCreated, gin.H{"ok": true})
	})

	// Legacy mobile without X-App-Version -> 426
	req := httptest.NewRequest(http.MethodPost, "/orders", nil)
	req.Header.Set("X-Order-Source", "MOBILE")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUpgradeRequired {
		t.Fatalf("expected 426 for legacy mobile without version, got %d", w.Code)
	}

	// Outdated mobile 1.0.0 -> 426
	req = httptest.NewRequest(http.MethodPost, "/orders", nil)
	req.Header.Set("X-Order-Source", "MOBILE")
	req.Header.Set("X-App-Version", "1.0.0")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUpgradeRequired {
		t.Fatalf("expected 426 for outdated mobile 1.0.0, got %d", w.Code)
	}

	// 1.1.0 without idempotency-v1 capability -> 426
	req = httptest.NewRequest(http.MethodPost, "/orders", nil)
	req.Header.Set("X-Order-Source", "MOBILE")
	req.Header.Set("X-App-Version", "1.1.0")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUpgradeRequired {
		t.Fatalf("expected 426 when idempotency-v1 capability is missing, got %d", w.Code)
	}

	// Current mobile 1.1.0 with capability -> 201
	req = httptest.NewRequest(http.MethodPost, "/orders", nil)
	req.Header.Set("X-Order-Source", "MOBILE")
	req.Header.Set("X-App-Version", "1.1.0")
	req.Header.Set("X-Client-Capabilities", "idempotency-v1,abs-img-v1")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for current mobile 1.1.0 with capability, got %d", w.Code)
	}

	// Web checkout -> 201
	req = httptest.NewRequest(http.MethodPost, "/orders", nil)
	req.Header.Set("X-Order-Source", "WEB")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for web, got %d", w.Code)
	}
}
