// Package apiclient is the transform command's view of the control plane's REST API.
package apiclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TokenSource hands out the bearer token. With force, it must get a new one (the server refused the old).
type TokenSource interface {
	Token(ctx context.Context, force bool) (string, error)
}

// Client calls one control plane.
type Client struct {
	Server    string // base URL without a trailing slash
	HTTP      *http.Client
	Tokens    TokenSource
	UserAgent string
	// Timeout bounds an ordinary call (not a stream); zero means 30 seconds.
	Timeout time.Duration
}

// Error is an error answer from the server (RFC 9457 problem details).
type Error struct {
	Status    int
	Code      string
	Title     string
	Detail    string
	RequestID string
	// Feature and RequiredPlan are set on 402 plan_required: what the organization's plan does not
	// allow, and the smallest plan that does.
	Feature      string
	RequiredPlan string
}

func (e *Error) Error() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return msg
}

// IsStatus reports whether err is a server error with that HTTP status.
func IsStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// Code returns the server's error code ("" when err is not one).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// ErrNoLogin means no credentials are known for the server.
var ErrNoLogin = errors.New("not signed in")

const maxResponse = 16 << 20

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 30 * time.Second
}

// Path joins escaped segments; "%s" in format are replaced by the escaped args.
func Path(format string, args ...string) string {
	esc := make([]any, len(args))
	for i, a := range args {
		esc[i] = url.PathEscape(a)
	}
	return fmt.Sprintf(format, esc...)
}

func (c *Client) newRequest(ctx context.Context, method, path string, body []byte, force bool, accept string, extra http.Header) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", accept)
	for k, v := range extra {
		req.Header[k] = v
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Tokens != nil {
		tok, err := c.Tokens.Token(ctx, force)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return req, nil
}

// send makes the request, retrying once with a fresh token when the server says 401.
func (c *Client) send(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	return c.sendAs(ctx, method, path, body, "application/json", nil)
}

// sendAs is send with another Accept header and extra request headers.
func (c *Client) sendAs(ctx context.Context, method, path string, body []byte, accept string, extra http.Header) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := c.newRequest(ctx, method, path, body, attempt > 0, accept, extra)
		if err != nil {
			return nil, err
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("cannot reach %s: %w", c.Server, err)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 && c.Tokens != nil {
			_ = resp.Body.Close()
			continue
		}
		return resp, nil
	}
}

func problem(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	e := &Error{Status: resp.StatusCode}
	var p struct {
		Title        string `json:"title"`
		Detail       string `json:"detail"`
		Code         string `json:"code"`
		RequestID    string `json:"request_id"`
		Feature      string `json:"feature"`
		RequiredPlan string `json:"required_plan"`
	}
	if json.Unmarshal(b, &p) == nil {
		e.Title, e.Detail, e.Code, e.RequestID = p.Title, p.Detail, p.Code, p.RequestID
		e.Feature, e.RequiredPlan = p.Feature, p.RequiredPlan
	}
	if e.Detail == "" && e.Title == "" {
		e.Title = strings.TrimSpace(string(b))
		if len(e.Title) > 200 || strings.ContainsAny(e.Title, "<\x00") {
			e.Title = ""
		}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		e.Detail = "the server did not accept your sign-in; run transform login"
	}
	return e
}

// Do sends a JSON request and decodes a JSON answer into out (which may be nil).
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	resp, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return problem(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(out); err != nil {
		return fmt.Errorf("the server's answer to %s %s is not what was expected: %w", method, path, err)
	}
	return nil
}

// Lines reads a newline-delimited JSON response, calling fn with each line until the server ends
// the response, fn returns an error or ctx is done. A cancelled ctx is not an error.
func (c *Client) Lines(ctx context.Context, path string, fn func(line []byte) error) error {
	resp, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return problem(resp)
	}
	r := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if ferr := fn(bytes.TrimSpace(line)); ferr != nil {
				return ferr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}
