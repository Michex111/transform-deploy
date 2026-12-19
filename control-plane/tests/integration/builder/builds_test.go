package builder_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/build"
)

func TestBuildsAnImageAndSeparatesContextFromDockerfile(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	spec := container("app", "build/Dockerfile")
	spec.Target = "prod"
	spec.Args = map[string]string{"GREETING": "hello"}
	out, log, err := e.build(context.Background(), spec, map[string]string{
		// The Dockerfile is not inside the context, as transform.yaml allows.
		"build/Dockerfile": "ARG GREETING=none\nFROM scratch AS dev\nCOPY dev.txt /v\nFROM scratch AS prod\nARG GREETING\nCOPY prod.txt /v\nCOPY --from=dev /v /dev.txt\nLABEL greeting=$GREETING\n",
		"app/prod.txt":     "production\n",
		"app/dev.txt":      "development\n",
		"app/ignored.txt":  "not copied\n",
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.text())
	}
	files := imageFiles(t, out)
	if files["v"] != "production\n" || files["dev.txt"] != "development\n" || files["ignored.txt"] != "" {
		t.Fatalf("image contents: %v", files)
	}
	if !strings.Contains(log.text(), "builder started") || !strings.Contains(log.text(), "COPY prod.txt /v") || !strings.Contains(log.text(), "DONE") {
		t.Fatalf("the log does not read like a build:\n%s", log.text())
	}
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("the builder container outlived the build: %v", left)
	}
}

func TestADockerfileThatPointsOutsideTheCheckoutIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	secret := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secret, []byte("FROM scratch\nCOPY /etc/passwd /\n"), 0o600)

	src := t.TempDir()
	write(t, src, map[string]string{"ok/Dockerfile": "FROM scratch\n"})
	_ = os.Symlink(secret, filepath.Join(src, "Dockerfile"))
	_ = os.Symlink("/etc", filepath.Join(src, "etc-link"))
	_ = os.Symlink("ok", filepath.Join(src, "alias"))
	for name, spec := range map[string]build.Spec{
		"Dockerfile is a symlink":  container(".", "Dockerfile"),
		"Dockerfile via a symlink": container(".", "alias/Dockerfile"),
		"context is a symlink":     container("etc-link", "ok/Dockerfile"),
		"missing Dockerfile":       container(".", "nope/Dockerfile"),
		"Dockerfile is a folder":   container(".", "ok"),
	} {
		err := e.b.Build(context.Background(), build.Request{ID: "x", SrcDir: src, Spec: spec, OutPath: filepath.Join(t.TempDir(), "o"), Log: &logSink{}})
		if !isUser(err, build.FailSource) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("a refused build started a container: %v", left)
	}
}

func TestAFailingStepIsTheUsersFailureAndShowsItsOutput(t *testing.T) {
	needHub(t)
	t.Parallel()
	e := newEnv(t, nil)
	_, log, err := e.build(context.Background(), container(".", "Dockerfile"), map[string]string{
		"Dockerfile": "FROM busybox\nRUN echo compiling the thing && echo oops-on-stderr >&2 && exit 3\n",
	})
	if !isUser(err, build.FailBuild) {
		t.Fatalf("got %v\n%s", err, log.text())
	}
	for _, want := range []string{"out #5 compiling the thing", "err #5 oops-on-stderr", "err #5 ERROR"} {
		if !strings.Contains(log.text(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.text())
		}
	}
	if !strings.Contains(err.Error(), "exit code: 3") {
		t.Errorf("the error does not say how the step failed: %v", err)
	}
}

