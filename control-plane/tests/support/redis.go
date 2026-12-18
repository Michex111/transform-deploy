package support

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// RedisImage is the Redis the rate-limit tests run against.
const RedisImage = "redis:7-alpine"

// RedisServer is a throwaway Redis (cp-it-redis-*).
type RedisServer struct {
	// URL is what CP_REDIS_URL takes.
	URL string
	ctr testcontainers.Container
}

// Stop stops the server, to see what the platform does without it.
func (r *RedisServer) Stop(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := r.ctr.Stop(ctx, nil); err != nil {
		t.Fatalf("stop redis: %v", err)
	}
}

// Redis starts a Redis on loopback and removes it when the test ends. Needs DOCKER_TESTS=1.
func Redis(t testing.TB) *RedisServer {
	t.Helper()
	RequireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctr, err := testcontainers.Run(ctx, RedisImage,
		testcontainers.WithName("cp-it-redis-"+randHex(4)),
		testcontainers.WithLabels(map[string]string{"cp-it": "true"}),
		testcontainers.WithExposedPorts("6379/tcp"),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.PortBindings = network.PortMap{network.MustParsePort("6379/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
		}),
		testcontainers.WithWaitStrategy(wait.ForLog("Ready to accept connections").WithStartupTimeout(60*time.Second)),
	)
	if ctr != nil {
		t.Cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = ctr.Terminate(c)
		})
	}
	if err != nil {
		t.Fatalf("start redis: %v", err)
	}
	host, _ := ctr.Host(ctx)
	port, err := ctr.MappedPort(ctx, "6379/tcp")
	if err != nil {
		t.Fatal(err)
	}
	return &RedisServer{URL: "redis://" + net.JoinHostPort(host, port.Port()) + "/0", ctr: ctr}
}
