package deploy

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// GitHubReporter mirrors deployments to GitHub's deployments API, so a commit
// shows where it is running. Whatever goes wrong here is logged and ignored:
// reporting never decides whether something deploys.
type GitHubReporter struct {
	Store     *store.Store
	Provider  gitprovider.Provider
	Log       *slog.Logger
	PublicURL string
}

// Report implements Reporter.
func (r *GitHubReporter) Report(ctx context.Context, rep Report) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := r.report(ctx, rep); err != nil {
		r.Log.WarnContext(ctx, "report a deployment to GitHub", "deployment_id", rep.Deployment.ID.String(), "err", err)
	}
}

func (r *GitHubReporter) report(ctx context.Context, rep Report) error {
	dep := rep.Deployment
	if dep.Sha == "" || dep.Status == "skipped" || dep.Status == "superseded" {
		return nil
	}
	project, err := r.Store.GetProjectByID(ctx, rep.ServiceEnv.ProjectID)
	if err != nil {
		return err
	}
	inst, err := r.Store.GetInstallationByID(ctx, project.InstallationID)
	if err != nil {
		return err
	}
	if inst.DeletedAt != nil || inst.SuspendedAt != nil {
		return nil
	}
	id := int64(0)
	if dep.ProviderID != nil {
		id = *dep.ProviderID
	}
	if id == 0 {
		id, err = r.Provider.CreateDeployment(ctx, inst.InstallationID, project.FullName, gitprovider.Deployment{
			SHA: dep.Sha, Environment: rep.ServiceEnv.ServiceName + "/" + rep.ServiceEnv.EnvironmentName,
			Description: "Deployed by Transform", Production: rep.ServiceEnv.EnvironmentBranch == project.DefaultBranch,
		})
		if err != nil {
			return err
		}
		if err := r.Store.SetDeploymentProviderID(ctx, db.SetDeploymentProviderIDParams{ID: dep.ID, ProviderID: &id}); err != nil {
			return err
		}
	}
	return r.Provider.SetDeploymentStatus(ctx, inst.InstallationID, project.FullName, id, gitprovider.DeploymentStatus{
		State: rep.State, Description: strings.TrimSpace(rep.Description),
	})
}
