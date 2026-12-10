#!/usr/bin/env python3
"""Tether Hyper-V smoke: concurrent SQLite + atomic temp-file replace over a 9P share.

Mechanism under test (upstream p9 #114): POSIX advisory locks across
concurrent writers (used to die with ENOSYS -> SQLite disk I/O error) and
POSIX rename-by-handle incl. rename-over-open (used to fail Access denied).

Exit 0 iff no durability/IO violation observed. Verdict logic (deliberate):
plain "database is locked" busy-exhaustions are COUNTED but tolerated —
they are contention noise whose rate depends on FS speed, and a slow-but-
correct 9P share can legitimately exhaust a busy timeout under 8 writers.
The signatures of BROKEN locks fail the run instead: SQLITE_IOERR /
"disk I/O error" (fcntl failed, the pre-fix Tether behavior), torn reads
(mutual exclusion violated), rename errors (Access denied), and any other
unexpected error class. Compare the reported lock-busy rate local-vs-share:
a broken lock layer shows IO errors or an absurd busy rate, not silence.

Usage:
    python smoke_sqlite_concurrent.py --dir <mounted-share> [--workers N] [--seconds S]
"""

import argparse
import contextlib
import os
import sqlite3
import sys
import tempfile
import threading
import time

VERSIONS = [b"v1-" + bytes([48 + (i % 10)]) * 64 for i in range(4)]


def sqlite_worker(db_path, stop_at, stats, wid):
    con = sqlite3.connect(db_path, timeout=30.0, isolation_level=None)
    try:
        con.execute("PRAGMA busy_timeout=10000;")
        n = 0
        while time.monotonic() < stop_at:
            try:
                con.execute("BEGIN IMMEDIATE;")
                con.execute(
                    "INSERT OR REPLACE INTO t (id, w, v) VALUES (?, ?, ?)",
                    (wid, wid, VERSIONS[n % len(VERSIONS)]),
                )
                con.execute("COMMIT;")
                n += 1
            except sqlite3.OperationalError as e:
                # "database is locked" = busy-handler exhaustion (contention
                # noise; counted for the local-vs-share rate comparison).
                # Anything else (e.g. "disk I/O error" = fcntl failed,
                # the pre-fix Tether signature) fails the run.
                if "locked" in str(e):
                    stats["lock_errors"] += 1
                    stats["lock_error_samples"].append(f"w{wid}: {e}")
                else:
                    stats["other_errors"] += 1
                    stats["other_error_samples"].append(f"w{wid}: {e}")
                with contextlib.suppress(sqlite3.Error):
                    con.execute("ROLLBACK;")
            except sqlite3.Error as e:
                stats["other_errors"] += 1
                stats["other_error_samples"].append(f"w{wid}: {e}")
        stats["commits"] += n
    finally:
        con.close()


def rename_worker(share_dir, stop_at, stats, name="payload.bin"):
    target = os.path.join(share_dir, name)
    i = 0
    versions_seen = set()
    while time.monotonic() < stop_at:
        blob = VERSIONS[i % len(VERSIONS)]
        fd, tmp = tempfile.mkstemp(dir=share_dir, prefix=".tmp-replace-")
        try:
            with os.fdopen(fd, "wb") as f:
                f.write(blob)
                f.flush()
                os.fsync(f.fileno())
            os.replace(tmp, target)  # atomic temp-file replace (composer-style)
            tmp = None
            with open(target, "rb") as f:
                seen = f.read()
            if seen not in VERSIONS:
                stats["torn_reads"] += 1
                stats["torn_samples"].append(seen[:16])
            else:
                versions_seen.add(seen)
            i += 1
        except OSError as e:
            stats["rename_errors"] += 1
            stats["rename_error_samples"].append(str(e)[:120])
        finally:
            if tmp is not None and os.path.exists(tmp):
                with contextlib.suppress(OSError):
                    os.unlink(tmp)
    stats["replaces"] += i
    stats["versions_seen"] = len(versions_seen)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dir", required=True, help="mounted share under test")
    ap.add_argument("--workers", type=int, default=8)
    ap.add_argument("--seconds", type=int, default=60)
    ap.add_argument("--db", default="smoke.db")
    args = ap.parse_args()
    if not os.path.isdir(args.dir):
        print(f"not a directory: {args.dir}", file=sys.stderr)
        return 2

    db_path = os.path.join(args.dir, args.db)
    for suffix in ("", "-wal", "-shm", "-journal"):
        try:
            if os.path.exists(db_path + suffix):
                os.unlink(db_path + suffix)
        except OSError:
            pass

    # Single-threaded first touch: DDL + journal-mode switch happen once,
    # before any contention. Workers below only ever do DML, so any
    # escaping lock error is a genuine server bug signal, not setup noise.
    setup = sqlite3.connect(db_path, timeout=30.0, isolation_level=None)
    try:
        setup.execute("PRAGMA busy_timeout=10000;")
        setup.execute("PRAGMA journal_mode=WAL;")
        setup.execute(
            "CREATE TABLE IF NOT EXISTS t (id INTEGER PRIMARY KEY, w INTEGER, v BLOB)"
        )
        setup.commit()
    finally:
        setup.close()

    stop_at = time.monotonic() + args.seconds
    stats = {
        "commits": 0,
        "replaces": 0,
        "versions_seen": 0,
        "lock_errors": 0,
        "other_errors": 0,
        "rename_errors": 0,
        "torn_reads": 0,
        "lock_error_samples": [],
        "other_error_samples": [],
        "rename_error_samples": [],
        "torn_samples": [],
    }
    threads = [
        threading.Thread(
            target=sqlite_worker, args=(db_path, stop_at, stats, w), daemon=True
        )
        for w in range(args.workers)
    ]
    threads.append(
        threading.Thread(
            target=rename_worker, args=(args.dir, stop_at, stats), daemon=True
        )
    )
    t0 = time.monotonic()
    for t in threads:
        t.start()
    for t in threads:
        t.join(timeout=args.seconds + 60)
    dt = time.monotonic() - t0

    print(f"dir={args.dir} workers={args.workers} seconds={args.seconds:.0f} elapsed={dt:.1f}s")
    print(f"sqlite commits={stats['commits']} lock_errors={stats['lock_errors']} other_errors={stats['other_errors']}")
    print(f"replaces={stats['replaces']} versions_seen={stats['versions_seen']} torn_reads={stats['torn_reads']} rename_errors={stats['rename_errors']}")
    for sample in stats["lock_error_samples"][:5]:
        print(f"  lock-err: {sample}")
    for sample in stats["other_error_samples"][:5]:
        print(f"  other-err: {sample}")
    for sample in stats["rename_error_samples"][:5]:
        print(f"  rename-err: {sample}")

    failed = (
        stats["other_errors"] > 0
        or stats["torn_reads"] > 0
        or stats["rename_errors"] > 0
    )
    busy_rate = stats["lock_errors"] / max(dt, 0.001)
    print(f"lock-busy rate={busy_rate:.2f}/s (tolerated noise; compare local vs share)")
    print("RESULT:", "FAIL" if failed else "PASS")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
