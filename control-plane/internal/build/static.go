package build

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// reImage is the shape of an image reference a static build may start from. It
// is checked even though the reference reaches BuildKit as a build argument,
// not as Dockerfile text.
var reImage = regexp.MustCompile(`^(?:[a-zA-Z0-9][a-zA-Z0-9.-]*(?::[0-9]{1,5})?/)?[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*)*(?::[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?(?:@sha256:[a-f0-9]{64})?$`)

// StaticDockerfile is the Dockerfile for a static build: run the command in the
// user's image on a copy of the repository, then export only the output
// directory. The user's text only ever appears JSON-quoted, so it cannot add
// instructions, and the base image arrives through a build argument.
func StaticDockerfile(s Spec) (string, error) {
	if len(s.Image) > 255 || !reImage.MatchString(s.Image) {
		return "", Userf(FailConfig, "the build image %q is not a valid image reference", s.Image)
	}
	out := path.Clean("/src/" + s.Output)
	if !strings.HasPrefix(out, "/src/") {
		return "", Userf(FailConfig, "the output path %q must stay inside the repository", s.Output)
	}
	cmd, _ := json.Marshal([]string{"/bin/sh", "-c", s.Command})
	from, _ := json.Marshal([]string{out + "/", "/"})
	return "ARG BASE\nFROM ${BASE} AS build\nWORKDIR /src\nCOPY . /src\nRUN " + string(cmd) +
		"\nFROM scratch AS out\nCOPY --from=build " + string(from) + "\n", nil
}

// Artifact describes a packed static site.
type Artifact struct {
	SHA256 string
	Size   int64 // of the compressed archive
	Files  int
	Bytes  int64 // uncompressed
}

const maxArtifactFiles = 100_000

// PackStatic turns the tar BuildKit exported into the archive that is stored
// and served: a gzip-compressed tar of regular files and directories with
// ownership, times and modes normalized, so the same content always has the
// same digest. Symbolic links are dropped (a site served from object storage
// cannot have them) and reported through skipped.
func PackStatic(in io.Reader, out io.Writer, maxBytes int64, skipped func(string)) (Artifact, error) {
	h := sha256.New()
	cw := &countingWriter{w: io.MultiWriter(out, h), max: maxBytes}
	gz, err := gzip.NewWriterLevel(cw, gzip.BestCompression)
	if err != nil {
		return Artifact{}, err
	}
	gz.ModTime = time.Unix(0, 0)
	tw := tar.NewWriter(gz)
	tr := tar.NewReader(in)
	var art Artifact
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return art, Userf(FailBuild, "the build output is not a valid archive: %v", err)
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if name == "." || name == "" {
			continue
		}
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsRune(name, 0) {
			return art, Userf(FailBuild, "the build output contains an unsafe path %q", hdr.Name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		art.Files++
		if art.Files > maxArtifactFiles {
			return art, Userf(FailLimit, "the build output has more than %d files", maxArtifactFiles)
		}
		nh := &tar.Header{Name: name, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		switch hdr.Typeflag {
		case tar.TypeDir:
			nh.Typeflag, nh.Mode, nh.Name = tar.TypeDir, 0o755, name+"/"
			if err := tw.WriteHeader(nh); err != nil {
				return art, packErr(err)
			}
		case tar.TypeReg:
			art.Bytes += hdr.Size
			if maxBytes > 0 && art.Bytes > maxBytes {
				return art, Userf(FailLimit, "the build output is larger than %d MiB", maxBytes>>20)
			}
			nh.Typeflag, nh.Size, nh.Mode = tar.TypeReg, hdr.Size, 0o644
			if hdr.Mode&0o111 != 0 {
				nh.Mode = 0o755
			}
			if err := tw.WriteHeader(nh); err != nil {
				return art, packErr(err)
			}
			if _, err := io.Copy(tw, io.LimitReader(tr, hdr.Size)); err != nil {
				return art, packErr(err)
			}
		case tar.TypeSymlink, tar.TypeLink:
			if skipped != nil {
				skipped(name)
			}
		default:
			return art, Userf(FailBuild, "the build output contains %q, which is neither a file nor a directory", hdr.Name)
		}
	}
	if err := tw.Close(); err != nil {
		return art, packErr(err)
	}
	if err := gz.Close(); err != nil {
		return art, packErr(err)
	}
	if art.Files == 0 {
		return art, Userf(FailBuild, "the build produced an empty output directory")
	}
	art.SHA256 = hex.EncodeToString(h.Sum(nil))
	art.Size = cw.n
	return art, nil
}

func packErr(err error) error {
	if errors.Is(err, errOverLimit) {
		return Userf(FailLimit, "the packed build output exceeds its size limit")
	}
	return fmt.Errorf("pack build output: %w", err)
}

// PackStaticFile packs the tar at src into dst.
func PackStaticFile(src, dst string, maxBytes int64, skipped func(string)) (Artifact, error) {
	in, err := os.Open(src) //nolint:gosec // a path the worker made
	if err != nil {
		return Artifact{}, err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a path the worker made
	if err != nil {
		return Artifact{}, err
	}
	art, perr := PackStatic(in, out, maxBytes, skipped)
	if cerr := out.Close(); perr == nil {
		perr = cerr
	}
	return art, perr
}
