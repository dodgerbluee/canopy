package identity

import (
	"sort"
	"sync"
	"time"
)

// Limiter is a sliding-window login limiter with bounded memory: the key
// map is pruned on every call and hard-capped, so an attacker spraying
// source addresses cannot grow server memory (02-architecture: "bounded
// memory"). Not shared across processes; v1 runs a single API process.
type Limiter struct {
	mu         sync.Mutex
	hits       map[string][]time.Time
	limit      int
	window     time.Duration
	maxEntries int
	now        func() time.Time
}

// NewLoginLimiter allows limit attempts per 15 minutes per key. Keys that
// clients can make up freely, such as addresses, need a limiter of their own:
// see NewSibling.
func NewLoginLimiter(limit int) *Limiter {
	return &Limiter{
		hits:       map[string][]time.Time{},
		limit:      limit,
		window:     15 * time.Minute,
		maxEntries: 10_000,
		now:        time.Now,
	}
}

// NewSibling has the same limit and window but its own memory, so filling one
// never pushes counters out of the other.
func (l *Limiter) NewSibling() *Limiter { return NewLoginLimiter(l.limit) }

// Allow counts an attempt, unless the key has used up its limit.
func (l *Limiter) Allow(key string) bool { return l.take(key, l.limit) }

// AllowFew is Allow with a third of the usual limit.
func (l *Limiter) AllowFew(key string) bool { return l.take(key, max(1, l.limit/3)) }

// AllowMany is Allow with ten times the usual limit.
func (l *Limiter) AllowMany(key string) bool { return l.take(key, 10*l.limit) }

// Refund takes back the last attempt, which turned out not to be one.
func (l *Limiter) Refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.hits[key]); n > 1 {
		l.hits[key] = l.hits[key][:n-1]
	} else {
		delete(l.hits, key)
	}
}

// Forget clears a key once whoever used it has proved who they are.
func (l *Limiter) Forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

func (l *Limiter) take(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)

	recent := l.hits[key]
	kept := recent[:0]
	for _, t := range recent {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= limit {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)

	if len(l.hits) > l.maxEntries {
		l.pruneLocked(cutoff)
	}
	return true
}

func (l *Limiter) pruneLocked(cutoff time.Time) {
	type entry struct {
		key  string
		last time.Time
		hits int
	}
	ents := make([]entry, 0, len(l.hits))
	for k, ts := range l.hits {
		if last := ts[len(ts)-1]; last.After(cutoff) {
			ents = append(ents, entry{k, last, len(ts)})
		} else {
			delete(l.hits, k)
		}
	}
	if len(ents) <= l.maxEntries {
		return
	}
	// Still full: drop the keys with the fewest attempts, oldest first. Made-up
	// names have one each, so they never push out an account being guessed at.
	// A tenth goes at once, so a flood does not sort the map on every request.
	sort.Slice(ents, func(i, j int) bool {
		if ents[i].hits != ents[j].hits {
			return ents[i].hits < ents[j].hits
		}
		return ents[i].last.Before(ents[j].last)
	})
	for _, e := range ents[:len(ents)-l.maxEntries*9/10] {
		delete(l.hits, e.key)
	}
}
