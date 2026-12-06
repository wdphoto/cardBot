#!/usr/bin/env python3
"""Run the real terminal/cancellation fixture without physical media or host services."""

import errno
import os
from pathlib import Path
import pty
import select
import subprocess
import tempfile
import time


ROOT = Path(__file__).resolve().parents[1]


def capture_terminal(binary, env):
    master, slave = pty.openpty()
    try:
        child = subprocess.Popen(
            [str(binary), "-test.run=^TestCopyLifecycle_InterruptOwnsCleanup$", "-test.v"],
            cwd=ROOT, env=env, stdin=subprocess.DEVNULL, stdout=slave, stderr=slave,
        )
        os.close(slave)
        slave = None
        output = bytearray()
        deadline = time.monotonic() + 45
        try:
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise RuntimeError("terminal fixture timed out")
                ready, _, _ = select.select([master], [], [], min(remaining, 0.5))
                if not ready:
                    if child.poll() is not None:
                        break
                    continue
                try:
                    chunk = os.read(master, 65536)
                except OSError as exc:
                    if exc.errno == errno.EIO:  # PTY slave closed on Darwin/Linux.
                        break
                    raise
                if not chunk:
                    break
                output.extend(chunk)
            if child.wait(timeout=max(1, deadline - time.monotonic())) != 0:
                raise RuntimeError(f"terminal fixture failed: {bytes(output)!r}")
        finally:
            if child.poll() is None:
                child.kill()
                child.wait()
        # ONLCR is a PTY line discipline, not an application redraw.
        return bytes(output).replace(b"\r\n", b"\n")
    finally:
        if slave is not None:
            os.close(slave)
        os.close(master)


def check_transcript(data, color):
    cases = data.split(b"Shutting down...")
    if len(cases) != 3 or b"PASS" not in cases[-1]:
        raise RuntimeError(f"missing both fixture shutdowns: {data!r}")
    if not color:
        if b"\x1b" in data or b"\r" in data:
            raise RuntimeError(f"plain terminal emitted styling/redraws: {data!r}")
        return
    hide, show = b"\x1b[?25l", b"\x1b[?25h"
    for case in cases[:-1]:
        if case.count(hide) != 1 or case.count(show) != 1 or case.index(hide) > case.index(show):
            raise RuntimeError(f"unbalanced terminal cursor state: {case!r}")
        if b"\x1b[K" not in case or b"Copying  1/2" not in case:
            raise RuntimeError(f"missing scan completion or copy progress: {case!r}")
    if b"\x1b" in cases[-1]:
        raise RuntimeError(f"terminal controls after shutdown: {cases[-1]!r}")


def main():
    env = dict(os.environ, CARDBOT_TEST_LIVE_DETECTOR="0")
    with tempfile.TemporaryDirectory(prefix="cardbot-terminal-qa-") as temp:
        binary = Path(temp) / "app.test"
        subprocess.run(["go", "test", "-c", "-o", str(binary), "./app"], cwd=ROOT, env=env, check=True)
        home = Path(temp) / "home"
        home.mkdir()
        env.update(HOME=str(home), XDG_CONFIG_HOME=str(home),
                   CARDBOT_TEST_TERMINAL_FIXTURE="1", TERM="xterm-256color", CI="")
        for color in (False, True):
            env["NO_COLOR"] = "" if color else "1"
            check_transcript(capture_terminal(binary, env), color)
            print(f"{'colored' if color else 'plain'} PTY: copy/read-back cancellation, payload and terminal cleanup passed")


if __name__ == "__main__":
    main()
