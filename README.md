## Tether

[![CircleCI](https://circleci.com/gh/Seinra/Tether.svg?style=svg)](https://circleci.com/gh/Seinra/Tether)
[![Go Report Card](https://goreportcard.com/badge/github.com/Seinra/Tether)](https://goreportcard.com/report/github.com/Seinra/Tether)
[![GoDoc](https://godoc.org/github.com/Seinra/Tether?status.svg)](https://godoc.org/github.com/Seinra/Tether)

Tether is a Golang 9P2000.L client and server, forked from `hugelgupf/p9`
(originally written for gVisor). Tether
supports Windows, BSD, and Linux on most Go-available architectures.

### Server Example

For how to start a server given a `tether.Attacher` implementation, see
[cmd/tether](cmd/tether/tether.go).

For how to implement a `tether.Attacher` and `tether.File`, see as an example
[staticfs](fsimpl/staticfs/staticfs.go), a simple static file system.
Boilerplate templates for `tether.File` implementations are in
[templatefs](fsimpl/templatefs/).

A test suite for server-side `tether.Attacher` and `tether.File` implementations is
being built at [fsimpl/test](fsimpl/test/filetest.go).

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
