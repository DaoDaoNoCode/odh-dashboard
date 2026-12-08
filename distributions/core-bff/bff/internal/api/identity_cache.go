package api

// RHAISTRAT-3163 POC: a short-lived cache of who a token belongs to, for the brand read API only.
// Every open page asks that API about twice a minute while it is visible; without the cache each
// ask, a 304 included, costs a SelfSubjectReview against the API server.

import (
	"crypto/sha256"
	"net/http"
	"sync"
	"time"

	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
	k8s "github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/integrations/kubernetes"
)

const (
	// identityCacheTTL is how long a resolved user name is reused for the same token.
	identityCacheTTL = 60 * time.Second
	// identityCacheSize bounds the number of tokens remembered at once.
	identityCacheSize = 1024
)

type identityCacheEntry struct {
	user    string
	expires time.Time
}

// identityCache remembers, per token, the user name a SelfSubjectReview returned. It keys on a
// SHA-256 of the token and never holds the token itself. Only successful reviews are stored, so a
// rejected token is reviewed again on every request. A nil cache stores nothing.
//
// A token that is revoked keeps reading the brand for at most identityCacheTTL. Use it only for
// routes whose answer is as public as the brand: names and file URLs anyone can fetch.
type identityCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	entries map[[sha256.Size]byte]identityCacheEntry
}

func newIdentityCache(ttl time.Duration, maxEntries int) *identityCache {
	return &identityCache{ttl: ttl, max: maxEntries, now: time.Now,
		entries: map[[sha256.Size]byte]identityCacheEntry{}}
}

// identityKey hashes what decides who a request runs as: the token, and whether the request falls
// back to the development kubeconfig instead of it.
func identityKey(id *k8s.RequestIdentity) [sha256.Size]byte {
	fallback := "0"
	if id.DevFallback {
		fallback = "1"
	}
	return sha256.Sum256([]byte(fallback + "\x00" + id.Token.Raw()))
}

// get returns the cached user name for id, if one is cached and not expired.
func (c *identityCache) get(id *k8s.RequestIdentity) (string, bool) {
	if c == nil || id == nil {
		return "", false
	}
	key := identityKey(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return "", false
	}
	if !c.now().Before(e.expires) {
		delete(c.entries, key)
		return "", false
	}
	return e.user, true
}

// put stores the user name a successful review returned for id. When the cache is full it drops
// expired entries first, then the entry that expires soonest.
func (c *identityCache) put(id *k8s.RequestIdentity, user string) {
	if c == nil || id == nil || user == "" || c.max <= 0 {
		return
	}
	key := identityKey(id)
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; !ok && len(c.entries) >= c.max {
		var oldest [sha256.Size]byte
		var oldestAt time.Time
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
				continue
			}
			if oldestAt.IsZero() || e.expires.Before(oldestAt) {
				oldest, oldestAt = k, e.expires
			}
		}
		if len(c.entries) >= c.max {
			delete(c.entries, oldest)
		}
	}
	c.entries[key] = identityCacheEntry{user: user, expires: now.Add(c.ttl)}
}

// size is the number of entries held, expired ones included until they are dropped.
func (c *identityCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// secureCachedRoute is secureRoute with the caller's user name taken from cache when the same
// token was reviewed within the cache's TTL. The request still needs a credential, a token the API
// server rejected is never cached, and every request still gets its audit line.
func (app *App) secureCachedRoute(cache *identityCache, next httprouter.Handle) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
		if identity, ok := r.Context().Value(constants.RequestIdentityKey).(*k8s.RequestIdentity); ok {
			if user, hit := cache.get(identity); hit {
				app.emitAuditLog(user, r, false, false)
				next(w, r, ps)
				return
			}
		}
		username, _, identity, ok := app.resolveRequestAuth(w, r, false)
		if !ok {
			return
		}
		cache.put(identity, username)
		app.emitAuditLog(username, r, false, false)
		next(w, r, ps)
	}
}
