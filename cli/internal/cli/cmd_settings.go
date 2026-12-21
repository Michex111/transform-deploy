package cli

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
	"transform-deploy/core/spec"
)

// settingsCmd shows a service's settings with where each value comes from, and overrides or restores them.
func (e *Env) settingsCmd(args []string) int {
	const usage = "usage: transform settings <service> [--env NAME]   |   settings <service> set KEY=VALUE...   |   settings <service> unset KEY...   (--wait=false to not follow the redeploy)"
	fs := newFlagSet("transform settings", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	wait := fs.Bool("wait", true, "after a change, wait for the redeploy to finish")
	timeout := fs.Duration("timeout", 30*time.Minute, "how long to wait")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) == 0 || len(pos) == 2 || (len(pos) > 2 && pos[1] != "set" && pos[1] != "unset") {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	var set map[string]string
	var unset []string
	if len(pos) > 2 {
		switch pos[1] {
		case "set":
			set = map[string]string{}
			for _, kv := range pos[2:] {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || k == "" {
					return e.fail(fmt.Errorf("%q is not KEY=VALUE (quote a value with spaces: run.command=\"node server.js\")", kv))
				}
				if _, known := spec.SettingFor(k); !known {
					return e.fail(unknownSetting(k))
				}
				set[k] = v
			}
		case "unset":
			for _, k := range pos[2:] {
				if _, known := spec.SettingFor(k); !known {
					return e.fail(unknownSetting(k))
				}
				unset = append(unset, k)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	se, err := pick(all, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/settings", s.org, se.ID)

	if set == nil && unset == nil {
		var st ServiceSettings
		if err := s.api.Do(ctx, http.MethodGet, path, nil, &st); err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, st)
			return ExitOK
		}
		e.printSettings(se, st)
		return ExitOK
	}

	return e.patchSettings(ctx, s, &c, se, path, set, unset, *wait)
}

// patchSettings changes a service's settings and, when something is deployed, follows the redeploy it causes.
func (e *Env) patchSettings(ctx context.Context, s *session, c *common, se ServiceEnv, path string, set map[string]string, unset []string, wait bool) int {
	body := map[string]any{}
	if len(set) > 0 {
		body["set"] = set
	}
	if len(unset) > 0 {
		body["unset"] = unset
	}
	var resp struct {
		Settings ServiceSettings `json:"settings"`
		PushID   *string         `json:"push_id"`
	}
	if err := s.api.Do(ctx, http.MethodPatch, path, body, &resp); err != nil {
		return e.fail(err)
	}
	if !c.json {
		var names []string
		for k := range set {
			names = append(names, k)
		}
		names = append(names, unset...)
		sort.Strings(names)
		_, _ = fmt.Fprintf(e.Stdout, "Updated %s of %s (%s).\n", strings.Join(names, ", "), se.ServiceName, se.EnvironmentName)
	}
	if resp.PushID == nil {
		keys := append(keysOfSet(set), unset...)
		if c.json {
			printJSON(e.Stdout, map[string]any{"settings": resp.Settings, "ok": true})
		} else if !spec.NeedsDeploy(keys) {
			_, _ = fmt.Fprintln(e.Stdout, "These take effect now, without a deployment.")
		} else {
			_, _ = fmt.Fprintln(e.Stdout, "Nothing is deployed yet, so these apply to its first deployment.")
		}
		return ExitOK
	}
	if !c.json {
		_, _ = fmt.Fprintln(e.Stdout, "Redeploying with the new settings.")
	}
	return e.followPush(ctx, s, c.json, *resp.PushID, []string{se.ServiceName}, wait)
}

func unknownSetting(k string) error {
	var keys []string
	for _, st := range spec.Settings() {
		keys = append(keys, st.Key)
	}
	return fmt.Errorf("%q is not a setting that can be changed; they are: %s", k, strings.Join(keys, ", "))
}

func (e *Env) printSettings(se ServiceEnv, st ServiceSettings) {
	if len(st.Settings) == 0 {
		_, _ = fmt.Fprintf(e.Stdout, "%s (%s) has not been through a push yet, so it has no settings to show.\n", se.ServiceName, se.EnvironmentName)
		return
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s (%s)\n\n", se.ServiceName, se.EnvironmentName)
	var rows [][]string
	for _, v := range st.Settings {
		from := v.From
		if v.From == "override" {
			from = "override (transform.yaml: " + dash(oneLine(v.File, 40)) + ")"
		}
		rows = append(rows, []string{v.Key, dash(oneLine(v.Value, 60)), from})
	}
	table(e.Stdout, []string{"SETTING", "VALUE", "FROM"}, rows)
	if len(st.Overrides) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "\nNothing is overridden. Change one with: transform settings "+se.ServiceName+" set KEY=VALUE")
	}
}

func keysOfSet(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
