## Tether

Tether is a Golang 9P2000.L client and server, forked from `hugelgupf/p9`
(originally written for gVisor). Tether
supports Windows, BSD, and Linux on most Go-available architectures.

### Quick path

1. Get the binary: download `tether.exe` from the latest release on
   GitHub, or build from source (Go 1.27.3 or newer; see `go.mod`).
2. Serve a directory over Hyper-V vsock: `tether -vsock <port> -root <dir>`
   (`-root` is required in vsock mode).
3. Confirm the startup line on stderr:
   `tether: serving root <dir> on vsock port <port>`.

### Why Tether?

Tether exists to run Podman machines on Windows reliably. Podman serves the
guest filesystem over 9P with a server derived from `hugelgupf/p9`, and on
Windows that server falls short: file locks go unimplemented (`ENOSYS`, no
`Tgetlock` support, so SQLite reports disk I/O errors), Unix execute bits are
lost, leaked file handles block renames on NTFS, and renames do not hold up
under concurrent load. Upstream has been quiet for months, so Tether carries
these fixes in a maintained fork.

Current status: `v0.7.0` is the latest release (see `CHANGELOG/` and
`VERSIONING.md`).

### Server Example

For how to start a server given a `tether.Attacher` implementation, see
[cmd/tether](cmd/tether/tether.go).

For how to implement a `tether.Attacher` and `tether.File`, see as an example
[staticfs](fsimpl/staticfs/staticfs.go), a simple static file system.
Boilerplate templates for `tether.File` implementations are in
[templatefs](fsimpl/templatefs/).

Run the test suite for server-side `tether.Attacher` and `tether.File`
implementations at [fsimpl/test](fsimpl/test/filetest.go) to verify yours.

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
`tether --version` prints the build version.

### Client Example

Connect with `tether.NewClient` and attach a root. The snippet below is
illustrative; the canonical server wiring lives in
[cmd/tether](cmd/tether/tether.go).

```go
import (
    "log"
    "net"

    "github.com/Seinra/Tether/tether"
)

func main() {
  conn, err := net.Dial("tcp", "localhost:8000")
  if err != nil {
    log.Fatal(err)
  }

  // conn can be any net.Conn.
  client, err := tether.NewClient(conn)
  if err != nil {
    log.Fatal(err)
  }

  // root will be a tether.File and supports all those operations.
  root, err := client.Attach("/")
  if err != nil {
    log.Fatal(err)
  }

  // For example:
  _, _, attrs, err := root.GetAttr(tether.AttrMaskAll)
  if err != nil {
    log.Fatal(err)
  }

  log.Printf("Attrs of /: %v", attrs)
}
```
