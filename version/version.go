// Package version is the single source of truth for the Tether product
// version (strict SemVer, 0.x track — see VERSIONING.md).
//
// Every other surface reads it from here, so a bump is a one-line diff:
//   - `tether --version` prints String();
//   - `CHANGELOG/CHANGELOG-X.Y.Z.md` heads name the same number;
//   - the `vX.Y.Z` tag points at the release SHA.
package version

// Version is the current product version. Bump it in the release commit.
var Version = "0.8.0"

// Branch and Commit identify the build source. They default to "dev" and
// are set at release-build time via -ldflags:
//
//	go build -ldflags "-X github.com/Seinra/Tether/version.Branch=main -X github.com/Seinra/Tether/version.Commit=<sha>" ./cmd/tether
var (
	Branch = "dev"
	Commit = "dev"
)

// String renders the one-line `tether --version` output.
func String() string {
	if Branch == "dev" && Commit == "dev" {
		return "tether v" + Version
	}
	return "tether v" + Version + " (" + Branch + "/" + Commit + ")"
}
