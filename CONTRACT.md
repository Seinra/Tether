# Tether Binary Contract

The stable surface an orchestrator (or any supervisor) can rely on when
launching, pinning, and supervising the `tether` binary. Protocol details
of 9P2000.L itself are out of scope; this page covers only the binary's
observable contract. Source of truth for flag help text is
[`cmd/tether/tether.go`](cmd/tether/tether.go) (`Usage` output).

## Invocation

```text
tether [options] <bind-addr:port>   TCP (or unix socket with -unix)
tether -vsock <port> -root <dir>    Hyper-V vsock
```

| Flag | Meaning |
|---|---|
| `-root <dir>` | Directory served to guests. Resolved to an absolute path and validated before bind (must exist, be a directory, and be readable). Default `"/"` in TCP/unix mode. **Required and explicit in vsock mode since v0.8.0** — a missing `-root` exits non-zero before anything is bound. |
| `-vsock <port>` | Listen on AF_HYPERV/AF_VSOCK instead of TCP. The port selects the Hyper-V ServiceID by convention (template GUID `00000000-facb-11e6-bd58-64006a7986d3`, Data1 = port, VMID wildcard). Takes no positional address argument. |
| `-unix` | Listen on a unix domain socket at the positional path instead of TCP. Mutually exclusive with `-vsock`. |
| `-v` | Verbose server logging. |
| `-version` | Print the build version and exit 0. |

On Windows, the default `/` root resolves to the volume root of the
process working directory. Serving a wrong tree silently is exactly the
failure the vsock requirement exists to prevent — always pass `-root`
explicitly in production invocations, in every mode.

## Startup, announcement, and exit codes

Startup order is fixed: validate configuration and root, **then** bind,
then announce, then serve. Observable outcomes:

| Outcome | Exit code | stderr |
|---|---|---|
| `-version` | 0 | version line on stdout |
| Help (`-h`) | 0 | usage text |
| Bad flags, missing required `-root` (vsock), invalid or unreadable root | 1 | `err: ...` naming the cause |
| Bind failure (e.g. port in use) | 2 | `err binding: ...` |
| Running normally | — | one announcement line after successful bind: `tether: serving root <abs-dir> on <endpoint>` where endpoint is `tcp <addr>`, `unix <path>`, or `vsock port <n>` |

Version output format: `tether vX.Y.Z` for plain builds, and
`tether vX.Y.Z (main/<full-commit-sha>)` for release builds stamped
with `-ldflags` (see [VERSIONING.md](VERSIONING.md)).

## Identity and lock guarantees

- A file's QID path is stable across renames within a server lifetime,
  and unique per file: on Windows it mixes the volume serial with the
  file index (since v0.8.0), on unix it encodes dev+inode. Locking and
  identity therefore never conflate distinct files on different volumes.
- Advisory locks are authoritative on Windows. Guarantees a client can
  rely on: a conflicting grant is never issued over a held range
  (denial is always safe-sided), an unlock of a held range always
  proceeds (including partial releases at table capacity), and new
  grants are bounded — the global table caps at 4096 entries and
  further grants fail with `ENOLCK` leaving state unchanged.
- Opening a path that does not exist yields `ENOENT` semantics end to
  end, never a generic I/O error.
- The per-share sidecar directory (`.tether`, holding exec-bit state)
  is never served: walks, listings, creates, links, symlinks, and
  renames naming it (in any letter case) are denied or hidden.

## Pin manifest

Each release ships `tether-pin.json` next to `tether.exe` and
`SHA256SUMS.txt`:

```json
{
  "schema_version": 1,
  "version": "v0.8.0",
  "asset": "tether.exe",
  "url": "https://github.com/Seinra/Tether/releases/download/v0.8.0/tether.exe",
  "sha256": "..."
}
```

Consumers pin by URL + SHA-256, never by version range: download the
asset, verify `sha256` (and `SHA256SUMS.txt`) before executing, and only
then supervise it. Generate manifests for new releases with
[`scripts/release-manifest.sh`](scripts/release-manifest.sh)
`<version> <asset> <url>`.

## Smoke guidance for integrators

Verify serving behavior by counting, not by exit codes: after any
guest-side workload, assert the exact final file set on both sides.
List with dotfiles included (`ls -1A` in a guest) — plain `ls -1`
hides dotfiles and produces false mismatches. Treat any extra file
as a hard failure, even when clients reported success.
