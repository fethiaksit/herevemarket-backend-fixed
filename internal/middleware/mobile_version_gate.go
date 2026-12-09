package middleware

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// MobileVersionGate rejects legacy mobile checkout requests older than minVersion
// without fabricating idempotency keys on the server.
func MobileVersionGate(minVersion string) gin.HandlerFunc {
	minVersion = strings.TrimSpace(minVersion)
	return func(c *gin.Context) {
		if minVersion == "" {
			c.Next()
			return
		}
		source := strings.ToUpper(strings.TrimSpace(c.GetHeader("X-Order-Source")))
		platform := strings.ToUpper(strings.TrimSpace(c.GetHeader("X-Client-Platform")))
		isMobile := source == "MOBILE" || platform == "MOBILE" || (source == "" && platform == "" && strings.TrimSpace(c.GetHeader("Idempotency-Key")) == "")
		if !isMobile {
			c.Next()
			return
		}
		clientVersion := strings.TrimSpace(c.GetHeader("X-App-Version"))
		caps := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Client-Capabilities")))
		hasIdempotencyCap := strings.Contains(caps, "idempotency-v1")
		if clientVersion == "" || compareSemver(clientVersion, minVersion) < 0 || !hasIdempotencyCap {
			c.AbortWithStatusJSON(http.StatusUpgradeRequired, gin.H{
				"success":    false,
				"code":       "CLIENT_UPDATE_REQUIRED",
				"error":      "Devam etmek için HereveMarket uygulamasını güncelleyin.",
				"minVersion": minVersion,
			})
			return
		}
		c.Next()
	}
}

func compareSemver(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemverParts(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err == nil && n >= 0 {
			out[i] = n
		}
	}
	return out
}