func TestStaticSitesAreBuiltPackedAndStripped(t *testing.T) {
	needHub(t)
	t.Parallel()
	e := newEnv(t, nil)
	spec := build.Spec{V: 1, Type: "static", Image: "busybox", Output: "site",
		Command: "mkdir -p site/assets && echo '<h1>hi</h1>' > site/index.html && echo 'x=1' > site/assets/app.js && ln -s index.html site/home && echo $SECRET_FROM_ENV > site/env.txt"}
	out, log, err := e.build(context.Background(), spec, map[string]string{"README.md": "repo\n"})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.text())
	}
	packed := filepath.Join(t.TempDir(), "site.tar.gz")
	var skipped []string
	art, err := build.PackStaticFile(out, packed, 64<<20, func(p string) { skipped = append(skipped, p) })
	if err != nil {
		t.Fatal(err)
	}
	if art.Files < 3 || len(skipped) != 1 || skipped[0] != "home" {
		t.Fatalf("%+v skipped %v", art, skipped)
	}

	// A build command that fails is the user's, and a missing output directory says which.
	bad := spec
	bad.Command = "exit 1"
	if _, _, err := e.build(context.Background(), bad, nil); !isUser(err, build.FailBuild) {
		t.Fatalf("%v", err)
	}
	bad.Command, bad.Output = "true", "dist"
	if _, _, err := e.build(context.Background(), bad, nil); !isUser(err, build.FailBuild) || !strings.Contains(err.Error(), "dist") {
		t.Fatalf("a missing output directory: %v", err)
	}
}

