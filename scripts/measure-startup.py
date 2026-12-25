"""Measure fresh Windows processes, with normal OS and graphics caches intact."""
import argparse
import ctypes
import json
import os
from pathlib import Path
import re
import runpy
import statistics
import subprocess
import tempfile
import time
from ctypes import wintypes

launch = runpy.run_path(str(Path(__file__).with_name("launch-intercut.py")))
user = launch["user"]
dwm = ctypes.WinDLL("dwmapi")
frame = re.compile(r"mygo: frame (\d+) took ([\d.]+) ms:.*?drawn on the (CPU|GPU)")


def cloaked(handle):
    # MyGo can show a cloaked window until its first frame is composed.
    hidden = wintypes.DWORD()
    hr = dwm.DwmGetWindowAttribute(handle, 14, ctypes.byref(hidden), ctypes.sizeof(hidden))
    if hr != 0:
        raise OSError(f"DwmGetWindowAttribute failed: {hr:#x}")
    return bool(hidden.value)


def probe(handle):
    # WM_NULL probes message dispatch, not the first completed animation.
    if not user.SendMessageTimeoutW(handle, 0, 0, 0, 2, 5000, None):
        raise RuntimeError("Window unresponsive")
    return time.perf_counter()


def measure(exe, directory, page, profile):
    if launch["matching_pids"](exe):
        raise RuntimeError(f"Already running: {exe}")
    workspace = directory / "workspace.json"
    workspace.write_text(json.dumps({
        "guide_version": 0 if page == "guide" else 999,
        "interface": {"appearance": 2 if page == "light" else 1, "sound_off": True},
    }), encoding="utf-8")
    env = dict(os.environ, APPDATA=str(directory / "roaming"), LOCALAPPDATA=str(directory / "local"))
    if profile:
        env["MYGO_FRAME_STATS"] = "all"
    else:
        env.pop("MYGO_FRAME_STATS", None)
    args = [str(exe), "-silent", "-config", str(workspace), "-roster", str(directory / "empty.json")]
    with tempfile.TemporaryFile(dir=directory) as log:
        start = time.perf_counter()
        child = subprocess.Popen(args, cwd=exe.parent, env=env, stdout=log, stderr=log)
        while not (window := launch["find_window"]({child.pid})):
            if child.poll() is not None or time.perf_counter() - start > 15:
                raise RuntimeError(f"No visible window for {exe} (pid {child.pid})")
            time.sleep(.001)
        handle = wintypes.HWND(window[1])
        try:
            while cloaked(handle):
                if time.perf_counter() - start > 15:
                    raise RuntimeError(f"Window stayed cloaked: {exe}")
                time.sleep(.001)
            visible = time.perf_counter()
            responsive = probe(handle)
            if profile:
                longest = responsive - visible
                while time.perf_counter() - visible < 3.5:
                    time.sleep(.016)
                    sent = time.perf_counter()
                    longest = max(longest, probe(handle) - sent)
            else:
                time.sleep(.25)
        finally:
            if child.poll() is None and launch["find_window"]({child.pid}) == window:
                user.PostMessageW(handle, 0x10, 0, 0)  # WM_CLOSE only this test process
            if child.wait(timeout=10):
                raise RuntimeError(f"Abnormal exit for {exe}")
        data = {
            "visible_ms": round((visible - start) * 1000, 2),
            "responsive_ms": round((responsive - start) * 1000, 2),
        }
        if profile:
            data["max_dispatch_ms"] = round(longest * 1000, 2)
            log.seek(0)
            data["frames"] = [[int(i), float(ms), kind] for i, ms, kind in
                              frame.findall(log.read().decode("utf-8", errors="replace"))]
        return data


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("builds", nargs="+", type=Path)
    parser.add_argument("--runs", type=int, default=5)
    parser.add_argument("--page", choices=("home", "light", "guide"), default="home")
    parser.add_argument("--profile", action="store_true", help="include MyGo frame statistics (adds overhead)")
    args = parser.parse_args()
    builds = [p.resolve(strict=True) for p in args.builds]
    if args.runs < 1 or len(set(builds)) != len(builds):
        parser.error("expected distinct builds and at least one run")
    tmp = Path(__file__).resolve().parents[1] / "tmp"
    tmp.mkdir(exist_ok=True)
    samples = {exe: [] for exe in builds}
    with tempfile.TemporaryDirectory(dir=tmp) as path:
        # Allow ordinary window-state and shader-cache reuse within each build.
        profiles = {exe: Path(path) / str(i) for i, exe in enumerate(builds)}
        for directory in profiles.values():
            directory.mkdir()
        for i in range(args.runs):
            for exe in (reversed(builds) if i % 2 else builds):
                result = measure(exe, profiles[exe], args.page, args.profile)
                samples[exe].append(result)
                print(json.dumps(dict(exe=str(exe), run=i + 1, **result)), flush=True)
    for exe, rows in samples.items():
        metrics = {k: statistics.median(r[k] for r in rows) for k in ("visible_ms", "responsive_ms")}
        print(json.dumps(dict(exe=str(exe), median=metrics)))


if __name__ == "__main__":
    main()
