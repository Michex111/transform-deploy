package cpadmin

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/retention"
	"transform-deploy/control-plane/internal/server"
	"transform-deploy/control-plane/internal/store"
)

// ArchiveUsage is shown for `transform-cp archive`.
const ArchiveUsage = `  archive get --table T [--org SLUG] [--from DATE] [--to DATE]   print archived rows (JSON lines) that retention removed: tables are
                       service_events, deployment_events, audit_log (with or without --org) and host_events (never --org)
`

// Archive runs `archive ...`. getenv supplies CP_DATABASE_URL and the object storage settings.
func Archive(ctx context.Context, args []string, getenv config.Getenv, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "get" {
		_, _ = fmt.Fprint(stderr, "usage: transform-cp archive get ...\n"+ArchiveUsage)
		return 2
	}
	fs := flag.NewFlagSet("transform-cp archive get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	table := fs.String("table", "", "the table: "+fmt.Sprint(retention.Tables))
	org := fs.String("org", "", "the organization's slug; leave out for rows that belong to none (and for host_events)")
	fromS := fs.String("from", "", "oldest row to print, as 2026-01-31 or RFC 3339 (default: the beginning)")
	toS := fs.String("to", "", "first row not to print (default: now)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *table == "" || fs.NArg() != 0 {
		_, _ = fmt.Fprint(stderr, "usage: transform-cp archive get --table T [--org SLUG] [--from DATE] [--to DATE]\n")
		return 2
	}
	from, to := time.Unix(0, 0).UTC(), time.Now().UTC().Add(time.Minute)
	for _, p := range []struct {
		in  string
		out *time.Time
	}{{*fromS, &from}, {*toS, &to}} {
		if p.in == "" {
			continue
		}
		t, err := parseTime(p.in)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "transform-cp archive get: %q is not a date (2026-01-31) or a time (RFC 3339)\n", p.in)
			return 2
		}
		*p.out = t
	}
	dsn, err := config.DatabaseURL(getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp archive get:", err)
		return 2
	}
	bc, err := config.LoadBlob(getenv)
	if err != nil || !bc.Enabled() {
		_, _ = fmt.Fprintln(stderr, "transform-cp archive get: object storage is not configured (CP_BLOB_DIR or CP_S3_*)")
		return 2
	}
	st, err := store.Open(ctx, dsn)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp archive get: database:", err)
		return 1
	}
	defer st.Close()
	blobs, err := server.OpenBlob(ctx, bc, false)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp archive get: object storage:", err)
		return 1
	}
	scope := retention.Platform
	if *org != "" {
		o, err := st.GetOrgBySlug(ctx, *org)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "transform-cp archive get: no organization %q\n", *org)
			return 1
		}
		scope = o.ID.String()
	}
	out := bufio.NewWriter(stdout)
	n, err := retention.Fetch(ctx, st.Queries, blobs, scope, *table, from, to, func(line []byte) error {
		_, err := out.Write(line)
		return err
	})
	_ = out.Flush()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp archive get:", err)
		return 1
	}
	_, _ = fmt.Fprintf(stderr, "%d rows\n", n)
	return 0
}

func parseTime(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, s)
	return t.UTC(), err
}
