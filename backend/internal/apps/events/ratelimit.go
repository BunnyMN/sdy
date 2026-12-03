package events

// Per-person rate limits for the routes members use at the event itself.
//
// The platform's limiter (nexus.RateLimit) counts by IP address. At an event
// that is the wrong unit: hundreds of people reach the server from the venue's
// Wi-Fi, or from a mobile carrier's shared address (carrier-grade NAT), and a
// budget meant for one person — ten check-ins a minute — would turn most of
// the room away. These routes are signed in, so they are limited per person
// instead: each member gets their own budget, whoever shares their network.
//
// In memory, per process. SDY runs one backend replica (docs/MZH.md); with
// more, each replica would grant the budget once — still a per-person bound,
// just a looser one.

import (
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"golang.org/x/time/rate"
)

// personLimitsOff is set by the database tests, which drive one person through
// a route many times on purpose — the way nexus.RateLimit is unlimited there
// for want of a limiter.
var personLimitsOff atomic.Bool

type personLimiter struct {
	every rate.Limit
	burst int

	mu      sync.Mutex
	people  map[string]*personBucket
	cleaned time.Time
}

type personBucket struct {
	limiter *rate.Limiter
	seen    time.Time
}

func newPersonLimiter(perMinute float64, burst int) *personLimiter {
	return &personLimiter{every: rate.Limit(perMinute / 60), burst: burst, people: map[string]*personBucket{}}
}

func (p *personLimiter) allow(person string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	// Forget people idle for ten minutes, at most once a minute.
	if now.Sub(p.cleaned) > time.Minute {
		for id, b := range p.people {
			if now.Sub(b.seen) > 10*time.Minute {
				delete(p.people, id)
			}
		}
		p.cleaned = now
	}
	b, ok := p.people[person]
	if !ok {
		b = &personBucket{limiter: rate.NewLimiter(p.every, p.burst)}
		p.people[person] = b
	}
	b.seen = now
	return b.limiter.Allow()
}

// perPerson limits a signed-in route per caller. A request without a person
// is left to the permission gate in front of it, which refuses it.
func perPerson(perMinute float64, burst int) func(http.Handler) http.Handler {
	limiter := newPersonLimiter(perMinute, burst)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, err := nexus.UserFromContext(r.Context())
			if err == nil && !personLimitsOff.Load() && !limiter.allow(claims.UserID) {
				w.Header().Set("Retry-After", "10")
				nexus.Error(w, http.StatusTooManyRequests, "too many requests: rate limit exceeded, try again later")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
