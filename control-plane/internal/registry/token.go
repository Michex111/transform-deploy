package registry

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// TokenServer is the registry's token endpoint (the "realm" in its configuration).
type TokenServer struct {
	Key     *Key
	Tickets Tickets
	Service string        // must match the registry's auth.token.service
	Issuer  string        // must match the registry's auth.token.issuer
	TTL     time.Duration // lifetime of a token; zero means five minutes
	Log     *slog.Logger
	Now     func() time.Time
}

// ServeHTTP implements http.Handler for GET /registry/token.
func (s *TokenServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	q := r.URL.Query()
	if svc := q.Get("service"); svc != "" && svc != s.Service {
		http.Error(w, "unknown service", http.StatusBadRequest)
		return
	}
	var asked []Access
	for _, sc := range q["scope"] {
		// Docker clients may join several scopes with a space.
		for _, one := range splitScopes(sc) {
			if a, ok := ParseScope(one); ok {
				asked = append(asked, a)
			}
		}
		if len(asked) > 32 {
			http.Error(w, "too many scopes", http.StatusBadRequest)
			return
		}
	}

	var access []Access
	subject := "anonymous"
	if _, pass, ok := r.BasicAuth(); ok {
		tk, err := s.Tickets.Parse(pass, now)
		if err != nil {
			// The same answer for a forged, expired or malformed ticket.
			w.Header().Set("WWW-Authenticate", `Basic realm="transform registry"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		subject = tk.Subject
		access = Narrow(asked, tk.Grants)
	}
	ttl := s.TTL
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	tok, err := s.Key.Issue(s.Issuer, s.Service, subject, access, ttl, now)
	if err != nil {
		if s.Log != nil {
			s.Log.ErrorContext(r.Context(), "issue registry token", "err", err)
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token": tok, "access_token": tok, "expires_in": int(ttl.Seconds()), "issued_at": now.UTC().Format(time.RFC3339),
	})
}

func splitScopes(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ' ' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}
