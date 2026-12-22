package fakeoidc

import (
	"encoding/json"
	"net/http"
	"strings"

	jose "github.com/go-jose/go-jose/v4"
)

// Account is a user of the fake's account API (/api/users/...), which the dashboard's own sign-in calls.
type Account struct {
	Sub, Username, Email, Password, DisplayName string
	Verified, Inactive                          bool
}

// Mail is an email the fake would have sent: the app it links to and the token in the link.
type Mail struct{ Kind, To, App, Token string }

type accounts struct {
	byName       map[string]*Account
	mails        []Mail
	requireEmail bool
	down         int // when set, the account API answers this status
}

// AddAccount adds an account that can sign in with its password.
func (s *Server) AddAccount(a Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acct.byName[strings.ToLower(a.Username)] = &a
}

// RequireEmailVerification makes new accounts confirm their address before they can sign in.
func (s *Server) RequireEmailVerification() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acct.requireEmail = true
}

// AccountsDown makes the account API answer status (0 restores it).
func (s *Server) AccountsDown(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acct.down = status
}

// Mails returns the emails sent so far.
func (s *Server) Mails() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Mail(nil), s.acct.mails...)
}

// find returns the account with this username or email. The caller holds s.mu.
func (s *Server) find(name string) *Account {
	name = strings.ToLower(name)
	if a := s.acct.byName[name]; a != nil {
		return a
	}
	for _, a := range s.acct.byName {
		if strings.ToLower(a.Email) == name {
			return a
		}
	}
	return nil
}

func (s *Server) send(kind string, a *Account, app string) {
	s.acct.mails = append(s.acct.mails, Mail{Kind: kind, To: a.Email, App: app, Token: kind + "-" + randToken(12)})
}

// spend returns the account a mailed token belongs to and forgets the token. The caller holds s.mu.
func (s *Server) spend(kind, token string) *Account {
	for i, m := range s.acct.mails {
		if m.Kind == kind && m.Token == token && token != "" {
			s.acct.mails[i].Token = ""
			return s.find(m.To)
		}
	}
	return nil
}

func coded(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"detail": map[string]any{"code": code, "message": code}})
}

func (s *Server) accountRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h func(w http.ResponseWriter, r *http.Request, body map[string]string)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.acct.down != 0 {
				w.WriteHeader(s.acct.down)
				return
			}
			body := map[string]string{}
			if r.Header.Get("Content-Type") == "application/json" {
				_ = json.NewDecoder(r.Body).Decode(&body)
			} else if r.ParseForm() == nil {
				for k := range r.PostForm {
					body[k] = r.PostForm.Get(k)
				}
			}
			h(w, r, body)
		})
	}

	handle("POST /api/users/token", func(w http.ResponseWriter, _ *http.Request, b map[string]string) {
		a := s.find(b["username"])
		switch {
		case a == nil || a.Password != b["password"]:
			coded(w, http.StatusUnauthorized, "INVALID_CREDENTIALS")
		case a.Inactive:
			coded(w, http.StatusForbidden, "ACCOUNT_INACTIVE")
		case s.acct.requireEmail && !a.Verified:
			coded(w, http.StatusForbidden, "EMAIL_NOT_VERIFIED")
		default:
			sub, claims := a.Sub, Claims{"client_id": "transform-web", "username": a.Username, "email": a.Email}
			s.mu.Unlock() // signing takes the lock itself
			token := s.Access(sub, claims)
			s.mu.Lock()
			writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "refresh_token": "r-" + randToken(8), "token_type": "bearer"})
		}
	})

	handle("GET /api/users/me", func(w http.ResponseWriter, r *http.Request, _ map[string]string) {
		// The signature was checked by whoever called; the fake only needs the subject.
		parsed, err := jose.ParseSigned(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), []jose.SignatureAlgorithm{jose.RS256, jose.ES256})
		if err == nil {
			var claims struct {
				Sub string `json:"sub"`
			}
			_ = json.Unmarshal(parsed.UnsafePayloadWithoutVerification(), &claims)
			for _, a := range s.acct.byName {
				if a.Sub == claims.Sub {
					writeJSON(w, http.StatusOK, map[string]any{"username": a.Username, "email": a.Email, "display_name": a.DisplayName})
					return
				}
			}
		}
		coded(w, http.StatusUnauthorized, "INVALID_TOKEN")
	})

	handle("POST /api/users/register", func(w http.ResponseWriter, _ *http.Request, b map[string]string) {
		if len(b["password"]) < 8 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []map[string]any{
				{"loc": []any{"body", "password"}, "msg": "Password must be at least 8 characters"},
			}})
			return
		}
		if s.find(b["username"]) != nil || s.find(b["email"]) != nil {
			coded(w, http.StatusConflict, "CONFLICT")
			return
		}
		a := &Account{Sub: "sub-" + randToken(8), Username: b["username"], Email: b["email"], Password: b["password"],
			DisplayName: strings.TrimSpace(b["first_name"] + " " + b["last_name"]), Verified: !s.acct.requireEmail}
		s.acct.byName[strings.ToLower(a.Username)] = a
		if s.acct.requireEmail {
			s.send("verify", a, b["app"])
		}
		writeJSON(w, http.StatusCreated, map[string]any{"username": a.Username, "email_verified": a.Verified})
	})

	handle("POST /api/users/verify-email", func(w http.ResponseWriter, _ *http.Request, b map[string]string) {
		a := s.spend("verify", b["token"])
		if a == nil {
			coded(w, http.StatusBadRequest, "INVALID_TOKEN")
			return
		}
		a.Verified = true
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "already_verified": false, "username": a.Username})
	})

	for path, kind := range map[string]string{"resend-verification": "verify", "forgot-password": "reset"} {
		handle("POST /api/users/"+path, func(w http.ResponseWriter, _ *http.Request, b map[string]string) {
			if a := s.find(b["email"]); a != nil {
				s.send(kind, a, b["app"])
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
		})
	}

	handle("POST /api/users/reset-password", func(w http.ResponseWriter, _ *http.Request, b map[string]string) {
		a := s.spend("reset", b["token"])
		if a == nil {
			coded(w, http.StatusBadRequest, "INVALID_TOKEN")
			return
		}
		a.Password = b["new_password"]
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": a.Username})
	})
}
