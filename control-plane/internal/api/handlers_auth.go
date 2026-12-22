package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store/db"
)

// The dashboard's own sign-in, sign-up and password pages. These are the only API operations that need
// no credentials: identity holds the accounts, and we start a session once it has accepted a password.

type writerKey struct{}

// browserRequest refuses a request another site made. There is no session yet and so no CSRF token:
// the browser's own account of where the request came from is what stops a forged sign-in. The API
// also accepts only application/json here, which a plain form on another site cannot send.
func (s *Server) browserRequest(ctx context.Context) (*http.Request, error) {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		return nil, errors.New("no request in context")
	}
	if o := r.Header.Get("Origin"); o != "" && o != s.Cfg.Origin() {
		return nil, errForbidden("csrf_origin", "cross-origin request refused")
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return nil, errForbidden("csrf_origin", "cross-origin request refused")
	}
	return r, nil
}

// authCall checks where a request came from and how often it has been made.
func (s *Server) authCall(ctx context.Context, account string) (*http.Request, error) {
	r, err := s.browserRequest(ctx)
	if err != nil {
		return nil, err
	}
	if s.Identity == nil {
		return nil, errUnavailable("sign-in is not configured")
	}
	if err := s.Rates.takeLogin(r, account); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Server) identityError(ctx context.Context, err error) error {
	var input *auth.InputError
	switch {
	case errors.Is(err, auth.ErrWrongPassword):
		return errForbidden("bad_credentials", "incorrect email, username or password")
	case errors.Is(err, auth.ErrEmailNotVerified):
		return errForbidden("email_not_verified", "confirm your email address first: open the link we sent you")
	case errors.Is(err, auth.ErrAccountInactive):
		return errForbidden("account_disabled", "this account is disabled")
	case errors.Is(err, auth.ErrAccountTaken):
		return newErr(http.StatusConflict, "account_taken", "Already registered", "that username or email address is already in use")
	case errors.Is(err, auth.ErrBadLink):
		return errBadRequest("bad_link", "this link is invalid or has expired")
	case errors.Is(err, auth.ErrIdentityBusy):
		return newErr(http.StatusTooManyRequests, "rate_limited", "Too many requests", "too many attempts; wait a minute and try again")
	case errors.As(err, &input):
		e := errUnprocessable("invalid_field", "check the highlighted fields")
		for _, f := range input.Fields {
			e.Fields = append(e.Fields, FieldError{Field: f.Field, Message: f.Message})
		}
		return e
	case errors.Is(err, auth.ErrIdentityDown):
		s.Log.ErrorContext(ctx, "identity unavailable", "request_id", RequestID(ctx), "err", err)
		return errUnavailable("the sign-in service is unavailable, try again shortly")
	}
	return err
}

// AuthLogin checks a password with identity and starts a dashboard session.
func (s *Server) AuthLogin(ctx context.Context, req apigen.AuthLoginRequestObject) (apigen.AuthLoginResponseObject, error) {
	name := strings.TrimSpace(req.Body.Login)
	r, err := s.authCall(ctx, name)
	if err != nil {
		return nil, err
	}
	token, err := s.Identity.Token(ctx, name, req.Body.Password)
	if err != nil {
		return nil, s.identityError(ctx, err)
	}
	// The token is verified like any other before its subject is believed.
	claims, err := s.Verifier.Verify(ctx, token)
	if err != nil {
		s.Log.ErrorContext(ctx, "identity issued a token we cannot verify", "request_id", RequestID(ctx), "err", err)
		return nil, errUnavailable("the sign-in service is misconfigured")
	}
	me, err := s.Identity.Me(ctx, token)
	if err != nil {
		return nil, s.identityError(ctx, err)
	}
	var email *string
	if me.Email != "" {
		email = &me.Email
	}
	user, err := s.Store.UpsertUserBySub(ctx, db.UpsertUserBySubParams{
		IdentitySub: claims.Sub, Username: me.Username, Email: email, DisplayName: me.DisplayName,
	})
	if err != nil {
		return nil, err
	}
	if user.DisabledAt != nil {
		return nil, errForbidden("account_disabled", "this account is disabled")
	}
	session, expires, err := s.Sessions.Create(ctx, user.ID, r.UserAgent())
	if err != nil {
		return nil, err
	}
	w, ok := ctx.Value(writerKey{}).(http.ResponseWriter)
	if !ok {
		return nil, errors.New("no response writer in context")
	}
	w.Header().Set("Cache-Control", "no-store")
	s.Sessions.SetCookie(w, session, expires)
	return apigen.AuthLogin204Response{}, nil
}

