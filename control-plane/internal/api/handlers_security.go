package api

import (
	"context"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store/db"
)

// GetUsageHistory is what each project used, per UTC day.
func (s *Server) GetUsageHistory(ctx context.Context, req apigen.GetUsageHistoryRequestObject) (apigen.GetUsageHistoryResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	days := 30
	if req.Params.Days != nil {
		days = min(max(*req.Params.Days, 1), 90)
	}
	since := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-days)
	rows, err := s.Store.UsageHistory(ctx, db.UsageHistoryParams{OrgID: a.Org.ID, Since: since})
	if err != nil {
		return nil, err
	}
	out := apigen.UsageHistory{}
	for _, r := range rows {
		out.Items = append(out.Items, struct {
			BuildMinutes  float64            `json:"build_minutes"`
			BytesIn       int64              `json:"bytes_in"`
			BytesOut      int64              `json:"bytes_out"`
			Day           openapi_types.Date `json:"day"`
			InstanceHours int64              `json:"instance_hours"`
			MemoryGbHours float64            `json:"memory_gb_hours"`
			ProjectId     openapi_types.UUID `json:"project_id"`
			Requests      int64              `json:"requests"`
		}{
			Day: openapi_types.Date{Time: r.Day.Time}, ProjectId: r.ProjectID, Requests: r.Requests, BytesIn: r.BytesIn, BytesOut: r.BytesOut,
			BuildMinutes: r.BuildSeconds / 60, InstanceHours: r.InstanceHours, MemoryGbHours: r.MemBytesHours / (1 << 30),
		})
	}
	if out.Items == nil {
		out.Items = out.Items[:0]
	}
	return apigen.GetUsageHistory200JSONResponse(out), nil
}

func (s *Server) securityView(ctx context.Context, org uuid.UUID) (apigen.Security, error) {
	sec, err := s.Store.GetOrgSecurity(ctx, org)
	if err != nil {
		return apigen.Security{}, err
	}
	rows, err := s.Store.ListOrgTokens(ctx, org)
	if err != nil {
		return apigen.Security{}, err
	}
	out := apigen.Security{RequireVerifiedCommits: sec.RequireVerifiedCommits, TokensRevokedAt: sec.TokensRevokedAt, Tokens: []apigen.TeamToken{}}
	for _, t := range rows {
		// A token the team revoked no longer reaches it.
		if sec.TokensRevokedAt != nil && !t.CreatedAt.After(*sec.TokensRevokedAt) {
			continue
		}
		out.Tokens = append(out.Tokens, apigen.TeamToken{
			Id: t.ID, Name: t.Name, Owner: t.Owner, Hint: t.TokenHint, Scoped: t.OrgID.Valid,
			CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, ExpiresAt: t.ExpiresAt,
		})
	}
	return out, nil
}

// GetSecurity reports the team's security rules and the tokens that reach it.
func (s *Server) GetSecurity(ctx context.Context, req apigen.GetSecurityRequestObject) (apigen.GetSecurityResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	out, err := s.securityView(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetSecurity200JSONResponse(out), nil
}

// UpdateSecurity changes the rules.
func (s *Server) UpdateSecurity(ctx context.Context, req apigen.UpdateSecurityRequestObject) (apigen.UpdateSecurityResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.SetOrgVerifiedCommits(ctx, db.SetOrgVerifiedCommitsParams{ID: a.Org.ID, RequireVerifiedCommits: req.Body.RequireVerifiedCommits}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "security.update", "org", a.Org.ID.String(), map[string]any{"require_verified_commits": req.Body.RequireVerifiedCommits})
	})
	if err != nil {
		return nil, err
	}
	out, err := s.securityView(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateSecurity200JSONResponse(out), nil
}

// RevokeTeamTokens refuses every personal access token made before now.
func (s *Server) RevokeTeamTokens(ctx context.Context, req apigen.RevokeTeamTokensRequestObject) (apigen.RevokeTeamTokensResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.RevokeOrgTokens(ctx, a.Org.ID); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "security.tokens_revoked", "org", a.Org.ID.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	out, err := s.securityView(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.RevokeTeamTokens200JSONResponse(out), nil
}

// DeleteTeamToken removes a token that is scoped to this team.
func (s *Server) DeleteTeamToken(ctx context.Context, req apigen.DeleteTeamTokenRequestObject) (apigen.DeleteTeamTokenResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteOrgToken(ctx, db.DeleteOrgTokenParams{ID: req.TokenId, OrgID: uuid.NullUUID{UUID: a.Org.ID, Valid: true}})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound("token_not_found", "no token of this team with that id; a token for all of someone's teams is theirs to delete")
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "security.token_deleted", "token", req.TokenId.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteTeamToken204Response{}, nil
}
