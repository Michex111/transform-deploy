package config

import (
	"crypto/x509"
	"errors"
	"os"
	"time"
)

// Webhooks is how the platform sends an organization's events to the addresses it registered.
type Webhooks struct {
	// AllowPrivate lets webhooks reach loopback and private addresses (CP_WEBHOOK_ALLOW_PRIVATE). Off by default:
	// every address a delivery dials must be on the public internet, so a team cannot point a webhook at the
	// platform's own network.
	AllowPrivate bool
	// Timeout bounds one delivery (CP_WEBHOOK_TIMEOUT, default 10s).
	Timeout time.Duration
	// CAFile adds certificate authorities to the system's for webhook endpoints (CP_WEBHOOK_CA_FILE, PEM).
	CAFile string
	// RootCAs is the system pool plus CAFile; nil means the system pool.
	RootCAs *x509.CertPool
}

func (r *reader) loadWebhooks() Webhooks {
	w := Webhooks{
		AllowPrivate: r.boolean("CP_WEBHOOK_ALLOW_PRIVATE", false),
		Timeout:      r.dur("CP_WEBHOOK_TIMEOUT", 10*time.Second),
		CAFile:       r.str("CP_WEBHOOK_CA_FILE", ""),
	}
	if w.CAFile != "" {
		pem, err := os.ReadFile(w.CAFile)
		if err != nil {
			r.errs = append(r.errs, errors.New("CP_WEBHOOK_CA_FILE cannot be read"))
			return w
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			r.errs = append(r.errs, errors.New("CP_WEBHOOK_CA_FILE holds no PEM certificate"))
		}
		w.RootCAs = pool
	}
	return w
}

func (w Webhooks) validate() []error {
	if w.Timeout < time.Second || w.Timeout > time.Minute {
		return []error{errors.New("CP_WEBHOOK_TIMEOUT must be between 1s and 1m")}
	}
	return nil
}
