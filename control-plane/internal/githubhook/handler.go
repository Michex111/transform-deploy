// Package githubhook receives GitHub webhooks.
//
// The signature is verified over the raw body before anything is parsed, in
// constant time. Deliveries are deduplicated by their delivery id, and a push is
// stored in the same transaction that enqueues its resolve job, so a push is
// never accepted without being processed. The handler only records and enqueues:
// all real work happens in the job, so GitHub gets its answer in milliseconds.
//
// Request bodies, signatures and tokens are never logged.
package githubhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// MaxBody is GitHub's documented payload limit.
const MaxBody = 25 << 20

// Enqueuer schedules push resolution.
type Enqueuer interface {
	EnqueueResolve(ctx context.Context, tx pgx.Tx, pushID uuid.UUID) error
}

// Handler serves POST /webhooks/github.
type Handler struct {
	Secret []byte
	Store  *store.Store
	Jobs   Enqueuer
	Log    *slog.Logger
}

var (
	reSHA        = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	reDeliveryID = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,100}$`)
)

type reply struct {
	Status string `json:"status"`
	PushID string `json:"push_id,omitempty"`
}

func respond(w http.ResponseWriter, code int, status string, pushID string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(reply{Status: status, PushID: pushID})
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Hub-Signature-256") == "" {
		respond(w, http.StatusUnauthorized, "missing signature", "")
		return
	}
	if ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(ct) != "application/json" {
		respond(w, http.StatusUnsupportedMediaType, "send JSON (set the webhook content type to application/json)", "")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			respond(w, http.StatusRequestEntityTooLarge, "payload too large", "")
			return
		}
		respond(w, http.StatusBadRequest, "could not read the body", "")
		return
	}
	if !gitprovider.VerifySignature(h.Secret, r.Header.Get("X-Hub-Signature-256"), body) {
		h.Log.WarnContext(r.Context(), "webhook signature rejected")
		respond(w, http.StatusUnauthorized, "invalid signature", "")
		return
	}

	delivery := r.Header.Get("X-GitHub-Delivery")
	event := r.Header.Get("X-GitHub-Event")
	if !reDeliveryID.MatchString(delivery) {
		respond(w, http.StatusBadRequest, "missing or malformed delivery id", "")
		return
	}
	switch event {
	case "ping":
		respond(w, http.StatusOK, "pong", "")
	case "push":
		h.push(w, r, delivery, body)
	case "installation":
		h.installation(w, r, body)
	default:
		respond(w, http.StatusAccepted, "ignored", "")
	}
}

type pushPayload struct {
	Ref     string `json:"ref"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Deleted bool   `json:"deleted"`
	Repo    struct {
		ID int64 `json:"id"`
	} `json:"repository"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	HeadCommit *struct {
		Message string `json:"message"`
	} `json:"head_commit"`
	Pusher struct {
		Name string `json:"name"`
	} `json:"pusher"`
}

func (h *Handler) push(w http.ResponseWriter, r *http.Request, delivery string, body []byte) {
	ctx := r.Context()
	var p pushPayload
	if err := json.Unmarshal(body, &p); err != nil {
		respond(w, http.StatusBadRequest, "malformed payload", "")
		return
	}
	branch, isBranch := strings.CutPrefix(p.Ref, "refs/heads/")
	switch {
	case !isBranch || branch == "" || len(p.Ref) > 255:
		respond(w, http.StatusAccepted, "ignored: not a branch", "")
		return
	case p.Deleted:
		respond(w, http.StatusAccepted, "ignored: branch deleted", "")
		return
	case !reSHA.MatchString(p.After) || !reSHA.MatchString(p.Before) || p.Repo.ID == 0:
		respond(w, http.StatusBadRequest, "malformed payload", "")
		return
	}

	project, err := h.Store.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Provider: "github", RepoID: p.Repo.ID})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			respond(w, http.StatusAccepted, "ignored: repository is not connected", "")
			return
		}
		h.Log.ErrorContext(ctx, "webhook: project lookup", "err", err)
		respond(w, http.StatusInternalServerError, "try again", "")
		return
	}
	inst, err := h.Store.GetInstallationByID(ctx, project.InstallationID)
	if err != nil {
		h.Log.ErrorContext(ctx, "webhook: installation lookup", "err", err)
		respond(w, http.StatusInternalServerError, "try again", "")
		return
	}
	// The event must come from the installation this project is connected through.
	if inst.InstallationID != p.Installation.ID {
		respond(w, http.StatusAccepted, "ignored: installation mismatch", "")
		return
	}
	envs, err := h.Store.ListEnvironmentsForBranch(ctx, db.ListEnvironmentsForBranchParams{ProjectID: project.ID, Branch: branch})
	if err != nil {
		h.Log.ErrorContext(ctx, "webhook: environments", "err", err)
		respond(w, http.StatusInternalServerError, "try again", "")
		return
	}
	if len(envs) == 0 {
		respond(w, http.StatusAccepted, "ignored: branch is not deployed", "")
		return
	}

	msg, pusher := "", clip(p.Pusher.Name, 100)
	if p.HeadCommit != nil {
		msg = clip(p.HeadCommit.Message, 1000)
	}
	var pushID uuid.UUID
	duplicate := false
	err = h.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.InsertPush(ctx, db.InsertPushParams{
			OrgID: project.OrgID, ProjectID: project.ID, DeliveryID: delivery, Ref: p.Ref,
			BeforeSha: p.Before, AfterSha: p.After, Pusher: pusher, HeadMessage: msg, Source: "webhook",
		})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				duplicate = true // ON CONFLICT DO NOTHING: GitHub redelivered
				return nil
			}
			return err
		}
		pushID = row.ID
		return h.Jobs.EnqueueResolve(ctx, tx, row.ID)
	})
	switch {
	case err != nil:
		// A non-2xx makes GitHub (or an operator) redeliver, which is what we want.
		h.Log.ErrorContext(ctx, "webhook: store push", "err", err)
		respond(w, http.StatusInternalServerError, "try again", "")
	case duplicate:
		respond(w, http.StatusOK, "duplicate", "")
	default:
		respond(w, http.StatusAccepted, "queued", pushID.String())
	}
}

type installationPayload struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
}

// installation keeps our copy of an installation's lifecycle in step with GitHub.
// Installations we do not know are ignored: they are bound to an organization
// through the connect flow, never by a webhook.
func (h *Handler) installation(w http.ResponseWriter, r *http.Request, body []byte) {
	ctx := r.Context()
	var p installationPayload
	if err := json.Unmarshal(body, &p); err != nil || p.Installation.ID == 0 {
		respond(w, http.StatusBadRequest, "malformed payload", "")
		return
	}
	row, err := h.Store.GetInstallationByProviderID(ctx, db.GetInstallationByProviderIDParams{Provider: "github", InstallationID: p.Installation.ID})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			respond(w, http.StatusAccepted, "ignored: unknown installation", "")
			return
		}
		respond(w, http.StatusInternalServerError, "try again", "")
		return
	}
	now := time.Now()
	suspended, deleted := row.SuspendedAt, row.DeletedAt
	switch p.Action {
	case "deleted":
		deleted = &now
	case "suspend":
		suspended = &now
	case "unsuspend":
		suspended = nil
	default:
		respond(w, http.StatusAccepted, "ignored", "")
		return
	}
	if err := h.Store.SetInstallationState(ctx, db.SetInstallationStateParams{
		Provider: "github", InstallationID: p.Installation.ID, SuspendedAt: suspended, DeletedAt: deleted}); err != nil {
		h.Log.ErrorContext(ctx, "webhook: installation state", "err", err)
		respond(w, http.StatusInternalServerError, "try again", "")
		return
	}
	respond(w, http.StatusOK, "updated", "")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
