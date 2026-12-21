package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const settingsPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/settings"

func settingsBody(version int64, overrides map[string]string) map[string]any {
	val := func(key, kind, doc, yaml string) map[string]any {
		m := map[string]any{"key": key, "kind": kind, "doc": doc, "value": yaml, "from": "default"}
		if yaml != "" {
			m["from"] = "transform.yaml"
		}
		if o, ok := overrides[key]; ok {
			m["file"], m["value"], m["from"] = yaml, o, "override"
		}
		return m
	}
	return map[string]any{"service_env_id": apiProd, "version": version, "overrides": overrides, "settings": []any{
		val("run.command", "string", "replaces the start command", ""),
		val("run.port", "int", "the port", "8000"),
		val("run.health.http", "string", "health path", "/healthz"),
	}}
}

func TestSettingsShowWhereEachValueComesFrom(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+settingsPath, 200, settingsBody(2, map[string]string{"run.port": "9001", "run.command": "node server.js"}))
	_, _, _ = r.Run("link")
	code, out, e := r.Run("settings", "api")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "settings", out, "api (production)", "SETTING", "run.command", "node server.js", "override (transform.yaml: -)",
		"run.port", "9001", "override (transform.yaml: 8000)", "run.health.http", "/healthz", "transform.yaml")
	mustNotContain(t, "settings", out, "Nothing is overridden")

	code, out, _ = r.Run("settings", "api", "--json")
	var st struct {
		Version   int64
		Overrides map[string]string
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.Version != 2 || st.Overrides["run.port"] != "9001" {
		t.Fatalf("%d %s", code, out)
	}
	// staging was asked for, not production.
	r.Run("settings", "api", "--env", "staging")
	if len(cp.Requests("GET", "/api/v1/orgs/acme/service-envs/"+apiStg+"/settings")) != 1 {
		t.Fatal("--env was not used")
	}
}

func TestSettingsSayWhenThereIsNothingToShowOrNothingOverridden(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+settingsPath, 200, map[string]any{"service_env_id": apiProd, "version": 0, "overrides": map[string]string{}, "settings": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/settings", 200, settingsBody(0, map[string]string{}))
	_, _, _ = r.Run("link")
	if _, out, _ := r.Run("settings", "api"); !strings.Contains(out, "has not been through a push yet") {
		t.Fatal(out)
	}
	if _, out, _ := r.Run("settings", "web"); !strings.Contains(out, "Nothing is overridden. Change one with: transform settings web set KEY=VALUE") {
		t.Fatal(out)
	}
}

func TestSettingsSetAndUnsetSendWhatWasTypedAndFollowThePush(t *testing.T) {
	r, cp := shop(t)
	var bodies []string
	cp.Mux.HandleFunc("PATCH "+settingsPath, func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		bodies = append(bodies, string(b))
		_ = json.NewEncoder(w).Encode(map[string]any{"push_id": "p-1", "settings": settingsBody(1, map[string]string{"run.command": "node server.js --port=8000"})})
	})
	cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", 200, map[string]any{"items": []any{
		map[string]any{"id": "p-1", "seq": 1, "ref": "refs/heads/main", "before_sha": "0", "after_sha": "abc", "pusher": "settings", "message": "m",
			"status": "resolved", "source": "manual", "received_at": time.Now().UTC().Format(time.RFC3339),
			"decisions": []any{map[string]any{"service": "api", "environment": "production", "outcome": "skip", "reason": "nothing changed for this service"}}},
	}})
	_, _, _ = r.Run("link")

	// The shell has already split the quotes: one argument holds the whole value, equals signs and all.
	code, out, e := r.Run("settings", "api", "set", "run.command=node server.js --port=8000")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "set", out, "Updated run.command of api (production).", "Redeploying with the new settings.", "api", "skip", "nothing changed for this service")
	if len(bodies) != 1 || bodies[0] != `{"set":{"run.command":"node server.js --port=8000"}}` {
		t.Fatalf("%q", bodies)
	}

	if code, out, e := r.Run("settings", "api", "unset", "run.command", "run.port", "--wait=false"); code != 0 || !strings.Contains(out, "Updated run.command, run.port of api") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if bodies[1] != `{"unset":["run.command","run.port"]}` {
		t.Fatalf("%q", bodies[1])
	}
}

func TestSettingsOfAServiceThatIsNotDeployedYetNeedNoRedeploy(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("PATCH "+settingsPath, 200, map[string]any{"push_id": nil, "settings": settingsBody(1, map[string]string{"run.port": "9000"})})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("settings", "api", "set", "run.port=9000")
	if code != 0 || !strings.Contains(out, "Nothing is deployed yet, so these apply to its first deployment.") || strings.Contains(out, "Redeploying") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}

func TestSettingsErrorsAreSaidBeforeAndAfterTheServer(t *testing.T) {
	r, cp := shop(t)
	cp.Problem("PATCH "+settingsPath, 422, "invalid_settings", "with these settings the service would not be valid: port 70000 is out of range 1-65535")
	_, _, _ = r.Run("link")

	// A mistyped key never reaches the server, and the message lists the ones that exist.
	code, _, e := r.Run("settings", "api", "set", "run.prot=9000")
	if code != 1 || !strings.Contains(e, `"run.prot" is not a setting that can be changed`) || !strings.Contains(e, "run.command") || !strings.Contains(e, "build.command") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := r.Run("settings", "api", "unset", "nope"); code != 1 || !strings.Contains(e, "not a setting") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := r.Run("settings", "api", "set", "run.port"); code != 1 || !strings.Contains(e, "is not KEY=VALUE") {
		t.Fatalf("%d %s", code, e)
	}
	if n := len(cp.Requests("PATCH", settingsPath)); n != 0 {
		t.Fatalf("%d requests reached the server", n)
	}
	// What the server refuses is shown as it said it.
	if code, _, e := r.Run("settings", "api", "set", "run.port=70000"); code != 1 || !strings.Contains(e, "out of range 1-65535") {
		t.Fatalf("%d %s", code, e)
	}
	// Usage.
	for _, args := range [][]string{{"settings"}, {"settings", "api", "set"}, {"settings", "api", "frobnicate", "x"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

// Sleep settings take effect at once on a deployed service; the command says so instead of waiting for a deployment.
func TestSleepSettingsTakeEffectWithoutADeployment(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("PATCH "+settingsPath, 200, map[string]any{"push_id": nil, "settings": settingsBody(1, map[string]string{"run.sleep.after": "30"})})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("settings", "api", "set", "run.sleep.after=30", "run.sleep.enabled=false")
	if code != 0 || !strings.Contains(out, "These take effect now, without a deployment.") || strings.Contains(out, "Nothing is deployed yet") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}
