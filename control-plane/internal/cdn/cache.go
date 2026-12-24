package cdn

import (
	"container/list"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// The edge cache: each router keeps the responses services allow shared caches to keep, in memory, bounded in bytes,
// least recently used first out. A response is kept only when it says so for shared caches (CDN-Cache-Control's
// max-age, or Cache-Control's s-maxage; a plain max-age is for browsers), is a 200 to a GET without credentials, sets
// no cookie, and varies at most by encoding. Its Cache-Tag header names tags it can be purged by and is not sent on.

// MaxEntryBytes is the largest response the cache keeps.
const MaxEntryBytes = 4 << 20

// CacheTagHeader is where a service names a response's cache tags (comma-separated).
const CacheTagHeader = "Cache-Tag"

// Entry is one kept response.
type Entry struct {
	Status  int
	Header  http.Header
	Body    []byte
	Stored  time.Time
	Expires time.Time
	Tags    []string
	Env     uuid.UUID
	Path    string
	key     string
}

func (e *Entry) size() int64 {
	n := int64(len(e.Body) + len(e.key) + 256)
	for k, vs := range e.Header {
		n += int64(len(k))
		for _, v := range vs {
			n += int64(len(v))
		}
	}
	return n
}

// Cache is one router's edge cache.
type Cache struct {
	mu    sync.Mutex
	max   int64
	size  int64
	lru   *list.List // of *Entry, most recent first
	items map[string]*list.Element
}

// NewCache returns a cache of at most maxBytes.
func NewCache(maxBytes int64) *Cache {
	return &Cache{max: maxBytes, lru: list.New(), items: map[string]*list.Element{}}
}

// Key is what a request is kept under: the service environment, the host, the path with its query, and whether the
// client takes gzip (services may answer differently).
func Key(env uuid.UUID, host, uri, acceptEncoding string) string {
	enc := ""
	if strings.Contains(acceptEncoding, "gzip") {
		enc = "gzip"
	}
	return env.String() + "\x00" + strings.ToLower(host) + "\x00" + uri + "\x00" + enc
}

// Get returns the fresh entry for key.
func (c *Cache) Get(key string, now time.Time) (*Entry, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*Entry)
	if !now.Before(e.Expires) {
		c.remove(el)
		return nil, false
	}
	c.lru.MoveToFront(el)
	return e, true
}

// Put keeps e under key, making room as needed.
func (c *Cache) Put(key string, e *Entry) {
	if c == nil || c.max <= 0 {
		return
	}
	e.key = key
	sz := e.size()
	if sz > c.max/4 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.remove(el)
	}
	for c.size+sz > c.max && c.lru.Len() > 0 {
		c.remove(c.lru.Back())
	}
	c.items[key] = c.lru.PushFront(e)
	c.size += sz
}

func (c *Cache) remove(el *list.Element) {
	e := el.Value.(*Entry)
	c.lru.Remove(el)
	delete(c.items, e.key)
	c.size -= e.size()
}

// Len is how many responses are kept.
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

// Purge removes a service environment's entries: those with any of the tags (kind tag), those whose path is one of
// the targets or under one ending in / (kind path), or all of them.
func (c *Cache) Purge(env uuid.UUID, kind string, targets []string) int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for el := c.lru.Front(); el != nil; {
		next := el.Next()
		e := el.Value.(*Entry)
		if e.Env == env && purges(e, kind, targets) {
			c.remove(el)
			n++
		}
		el = next
	}
	return n
}

func purges(e *Entry, kind string, targets []string) bool {
	switch kind {
	case "all":
		return true
	case "tag":
		for _, t := range targets {
			for _, have := range e.Tags {
				if have == t {
					return true
				}
			}
		}
	case "path":
		for _, t := range targets {
			if e.Path == t || (strings.HasSuffix(t, "/") && strings.HasPrefix(e.Path, t)) {
				return true
			}
		}
	}
	return false
}

// Cacheable says whether a request may be answered from the cache at all.
func Cacheable(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Header.Get("Authorization") == "" && r.Header.Get("Range") == ""
}

// Storable returns how long a response may be kept, or false.
func Storable(status int, h http.Header) (time.Duration, bool) {
	if status != http.StatusOK || len(h.Values("Set-Cookie")) > 0 {
		return 0, false
	}
	for _, v := range h.Values("Vary") {
		for _, f := range strings.Split(v, ",") {
			if f = strings.TrimSpace(f); f != "" && !strings.EqualFold(f, "Accept-Encoding") {
				return 0, false
			}
		}
	}
	if ttl, ok := directive(h.Get("CDN-Cache-Control"), "max-age"); ok {
		return ttl, ttl > 0
	}
	cc := strings.ToLower(h.Get("Cache-Control"))
	for _, f := range strings.Split(cc, ",") {
		switch strings.TrimSpace(f) {
		case "no-store", "private", "no-cache":
			return 0, false
		}
	}
	ttl, ok := directive(cc, "s-maxage")
	return ttl, ok && ttl > 0
}

func directive(header, name string) (time.Duration, bool) {
	for _, f := range strings.Split(strings.ToLower(header), ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(f), "=")
		if ok && k == name {
			n, err := strconv.Atoi(strings.Trim(v, `"`))
			if err != nil || n < 0 {
				return 0, false
			}
			return time.Duration(min(n, 365*24*3600)) * time.Second, true
		}
	}
	return 0, false
}

// Tags reads a response's cache tags.
func Tags(h http.Header) []string {
	var out []string
	for _, v := range h.Values(CacheTagHeader) {
		for _, t := range strings.Split(v, ",") {
			if t = strings.TrimSpace(t); t != "" && len(t) <= 256 && len(out) < 64 {
				out = append(out, t)
			}
		}
	}
	return out
}
