package microvm

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Dial connects to a guest vsock port through the unix socket Firecracker makes for the VM: connect, send
// "CONNECT <port>\n", and wait for "OK <host port>\n". The returned connection then carries the guest's
// stream. A guest that is not listening yet closes the connection, which is an error here, so the caller
// retries until the VM is up.
func Dial(ctx context.Context, uds string, port uint32, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "unix", uds)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(c, "CONNECT %d\n", port); err != nil {
		_ = c.Close()
		return nil, err
	}
	// Read the answer a byte at a time: whatever follows it belongs to the guest's stream.
	var line []byte
	one := make([]byte, 1)
	for len(line) < 64 {
		if _, err := c.Read(one); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("the VM did not accept port %d: %w", port, err)
		}
		if one[0] == '\n' {
			break
		}
		line = append(line, one[0])
	}
	if !strings.HasPrefix(string(line), "OK ") {
		_ = c.Close()
		return nil, fmt.Errorf("the VM refused port %d: %q", port, string(line))
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// Relay copies stdin to the connection and the connection to stdout, and returns when the connection ends (the
// caller then exits, which ends a stdin read that is still waiting). Closing stdin only closes the
// connection's sending side, so the answer to what was already sent still arrives.
func Relay(conn net.Conn, in io.Reader, out io.Writer) error {
	go func() {
		_, _ = io.Copy(conn, in)
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	_, err := io.Copy(out, conn)
	_ = conn.Close()
	return err
}
