package handlers

import (
	"bytes"
	"github.com/gin-gonic/gin"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegistrationNeverLogsPasswordOrPayload(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	r := gin.New()
	r.POST("/auth/register", Register(nil, "test", time.Minute))
	req := httptest.NewRequest("POST", "/auth/register", strings.NewReader(`{"password":"PRIVATE-AUTH-PASSWORD","email":"PRIVATE-AUTH-EMAIL"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status=%d", w.Code)
	}
	if strings.Contains(logs.String(), "PRIVATE-AUTH") {
		t.Fatal("registration payload leaked to logs")
	}
}
