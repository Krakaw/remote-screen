"""Exercise both roles of one Remote Screen executable on loopback without screen capture."""

import argparse
import json
import re
import subprocess
import tempfile
import time
import urllib.request
from pathlib import Path


def check(executable, duration, software):
    # Avoid logging the credentials or putting the code in command arguments.
    local = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with tempfile.TemporaryFile() as log:
        server = subprocess.Popen(
            [executable, "host", "-test-pattern", "-no-open", "-listen", "127.0.0.1:0"],
            stdout=log,
            stderr=subprocess.STDOUT,
        )
        try:
            deadline = time.monotonic() + 15
            while True:
                log.seek(0)
                data = log.read()
                match = re.search(rb"Host controls\s+(http://127\.0\.0\.1:\d+/)", data)
                if match and b"Ctrl+C" in data:
                    break
                if server.poll() is not None or time.monotonic() > deadline:
                    raise RuntimeError("Loopback host failed to start")
                time.sleep(0.1)

            def status():
                with local.open(match[1].decode() + "mode", timeout=4) as response:
                    return json.load(response)

            for mode in ("desktop", "video"):
                state = status()
                args = [
                    executable, "viewer", "-headless", "-host", state["URLs"][0],
                    "-fingerprint", state["Fingerprint"], "-size", "1280x720",
                    "-playback", mode, "-duration", f"{duration}s",
                ]
                if software:
                    args.append("-software")
                result = subprocess.run(
                    args, input=state["Code"] + "\n", text=True, check=True,
                    stdout=subprocess.PIPE, timeout=duration + 15,
                )
                print(result.stdout, end="")
                if f"1280x720 {mode} " not in result.stdout or "submissions," not in result.stdout:
                    raise RuntimeError("No decoded frames after warmup")
                deadline = time.monotonic() + 5
                while status()["Displays"]:
                    if time.monotonic() > deadline:
                        raise RuntimeError("Host retained a disconnected display")
                    time.sleep(0.1)
        finally:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("executable", type=Path)
    parser.add_argument("--duration", type=int, default=12, help="seconds per mode")
    parser.add_argument("--software", action="store_true")
    opts = parser.parse_args()
    if opts.duration < 5:
        parser.error("Allow at least five seconds per mode for the warmup")
    check(opts.executable.resolve(), opts.duration, opts.software)
