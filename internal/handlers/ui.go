package handlers

import (
	"strings"

	"github.com/gin-gonic/gin"
)

func Home() gin.HandlerFunc {
	return func(c *gin.Context) {
		prefix := strings.TrimSuffix(strings.TrimSpace(c.GetHeader("X-Forwarded-Prefix")), "/")
		if prefix != "" && !strings.HasPrefix(prefix, "/") {
			prefix = "/" + prefix
		}
		c.Redirect(302, prefix+"/admin/login")
	}
}
