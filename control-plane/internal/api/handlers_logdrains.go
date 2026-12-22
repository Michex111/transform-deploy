package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// Log drains send a team's runtime logs to an address of its own, signed like webhooks. Sending is best effort and at
// least once: a batch that is not accepted is sent again, and the cursor moves only when it was.

const (
	maxDrains   = 5
	drainBatch  = 500
	drainEvery  = 5 * time.Second
	drainRounds = 10 // batches one pass may send for one drain
)

func drainSecretName(id uuid.UUID) string { return "logdrain:" + id.String() }

func drainView(d db.LogDrain) apigen.LogDrain {
	projects := d.Projects
	if projects == nil {
		projects = []uuid.UUID{}
	}
	return apigen.LogDrain{Id: d.ID, Url: d.Url, Hint: d.SecretHint, Projects: projects, CreatedAt: d.CreatedAt, LastSentAt: d.LastSentAt, LastError: d.LastError}
}

// ListLogDrains lists where logs go.
func (s *Server) ListLogDrains(ctx context.Context, req apigen.ListLogDrainsRequestObject) (apigen.ListLogDrainsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListLogDrains(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.LogDrainList{Items: []apigen.LogDrain{}}
	for _, r := range rows {
		out.Items = append(out.Items, drainView(r))
	}
	return apigen.ListLogDrains200JSONResponse(out), nil
}

// CreateLogDrain adds one.
func (s *Server) CreateLogDrain(ctx context.Context, req apigen.CreateLogDrainRequestObject) (apigen.CreateLogDrainResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	addr, err := webhooks.CheckURL(req.Body.Url, s.Cfg.Webhooks.AllowPrivate)
	if err != nil {
		return nil, titled(errUnprocessable("bad_url", err.Error()), "Bad URL")
	}
	projects := []uuid.UUID{}
	if req.Body.Projects != nil {
		for _, id := range *req.Body.Projects {
			if _, err := s.activeProject(ctx, a.Org.ID, id); err != nil {
				return nil, err
			}
			projects = append(projects, id)
		}
	}
	have, err := s.Store.ListLogDrains(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	if len(have) >= maxDrains {
		return nil, errConflict("drain_limit", "an organization may have 5 log drains")
	}
	secret, err := webhooks.NewSecret()
	if err != nil {
		return nil, err
	}
	// A drain sends what is written after it was made.
	var cursor int64
	if err := s.Store.Pool.QueryRow(ctx, `select case when is_called then last_value else 0 end from runtime_logs_id_seq`).Scan(&cursor); err != nil {
		return nil, err
	}
	id := uuid.New()
	sealed, err := s.Vault.Seal(ctx, a.Org.ID, uuid.Nil, drainSecretName(id), []byte(secret))
	if err != nil {
		return nil, err
	}
	var row db.LogDrain
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if row, err = q.InsertLogDrain(ctx, db.InsertLogDrainParams{ID: id, OrgID: a.Org.ID, Url: addr, SecretEnc: sealed, SecretHint: secret[len(secret)-4:], Projects: projects, Cursor: cursor}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "logdrain.create", "log_drain", id.String(), map[string]any{"url": addr})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateLogDrain201JSONResponse(apigen.CreatedLogDrain{Drain: drainView(row), Secret: secret}), nil
}

// DeleteLogDrain removes one.
func (s *Server) DeleteLogDrain(ctx context.Context, req apigen.DeleteLogDrainRequestObject) (apigen.DeleteLogDrainResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteLogDrain(ctx, db.DeleteLogDrainParams{ID: req.DrainId, OrgID: a.Org.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound("drain_not_found", "no such log drain")
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "logdrain.delete", "log_drain", req.DrainId.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteLogDrain204Response{}, nil
}

type drainLine struct {
	Time        time.Time `json:"time"`
	Project     uuid.UUID `json:"project_id"`
	Service     string    `json:"service"`
	Environment string    `json:"environment"`
	Instance    int32     `json:"instance"`
	Stream      string    `json:"stream"`
	Line        string    `json:"line"`
}

var drainStreams = []string{"stdout", "stderr", "system"}

// SendLogDrains sends every drain what has arrived since it was last accepted.
func (s *Server) SendLogDrains(ctx context.Context) error {
	if s.Vault == nil {
		return nil
	}
	drains, err := s.Store.ListAllLogDrains(ctx)
	if err != nil {
		return err
	}
	for _, d := range drains {
		if err := s.sendDrain(ctx, d); err != nil {
			msg := err.Error()
			if len(msg) > 300 {
				msg = msg[:300]
			}
			if err := s.Store.SetLogDrainError(ctx, db.SetLogDrainErrorParams{ID: d.ID, LastError: &msg}); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func (s *Server) sendDrain(ctx context.Context, d db.LogDrain) error {
	cursor := d.Cursor
	for round := 0; round < drainRounds; round++ {
		rows, err := s.Store.DrainLines(ctx, db.DrainLinesParams{OrgID: d.OrgID, Projects: d.Projects, After: cursor, Lim: drainBatch})
		if err != nil || len(rows) == 0 {
			return err
		}
		lines := make([]drainLine, len(rows))
		for i, r := range rows {
			stream := "system"
			if int(r.Stream) < len(drainStreams) {
				stream = drainStreams[r.Stream]
			}
			lines[i] = drainLine{Time: r.Ts, Project: r.ProjectID, Service: r.Service, Environment: r.Environment, Instance: r.Instance, Stream: stream, Line: r.Line}
		}
		body, err := json.Marshal(map[string]any{"lines": lines})
		if err != nil {
			return err
		}
		secret, err := s.Vault.Open(ctx, d.OrgID, uuid.Nil, drainSecretName(d.ID), d.SecretEnc)
		if err != nil {
			return err
		}
		res := webhooks.Send(ctx, s.webhookClient(), d.Url, string(secret), uuid.NewString(), "logs", body)
		if !res.OK {
			return fmt.Errorf("the address answered %d %s", res.Status, res.Err)
		}
		cursor = rows[len(rows)-1].ID
		if err := s.Store.SetLogDrainSent(ctx, db.SetLogDrainSentParams{ID: d.ID, Cursor: cursor}); err != nil {
			return err
		}
		if len(rows) < drainBatch {
			return nil
		}
	}
	return nil
}

// RegisterLogDrainTasks sends drains in the background.
func (s *Server) RegisterLogDrainTasks(r *background.Runner) {
	r.Add(background.Task{Name: "log-drains", Every: drainEvery, Run: s.SendLogDrains})
}
