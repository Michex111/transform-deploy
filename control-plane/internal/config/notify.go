package config

import (
	"errors"
	"net"
	"net/mail"
)

// Mail is how the platform sends e-mail (invitations, failed deployments, alerts, usage warnings). Without an SMTP
// server, mail is only written to the mail_outbox table and logged.
type Mail struct {
	SMTPAddr string // host:port; empty sends nothing
	From     string // the sender address
	Username string // empty for no authentication
	Password string
}

// Enabled reports whether an SMTP server is configured.
func (m Mail) Enabled() bool { return m.SMTPAddr != "" }

func (r *reader) loadMail() Mail {
	return Mail{
		SMTPAddr: r.str("CP_SMTP_ADDR", ""),
		From:     r.str("CP_SMTP_FROM", ""),
		Username: r.str("CP_SMTP_USERNAME", ""),
		Password: r.secret("CP_SMTP_PASSWORD"),
	}
}

func (m Mail) validate() []error {
	if !m.Enabled() {
		return nil
	}
	var errs []error
	if _, _, err := net.SplitHostPort(m.SMTPAddr); err != nil {
		errs = append(errs, errors.New("CP_SMTP_ADDR must be host:port"))
	}
	if _, err := mail.ParseAddress(m.From); err != nil {
		errs = append(errs, errors.New("CP_SMTP_FROM must be an e-mail address when CP_SMTP_ADDR is set"))
	}
	if (m.Username == "") != (m.Password == "") {
		errs = append(errs, errors.New("CP_SMTP_USERNAME and CP_SMTP_PASSWORD must be set together"))
	}
	return errs
}
