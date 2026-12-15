<hr>

## v0.7.0 (pending — not tagged yet)

Tether identity line: the fork gets its own name everywhere, plus
single-source versioning and public docs. Zero behavior change
(pure renames + additive surfaces); the `p9.*` API break is
intentional and consumers migrate imports.

### Breaking

- Package `github.com/Seinra/Tether/p9` → `github.com/Seinra/Tether/tether`
  (`p9.Attacher` → `tether.Attacher`, etc.). Commits `a6ba80b` +
  `20a84dd`, fast-forwarded to `main`.
- Binary `p9ufs`/`p9ufs.exe` → `tether`/`tether.exe`; workflow
  `.github/workflows/p9.yml` → `tether.yml`.
- Consumers (Conduit) migrate imports and re-pin URL+sha on release.

### Added

- `version/version.go`: single source of truth (`Version`, `Branch`/
  `Commit` via `-ldflags`, `String()`).
- `tether --version` prints the single source (exit 0).
- Pin test in `version/` (constant == CLI output, strict semver).
- `CHANGELOG/` per release (this file; `0.6.0`/`0.6.1` retro with
  their real `p9ufs.exe` assets).
- README "Why Tether?": Podman-on-Windows rationale, status, releases.

### Release notes

- Ships `tether.exe` (windows/amd64, `-trimpath`) + `SHA256SUMS.txt`
  when the `v0.7.0` tag is cut. Standing record in `VERSIONING.md`.

<hr>
