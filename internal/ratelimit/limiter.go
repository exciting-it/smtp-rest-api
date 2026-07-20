// Package ratelimit provides a single process-wide token bucket for the
// whole server, sized for the expected traffic from a handful of Cloudflare
// Workers rather than per-client tracking.
package ratelimit

import "golang.org/x/time/rate"

// Limiter wraps golang.org/x/time/rate, with rps<=0 disabling limiting
// entirely (RATE_LIMIT_RPS=0 in config).
type Limiter struct {
	limiter *rate.Limiter
	enabled bool
}

func New(rps float64, burst int) *Limiter {
	if rps <= 0 {
		return &Limiter{enabled: false}
	}
	return &Limiter{limiter: rate.NewLimiter(rate.Limit(rps), burst), enabled: true}
}

// Allow reports whether a request may proceed right now.
func (l *Limiter) Allow() bool {
	if !l.enabled {
		return true
	}
	return l.limiter.Allow()
}
