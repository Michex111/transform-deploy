package registry

import (
	"context"
	"fmt"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// Client pushes images with a ticket. The registry's own 401 tells it which
// token endpoint to use, so only the registry's address is configured.
type Client struct {
	Addr     string // host:port of the registry
	Insecure bool   // plain http; development and tests only
}

func (c *Client) repo(repo string) (name.Repository, error) {
	var opts []name.Option
	if c.Insecure {
		opts = append(opts, name.Insecure)
	}
	return name.NewRepository(c.Addr+"/"+repo, opts...)
}

// Push uploads img to repo under tag and returns its manifest digest.
func (c *Client) Push(ctx context.Context, ticket, repo, tag string, img v1.Image) (string, error) {
	r, err := c.repo(repo)
	if err != nil {
		return "", err
	}
	ref := r.Tag(tag)
	auth := &authn.Basic{Username: "transform", Password: ticket}
	if err := remote.Write(ref, img, remote.WithContext(ctx), remote.WithAuth(auth)); err != nil {
		return "", fmt.Errorf("push %s: %w", repo, err)
	}
	d, err := img.Digest()
	if err != nil {
		return "", err
	}
	return d.String(), nil
}

// Image fetches an image by digest or tag, for tests and for verification.
func (c *Client) Image(ctx context.Context, ticket, repo, ref string) (v1.Image, error) {
	r, err := c.repo(repo)
	if err != nil {
		return nil, err
	}
	var n name.Reference = r.Tag(ref)
	if len(ref) > 7 && ref[:7] == "sha256:" {
		n = r.Digest(ref)
	}
	auth := authn.Anonymous
	if ticket != "" {
		auth = &authn.Basic{Username: "transform", Password: ticket}
	}
	return remote.Image(n, remote.WithContext(ctx), remote.WithAuth(auth))
}
