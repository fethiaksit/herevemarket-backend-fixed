package middleware

import "github.com/gin-gonic/gin"

// Pause only order acceptance; catalog, fulfillment, collection and outbox remain available.
func CheckoutGate(paused bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if paused {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(503, gin.H{"code": "CHECKOUT_PAUSED", "error": "Sipariş kabulü geçici olarak duraklatıldı. Aynı bilgilerle tekrar deneyin."})
			return
		}
		c.Next()
	}
}
