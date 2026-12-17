package build

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

const (
	maxLineBytes  = 4096
	flushInterval = 400 * time.Millisecond
	flushBatch    = 500
)

// LogSink stores a build's log in the database as it is written, so it can be
// followed live, and caps what one build may store.
type LogSink struct {
	st       *store.Store
	log      *slog.Logger
	id       uuid.UUID
	max      int64
	redact   []string
	mu       sync.Mutex
	seq      int64
	bytes    int64
	trunc    bool
	pending  []db.InsertBuildLogParams
	stop     chan struct{}
	finished chan struct{}
}

// NewLogSink starts flushing in the background. Close it to flush the rest.
// redact lists strings (tokens) that must never be stored.
func NewLogSink(st *store.Store, log *slog.Logger, id uuid.UUID, maxBytes int64, redact []string) *LogSink {
	l := &LogSink{st: st, log: log, id: id, max: maxBytes, stop: make(chan struct{}), finished: make(chan struct{})}
	for _, r := range redact {
		if len(r) >= 6 {
			l.redact = append(l.redact, r)
		}
	}
	go l.loop()
	return l
}

// Redact makes the sink replace s with *** from now on.
func (l *LogSink) Redact(s string) {
	if len(s) < 6 {
		return
	}
	l.mu.Lock()
	l.redact = append(l.redact, s)
	l.mu.Unlock()
}

// Line implements Sink. It never blocks on the database.
func (l *LogSink) Line(stream, line string) {
	line = strings.ToValidUTF8(strings.ReplaceAll(line, "\x00", ""), "�")
	if len(line) > maxLineBytes {
		cut := maxLineBytes
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = line[:cut] + " [line cut]"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.redact {
		line = strings.ReplaceAll(line, r, "***")
	}
	if l.trunc {
		return
	}
	if l.max > 0 && l.bytes+int64(len(line)) > l.max {
		l.trunc = true
		l.add("sys", "log limit reached: the rest of the output is not stored")
		return
	}
	l.bytes += int64(len(line)) + 1
	l.add(stream, line)
}

func (l *LogSink) add(stream, line string) {
	l.seq++
	l.pending = append(l.pending, db.InsertBuildLogParams{BuildID: l.id, Seq: l.seq, At: time.Now(), Stream: stream, Line: line})
}

func (l *LogSink) loop() {
	defer close(l.finished)
	t := time.NewTicker(flushInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			l.flush()
		case <-l.stop:
			l.flush()
			return
		}
	}
}

func (l *LogSink) flush() {
	l.mu.Lock()
	batch := l.pending
	l.pending = nil
	l.mu.Unlock()
	for len(batch) > 0 {
		n := min(len(batch), flushBatch)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := l.st.InsertBuildLog(ctx, batch[:n])
		cancel()
		if err != nil {
			l.log.Warn("store build log", "build", l.id, "err", err)
			return
		}
		batch = batch[n:]
	}
}

// Close flushes and reports what was stored.
func (l *LogSink) Close() (bytes int64, truncated bool) {
	close(l.stop)
	<-l.finished
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.bytes, l.trunc
}

// Entry is one stored log line.
type Entry struct {
	Seq    int64     `json:"seq"`
	At     time.Time `json:"at"`
	Stream string    `json:"stream"`
	Line   string    `json:"line"`
}

// LogKey is where a build's archived log lives.
func LogKey(org, build uuid.UUID) string {
	return "logs/" + org.String() + "/" + build.String() + ".ndjson"
}

// Archive moves a finished build's log from the database to blob storage and
// returns its key. The rows are deleted only after the object is stored.
func Archive(ctx context.Context, st *store.Store, bs blob.Store, org, build uuid.UUID) (string, error) {
	pr, pw := io.Pipe()
	key := LogKey(org, build)
	go func() {
		enc := json.NewEncoder(pw)
		var after int64
		for {
			rows, err := st.ListBuildLogs(ctx, db.ListBuildLogsParams{BuildID: build, Seq: after, Limit: 2000})
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			for _, r := range rows {
				if err := enc.Encode(Entry{Seq: r.Seq, At: r.At, Stream: r.Stream, Line: r.Line}); err != nil {
					_ = pw.CloseWithError(err)
					return
				}
				after = r.Seq
			}
			if len(rows) < 2000 {
				_ = pw.Close()
				return
			}
		}
	}()
	err := bs.Put(ctx, key, pr, 0)
	_ = pr.CloseWithError(err)
	if err != nil {
		return "", err
	}
	return key, nil
}
