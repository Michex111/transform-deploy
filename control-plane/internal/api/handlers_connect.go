package api

import (
	"context"
	"fmt"
	"sort"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
)

// GetServiceEnvConnect implements apigen.StrictServerInterface.
func (s *Server) GetServiceEnvConnect(ctx context.Context, req apigen.GetServiceEnvConnectRequestObject) (apigen.GetServiceEnvConnectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	out := apigen.ConnectInfo{
		Service: se.ServiceName, Environment: se.EnvironmentName, Type: apigen.ConnectInfoType(se.ServiceType),
		Deployed: se.CurrentDeploymentID.Valid, Domains: []apigen.Domain{}, Snippets: []apigen.ConnectSnippet{},
	}

	rows, err := s.Store.ListDomains(ctx, db.ListDomainsParams{OrgID: a.Org.ID, ServiceEnvID: se.ID})
	if err != nil {
		return nil, err
	}
	var platformURL, firstVerified string
	var pending []string
	for _, d := range rows {
		v := s.domainView(d)
		out.Domains = append(out.Domains, v)
		switch {
		case v.Verified && v.Kind == apigen.DomainKind("platform") && platformURL == "":
			platformURL = deref(v.Url)
		case v.Verified && firstVerified == "":
			firstVerified = deref(v.Url)
		case !v.Verified:
			pending = append(pending, v.Hostname)
		}
	}
	switch {
	case platformURL != "":
		out.Url = &platformURL
	case firstVerified != "":
		out.Url = &firstVerified
	}

	if se.ServiceType == spec.TypeContainer && se.CurrentDeploymentID.Valid {
		if dep, err := s.Store.GetDeployment(ctx, se.CurrentDeploymentID.UUID); err == nil {
			if rs, err := spec.ParseRuntimeSpec(dep.RuntimeSpec); err == nil && rs.Port > 0 {
				port, proto := rs.Port, "http"
				out.Port, out.Protocol = &port, &proto
			}
		}
	}

	name, env := se.ServiceName, se.EnvironmentName
	if a.Role.AtLeast(auth.RoleDeveloper) {
		hooks, err := s.Store.ListDeployHooks(ctx, db.ListDeployHooksParams{OrgID: a.Org.ID, ProjectID: se.ProjectID})
		if err != nil {
			return nil, err
		}
		list := []apigen.DeployHook{}
		for _, h := range hooks {
			if h.EnvironmentName == env {
				list = append(list, toDeployHook(h.ID, h.Name, h.EnvironmentName, h.TokenHint, h.CreatedAt, h.LastUsedAt))
			}
		}
		out.DeployHooks = &list
		tmpl := s.Cfg.Origin() + "/hooks/deploy/<token>"
		out.DeployHookUrl = &tmpl
	}

	add := func(title, command string) {
		out.Snippets = append(out.Snippets, apigen.ConnectSnippet{Title: title, Command: command})
	}
	if out.Url != nil {
		add("Check that it answers", "curl -i "+*out.Url+"/")
	}
	add("Follow what it prints", fmt.Sprintf("transform logs %s --env %s -f", name, env))
	add("Deploy it again", fmt.Sprintf("transform deploy %s --env %s", name, env))
	if out.DeployHooks != nil && len(*out.DeployHooks) > 0 {
		add("Deploy from a script or CI (the token is shown only when a hook is created)", "curl -X POST "+*out.DeployHookUrl)
	}
	sort.Strings(pending)
	for _, h := range pending {
		add("Check the DNS records for "+h, fmt.Sprintf("transform domains verify %s %s --env %s", name, h, env))
	}
	return apigen.GetServiceEnvConnect200JSONResponse(out), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
