<hr>

## v0.8.0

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
