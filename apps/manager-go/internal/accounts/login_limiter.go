package accounts

import (
	"crypto/sha256"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

type loginWindow struct {
	start time.Time
	count int
}

// LoginLimiter bounds management password work by source, account and global
// concurrency. Its zero value is ready for use.
type LoginLimiter struct {
	mu      sync.Mutex
	windows map[string]loginWindow
	active  int
	now     func() time.Time
}

// Acquire admits management login/setup work and returns an idempotent release
// function. Callers pass RemoteAddr rather than trusting forwarding headers;
// reverse proxies should enforce their own per-client limits when they hide it.
func (l *LoginLimiter) Acquire(address, username string) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	if l.windows == nil {
		l.windows = map[string]loginWindow{}
	}
	for key, w := range l.windows {
		if now.Sub(w.start) >= time.Minute {
			delete(l.windows, key)
		}
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	identity := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	keys := []string{"ip:" + host, fmt.Sprintf("account:%s:%x", host, identity)}
	limits := []int{120, 10}
	if l.active >= 4 {
		return nil, false
	}
	missing := 0
	for i, key := range keys {
		w, exists := l.windows[key]
		if w.count >= limits[i] {
			return nil, false
		}
		if !exists {
			missing++
		}
	}
	if len(l.windows)+missing > 4096 {
		return nil, false
	}
	for _, key := range keys {
		w := l.windows[key]
		if w.start.IsZero() {
			w.start = now
		}
		w.count++
		l.windows[key] = w
	}
	l.active++
	var once sync.Once
	return func() { once.Do(func() { l.mu.Lock(); l.active--; l.mu.Unlock() }) }, true
}
