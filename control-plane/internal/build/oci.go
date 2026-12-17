package build

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/layout"
)

var reBlob = regexp.MustCompile(`^blobs/sha256/[a-f0-9]{64}$`)

// ExtractOCI unpacks the OCI image layout tar BuildKit exports into dir. It
// accepts only the names an image layout has (oci-layout, index.json and blobs
// by digest) and only regular files, so a hostile tar cannot write elsewhere,
// and it stops at maxBytes.
func ExtractOCI(r io.Reader, dir string, maxBytes int64) error {
	if err := os.MkdirAll(filepath.Join(dir, "blobs", "sha256"), 0o700); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("image archive: %w", err)
		}
		name := path.Clean(hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg || (name != "oci-layout" && name != "index.json" && !reBlob.MatchString(name)) {
			return fmt.Errorf("image archive: unexpected entry %q", hdr.Name)
		}
		total += hdr.Size
		if maxBytes > 0 && total > maxBytes {
			return Userf(FailLimit, "the image is larger than %d MiB", maxBytes>>20)
		}
		f, err := os.OpenFile(filepath.Join(dir, filepath.FromSlash(name)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // name is validated above
		if err != nil {
			return err
		}
		_, cerr := io.Copy(f, io.LimitReader(tr, hdr.Size))
		if err := f.Close(); cerr == nil {
			cerr = err
		}
		if cerr != nil {
			return cerr
		}
	}
}

// LoadImage reads the single image of a layout directory. Attestation
// manifests, if BuildKit added any, are ignored.
func LoadImage(dir string) (v1.Image, error) {
	idx, err := layout.ImageIndexFromPath(dir)
	if err != nil {
		return nil, fmt.Errorf("image layout: %w", err)
	}
	m, err := idx.IndexManifest()
	if err != nil {
		return nil, err
	}
	for _, d := range m.Manifests {
		if d.Annotations["vnd.docker.reference.type"] == "attestation-manifest" {
			continue
		}
		if d.MediaType.IsImage() {
			return idx.Image(d.Digest)
		}
	}
	return nil, errors.New("image layout has no image")
}
