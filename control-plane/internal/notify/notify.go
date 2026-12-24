// Package notify sends the platform's e-mail. Every message is first written to the mail_outbox table, in the
// transaction of whatever caused it (Queue), so mail is never sent for a change that rolled back and never lost when
// the SMTP server is down. A background task (Sender.RunOnce) sends what is unsent when an SMTP server is configured;
// without one the outbox and the log are the record, which is also what tests read.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/store/db"
)

// Kinds of mail, as the notification preferences name them.
const (
	KindInvite       = "invite"
	KindDeployFailed = "deploy_failed"
	KindAlertFired   = "alert_fired"
	KindUsage80      = "usage_80"
)

// Message is one e-mail.
type Message struct {
	OrgID   uuid.UUID // zero for mail that belongs to no organization
	Kind    string
	To      string
	Subject string
	Body    string // plain text
}

// Writer is the part of the generated queries Queue needs; *db.Queries satisfies it.
type Writer interface {
	InsertMail(ctx context.Context, arg db.InsertMailParams) (int64, error)
}

// ErrBadAddress is returned for a recipient that is not an e-mail address.
var ErrBadAddress = errors.New("notify: not an e-mail address")

// Queue writes m to the outbox. Call it with the queries of the transaction that causes the mail.
func Queue(ctx context.Context, w Writer, log *slog.Logger, m Message) error {
	addr, err := mail.ParseAddress(m.To)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadAddress, err)
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return errors.New("notify: a subject is one line")
	}
	id, err := w.InsertMail(ctx, db.InsertMailParams{
		OrgID: uuid.NullUUID{UUID: m.OrgID, Valid: m.OrgID != uuid.Nil},
		Kind:  m.Kind, ToAddr: addr.Address, Subject: m.Subject, Body: m.Body,
	})
	if err != nil {
		return err
	}
	if log != nil {
		// The address is the recipient's own; the body may name things they asked about, so it stays out of the log.
		log.InfoContext(ctx, "mail queued", "id", id, "kind", m.Kind, "subject", m.Subject)
	}
	return nil
}

// Sender delivers the outbox over SMTP.
type Sender struct {
	Q    *db.Queries
	Mail config.Mail
	Log  *slog.Logger
	// Send is the SMTP call; tests replace it. Nil uses net/smtp.
	Send func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
	// MaxAttempts is how many times one message is tried (default 5).
	MaxAttempts int
}

// RunOnce sends up to a batch of unsent messages. It does nothing when no SMTP server is configured.
func (s *Sender) RunOnce(ctx context.Context) error {
	if !s.Mail.Enabled() {
		return nil
	}
	maxAttempts := s.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	rows, err := s.Q.ListUnsentMail(ctx, db.ListUnsentMailParams{Attempts: int32(maxAttempts), Limit: 100})
	if err != nil {
		return err
	}
	send := s.Send
	if send == nil {
		send = smtp.SendMail
	}
	var auth smtp.Auth
	if s.Mail.Username != "" {
		host, _, _ := strings.Cut(s.Mail.SMTPAddr, ":")
		auth = smtp.PlainAuth("", s.Mail.Username, s.Mail.Password, host)
	}
	for _, m := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := send(s.Mail.SMTPAddr, auth, s.Mail.From, []string{m.ToAddr}, Render(s.Mail.From, m)); err != nil {
			if mErr := s.Q.MarkMailFailed(ctx, db.MarkMailFailedParams{ID: m.ID, LastError: ptr(err.Error())}); mErr != nil {
				return mErr
			}
			s.log().WarnContext(ctx, "mail not sent", "id", m.ID, "kind", m.Kind, "err", err)
			continue
		}
		if err := s.Q.MarkMailSent(ctx, m.ID); err != nil {
			return err
		}
	}
	return nil
}

// Render builds the RFC 5322 message for one outbox row.
func Render(from string, m db.MailOutbox) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n", from, m.ToAddr, m.Subject,
		m.CreatedAt.UTC().Format(time.RFC1123Z))
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(m.Body, "\r\n", "\n"), "\n", "\r\n"))
	b.WriteString("\r\n")
	return []byte(b.String())
}

func (s *Sender) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func ptr[T any](v T) *T { return &v }
