// Command client is a minimal Tether client example: dial a server,
// attach the root, and read its attributes. It is the runnable
// companion to the Client Example in README.md and is compiled by CI
// (go build ./...) so it cannot drift from the API.
package main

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