func TestLimitsStopRunawayBuilds(t *testing.T) {
	needHub(t)
	t.Parallel()
	e := newEnv(t, func(l *build.Limits) { l.Timeout = 40 * time.Second })
	ctx := context.Background()

	t.Run("time", func(t *testing.T) {
		start := time.Now()
		_, log, err := e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN sleep 600\n"})
		if !isUser(err, build.FailTimeout) {
			t.Fatalf("got %v\n%s", err, log.text())
		}
		if time.Since(start) > 2*time.Minute {
			t.Fatalf("took %s to enforce a 40s limit", time.Since(start))
		}
	})
	t.Run("scratch space", func(t *testing.T) {
		_, log, err := e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN dd if=/dev/zero of=/big bs=1M count=900\n"})
		if !isUser(err, build.FailDisk) {
			t.Fatalf("got %v\n%s", err, log.text())
		}
	})
	t.Run("scratch space freed before the build ends", func(t *testing.T) {
		// The disk is empty again by the time the build is classified, so only what the step said can show it was
		// full. This is the case that depended on timing when the disk itself was the only evidence.
		_, log, err := e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN dd if=/dev/zero of=/big bs=1M count=900; rm -f /big; exit 1\n"})
		if !isUser(err, build.FailDisk) {
			t.Fatalf("got %v\n%s", err, log.text())
		}
	})
	t.Run("a failure that only mentions space in its name is an ordinary one", func(t *testing.T) {
		_, log, err := e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN echo no space left on device is not what happened >/dev/null; exit 3\n"})
		if !isUser(err, build.FailBuild) {
			t.Fatalf("got %v\n%s", err, log.text())
		}
	})
	t.Run("memory", func(t *testing.T) {
		_, log, err := e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN a=xxxxxxxxxxxxxxxx; while true; do a=\"$a$a\"; done\n"})
		if !isUser(err, build.FailOOM) {
			t.Fatalf("got %v\n%s", err, log.text())
		}
	})
	t.Run("processes", func(t *testing.T) {
		// Starting 1500 processes under a limit of 256 must hit the limit: the
		// shell reports it can no longer fork.
		out, log, err := e.build(ctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": `FROM busybox AS probe
RUN for i in $(seq 1 1500); do (sleep 4 &) 2>/dev/null; done; ls /proc | grep -c '^[0-9]' > /count; true
FROM scratch
COPY --from=probe /count /count
`})
		if err != nil {
			if !strings.Contains(log.text(), "can't fork") {
				t.Fatalf("%v\n%s", err, log.text())
			}
			return
		}
		if n, perr := strconv.Atoi(strings.TrimSpace(imageFiles(t, out)["count"])); perr != nil || n > 256 {
			t.Fatalf("a step saw %d processes (%v) under a limit of 256", n, perr)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		go func() { time.Sleep(15 * time.Second); cancel() }()
		_, _, err := e.build(cctx, container(".", "Dockerfile"), map[string]string{"Dockerfile": "FROM busybox\nRUN sleep 600\n"})
		if err == nil || !errorsIs(err, context.Canceled) {
			t.Fatalf("a canceled build must report the cancellation, got %v", err)
		}
	})
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("containers left behind: %v", left)
	}
}

// A destination is "blocked" only when the route refuses it outright. In a Docker builder the step gets
// "Permission denied" at once; in a microVM the refusal comes back from the container that routes the VM's
// traffic, as "No route to host" or "Network is unreachable". A destination that merely does not answer, which
// is what an address with nothing behind it does, is not blocked: the same address could hold a real service
// somewhere else.
func TestBuildStepsReachOnlyThePublicInternet(t *testing.T) {
	needHub(t)
	t.Parallel()
	e := newEnv(t, nil)
	refused := `*"Permission denied"*`
	extra := ""
	if e.vm {
		refused = `*"Permission denied"*|*"No route to host"*|*"Network is unreachable"*`
		// Inside a VM the default gateway is the container that carries its traffic (nothing listens there). The
		// Docker network's own gateway, which is the host, is a different address, and it must be refused.
		gw := dockerCLI(t, "network", "inspect", e.net, "-f", "{{(index .IPAM.Config 0).Gateway}}")
		extra = "try hostgw http://" + gw + ":22/; try hostgw2375 http://" + gw + ":2375/; "
	}
	out, log, err := e.build(context.Background(), container(".", "Dockerfile"), map[string]string{"Dockerfile": `FROM busybox AS probe
RUN GW=$(ip route | awk '/^default/ {print $3}'); \
    try() { out=$(wget -q -T 4 -O /dev/null "$2" 2>&1); case "$out" in ` + refused + `) echo "$1=blocked";; "") echo "$1=reachable";; *) echo "$1=unrouted($out)";; esac; }; \
    ( try metadata http://169.254.169.254/latest/meta-data/; \
      try gateway "http://$GW:22/"; \
      try gateway53 "http://$GW:53/"; \
      try docker0 http://172.17.0.1:2375/; \
      try rfc1918-10 http://10.0.0.1/; \
      try rfc1918-192 http://192.168.0.1/; \
      try cgnat http://100.64.0.1/; \
      try multicast http://224.0.0.1/; \
      ` + extra + `\
      if wget -T 10 -S --spider https://registry-1.docker.io/v2/ 2>&1 | grep -q '401'; then echo public=reachable; else echo public=blocked; fi; \
      if ip route del prohibit 10.0.0.0/8 2>&1 | grep -qi 'not permitted'; then echo routes=immutable; else echo routes=CHANGEABLE; fi; \
      if ip link add dummy0 type dummy 2>&1 | grep -qi 'not permitted'; then echo netadmin=denied; else echo netadmin=GRANTED; fi; \
      if test -e /var/run/docker.sock; then echo dockersock=PRESENT; else echo dockersock=absent; fi; \
      echo uid=$(id -u) ) > /result
FROM scratch
COPY --from=probe /result /result
`})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.text())
	}
	got := imageFiles(t, out)["result"]
	want := []string{
		"metadata=blocked", "gateway=blocked", "gateway53=blocked", "docker0=blocked", "rfc1918-10=blocked", "rfc1918-192=blocked",
		"cgnat=blocked", "multicast=blocked", "public=reachable", "routes=immutable", "netadmin=denied", "dockersock=absent",
	}
	if e.vm {
		// The VM's gateway is the container at 10.255.255.1: reachable as an address, but with nothing to talk to.
		want = []string{
			"metadata=blocked", "gateway=unrouted(wget: can't connect to remote host (10.255.255.1): Connection refused)",
			"gateway53=unrouted(wget: can't connect to remote host (10.255.255.1): Connection refused)", "docker0=blocked",
			"rfc1918-10=blocked", "rfc1918-192=blocked", "cgnat=blocked", "multicast=blocked", "hostgw=blocked", "hostgw2375=blocked",
			"public=reachable", "routes=immutable", "netadmin=denied", "dockersock=absent",
		}
	}
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("want %s in:\n%s", w, got)
		}
	}
}
