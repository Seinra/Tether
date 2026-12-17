# Versioning — Tether (strict SemVer, 0.x track)

`MAJOR.MINOR.PATCH`. While `MAJOR` is `0`, anything MAY change, and this
project still versions strictly — by owner-declared scope lines:

- **MINOR**: opens a new scope line (e.g. `0.6` = Hyper-V stabilization).
  New backwards-compatible functionality that falls *outside* every open
  line's declared scope opens a new MINOR.
- **PATCH**: everything landing inside the open line's declared scope:
  fixes, hardening, tests, docs, internal refactors — and functionality
  the line already declared, even if it lands after an earlier patch tag
  of the same line (the line scope is declared by the owner, never
  inferred per flag).
- **MAJOR**: stays `0` until the 1.0 gate (all planned loop phases
  green + private audit closed). The 1.0 decision and its date are
  recorded here when taken.

Pre-releases (`-rc.N`, `-conduit.N`) may be cut for validation; a
validation-only tag never becomes the stable pointer without a
green re-run that counts resulting files exactly.

## Release process

1. `main` must equal the reviewed SHA (no extra commits between verdict
   and push — the 1:1 rule).
2. Tag `vX.Y.Z` on that SHA, push the tag.
3. GitHub release with `tether.exe` (windows/amd64, `-trimpath`,
   built from the tag HEAD, product tree verified clean, stamped
   `-X github.com/Seinra/Tether/version.Branch=main
   -X github.com/Seinra/Tether/version.Commit=<full-sha>`) plus
   `SHA256SUMS.txt` and `tether-pin.json` (generate with
   [`scripts/release-manifest.sh`](scripts/release-manifest.sh)
   `<version> <asset> <download-url>`);
   read the hashes back before announcing.
4. Publish URL+sha for pinning (see [CONTRACT.md](CONTRACT.md), “Pin
   manifest”); the version number in the tag still has to tell the truth.

## Changelog

Every release ships a per-release file under [`CHANGELOG/`](CHANGELOG/)
(`CHANGELOG-X.Y.Z.md`), its head naming the same number as
`version/version.go`. Retro: `0.6.0` / `0.6.1` (asset `p9ufs.exe`);
forward: `tether.exe`.

## Standing record (2026-12-10; updated 2026-12-17)

The `0.6` line scope = Hyper-V stabilization **including** vsock transport
(owner-declared; requested by Conduit as part of the same stabilization
effort). Released: `v0.6.0`, `v0.6.1` (assets `p9ufs.exe`). (An earlier
draft of this file claimed v0.7.0 by counting the new flag in isolation
— corrected at the time: line scope is owner-declared.)

The `0.7` line scope (owner-declared 2026-12-15) = Tether identity:
rename total `p9`/`p9ufs` → `tether` (breaking import path + binary),
single-source versioning (`version/` + `tether --version` + pin test),
`CHANGELOG/` per release, public README ("Why Tether?").
Released 2026-12-15: `v0.7.0` tag on `e447c41`, asset `tether.exe`
sha256 `72c5a732c3c195addd744c781c50d09d143822ad64743a47bd895ef70b171387`,
URL+sha announced to Conduit (orchestrator).

Declared 2026-12-17 (owner-approved two-slice split: scope lines are
declared BEFORE the feature code lands;
PATCH never breaks pre-1.0):

- **v0.7.1 (PATCH, inside the 0.7 line, non-breaking)**: startup
  hardening after the Conduit `-root`-omitted episode — `-root`
  resolves to an absolute path and is validated (exists, directory)
  before bind, one startup line always announces root + listen
  endpoint, `Usage()` documents `-root` for vsock, and a pin test
  locks ENOENT-on-wire for a missing file. No Breaking entries.
- **0.8 line (MINOR, opens new scope)**: deployment-contract
  hardening — `-root` REQUIRED and explicit in vsock mode (fail
  closed before bind). Breaking: invocations relying on the `"/"`
  default break. Migration: pass `-root <abs-dir>` explicitly.
  Release `v0.8.0` (since released — see below), with the Breaking
  entry + migration in its changelog. Tags/assets for both were
  release-gate decisions (owner), never part of the coding slices.

Released 2026-12-17 (repo made public the same day): `v0.7.1` tag on
`89be936`, asset `tether.exe` sha256
`c53fc7c27eb3e69023df9e7db956dc2afc80db12f8ea7a4aaf1d6c6ed285f49d`;
`v0.8.0` tag on `2929d94`, asset `tether.exe` sha256
`9013d6e483bf4796ecf31b8e4984ec5f316e520612620af48908878eb73e2471`.
Both with `SHA256SUMS.txt`, hashes read back from the published
assets. Conduit announcement follows with URL+sha per release.

- **v0.8.0 released 2026-12-17** (see the Released paragraph above
  and `CHANGELOG/CHANGELOG-0.8.0.md` for Breaking + migration).
  Releases ship `tether-pin.json` (schema v1) beside `SHA256SUMS.txt`;
  see [CONTRACT.md](CONTRACT.md) (Pin manifest).
