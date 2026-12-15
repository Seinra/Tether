// Rename-replace stress over a 9P listener with exact file-set accounting.
//
// Regression lock for the vsock garbage-file incident (odd/tasks/vsock-listen.md
// L8): the same binary was clean over TCP but created ~10% stray files over
// vsock. The workload must fail on ANY file outside the canonical set and on
// ANY unexpected rename ENOENT, not just on exit codes.
//
// Layout per worker w, iteration k:
//   - create w%02d-%08d.tmp, write a deterministic blob, rename to the
//     canonical final name (even k: unique w%02d-%08d.dat; odd k: replace
//     the worker-stable w%02d-current.dat), read back through 9P.
//
// The canonical set is every final name from a fully verified iteration.
// filepath.Walk at the end diffs actual vs canonical: extras (garbage) and
// missing files both fail the test with counts.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Seinra/Tether/fsimpl/localfs"
	"github.com/Seinra/Tether/linux"
	"github.com/Seinra/Tether/tether"
)

// stressConfig tunes the rename workload. Zero msize means the tether default.
type stressConfig struct {
	workers      int
	duration     time.Duration
	payloadSize  int
	msize        uint32
	sharedClient bool
}

func stressEnvInt(name string, def int) int {
	if val := os.Getenv(name); val != "" {
		if parsed, err := strconv.Atoi(val); err == nil && parsed > 0 {
			return parsed
		}
	}
	return def
}

// loadVsockStressConfig reads the workload knobs. Defaults reproduce the
// incident shape: 8 workers, ~30s, 67B blobs (L8).
func loadVsockStressConfig(t *testing.T) stressConfig {
	t.Helper()
	cfg := stressConfig{
		workers:      stressEnvInt("VSOCK_STRESS_WORKERS", 8),
		duration:     time.Duration(stressEnvInt("VSOCK_STRESS_SECONDS", 30)) * time.Second,
		payloadSize:  stressEnvInt("VSOCK_STRESS_PAYLOAD", 67),
		sharedClient: os.Getenv("VSOCK_STRESS_SHARED") == "1",
	}
	if val := os.Getenv("VSOCK_STRESS_MSIZE"); val != "" {
		if parsed, err := strconv.Atoi(val); err == nil && parsed > 0 {
			cfg.msize = uint32(parsed)
		}
	}
	return cfg
}

// stressPayload returns a deterministic blob for (worker, iter) so every
// readback has an independent oracle.
func stressPayload(worker, iter, size int) []byte {
	head := fmt.Sprintf("w%02d/i%08d:", worker, iter)
	payload := make([]byte, size)
	copy(payload, head)
	for i := len(head); i < size; i++ {
		payload[i] = byte('a' + (worker+iter+i)%26)
	}
	return payload
}

func recordStressError(mu *sync.Mutex, errs *[]string, capN int, format string, args ...any) {
	mu.Lock()
	defer mu.Unlock()
	if len(*errs) < capN {
		*errs = append(*errs, fmt.Sprintf(format, args...))
	}
}

