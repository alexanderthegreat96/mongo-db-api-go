package api

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// rateLimiter gives every client its own token bucket: "burst" requests at
// once, refilled at "perMinute". The state is kept in memory, per process.
type rateLimiter struct {
	perMinute int
	burst     int

	mu        sync.Mutex
	clients   map[string]*client
	lastSweep time.Time
}

type client struct {
	bucket   *rate.Limiter
	lastSeen time.Time
}

func newRateLimiter(perMinute, burst int) *rateLimiter {
	return &rateLimiter{perMinute: perMinute, burst: burst, clients: make(map[string]*client)}
}

// allow takes one token. When there is none it returns how long to wait.
func (l *rateLimiter) allow(id string, now time.Time) (bool, time.Duration) {
	if l.perMinute <= 0 {
		return true, 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)

	entry, ok := l.clients[id]
	if !ok {
		entry = &client{bucket: rate.NewLimiter(rate.Limit(float64(l.perMinute)/60), l.burst)}
		l.clients[id] = entry
	}
	entry.lastSeen = now

	reservation := entry.bucket.ReserveN(now, 1)
	if delay := reservation.DelayFrom(now); delay > 0 {
		reservation.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// sweep forgets clients whose bucket is full again, so the map cannot grow
// without bound.
func (l *rateLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	refill := time.Duration(float64(l.burst) / float64(l.perMinute) * float64(time.Minute))
	for id, entry := range l.clients {
		if now.Sub(entry.lastSeen) > refill {
			delete(l.clients, id)
		}
	}
}

// check answers with a 429 and returns false when the client is over its limit.
func (l *rateLimiter) check(c *gin.Context, id string) bool {
	allowed, wait := l.allow(id, time.Now())
	if allowed {
		return true
	}
	c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"status": false, "error": "Rate limit exceeded"})
	return false
}
