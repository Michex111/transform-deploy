package api

import (
	"encoding/json"
	"net/http"
	"strings"
)

// CLIConfig answers GET /api/v1/cli/config without authentication: what the `transform` command needs to
// sign a user in (which identity provider, which audience and scopes), so the only thing a user has to
// know is this server's address. Nothing here is secret: it is the same as the public login redirect.
func (s *Server) CLIConfig(w http.ResponseWriter, _ *http.Request) {
	audience := ""
	if len(s.Cfg.Audiences) > 0 {
		audience = s.Cfg.Audiences[0]
	}
	scopes := []string{"openid", "profile", "email", "offline_access"}
	if sc := strings.TrimSpace(s.Cfg.RequiredAPIScope); sc != "" {
		scopes = append(scopes, sc)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer":   s.Cfg.IssuerURL,
		"audience": audience,
		"scope":    strings.Join(scopes, " "),
		"api":      1,
	})
}
