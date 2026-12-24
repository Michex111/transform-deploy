package notify_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/notify"
	"transform-deploy/control-plane/internal/store/db"
)

type outbox struct{ got []db.InsertMailParams }

func (o *outbox) InsertMail(_ context.Context, p db.InsertMailParams) (int64, error) {
	o.got = append(o.got, p)
	return int64(len(o.got)), nil
}

func TestQueueKeepsOnlyTheAddressAndRefusesWhatIsNotOne(t *testing.T) {
	o := &outbox{}
	ctx := context.Background()
	if err := notify.Queue(ctx, o, nil, notify.Message{Kind: notify.KindInvite, To: "Dana <dana@example.org>", Subject: "Join acme", Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	if len(o.got) != 1 || o.got[0].ToAddr != "dana@example.org" || o.got[0].OrgID.Valid {
		t.Fatalf("%+v", o.got)
	}
	for _, bad := range []string{"", "dana", "dana@example.org, eve@example.org"} {
		if err := notify.Queue(ctx, o, nil, notify.Message{To: bad, Subject: "x"}); !errors.Is(err, notify.ErrBadAddress) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// A subject cannot carry a second header.
	if err := notify.Queue(ctx, o, nil, notify.Message{To: "a@example.org", Subject: "x\r\nBcc: eve@example.org"}); err == nil {
		t.Error("a subject with a line break was accepted")
	}
	if len(o.got) != 1 {
		t.Fatalf("a refused message was written: %+v", o.got)
	}
}

func TestRenderIsAPlainTextMessageWithCRLFLines(t *testing.T) {
	m := db.MailOutbox{ToAddr: "dana@example.org", Subject: "Deploy failed", Body: "line one\nline two", CreatedAt: time.Unix(0, 0)}
	got := string(notify.Render("Transform <noreply@example.org>", m))
	for _, want := range []string{"From: Transform <noreply@example.org>\r\n", "To: dana@example.org\r\n", "Subject: Deploy failed\r\n",
		"Content-Type: text/plain; charset=utf-8\r\n", "\r\n\r\nline one\r\nline two\r\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Error("a bare line feed is left")
	}
}
