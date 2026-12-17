// Package hostadmin enrolls and manages deploy hosts. The CLI and the API both use it.
package hostadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// NamePattern is what a host's display name may look like.
var NamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

// Enrolled is a host and the credentials issued to it.
type Enrolled struct {
	Host db.Host
	Cert *pki.Issued
}

// Enroll registers a host and issues its certificate. agentID defaults to name.
// The agent must run with the same agent id, since it is the certificate's CN.
func Enroll(ctx context.Context, st *store.Store, ca *pki.CA, name, agentID string, labels map[string]string) (*Enrolled, error) {
	if agentID == "" {
		agentID = name
	}
	if !NamePattern.MatchString(name) {
		return nil, fmt.Errorf("invalid host name %q (letters, digits, '.', '_' and '-')", name)
	}
	if !pki.AgentIDPattern.MatchString(agentID) {
		return nil, fmt.Errorf("invalid agent id %q", agentID)
	}
	raw, err := json.Marshal(labels)
	if err != nil {
		return nil, err
	}
	if labels == nil {
		raw = []byte("{}")
	}
	cert, err := ca.IssueAgent(agentID)
	if err != nil {
		return nil, err
	}
	h, err := st.CreateHost(ctx, db.CreateHostParams{
		AgentID: agentID, Name: name, Labels: raw, CertFingerprint: &cert.Fingerprint, CertExpiresAt: &cert.NotAfter})
	if err != nil {
		if store.IsUnique(err) {
			return nil, fmt.Errorf("a host named %q or with agent id %q already exists (use --rotate to issue a new certificate)", name, agentID)
		}
		return nil, err
	}
	return &Enrolled{Host: h, Cert: cert}, nil
}

// Rotate issues a new certificate for an existing host. The old certificate stops
// working at once: only the pinned fingerprint is accepted.
func Rotate(ctx context.Context, st *store.Store, ca *pki.CA, name string) (*Enrolled, error) {
	h, err := st.GetHostByName(ctx, name)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, fmt.Errorf("no host named %q", name)
		}
		return nil, err
	}
	cert, err := ca.IssueAgent(h.AgentID)
	if err != nil {
		return nil, err
	}
	h, err = st.SetHostCert(ctx, db.SetHostCertParams{ID: h.ID, CertFingerprint: &cert.Fingerprint, CertExpiresAt: &cert.NotAfter})
	if err != nil {
		return nil, err
	}
	return &Enrolled{Host: h, Cert: cert}, nil
}

// WriteBundle writes agent.pem, agent.key and ca.pem into dir. It never overwrites.
func WriteBundle(dir string, e *Enrolled, ca *pki.CA) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"agent.key", e.Cert.KeyPEM, 0o600},
		{"agent.pem", e.Cert.CertPEM, 0o644},
		{"ca.pem", ca.CertPEM, 0o644},
	}
	for _, f := range files {
		if err := pki.WriteNew(filepath.Join(dir, f.name), f.data, f.mode); err != nil {
			return fmt.Errorf("write %s: %w (nothing is overwritten; pick another --out directory)", f.name, err)
		}
	}
	return nil
}
