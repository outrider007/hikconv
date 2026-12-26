//go:build !windows

package mcpserver

import "path/filepath"

func realPath(path string) (string, error) { return filepath.EvalSymlinks(path) }
