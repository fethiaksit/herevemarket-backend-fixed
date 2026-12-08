package middleware

import (
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateLimitRejectsSpoofedForwardingAndBoundsClients(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	limiter := newIPLimiter(2, time.Minute, 2)
	now := time.Unix(100, 0)
	limiter.now = func() time.Time { return now }
	r.GET("/", limiter.handler(), func(c *gin.Context) { c.Status(204) })
	request := func(ip, forwarded string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("X-Forwarded-For", forwarded)
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s/%s status %d want %d", ip, forwarded, w.Code, want)
		}
	}
	request("192.0.2.1", "1.1.1.1", 204)
	request("192.0.2.1", "2.2.2.2", 204)
	request("192.0.2.1", "3.3.3.3", 429)
	request("192.0.2.2", "", 204)
	request("192.0.2.3", "", 429)
	if len(limiter.clients) != 2 {
		t.Fatal("client storage grew beyond limit")
	}
	now = now.Add(time.Minute)
	request("192.0.2.3", "", 204)
	request("127.0.0.1", "192.0.2.4", 204)
}
