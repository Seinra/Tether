# Tether

Tether is a Golang 9P2000.L client and server, forked from `hugelgupf/p9`
(originally written for gVisor). The library builds across Windows, BSD,
and Linux; the vsock transport
runs on Windows and Linux only, and release binaries are windows/amd64.

## Quick path

Prerequisites: a Windows host with Hyper-V for vsock serving (or any
host for TCP), and a guest with a 9P client (e.g. the Linux kernel's
9p filesystem, as configured by Podman machine).

1. Get the binary: download `tether.exe` from the
   [latest release](https://github.com/Seinra/Tether/releases), or build
   from source (Go 1.27.3 or newer; see [`go.mod`](go.mod)).
2. Serve a directory over Hyper-V vsock: `tether -vsock <port> -root <dir>`
   (`-root` is required in vsock mode).
3. Confirm the startup line on stderr:
   `tether: serving root <dir> on vsock port <port>`.
4. Verify from a guest: serving over TCP instead (same command with
   `127.0.0.1:3333` in place of `-vsock <port>`), run
   `mount -t 9p -o trans=tcp,port=3333 127.0.0.1 /mnt/share` and list
   `/mnt/share` — you should see your files. Hyper-V vsock guests reach
   the endpoint through the hypervisor's 9P configuration instead.

## Why Tether?

Tether exists to run Podman machines on Windows. Podman serves the
guest filesystem over 9P with a server derived from `hugelgupf/p9`, and on
Windows that server falls short: file locks go unimplemented (`ENOSYS`, no
`Tgetlock` support, so SQLite reports disk I/O errors), Unix execute bits are
lost, leaked file handles block renames on NTFS, and renames do not hold up
under concurrent load. Tether carries these fixes in a maintained fork.

Current status: `v0.8.0` is the latest release (see
[`CHANGELOG/`](CHANGELOG/) and [`VERSIONING.md`](VERSIONING.md)).
Source builds from `main` past a tag report the last release number
without the `(main/<sha>)` stamp — pin the stamped release asset, not
a source build.

| Doc | What it covers |
| --- | --- |
| [CONTRACT.md](CONTRACT.md) | Binary contract: invocation, startup, identity/locks, pinning |
| [VERSIONING.md](VERSIONING.md) | Version policy and release process |
| [CHANGELOG/](CHANGELOG/) | Per-release history and migrations |
| [LICENSE](LICENSE) | Apache-2.0 terms |

## Server Example

For how to start a server given a `tether.Attacher` implementation, see
[cmd/tether](cmd/tether/tether.go); implement the interface following
[staticfs](fsimpl/staticfs/staticfs.go) and
[templatefs](fsimpl/templatefs/), and run the suite in
[fsimpl/test](fsimpl/test/filetest.go) to verify yours.

### Running the Server

Build and run the `tether` binary, or install a release asset:

```sh
# TCP: serve <dir> on a local port
tether -root <dir> 127.0.0.1:3333

# Hyper-V vsock: -root is required and must be explicit
tether -vsock <port> -root <dir>
```

The server validates the root before binding (it must exist, be a directory,
and be readable) and announces the resolved root on stderr at startup.
`tether --version` prints the build version. Integrators pinning or
supervising the binary: see [CONTRACT.md](CONTRACT.md).

## Client Example

Connect with `tether.NewClient` and attach a root — see
[examples/client/main.go](examples/client/main.go), compiled by CI
(`go build ./...`). The canonical server wiring lives in
[cmd/tether](cmd/tether/tether.go).
