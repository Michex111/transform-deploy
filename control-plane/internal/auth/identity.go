package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Identity calls transform-identity's account API for the dashboard's own sign-in, sign-up and
// password pages. A password passes through here once: it is never stored, logged or put in an error.
type Identity struct {
	Provider *Provider
	// BaseURL is where the account API is reached; the issuer unless a private address is configured.
	BaseURL string
	// App names this app to identity, so the emails it sends link to this dashboard.
	App string
}

// What identity refused. Each is safe to tell the person who asked.
var (
	ErrWrongPassword    = errors.New("wrong name or password")
	ErrEmailNotVerified = errors.New("email not verified")
	ErrAccountInactive  = errors.New("account deactivated")
	ErrAccountTaken     = errors.New("username or email already in use")
	ErrBadLink          = errors.New("link invalid or expired")
	ErrIdentityBusy     = errors.New("identity is limiting requests")
	ErrIdentityDown     = errors.New("identity is unavailable")
)

// InputError is a field identity would not accept, in words meant for the person who filled it in.
type InputError struct{ Fields []InputField }

// InputField names one refused field.
type InputField struct{ Field, Message string }

func (e *InputError) Error() string { return "identity refused the input" }

// Profile is what identity says about the signed-in person.
type Profile struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

// NewAccount is a sign-up.
type NewAccount struct {
	Username, Email, Password, FirstName, LastName string
}

// Token checks a name (or email) and password and returns an access token.
func (i *Identity) Token(ctx context.Context, name, password string) (string, error) {
	var out struct {
		AccessToken string `json:"access_token"`
	}
	form := url.Values{"username": {name}, "password": {password}}.Encode()
	if err := i.call(ctx, http.MethodPost, "/api/users/token", "application/x-www-form-urlencoded", form, "", &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("%w: no access token", ErrIdentityDown)
	}
	return out.AccessToken, nil
}

// Me returns the profile behind an access token.
func (i *Identity) Me(ctx context.Context, accessToken string) (Profile, error) {
	var out Profile
	err := i.call(ctx, http.MethodGet, "/api/users/me", "", "", accessToken, &out)
	return out, err
}

// Register creates an account. verified is false when a confirmation email must be opened first.
func (i *Identity) Register(ctx context.Context, a NewAccount) (verified bool, err error) {
	var out struct {
		EmailVerified bool `json:"email_verified"`
	}
	body := map[string]any{"username": a.Username, "email": a.Email, "password": a.Password, "app": i.App}
	if a.FirstName != "" {
		body["first_name"] = a.FirstName
	}
	if a.LastName != "" {
		body["last_name"] = a.LastName
	}
	err = i.post(ctx, "/api/users/register", body, &out)
	return out.EmailVerified, err
}

// VerifyEmail spends the token of a confirmation link.
func (i *Identity) VerifyEmail(ctx context.Context, token string) (username string, already bool, err error) {
	var out struct {
		Username string `json:"username"`
		Already  bool   `json:"already_verified"`
	}
	err = i.post(ctx, "/api/users/verify-email", map[string]any{"token": token}, &out)
	return out.Username, out.Already, err
}

// ResendVerification asks for another confirmation email. Identity answers the same for any address.
func (i *Identity) ResendVerification(ctx context.Context, email string) error {
	return i.post(ctx, "/api/users/resend-verification", map[string]any{"email": email, "app": i.App}, nil)
}

// ForgotPassword asks for a reset email. Identity answers the same for any address.
func (i *Identity) ForgotPassword(ctx context.Context, email string) error {
	return i.post(ctx, "/api/users/forgot-password", map[string]any{"email": email, "app": i.App}, nil)
}

// ResetPassword spends the token of a reset link.
func (i *Identity) ResetPassword(ctx context.Context, token, password string) (username string, err error) {
	var out struct {
		Username string `json:"username"`
	}
	err = i.post(ctx, "/api/users/reset-password", map[string]any{"token": token, "new_password": password}, &out)
	return out.Username, err
}

func (i *Identity) post(ctx context.Context, path string, body map[string]any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return i.call(ctx, http.MethodPost, path, "application/json", string(raw), "", out)
}

func (i *Identity) call(ctx context.Context, method, path, contentType, body, bearer string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(i.BaseURL, "/")+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Accept", "application/json")
	res, err := i.Provider.Client().Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrIdentityDown, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrIdentityDown, err)
	}
	if res.StatusCode/100 == 2 {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%w: unreadable answer", ErrIdentityDown)
		}
		return nil
	}
	return refusal(res.StatusCode, raw)
}

// refusal turns identity's error answer into one of ours. Its body is never passed on as it is.
func refusal(status int, raw []byte) error {
	var named struct {
		Detail struct {
			Code string `json:"code"`
		} `json:"detail"`
	}
	_ = json.Unmarshal(raw, &named)
	switch named.Detail.Code {
	case "INVALID_CREDENTIALS":
		return ErrWrongPassword
	case "EMAIL_NOT_VERIFIED":
		return ErrEmailNotVerified
	case "ACCOUNT_INACTIVE":
		return ErrAccountInactive
	case "CONFLICT":
		return ErrAccountTaken
	case "INVALID_TOKEN":
		return ErrBadLink
	}
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		return ErrIdentityBusy
	}
	if status == http.StatusUnprocessableEntity {
		var invalid struct {
			Detail []struct {
				Loc []any  `json:"loc"`
				Msg string `json:"msg"`
			} `json:"detail"`
		}
		if json.Unmarshal(raw, &invalid) == nil && len(invalid.Detail) > 0 {
			e := &InputError{}
			for _, d := range invalid.Detail {
				field := ""
				if len(d.Loc) > 0 {
					field, _ = d.Loc[len(d.Loc)-1].(string)
				}
				e.Fields = append(e.Fields, InputField{Field: field, Message: d.Msg})
			}
			return e
		}
	}
	return fmt.Errorf("%w: status %d", ErrIdentityDown, status)
}
