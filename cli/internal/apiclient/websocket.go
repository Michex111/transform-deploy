package apiclient

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
)

// DialWebSocket opens a WebSocket to path on the server, signed in as for any other call. A refusal at
// the handshake comes back as the server's *Error.
func (c *Client) DialWebSocket(ctx context.Context, path, subprotocol string) (*websocket.Conn, error) {
	u := c.Server + path
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	for attempt := 0; ; attempt++ {
		h := http.Header{}
		if c.UserAgent != "" {
			h.Set("User-Agent", c.UserAgent)
		}
		if c.Tokens != nil {
			tok, err := c.Tokens.Token(ctx, attempt > 0)
			if err != nil {
				return nil, err
			}
			h.Set("Authorization", "Bearer "+tok)
		}
		conn, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: c.HTTP, HTTPHeader: h, Subprotocols: []string{subprotocol}})
		if err == nil {
			return conn, nil
		}
		if resp == nil {
			return nil, fmt.Errorf("cannot reach %s: %w", c.Server, err)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 && c.Tokens != nil {
			_ = resp.Body.Close()
			continue
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode >= 400 {
			return nil, problem(resp)
		}
		return nil, fmt.Errorf("the server did not open a shell connection: %w", err)
	}
}
