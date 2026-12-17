// Copyright 2018 The gVisor Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Binary tether provides a local 9P2000.L server for the tether package.
//
// To use, first start the server:
//
//	tether -root <dir> 127.0.0.1:3333
//
// Then, connect using the Linux 9P filesystem:
//
//	mount -t 9p -o trans=tcp,port=3333 127.0.0.1 /mnt
package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"

	"github.com/Seinra/Tether/fsimpl/localfs"
	"github.com/Seinra/Tether/tether"
	"github.com/Seinra/Tether/version"
	"github.com/u-root/uio/ulog"
)

var (
	verbose     = flag.Bool("v", false, "verbose logging")
	root        = flag.String("root", "/", "root dir of file system to expose (required with -vsock)")
	useUnix     = flag.Bool("unix", false, "use unix domain socket instead of TCP")
	vsockPort   = flag.Uint("vsock", 0, "use Hyper-V/VSOCK socket instead of TCP (value is the AF_VSOCK port; ServiceID follows the VsockServiceID convention, VMID is the wildcard)")
	showVersion = flag.Bool("version", false, "print version and exit")
)

// Prints custom help to document bind address/port and vsock usage.
func Usage() {
	fmt.Print("tether - local 9P2000.L server in userspace\n\n")
	fmt.Printf("usage: %s [options] <bind-addr:port>\n", os.Args[0])
	fmt.Printf("   or: %s -vsock <port> -root <dir>\n\noptions:\n", os.Args[0])
	// print options to stdout
	flag.CommandLine.SetOutput(os.Stdout)
	flag.PrintDefaults()
}

func main() {
	// 'flag' setup
	// - disable flag usage to avoid printing it after errors
	flag.Usage = func() {}
	// - return errors to handle them manually
	flag.CommandLine.Init("tether", flag.ContinueOnError)
	err := flag.CommandLine.Parse(os.Args[1:])
	if err != nil {
		// error is already printed to stderr at this point
		if err == flag.ErrHelp {
			// process -h, --help
			Usage()
			os.Exit(0)
		}
		os.Exit(1)
	}
	// - print the single-source version and exit before any other handling.
	if *showVersion {
		fmt.Println(version.String())
		os.Exit(0)
	}
	// - print usage if params are missing or inconsistent.
	cfg, err := resolveListen(*useUnix, *vsockPort, flag.Args())
	if err != nil {
		if errors.Is(err, errUsage) {
			Usage()
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "err: %v\n", err)
		os.Exit(1)
	}

	// Fail closed in vsock mode without an explicit -root, before
	// resolving the root or binding anything: never silently serve
	// the volume root of the cwd in vsock mode.
	rootSet := rootExplicitlySet(flag.CommandLine)
	if err := checkRootRequirement(cfg.network, rootSet); err != nil {
		fmt.Fprintf(os.Stderr, "err: %v\n", err)
		os.Exit(1)
	}

	// Resolve and validate the served root before binding anything:
	// a bad root must fail closed, never serve the wrong tree.
	absRoot, err := resolveRoot(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "err: %v\n", err)
		os.Exit(1)
	}

	// Bind and listen on the socket.
	var serverSocket net.Listener
	if cfg.network == "vsock" {
		serverSocket, err = vsockListen(cfg.vsockPort)
	} else {
		serverSocket, err = listenTCPUnix(cfg.network, cfg.address)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "err binding: %v\n", err)
		os.Exit(2)
	}

	var opts []tether.ServerOpt
	if *verbose {
		opts = append(opts, tether.WithServerLogger(ulog.Log))
	}
	// Run the server.
	// Best-effort close of pooled exec-mode sidecar DBs on graceful return.
	// Gneiss is crash-safe by design (no recovery needed), and there is no
	// signal handler in this binary — a killed process simply skips this.
	defer func() { _ = localfs.CloseModeStores() }()
	fmt.Fprintf(os.Stderr, "tether: serving root %s on %s\n", absRoot, listenDescription(cfg))
	srv := tether.NewServer(localfs.Attacher(absRoot), opts...)
	srv.Serve(serverSocket)
}
