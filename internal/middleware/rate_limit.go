package middleware

import (
	"github.com/gin-gonic/gin"
	"strconv"
	"sync"
	"time"
)

type rateEntry struct {
	until time.Time
	count int
}
type ipLimiter struct {
	mu              sync.Mutex
	clients         map[string]rateEntry
	limit, capacity int
	window          time.Duration
	now             func() time.Time
}

func newIPLimiter(limit int, window time.Duration, capacity int) *ipLimiter {
	return &ipLimiter{clients: make(map[string]rateEntry), limit: limit, capacity: capacity, window: window, now: time.Now}
}

// Each route family shares a quota. Unknown clients fail closed at capacity;
// a stream of distinct IPs cannot grow memory without bound.
func RateLimit(limit int, window time.Duration) gin.HandlerFunc {
	return newIPLimiter(limit, window, 10000).handler()
}

func (l *ipLimiter) handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		now := l.now()
		key := c.ClientIP()
		l.mu.Lock()
		entry, exists := l.clients[key]
		if !exists && len(l.clients) >= l.capacity {
			for ip, e := range l.clients {
				if !now.Before(e.until) {
					delete(l.clients, ip)
				}
			}
		}
		allowed := exists || len(l.clients) < l.capacity
		if allowed {
			if !now.Before(entry.until) {
				entry = rateEntry{until: now.Add(l.window)}
			}
			allowed = entry.count < l.limit
			if allowed {
				entry.count++
				l.clients[key] = entry
			}
		}
		l.mu.Unlock()
		if !allowed {
			c.Header("Retry-After", strconv.Itoa(int(l.window.Seconds())+1))
			c.AbortWithStatusJSON(429, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
