"""A real hub for the tests that need one: the hitokoma program built in this repository,
on a free port, with a data folder of its own. Tests that ask for it are skipped where
the program hasn't been built (make build)."""

import os
import socket
import subprocess
import time
from pathlib import Path

import httpx
import pytest

BIN = Path(os.environ.get("HITOKOMA_BIN") or Path(__file__).parents[3] / "bin" / "hitokoma")


@pytest.fixture
def hub(tmp_path, monkeypatch):
    if not BIN.exists():
        pytest.skip(f"the hitokoma program isn't built at {BIN}: run make build")
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    data = tmp_path / "hub"
    process = subprocess.Popen(
        [str(BIN), "-addr", f"127.0.0.1:{port}", "-data-dir", str(data), "-log-level", "warn"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    try:
        for _ in range(100):
            try:
                if httpx.get(f"http://127.0.0.1:{port}/healthz", timeout=1).is_success:
                    break
            except httpx.HTTPError:
                time.sleep(0.05)
        else:
            pytest.fail("the hub didn't start")
        # Everything the example runs finds this hub the way it finds any hub on this
        # machine: by its data folder, with nothing else set.
        for name in ("HITOKOMA_URL", "HITOKOMA_KEY", "HITOKOMA_PAGE"):
            monkeypatch.delenv(name, raising=False)
        monkeypatch.setenv("HITOKOMA_DATA_DIR", str(data))
        monkeypatch.setenv("HITOKOMA_BIN", str(BIN))
        monkeypatch.chdir(tmp_path)  # the stand-in tickets keep their state where they run
        yield f"http://127.0.0.1:{port}"
    finally:
        process.terminate()
        process.wait(timeout=10)
