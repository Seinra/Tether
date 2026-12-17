package main

import (
	"flag"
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
