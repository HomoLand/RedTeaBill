package api

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/auth"
)

const (
	authRateLimitMax    = 10
	authRateLimitWindow = 5 * time.Minute
	authRateMaxEntries  = 4096
)

type rateBucket struct {
	count   int
	resetAt time.Time
}

type ipRateLimiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	buckets map[string]rateBucket
}

func newIPRateLimiter(max int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{
		max:     max,
		window:  window,
		buckets: make(map[string]rateBucket),
	}
}

func (l *ipRateLimiter) allow(ip string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	// Bounded cleanup when map grows large.
	if len(l.buckets) >= authRateMaxEntries {
		for k, b := range l.buckets {
			if now.After(b.resetAt) {
				delete(l.buckets, k)
			}
		}
		if len(l.buckets) >= authRateMaxEntries {
			// Evict oldest-expiring single bucket to keep memory bounded.
			var evictKey string
			var evictTime time.Time
			for k, b := range l.buckets {
				if evictKey == "" || b.resetAt.Before(evictTime) {
					evictKey = k
					evictTime = b.resetAt
				}
			}
			if evictKey != "" {
				delete(l.buckets, evictKey)
			}
		}
	}

	b, ok := l.buckets[ip]
	if !ok || now.After(b.resetAt) {
		l.buckets[ip] = rateBucket{count: 1, resetAt: now.Add(l.window)}
		return true, 0
	}
	if b.count >= l.max {
		retryAfter := int(b.resetAt.Sub(now).Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return false, retryAfter
	}
	b.count++
	l.buckets[ip] = b
	return true, 0
}

func authRateLimitMiddleware(limiter *ipRateLimiter, authSvc *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := auth.ClientIP(r, authSvc.GetSSOConfig(r.Context()).TrustedProxies)
			if ip == "" {
				ip = "unknown"
			}
			if ok, retryAfter := limiter.allow(ip, time.Now().UTC()); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				writeJSON(w, http.StatusTooManyRequests, map[string]string{
					"error": fmt.Sprintf("too many requests; retry in %ds", retryAfter),
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
