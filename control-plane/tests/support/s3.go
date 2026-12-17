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

	"transform-deploy/control-plane/internal/blob"
)

// S3Mock starts an S3-compatible server (cp-it-s3-*) and returns a store on a
// fresh bucket. Needs DOCKER_TESTS=1.
func S3Mock(t testing.TB) *blob.S3 {
	t.Helper()
	_, s3 := S3MockEndpoint(t)
	return s3
}

// S3MockEndpoint is S3Mock that also says where the server is (host:port), for clients that need it.
func S3MockEndpoint(t testing.TB) (string, *blob.S3) {
	t.Helper()
	RequireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctr, err := testcontainers.Run(ctx, "adobe/s3mock:latest",
		testcontainers.WithName("cp-it-s3-"+randHex(4)),
		testcontainers.WithLabels(map[string]string{"cp-it": "true"}),
		testcontainers.WithExposedPorts("9090/tcp"),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.PortBindings = network.PortMap{network.MustParsePort("9090/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
		}),
		testcontainers.WithWaitStrategy(wait.ForListeningPort("9090/tcp").WithStartupTimeout(90*time.Second)),
	)
	if ctr != nil {
		t.Cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = ctr.Terminate(c)
		})
	}
	if err != nil {
		t.Fatalf("start s3: %v", err)
	}
	host, _ := ctr.Host(ctx)
	port, err := ctr.MappedPort(ctx, "9090/tcp")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := net.JoinHostPort(host, port.Port())
	s3, err := blob.NewS3(blob.S3Config{
		Endpoint: endpoint, Bucket: "cp-it", AccessKey: "test", SecretKey: "test", Region: "us-east-1", Secure: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The server accepts connections slightly before it can serve requests.
	deadline := time.Now().Add(60 * time.Second)
	for {
		if err = s3.EnsureBucket(ctx); err == nil {
			return endpoint, s3
		}
		if time.Now().After(deadline) {
			t.Fatalf("s3 bucket: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
