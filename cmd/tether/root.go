package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// resolveRoot resolves the -root flag to an absolute path and validates
// it fail-closed BEFORE any socket is bound: the target must exist and
// be a directory. Serving an unintended tree (e.g. the volume root of
// the cwd when "/" was left as the default) must be impossible to miss:
// the resolved root is announced at startup by main.
func resolveRoot(root string) (string, error) {
	// RH-R3-001/R4-001: filepath.Abs("") silently yields the cwd, so an
	// empty (or blank) value must fail closed explicitly — including
	// an explicitly passed `-root ""`, which counts as set for the
	// vsock requirement check in main.
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("tether: -root: empty value (pass an explicit directory)")
	}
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
	// RH-R4-002: existence + type do not prove read/search permission.
	// Probe by opening the directory and reading one entry (io.EOF on
	// an empty dir is success). Residual TOCTOU: permissions revoked
	// after startup still fail per-request, as before.
	dir, err := os.Open(abs)
	if err != nil {
		return "", fmt.Errorf("tether: -root %q: cannot open directory: %w", abs, err)
	}
	defer func() { _ = dir.Close() }()
	if _, err := dir.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("tether: -root %q: cannot read directory: %w", abs, err)
	}
	return abs, nil
}

// rootExplicitlySet reports whether -root was explicitly set on fs
// (as opposed to left at its "/" default), via flag.Visit.
func rootExplicitlySet(fs *flag.FlagSet) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "root" {
			set = true
		}
	})
	return set
}

// checkRootRequirement enforces the vsock deployment contract: -root
// must be passed explicitly in vsock mode, fail-closed before bind.
// tcp/unix keep the "/" default for compatibility.
func checkRootRequirement(network string, rootSet bool) error {
	if network == "vsock" && !rootSet {
		return fmt.Errorf("tether: -root is required in vsock mode")
	}
	return nil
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
