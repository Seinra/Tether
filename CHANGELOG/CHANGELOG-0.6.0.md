## v0.6.0 — 2026-12-10

Tag `v0.6.0` on `5943c1e4f3b09984cac004ec8d084db880a39011`
("Hyper-V/Windows locks, POSIX rename, exec-bit sidecar. Hyper-V smoke green.").

### Tether

- Server-side advisory lock table for `Tlock`/`Tgetlock` (Hyper-V/Windows
  locks; issue #1, closed with this delivery).
- Rename path no longer fails on lock-tracked fids: walked fids are
  unwrapped before the backend assertion instead of panicking (the
  second-phase smoke caught this as a deterministic `EFAULT` on every
  9P rename; fixed
  in the tagged SHA).

### Release

- Asset: `p9ufs.exe` (windows/amd64, `-trimpath`, built from the tag HEAD
  with the product tree verified clean) plus `SHA256SUMS.txt`
  (`0f7d1f18…7e2c6a5`).
- URL+sha announced for pinning (pins carry URL+sha, never semver ranges).
- `main` was fast-forwarded to exactly the smoked SHA — no extra commits
  between verdict and push, so the smoke verdict holds 1:1.

### Validation (counting)

- Release-asset re-smoke: PASS, 120s, 2285 commits, 0 errors,
  busy-rate 0.00/s (the asset is lighter than the smoke binary —
  5647360 vs 5684736 bytes — because the release carries `-trimpath`).
