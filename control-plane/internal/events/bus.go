package events

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Channel is the Postgres notification channel the table's trigger signals on.
const Channel = "transform_events"

// Bus tells live streams that something new was written, on any replica. It carries no event
// data: a woken stream reads the table from its own cursor. That keeps the Bus trivially
// correct (a lost or duplicated wake-up changes timing, never content) and lets one LISTEN
// connection serve every stream in the process.
type Bus struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger

	mu   sync.Mutex
	subs map[chan struct{}]struct{}
}

// Subscribe returns a channel that receives a signal after new events may exist, and a function
// that ends the subscription. Signals coalesce: at most one is pending, so a slow reader never
// blocks the Bus and never sees a backlog.
func (b *Bus) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.subs == nil {
		b.subs = map[chan struct{}]struct{}{}
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// Subscribers reports how many streams are listening (for tests and metrics).
func (b *Bus) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Wake signals every subscriber.
func (b *Bus) Wake() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Run listens until ctx ends, reconnecting with backoff. After every (re)connect it wakes
// everyone, because events written while it was not listening were missed.
func (b *Bus) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := b.listenOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		b.Log.WarnContext(ctx, "events: notifications interrupted", "err", err)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

// listenOnce holds one connection that LISTENs. It is a connection of its own, not one borrowed
// from the pool: a borrowed connection held for the process's lifetime would make Pool.Close wait
// for it forever, and would take a slot from request handling.
func (b *Bus) listenOnce(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, b.Pool.Config().ConnConfig)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, "listen "+Channel); err != nil {
		return err
	}
	b.Wake()
	for {
		if _, err := conn.WaitForNotification(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return errors.Join(errors.New("wait for notification"), err)
		}
		b.Wake()
	}
}
