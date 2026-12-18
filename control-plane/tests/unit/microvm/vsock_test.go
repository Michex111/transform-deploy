package microvm_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/microvm"
)

// fakeFirecracker listens where Firecracker would and answers the way it does: it reads "CONNECT <port>\n" and
// replies "OK <n>\n", or closes the connection when nothing listens in the guest.
func fakeFirecracker(t *testing.T, accept map[string]bool, then func(net.Conn)) (string, chan string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v.sock")
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got := make(chan string, 4)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				line, err := bufio.NewReader(c).ReadString('\n')
				if err != nil {
					return
				}
				got <- line
				if !accept[strings.TrimSpace(line)] {
					return
				}
				_, _ = io.WriteString(c, "OK 1073741824\n")
				if then != nil {
					then(c)
				}
			}()
		}
	}()
	return path, got
}

func TestTheVsockHandshakeReachesTheGuestAgentsPort(t *testing.T) {
	path, got := fakeFirecracker(t, map[string]bool{"CONNECT 1024": true}, func(c net.Conn) { _, _ = io.WriteString(c, "hello from the guest") })
	conn, err := microvm.Dial(context.Background(), path, microvm.VsockPort, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if line := <-got; line != "CONNECT 1024\n" {
		t.Fatalf("sent %q", line)
	}
	// The bytes after the answer belong to the guest's stream and must not be swallowed by the handshake.
	b := make([]byte, 20)
	n, _ := io.ReadFull(conn, b)
	if string(b[:n]) != "hello from the guest" {
		t.Fatalf("stream: %q", b[:n])
	}
}

func TestTheHandshakeFailsWhenNothingListensInTheGuest(t *testing.T) {
	path, _ := fakeFirecracker(t, nil, nil)
	if _, err := microvm.Dial(context.Background(), path, microvm.VsockPort, time.Second); err == nil {
		t.Fatal("a closed port connected")
	}
	if _, err := microvm.Dial(context.Background(), filepath.Join(t.TempDir(), "none.sock"), microvm.VsockPort, time.Second); err == nil {
		t.Fatal("a missing socket connected")
	}
}

func TestRelayCarriesBothDirectionsAndStopsWhenTheGuestHangsUp(t *testing.T) {
	path, _ := fakeFirecracker(t, map[string]bool{"CONNECT 1024": true}, func(c net.Conn) {
		b, _ := io.ReadAll(io.LimitReader(c, 5))
		_, _ = io.WriteString(c, "echo:"+string(b))
	})
	conn, err := microvm.Dial(context.Background(), path, microvm.VsockPort, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- microvm.Relay(conn, strings.NewReader("hello"), &out) }()
	select {
	case err := <-done:
		if err != nil || out.String() != "echo:hello" {
			t.Fatalf("%v %q", err, out.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the relay did not end when the guest hung up")
	}
}
