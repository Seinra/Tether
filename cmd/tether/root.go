package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// resolveRoot resolves the -root flag to an absolute path and validates
// it fail-closed BEFORE any socket is bound: the target must exist and
// be a directory. Serving an unintended tree (e.g. the volume root of
// the cwd when "/" was left as the default) must be impossible to miss:
// the resolved root is announced at startup by main.
func resolveRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("tether: -root %q: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("tether: -root %q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("tether: -root %q: not a directory", abs)
	}
	return abs, nil
}

// listenDescription renders the resolved listen endpoint for the startup
// announcement ("serving root X on ...").
func listenDescription(cfg listenConfig) string {
	switch cfg.network {
	case "vsock":
		return fmt.Sprintf("vsock port %d", cfg.vsockPort)
	case "unix":
		return "unix " + cfg.address
	default:
		return "tcp " + cfg.address
	}
}