// runRenameWorkload serves localfs(dir) on l, drives cfg.workers diallers
// from dialFn through create/write/rename-replace/readback cycles until the
// deadline, then asserts the on-disk set equals the canonical verified set.
// It logs exact counts in every outcome; any extra file, missing file,
// rename ENOENT, or readback mismatch fails the test.
func runRenameWorkload(t *testing.T, l net.Listener, dir string, dialFn func() (net.Conn, error), cfg stressConfig) {
	t.Helper()

	srv := tether.NewServer(localfs.Attacher(dir))
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(l) }()
	defer func() { _ = l.Close() }()

	deadline := time.Now().Add(cfg.duration)

	var mu sync.Mutex
	verified := make(map[string][]byte) // canonical set: finalName -> oracle bytes
	var opErrs []string
	var iters atomic.Int64
	var renameENOENT atomic.Int64
	var readbackMismatch atomic.Int64

	newClient := func(conn net.Conn) (*tether.Client, error) {
		if cfg.msize != 0 {
			return tether.NewClient(conn, tether.WithMessageSize(cfg.msize))
		}
		return tether.NewClient(conn)
	}

	// Shared-client mode multiplexes every worker over one conn, stressing
	// tag interleave on a single stream; otherwise each worker dials its own.
	var sharedCli *tether.Client
	var sharedOnce sync.Once
	var sharedErr error
	sharedDial := func() (*tether.Client, net.Conn, error) {
		conn, err := dialFn()
		if err != nil {
			return nil, nil, err
		}
		cli, err := newClient(conn)
		if err != nil {
			_ = conn.Close()
			return nil, nil, err
		}
		return cli, conn, nil
	}
	if cfg.sharedClient {
		sharedOnce.Do(func() {
			sharedCli, _, sharedErr = sharedDial()
		})
		if sharedErr != nil {
			t.Fatalf("shared dial/NewClient: %v", sharedErr)
		}
		defer func() { _ = sharedCli.Close() }()
	}

	var wg sync.WaitGroup
	for w := 0; w < cfg.workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			var cli *tether.Client
			if cfg.sharedClient {
				cli = sharedCli
			} else {
				var conn net.Conn
				var err error
				cli, conn, err = sharedDial()
				if err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d: dial/client: %v", w, err)
					return
				}
				defer func() { _ = conn.Close() }()
				defer func() { _ = cli.Close() }()
			}

			root, err := cli.Attach("/")
			if err != nil {
				recordStressError(&mu, &opErrs, 10, "worker %d: attach root: %v", w, err)
				return
			}

			for k := 1; time.Now().Before(deadline); k++ {
				tmpName := fmt.Sprintf("w%02d-%08d.tmp", w, k)
				finalName := fmt.Sprintf("w%02d-%08d.dat", w, k)
				if k%2 == 1 {
					// Odd iterations rename-replace onto the stable name.
					finalName = fmt.Sprintf("w%02d-current.dat", w)
				}
				payload := stressPayload(w, k, cfg.payloadSize)

				mk, err := cli.Attach("/")
				if err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: attach mk: %v", w, k, err)
					continue
				}
				f, _, _, err := mk.Create(tmpName, tether.ReadWrite, 0o644, tether.NoUID, tether.NoGID)
				if err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: create %s: %v", w, k, tmpName, err)
					// f never existed here, so mk is still alive: release it.
					// (After a successful Create, f.Close releases the shared
					// domain and mk is already dead — closing it errors.)
					if cerr := mk.Close(); cerr != nil {
						t.Logf("worker %d iter %d: close mk after failed create: %v", w, k, cerr)
					}
					continue
				}
				if _, err := f.WriteAt(payload, 0); err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: write %s: %v", w, k, tmpName, err)
					_ = f.Close()
					continue
				}
				if err := f.Rename(root, finalName); err != nil {
					if errors.Is(err, linux.ENOENT) {
						renameENOENT.Add(1)
					}
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: rename %s->%s: %v", w, k, tmpName, finalName, err)
					_ = f.Close()
					continue
				}
				if err := f.Close(); err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: close %s: %v", w, k, finalName, err)
					continue
				}

				// Read back through 9P; only then is the name canonical.
				_, back, err := root.Walk([]string{finalName})
				if err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: walk %s: %v", w, k, finalName, err)
					continue
				}
				if _, _, err := back.Open(tether.ReadOnly); err != nil {
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: open %s: %v", w, k, finalName, err)
					_ = back.Close()
					continue
				}
				buf := make([]byte, len(payload))
				n, rerr := back.ReadAt(buf, 0)
				_ = back.Close()
				if rerr != nil || n != len(payload) || !bytes.Equal(buf, payload) {
					readbackMismatch.Add(1)
					recordStressError(&mu, &opErrs, 10, "worker %d iter %d: readback %s: n=%d err=%v match=%v", w, k, finalName, n, rerr, bytes.Equal(buf, payload))
					continue
				}

				mu.Lock()
				verified[finalName] = payload
				mu.Unlock()
				iters.Add(1)
			}
		}(w)
	}
	wg.Wait()

	// R3-001: surface an early server failure instead of letting workers
	// report it indirectly (or not at all).
	select {
	case serr := <-serveErr:
		t.Errorf("server failed during workload: %v", serr)
	default:
	}

	// Exact file-set accounting: every verified name must exist, and nothing
	// else may exist. Leftover .tmp files from failed iterations also show
	// up here as extras and fail the test.
	actual := make(map[string]bool)
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return rerr
		}
		actual[rel] = true
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk share dir: %v", walkErr)
	}

	var extras, missing []string
	for name := range actual {
		mu.Lock()
		_, ok := verified[name]
		mu.Unlock()
		if !ok {
			extras = append(extras, name)
		}
	}
	mu.Lock()
	for name := range verified {
		if !actual[name] {
			missing = append(missing, name)
		}
	}
	nVerified := len(verified)
	nOpErrs := len(opErrs)
	var sampleErrs []string
	if nOpErrs > 0 {
		sampleErrs = append(sampleErrs, opErrs...)
	}
	mu.Unlock()
	sort.Strings(extras)
	sort.Strings(missing)

	t.Logf("rename stress: workers=%d duration=%s payload=%dB msize=%d shared=%v iters=%d verified=%d ondisk=%d extras=%d missing=%d renameENOENT=%d readbackMismatch=%d operrs=%d",
		cfg.workers, cfg.duration, cfg.payloadSize, cfg.msize, cfg.sharedClient,
		iters.Load(), nVerified, len(actual), len(extras), len(missing),
		renameENOENT.Load(), readbackMismatch.Load(), nOpErrs)

	if iters.Load() == 0 || nVerified == 0 {
		t.Errorf("vacuous run: zero verified iterations (iters=%d verified=%d) — the counting lock is unproven", iters.Load(), nVerified)
	}
	if nOpErrs > 0 {
		t.Errorf("workload errors: %d (first %d shown)", nOpErrs, len(sampleErrs))
		for _, e := range sampleErrs {
			t.Logf("  operr: %s", e)
		}
	}
	if len(extras) > 0 {
		show := extras
		if len(show) > 20 {
			show = show[:20]
		}
		t.Errorf("stray files outside canonical set: %d, e.g. %q", len(extras), show)
	}
	if len(missing) > 0 {
		show := missing
		if len(show) > 20 {
			show = show[:20]
		}
		t.Errorf("canonical files missing from disk: %d, e.g. %q", len(missing), show)
	}
}

// TestTCPRenameStressCountControl runs the same workload over TCP. It must
// stay green: a red control means the harness (not the transport) is broken.
// Matrix knobs: TCP_STRESS_WORKERS (4), TCP_STRESS_SECONDS (10),
// TCP_STRESS_SHARED (0/1).
func TestTCPRenameStressCountControl(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcp listen: %v", err)
	}
	dir := t.TempDir()
	cfg := stressConfig{
		workers:      stressEnvInt("TCP_STRESS_WORKERS", 4),
		duration:     time.Duration(stressEnvInt("TCP_STRESS_SECONDS", 10)) * time.Second,
		payloadSize:  67,
		sharedClient: os.Getenv("TCP_STRESS_SHARED") == "1",
	}
	runRenameWorkload(t, l, dir, func() (net.Conn, error) {
		return net.Dial("tcp", l.Addr().String())
	}, cfg)
}
