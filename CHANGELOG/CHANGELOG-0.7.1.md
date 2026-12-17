## v0.7.1 — 2026-12-17

Startup hardening inside the 0.7 line (non-breaking patch): the
served root is resolved, validated, and announced before the server
accepts connections, so a misconfigured invocation fails closed
instead of silently serving the wrong tree.

### Added

- Startup announcement on stderr: `tether: serving root <abs-dir> on
  <network + endpoint>` (tcp address, unix socket, or vsock port),
  emitted after a successful bind and before serving.

### Changed

- `-root` is resolved to an absolute path and validated (must exist
  and be a directory) before any socket is bound; failures exit 1
  with `err: tether: -root "<path>": ...` instead of serving.
- `Usage()` documents the vsock form as `-vsock <port> -root <dir>`.

### Fixed

- ENOENT-on-wire for missing files is now pinned by test
  (`TestWalkMissingFileIsENOENT`): walking an absent path yields
  ENOENT semantics end to end, never a generic EIO.
