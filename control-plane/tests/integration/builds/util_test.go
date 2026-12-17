package builds_test

import (
	"log/slog"
	"os"

	"transform-deploy/control-plane/tests/support"
)

func osWrite(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }

func supportSite(files map[string]string) []byte { return support.SiteTar(files) }

func globDir(dir string) ([]os.DirEntry, error) { return os.ReadDir(dir) }

func nil2(r *rig) *slog.Logger { return slog.New(slog.NewJSONHandler(r.logs, nil)) }
