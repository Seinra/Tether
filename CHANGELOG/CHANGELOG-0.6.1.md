## v0.6.1 — 2026-12-10

Tag `v0.6.1` on `4a1a81eeba143ec19f7f4a44d26f30206e97783a`
("strict SemVer versioning policy (0.x scope lines)").

### Tether

- Docs only: the single commit on top of the smoked SHA adds `VERSIONING.md`
  (0.x scope lines, 1:1 rule, `p9ufs.exe`/`SHA256SUMS.txt` release shape).
  Verified diff against the smoked SHA is `VERSIONING.md` and nothing else —
  the green verdict below is inherited, no re-smoke needed.

### Release

- Asset: `p9ufs.exe` (windows/amd64, `-trimpath`) plus `SHA256SUMS.txt`
  (sha256 `7a94e6a6…`), hashes read back before announcing.
- URL+sha announced for pinning (pins carry URL+sha, never semver ranges).

### Validation (counting)

- Pre-bump re-smoke with file-set counting: green (passed), 60s, 0 errors,
  4292 replaces, exact file set (2 expected files, 0 stray, 0 `ENOENT`) —
  verdict: release approved.
