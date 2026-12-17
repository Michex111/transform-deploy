package edge_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/edge"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestABreakerOpensAfterEnoughFailuresInARowAndTestsWithOneRequest(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	b := &edge.Breakers{Threshold: 3, Cooldown: 10 * time.Second, Now: c.now}
	for i := 0; i < 2; i++ {
		if !b.Allow("u") {
			t.Fatal("closed")
		}
		b.Failure("u")
	}
	if !b.Allow("u") {
		t.Fatal("two failures are not enough")
	}
	b.Success("u") // one answer resets the count
	for i := 0; i < 2; i++ {
		b.Failure("u")
	}
	if !b.Allow("u") {
		t.Fatal("failures must be consecutive")
	}
	b.Failure("u")
	if b.Allow("u") {
		t.Fatal("open")
	}
	if b.Allow("other") != true {
		t.Fatal("breakers are per upstream")
	}
	c.t = c.t.Add(9 * time.Second)
	if b.Allow("u") {
		t.Fatal("still cooling down")
	}
	c.t = c.t.Add(2 * time.Second)
	if !b.Allow("u") {
		t.Fatal("the trial must be let through")
	}
	if b.Allow("u") {
		t.Fatal("only one trial at a time")
	}
	b.Failure("u") // the trial failed: closed again for another cooldown
	if b.Allow("u") {
		t.Fatal("open again")
	}
	c.t = c.t.Add(11 * time.Second)
	if !b.Allow("u") {
		t.Fatal("trial")
	}
	b.Success("u")
	if !b.Allow("u") || len(b.Open()) != 0 {
		t.Fatal("a successful trial closes the breaker")
	}
}

func TestATrialThatTellsNothingDoesNotJamTheBreaker(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	b := &edge.Breakers{Threshold: 1, Cooldown: time.Second, Now: c.now}
	b.Failure("u")
	c.t = c.t.Add(2 * time.Second)
	if !b.Allow("u") {
		t.Fatal("trial")
	}
	b.Release("u") // the client left
	if !b.Allow("u") {
		t.Fatal("the next request must be able to try")
	}
}

func TestBreakersOfUpstreamsThatAreGoneAreForgotten(t *testing.T) {
	b := &edge.Breakers{Threshold: 1}
	b.Failure("old")
	b.Failure("kept")
	b.Forget(map[string]bool{"kept": true})
	if got := b.Open(); len(got) != 1 || got[0] != "kept" {
		t.Fatalf("%v", got)
	}
}

func TestWhatCountsAsAnUpstreamBeingUnreachable(t *testing.T) {
	dial := &net.OpError{Op: "dial", Err: errors.New("i/o timeout")}
	for name, err := range map[string]error{
		"refused": fmt.Errorf("x: %w", syscall.ECONNREFUSED), "reset": syscall.ECONNRESET, "dial": dial, "no route": syscall.EHOSTUNREACH,
	} {
		if !edge.Unreachable(err) {
			t.Errorf("%s should count", name)
		}
	}
	for name, err := range map[string]error{
		"nil": nil, "canceled": context.Canceled, "deadline": context.DeadlineExceeded, "read": &net.OpError{Op: "read", Err: errors.New("x")}, "other": errors.New("x"),
	} {
		if edge.Unreachable(err) {
			t.Errorf("%s should not count", name)
		}
	}
}
