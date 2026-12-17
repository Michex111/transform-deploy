// Package creds keeps what the transform command remembers between runs: who it is signed in as on
// each server. Everything is in one file that only the user can read.
package creds

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Kinds of credential.
const (
	KindOAuth  = "oauth"   // an access token that expires, with a refresh token
	KindAPIKey = "api_key" // a long-lived key or token the user pasted (kept until logout)
)

// Entry is the sign-in on one server.
type Entry struct {
	Kind         string    `json:"kind"`
	Issuer       string    `json:"issuer,omitempty"`
	ClientID     string    `json:"client_id,omitempty"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	User         string    `json:"user,omitempty"` // for display only
}

// File is the whole file.
type File struct {
	Default string `json:"default,omitempty"` // the server used when none is named
	// Servers maps a server's base URL to its sign-in.
	Servers map[string]*Entry `json:"servers,omitempty"`
	// Clients maps an identity issuer to the OAuth client id this machine registered there.
	Clients map[string]string `json:"clients,omitempty"`
}

// Store reads and writes the file in Dir.
type Store struct {
	Dir string
}

const fileName = "credentials.json"

// DefaultDir is where the file lives: $TRANSFORM_CONFIG_DIR, else $XDG_CONFIG_HOME/transform, else
// ~/.config/transform.
func DefaultDir(getenv func(string) string) (string, error) {
	if d := getenv("TRANSFORM_CONFIG_DIR"); d != "" {
		return d, nil
	}
	if d := getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "transform"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("no home directory to keep settings in (set TRANSFORM_CONFIG_DIR): %w", err)
	}
	return filepath.Join(home, ".config", "transform"), nil
}

// Load reads the file; a missing file is an empty one.
func (s Store) Load() (*File, error) {
	f := &File{}
	b, err := os.ReadFile(filepath.Join(s.Dir, fileName))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, f); err != nil {
		return nil, fmt.Errorf("%s is damaged (%w); remove it and sign in again", filepath.Join(s.Dir, fileName), err)
	}
	return f, nil
}

// Save writes the file atomically with mode 0600, in a directory with mode 0700.
func (s Store) Save(f *File) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".credentials-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, filepath.Join(s.Dir, fileName)); err != nil {
		cleanup()
		return err
	}
	return nil
}

// Update loads the file, lets fn change it and saves it.
func (s Store) Update(fn func(*File)) error {
	f, err := s.Load()
	if err != nil {
		return err
	}
	fn(f)
	return s.Save(f)
}