// AuthRegister creates an identity account.
func (s *Server) AuthRegister(ctx context.Context, req apigen.AuthRegisterRequestObject) (apigen.AuthRegisterResponseObject, error) {
	b := req.Body
	email := strings.TrimSpace(b.Email)
	if _, err := s.authCall(ctx, email); err != nil {
		return nil, err
	}
	account := auth.NewAccount{Username: strings.TrimSpace(b.Username), Email: email, Password: b.Password}
	if b.FirstName != nil {
		account.FirstName = strings.TrimSpace(*b.FirstName)
	}
	if b.LastName != nil {
		account.LastName = strings.TrimSpace(*b.LastName)
	}
	verified, err := s.Identity.Register(ctx, account)
	if err != nil {
		return nil, s.identityError(ctx, err)
	}
	return apigen.AuthRegister201JSONResponse{EmailVerified: verified}, nil
}

// AuthVerifyEmail spends a confirmation link.
func (s *Server) AuthVerifyEmail(ctx context.Context, req apigen.AuthVerifyEmailRequestObject) (apigen.AuthVerifyEmailResponseObject, error) {
	if _, err := s.authCall(ctx, ""); err != nil {
		return nil, err
	}
	username, already, err := s.Identity.VerifyEmail(ctx, req.Body.Token)
	if err != nil {
		return nil, s.identityError(ctx, err)
	}
	return apigen.AuthVerifyEmail200JSONResponse{Username: username, AlreadyVerified: already}, nil
}

// AuthResendVerification asks identity for another confirmation email.
func (s *Server) AuthResendVerification(ctx context.Context, req apigen.AuthResendVerificationRequestObject) (apigen.AuthResendVerificationResponseObject, error) {
	email := strings.TrimSpace(req.Body.Email)
	if _, err := s.authCall(ctx, email); err != nil {
		return nil, err
	}
	if err := s.Identity.ResendVerification(ctx, email); err != nil {
		return nil, s.identityError(ctx, err)
	}
	return apigen.AuthResendVerification202Response{}, nil
}

// AuthForgotPassword asks identity for a reset email.
func (s *Server) AuthForgotPassword(ctx context.Context, req apigen.AuthForgotPasswordRequestObject) (apigen.AuthForgotPasswordResponseObject, error) {
	email := strings.TrimSpace(req.Body.Email)
	if _, err := s.authCall(ctx, email); err != nil {
		return nil, err
	}
	if err := s.Identity.ForgotPassword(ctx, email); err != nil {
		return nil, s.identityError(ctx, err)
	}
	return apigen.AuthForgotPassword202Response{}, nil
}

// AuthResetPassword sets a new password with a reset link.
func (s *Server) AuthResetPassword(ctx context.Context, req apigen.AuthResetPasswordRequestObject) (apigen.AuthResetPasswordResponseObject, error) {
	if _, err := s.authCall(ctx, ""); err != nil {
		return nil, err
	}
	username, err := s.Identity.ResetPassword(ctx, req.Body.Token, req.Body.Password)
	if err != nil {
		return nil, s.identityError(ctx, err)
	}
	return apigen.AuthResetPassword200JSONResponse{Username: username}, nil
}
