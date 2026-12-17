package version_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Seinra/Tether/version"
)

// semver matches strict MAJOR.MINOR.PATCH with no pre-release suffix:
// the 0.x track cuts plain tags only (see VERSIONING.md).
var semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func TestVersionIsValidSemVer(t *testing.T) {
	if !semver.MatchString(version.Version) {
		t.Fatalf("version.Version = %q, want strict MAJOR.MINOR.PATCH", version.Version)
	}
}

func TestVersionStringCarriesSingleSource(t *testing.T) {
	if !strings.Contains(version.String(), version.Version) {
		t.Fatalf("version.String() = %q, want it to carry version.Version = %q",
			version.String(), version.Version)
	}
	if strings.ContainsRune(version.String(), '\n') {
		t.Fatalf("version.String() = %q, want a single line", version.String())
	}
}

// TestVersionFlagPrintsSingleSource pins the constant to the CLI surface:
// the built binary's --version output must carry version.Version.
// Hermetic: local `go build` + local run only — no network, no git.
func TestVersionFlagPrintsSingleSource(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	bin := filepath.Join(t.TempDir(), "tether-under-test.exe")
	build := exec.Command(goBin, "build", "-o", bin, "./cmd/tether")
	build.Dir = ".."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/tether: %v\n%s", err, out)
	}
	run := exec.Command(bin, "--version")
	out, err := run.Output()
	if err != nil {
		t.Fatalf("tether --version: %v", err)
	}
	got := strings.TrimSpace(string(out))
	if !strings.Contains(got, version.Version) {
		t.Fatalf("tether --version = %q, want it to carry version.Version = %q",
			got, version.Version)
	}
	if got != version.String() {
		t.Fatalf("tether --version = %q, want version.String() = %q",
			got, version.String())
	}
}

// TestChangelogHeadMatchesVersion pins the release-gate agreement
// (loop-engineering Rule 19): the per-release changelog for the
// current Version must exist and name it in its head.
func TestChangelogHeadMatchesVersion(t *testing.T) {
	path := filepath.Join("..", "CHANGELOG", "CHANGELOG-"+version.Version+".md")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read changelog for %s: %v", version.Version, err)
	}
	if !strings.Contains(string(body), "## v"+version.Version) {
		t.Fatalf("changelog %s head does not name v%s", path, version.Version)
	}
}

// TestVersionBuildStampsDefaultToDev pins the documented -ldflags contract:
// unset stamps read "dev", so release builds are the only ones that move them.
func TestVersionBuildStampsDefaultToDev(t *testing.T) {
	if version.Branch != "dev" {
		t.Fatalf("version.Branch = %q, want default %q (set via -ldflags)", version.Branch, "dev")
	}
	if version.Commit != "dev" {
		t.Fatalf("version.Commit = %q, want default %q (set via -ldflags)", version.Commit, "dev")
	}
	if os.Getenv("CI") != "" && (version.Branch == "dev" || version.Commit == "dev") {
		t.Log("note: running under CI with default dev stamps — release builds set them via -ldflags")
	}
}
