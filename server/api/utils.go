package api

import (
	"errors"
	"io/fs"
	"path/filepath"

	"go.uber.org/zap"
)

// inTrustedRoot reports whether one of path's parent directories is
// trustedRoot. Both are compared as given, so callers pass resolved,
// absolute paths.
func inTrustedRoot(path string, trustedRoot string) error {
	for {
		parent := filepath.Dir(path)
		if parent == trustedRoot {
			return nil
		}
		if parent == path {
			// Reached "/" or "." without meeting trustedRoot.
			return errors.New("path is outside of trusted root")
		}
		path = parent
	}
}

// resolveExisting returns p made absolute, with symlinks resolved in its
// longest existing prefix; a tail that does not exist yet (a file about to be
// created) is appended unchanged.
func resolveExisting(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur, tail := abs, ""
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(resolved, tail), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

// verifyPath resolves path and checks that it stays inside trustedRoot, so
// neither ".." nor a symlink can lead outside it. The file itself need not
// exist: an upload verifies the path it is about to create. It returns the
// resolved path to open or create.
func verifyPath(path string, trustedRoot string, logger *zap.Logger) (string, error) {
	root, err := resolveExisting(trustedRoot)
	if err != nil {
		logger.Warn("Trusted root resolution failed", zap.Error(err))
		return "", errors.New("unsafe or invalid path specified")
	}
	r, err := resolveExisting(path)
	if err != nil {
		logger.Warn("Path verification failed", zap.Error(err))
		return "", errors.New("unsafe or invalid path specified")
	}
	logger.Debug("Resolved path", zap.String("path", r))

	if err := inTrustedRoot(r, root); err != nil {
		logger.Warn("Path outside trusted root", zap.Error(err))
		return r, errors.New("unsafe or invalid path specified")
	}
	return r, nil
}
