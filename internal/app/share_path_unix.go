//go:build !windows

package app

import "path/filepath"

func resolveSharePath(path string) (string, error) { return filepath.EvalSymlinks(path) }
