package deploy_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (w *world) envPath(service string) string {
	return "/api/v1/orgs/acme/service-envs/" + w.serviceEnv(service).ID.String() + "/env"
}

type envView struct {
	Version         int64
	DeployedVersion *int64 `json:"deployed_version"`
	Vars            []struct {
		Key    string
		Secret bool
		Value  *string
	}
}

func (w *world) envView(service string) envView {
	w.t.Helper()
	r := w.viewer.Do("GET", w.envPath(service), nil)
	if r.Status != 200 {
		w.t.Fatalf("%d %s", r.Status, r.Body)
	}
	var v envView
	r.JSON(&v)
	return v
}

func manyVars(prefix string, n int) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := range n {
		out = append(out, map[string]any{"key": fmt.Sprintf("%s_%03d", prefix, i), "value": fmt.Sprintf("v%d", i), "secret": i%10 == 0})
	}
	return out
}

func TestAnImportOfManyVariablesIsOneNewVersionAndOneRedeploy(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	before := w.envView("api")
	if before.DeployedVersion == nil || *before.DeployedVersion != before.Version {
		t.Fatalf("a service that was just deployed has what it runs with: %+v", before)
	}
	deployments := w.count(`select count(*) from deployments`)

	if r := w.dev.Do("PATCH", w.envPath("api"), map[string]any{"set": manyVars("BULK", 150)}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	after := w.envView("api")
	if after.Version != before.Version+1 || len(after.Vars) != len(before.Vars)+150 {
		t.Fatalf("150 variables are one change: %d -> %d, %d variables", before.Version, after.Version, len(after.Vars))
	}
	// The running service has not seen them yet, and the state says so until the redeploy lands.
	if after.DeployedVersion == nil || *after.DeployedVersion != before.Version {
		t.Fatalf("the running deployment still has the old values: %+v", after.DeployedVersion)
	}
	cmd := h.next()
	if env := cmd.GetDeployContainer().Env; env["BULK_001"] != "v1" || env["BULK_149"] != "v149" || len(cmd.GetDeployContainer().SecretKeys) < 16 {
		t.Fatalf("the redeploy carries all of them: %d", len(env))
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if n := w.count(`select count(*) from deployments`); n != deployments+1 {
		t.Fatalf("%d deployments for one import", n-deployments)
	}
	if v := w.envView("api"); v.DeployedVersion == nil || *v.DeployedVersion != after.Version {
		t.Fatalf("%+v", v.DeployedVersion)
	}
	var secrets, plainValues int
	for _, v := range w.envView("api").Vars {
		if strings.HasPrefix(v.Key, "BULK_") {
			if v.Secret && v.Value != nil {
				t.Fatalf("%s: a secret's value must not be returned", v.Key)
			}
			if v.Secret {
				secrets++
			} else if v.Value != nil {
				plainValues++
			}
		}
	}
	if secrets != 15 || plainValues != 135 {
		t.Fatalf("%d secrets, %d plain", secrets, plainValues)
	}
}

func TestTheNumberOfVariablesInOneRequestAndInTotalIsLimited(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	if r := w.dev.Do("PATCH", w.envPath("api"), map[string]any{"set": manyVars("A", 201)}); r.Status != 400 && r.Status != 422 {
		t.Fatalf("201 in one request: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("PATCH", w.envPath("api"), map[string]any{"set": manyVars("A", 190)}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	v, deployments := w.envView("api"), w.count(`select count(*) from deployments`)

	// Over the total: refused whole, the version does not move and nothing is redeployed.
	r := w.dev.Do("PATCH", w.envPath("api"), map[string]any{"set": manyVars("B", 50)})
	if r.Status != 422 || !strings.Contains(r.Body, "too_many_variables") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if now := w.envView("api"); now.Version != v.Version || len(now.Vars) != len(v.Vars) || w.count(`select count(*) from deployments`) != deployments {
		t.Fatalf("a refused import changed something: %d -> %d", v.Version, now.Version)
	}
	// Setting and removing in the same request counts what is left.
	unset := make([]string, 0, 45)
	for i := range 45 {
		unset = append(unset, fmt.Sprintf("A_%03d", i))
	}
	if r := w.dev.Do("PATCH", w.envPath("api"), map[string]any{"set": manyVars("B", 50), "unset": unset}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestConnectSaysHowToReachAServiceToThosePeopleAllowedToKnow(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	dns := &txtDNS{}
	w.app.App.API.TXT = dns
	path := func() string { return "/api/v1/orgs/acme/service-envs/" + w.serviceEnv("api").ID.String() + "/connect" }
	type info struct {
		Service, Environment, Type string
		Deployed                   bool
		URL                        *string
		Port                       *int
		Protocol                   *string
		Domains                    []struct {
			Hostname, Kind string
			Verified       bool
			DNS            *struct {
				TxtName     string `json:"txt_name"`
				TxtValue    string `json:"txt_value"`
				CnameTarget string `json:"cname_target"`
			} `json:"dns"`
		}
		DeployHooks   *[]struct{ Name, Environment, Hint string } `json:"deploy_hooks"`
		DeployHookURL *string                                     `json:"deploy_hook_url"`
		Snippets      []struct{ Title, Command string }
	}
	get := func(who *actor) (info, int) {
		r := who.Do("GET", path(), nil)
		var i info
		if r.Status == 200 {
			r.JSON(&i)
		}
		return i, r.Status
	}

	// Before the first deployment there is no address and nothing to listen on.
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	i, status := get(w.owner)
	if status != 200 || i.Deployed || i.URL != nil || i.Port != nil || i.Service != "api" || i.Environment != "production" || i.Type != "container" {
		t.Fatalf("%d %+v", status, i)
	}
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")

	// A domain of its own that DNS does not carry yet is listed with what to create.
	se := w.serviceEnv("api")
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/domains", map[string]any{"hostname": "app.customer.example.org"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/projects/"+w.proj.ID.String()+"/deploy-hooks", map[string]any{"name": "ci", "environment": "production"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	i, _ = get(w.owner)
	if !i.Deployed || i.URL == nil || !strings.HasSuffix(*i.URL, "."+platformDomain) || i.Port == nil || *i.Port != 8000 || i.Protocol == nil || *i.Protocol != "http" {
		t.Fatalf("%+v", i)
	}
	var pending, platform int
	for _, d := range i.Domains {
		switch {
		case d.Kind == "platform" && d.Verified:
			platform++
		case d.Hostname == "app.customer.example.org" && !d.Verified && d.DNS != nil && d.DNS.TxtName == "_transform-challenge.app.customer.example.org" &&
			strings.HasPrefix(d.DNS.TxtValue, "transform-verify=") && d.DNS.CnameTarget != "":
			pending++
		}
	}
	if platform != 1 || pending != 1 {
		t.Fatalf("%+v", i.Domains)
	}
	if i.DeployHooks == nil || len(*i.DeployHooks) != 1 || (*i.DeployHooks)[0].Name != "ci" || i.DeployHookURL == nil || !strings.HasSuffix(*i.DeployHookURL, "/hooks/deploy/<token>") {
		t.Fatalf("%+v", i.DeployHooks)
	}
	var verify, curl bool
	for _, s := range i.Snippets {
		verify = verify || strings.Contains(s.Command, "transform domains verify api app.customer.example.org --env production")
		curl = curl || strings.HasPrefix(s.Command, "curl -i "+*i.URL)
	}
	if !verify || !curl {
		t.Fatalf("%+v", i.Snippets)
	}
	for _, d := range i.Domains {
		if strings.Contains(fmt.Sprint(d), "hooks/deploy/dh_") {
			t.Fatal("a hook's address was shown again")
		}
	}

	// Hooks are for those who may deploy; a viewer sees the rest, and a stranger sees nothing.
	if v, status := get(w.viewer); status != 200 || v.DeployHooks != nil || v.DeployHookURL != nil || v.URL == nil || len(v.Domains) != 2 {
		t.Fatalf("viewer: %d %+v", status, v)
	}
	if d, status := get(w.dev); status != 200 || d.DeployHooks == nil {
		t.Fatalf("developer: %d", status)
	}
	if _, status := get(w.outsider); status != 404 {
		t.Fatalf("outsider: %d", status)
	}

	// Once the name is proven, it is verified, has nothing left to create and no check is suggested.
	dns.set("_transform-challenge.app.customer.example.org", "transform-verify="+func() string {
		for _, d := range i.Domains {
			if d.DNS != nil {
				return strings.TrimPrefix(d.DNS.TxtValue, "transform-verify=")
			}
		}
		return ""
	}())
	var domainID string
	{
		r := w.owner.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/domains", nil)
		var l struct {
			Items []struct{ ID, Hostname string }
		}
		r.JSON(&l)
		for _, d := range l.Items {
			if d.Hostname == "app.customer.example.org" {
				domainID = d.ID
			}
		}
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/acme/domains/"+domainID+"/verify", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	i, _ = get(w.owner)
	for _, d := range i.Domains {
		if !d.Verified || d.DNS != nil {
			t.Fatalf("%+v", d)
		}
	}
	for _, s := range i.Snippets {
		if strings.Contains(s.Command, "domains verify") {
			t.Fatalf("there is nothing left to verify: %+v", s)
		}
	}
}

func TestTheCommandImportsAFileAndSaysHowToReachTheService(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, e := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	file := filepath.Join(c.dir, ".env.production")
	body := "# production\nLOG_LEVEL=debug\nGREETING=\"hello world\"\nSESSION_SECRET=very-secret-value-123\nexport FEATURE_X=on\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	before := w.envView("api")

	code, out, e := c.run("env", "import", "api", ".env.production", "--dry-run")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "dry run", out, "+ LOG_LEVEL", "+ GREETING", "+ FEATURE_X", "+ SESSION_SECRET = (hidden here", "This was a dry run")
	if strings.Contains(out+e, "very-secret-value-123") || w.envView("api").Version != before.Version {
		t.Fatal("a dry run changed something or showed a value that looks secret")
	}

	code, out, e = c.run("env", "import", "api", ".env.production", "--secret", "SESSION_SECRET", "--yes")
	if code != 0 || strings.Contains(out+e, "very-secret-value-123") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "import", out, "+ SESSION_SECRET = (secret)", "Imported into api (production): 4 set, 0 removed")
	cmd := h.next()
	dc := cmd.GetDeployContainer()
	if dc.Env["GREETING"] != "hello world" || dc.Env["FEATURE_X"] != "on" || dc.Env["SESSION_SECRET"] != "very-secret-value-123" {
		t.Fatalf("%v", dc.Env)
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if v := w.envView("api"); v.Version != before.Version+1 {
		t.Fatalf("%d -> %d", before.Version, v.Version)
	}

	// Importing the same file again changes nothing, and so redeploys nothing.
	deployments := w.count(`select count(*) from deployments`)
	code, out, _ = c.run("env", "import", "api", ".env.production", "--secret", "SESSION_SECRET", "--yes")
	if code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	mustHave(t, "second import", out, "= 3 unchanged", "~ SESSION_SECRET = (secret) written again")
	if n := w.count(`select count(*) from deployments`); n != deployments+1 {
		// A secret cannot be compared, so writing it again is a change, and one redeploy.
		t.Fatalf("%d new deployments", n-deployments)
	}
	if code, out, _ = c.run("env", "list", "api"); code != 0 || !strings.Contains(out, "older version of these variables") {
		t.Fatalf("a redeploy is under way and the list should say so: %d %s", code, out)
	}
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")

	code, out, e = c.run("connect", "api")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "connect", out, "api (production)", "Address:   http://", "."+platformDomain, "Listens:   port 8000 (http)", "transform logs api --env production -f", "transform deploy api --env production")
	if code, out, _ = c.run("env", "list", "api"); code != 0 || strings.Contains(out, "older version") {
		t.Fatalf("%d %s", code, out)
	}
}
