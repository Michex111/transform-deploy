package cpadmin

import (
	"context"
	"flag"
	"fmt"
	"io"

	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/secrets"
	"transform-deploy/control-plane/internal/store"
)

//nolint:gosec // help text, not a credential
const secretsUsage = `usage:
  transform-cp secrets keygen [--id ID]   print a new key for CP_SECRETS_KEYS
  transform-cp secrets rewrap             move every organization's data key to the first key in CP_SECRETS_KEYS
`

// Secrets runs the `secrets` commands. keygen needs nothing; rewrap needs the database and CP_SECRETS_KEYS.
//
// To rotate: run keygen, put the new key first in CP_SECRETS_KEYS (before the
// old ones), restart, run rewrap, and only then drop the old key.
func Secrets(ctx context.Context, args []string, getenv config.Getenv, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, secretsUsage)
		return 2
	}
	switch args[0] {
	case "keygen":
		fs := flag.NewFlagSet("secrets keygen", flag.ContinueOnError)
		fs.SetOutput(stderr)
		id := fs.String("id", "k1", "name of the key (letters, digits, '.', '_' and '-')")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		k, err := secrets.GenerateKey(*id)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "secrets keygen:", err)
			return 2
		}
		_, _ = fmt.Fprintln(stdout, k)
		return 0
	case "rewrap":
		ring, err := secrets.ParseRing(getenv("CP_SECRETS_KEYS"))
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "secrets rewrap: CP_SECRETS_KEYS:", err)
			return 2
		}
		dsn, err := config.DatabaseURL(getenv)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "secrets rewrap:", err)
			return 2
		}
		st, err := store.Open(ctx, dsn)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "secrets rewrap: database:", err)
			return 1
		}
		defer st.Close()
		n, err := secrets.New(st, ring).Rewrap(ctx)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "secrets rewrap: %v (%d keys were moved before this)\n", err, n)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "%d organization key(s) now wrapped by %q\n", n, ring.Active())
		return 0
	}
	_, _ = fmt.Fprint(stderr, secretsUsage)
	return 2
}
