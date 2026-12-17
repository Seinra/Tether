## Tether

[![GitHub Actions](https://github.com/Seinra/Tether/actions/workflows/tether.yml/badge.svg)](https://github.com/Seinra/Tether/actions/workflows/tether.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Seinra/Tether)](https://goreportcard.com/report/github.com/Seinra/Tether)
[![Go Reference](https://pkg.go.dev/badge/github.com/Seinra/Tether.svg)](https://pkg.go.dev/github.com/Seinra/Tether)

Tether is a Golang 9P2000.L client and server, forked from `hugelgupf/p9`
(originally written for gVisor). Tether
supports Windows, BSD, and Linux on most Go-available architectures.

### Why Tether?

Tether exists to run Podman machines on Windows reliably. Podman serves the
guest filesystem over 9P with a server derived from `hugelgupf/p9`, and on
Windows that server falls short: file locks go unimplemented (`ENOSYS`, no
`Tgetlock` support, so SQLite reports disk I/O errors), Unix execute bits are
lost, leaked file handles block renames on NTFS, and renames do not hold up
under concurrent load. Upstream has been quiet for months, so Tether carries
these fixes in a maintained fork.

Current status: `v0.7.0` is the latest release (see `CHANGELOG/`); the `0.7`
line is Tether identity, and the `0.8` deployment-contract line is pending
release (see `VERSIONING.md`).

### Server Example

For how to start a server given a `tether.Attacher` implementation, see
[cmd/tether](cmd/tether/tether.go).

For how to implement a `tether.Attacher` and `tether.File`, see as an example
[staticfs](fsimpl/staticfs/staticfs.go), a simple static file system.
Boilerplate templates for `tether.File` implementations are in
[templatefs](fsimpl/templatefs/).

A test suite for server-side `tether.Attacher` and `tether.File` implementations is
being built at [fsimpl/test](fsimpl/test/filetest.go).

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
