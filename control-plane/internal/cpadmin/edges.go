package cpadmin

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"transform-deploy/control-plane/internal/api"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// EdgesUsage is shown for `transform-cp edges`.
const EdgesUsage = `  edges add NAME       register a router and print its token (shown once): set it as CP_EDGE_INGEST_TOKEN on that router
  edges list           show routers and when each last reported
  edges revoke NAME    refuse that router's token from now on
`

// Edges runs `edges ...`. getenv supplies CP_DATABASE_URL.
func Edges(ctx context.Context, args []string, getenv config.Getenv, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, "usage: transform-cp edges ...\n"+EdgesUsage)
		return 2
	}
	switch args[0] {
	case "add", "revoke":
		if len(args) != 2 {
			_, _ = fmt.Fprintf(stderr, "usage: transform-cp edges %s NAME\n", args[0])
			return 2
		}
	case "list":
		if len(args) != 1 {
			_, _ = fmt.Fprint(stderr, "usage: transform-cp edges list\n")
			return 2
		}
	default:
		_, _ = fmt.Fprintf(stderr, "transform-cp edges: unknown command %q\n", args[0])
		return 2
	}
	dsn, err := config.DatabaseURL(getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp edges:", err)
		return 2
	}
	st, err := store.Open(ctx, dsn)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp edges: database:", err)
		return 1
	}
	defer st.Close()

	switch args[0] {
	case "add":
		return edgeAdd(ctx, st, args[1], stdout, stderr)
	case "revoke":
		n, err := st.RevokeEdge(ctx, args[1])
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "transform-cp edges revoke:", err)
			return 1
		}
		if n == 0 {
			_, _ = fmt.Fprintf(stderr, "transform-cp edges revoke: no router named %q (or it is already revoked)\n", args[1])
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "router %q revoked: its token is refused from now on\n", args[1])
		return 0
	default:
		return edgeList(ctx, st, stdout, stderr)
	}
}

func edgeAdd(ctx context.Context, st *store.Store, name string, stdout, stderr io.Writer) int {
	token, err := api.NewEdgeToken()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp edges add:", err)
		return 1
	}
	e, err := st.InsertEdge(ctx, db.InsertEdgeParams{Name: name, TokenHash: api.HashEdgeToken(token), TokenHint: token[len(token)-4:]})
	if err != nil {
		switch {
		case store.IsUnique(err):
			_, _ = fmt.Fprintf(stderr, "transform-cp edges add: a router named %q already exists; revoke it first to reuse the name\n", name)
		default:
			_, _ = fmt.Fprintln(stderr, "transform-cp edges add:", err)
		}
		return 1
	}
	// The token is the only secret: it goes to the terminal once, and nowhere else.
	_, _ = fmt.Fprintf(stdout, "router %q registered. Set this on that router, and keep it secret; it cannot be shown again:\n\nCP_EDGE_INGEST_TOKEN=%s\n", e.Name, token)
	return 0
}

func edgeList(ctx context.Context, st *store.Store, stdout, stderr io.Writer) int {
	edges, err := st.ListEdges(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp edges list:", err)
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tTOKEN\tSTATUS\tLAST REPORT")
	for _, e := range edges {
		status, seen := "active", "never"
		if e.RevokedAt != nil {
			status = "revoked"
		}
		if e.LastSeenAt != nil {
			seen = e.LastSeenAt.Format(time.RFC3339)
		}
		_, _ = fmt.Fprintf(tw, "%s\t…%s\t%s\t%s\n", e.Name, e.TokenHint, status, seen)
	}
	_ = tw.Flush()
	return 0
}
