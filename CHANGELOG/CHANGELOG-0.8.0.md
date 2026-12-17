## v0.8.0 — 2026-12-17

Deployment-contract hardening inside the new 0.8 line (breaking
minor): in vsock mode `-root` must now be passed explicitly, so a
forgotten flag fails closed before anything is bound instead of
silently serving the wrong tree.

### Breaking

- **vsock mode now requires an explicit `-root`.** Invocations
  without `-root` now exit 1 before bind with
  `err: tether: -root is required in vsock mode`. Previously the
  `"/"` default was used silently — on Windows that resolves to the
  volume root of the cwd (e.g. `D:\`), exposing the whole drive.

  Migration: pass `-root <abs-dir>` explicitly in vsock mode, e.g.
  `tether -vsock <port> -root D:\path\to\share`. tcp/unix modes are
  unchanged and keep the `"/"` default.

### Changed

- `-root` flag help notes it is required with `-vsock`.
- `VERSION:` bumped to `0.8.0` (single source in `version/version.go`).

### Fixed

- Advisory follow-ups from the `v0.7.1` review: an empty `-root`
  value now fails closed at startup instead of resolving to the
  cwd (including an explicitly passed `-root ""` in vsock mode),
  and root validation probes read permission on the directory.
  Relative-root conversion and the full startup composition are
  now pinned by tests against the built binary.
- Sidecar advisories: the exec-bit read path no longer consults
  cwd-relative storage for an empty share root, reserved sidecar
  name hiding folds case (`.TETHER` and friends stay hidden on
  case-insensitive filesystems), and a `\\?\`-prefixed share
  root is normalized at attach so walks and the sidecar work
  through the serving surface.
- Windows QID paths now mix the volume serial into the file
  index, so the same index on different volumes no longer
  conflates unrelated files in the lock table (guest-visible
  QID values on Windows change; identity semantics unchanged).
- Sidecar close race: closing the exec-bit stores now quiesces
  against serving. A close racing with lookups/persists previously
  closed storage still in use; stores are now closed under a
  per-store lock, so reads on a closed store miss (fail-open) and
  writes fail closed, and the DB reopens clean.
- Advisory lock table: a partial unlock at the entry cap is no
  longer refused with ENOLCK while the lock stays held. Unlock
  splits are exempt from the cap within a bound (fragments born
  of an exempt split cannot split again over the cap); new grants
  remain capped.
