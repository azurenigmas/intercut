"""Build local replay fixtures from the measured KPL match anchors.

Run from repository root with Python 3 and NumPy. Never fetch media or
touch the audio device. Use a fresh directory if the recording changes.
"""
import ctypes as c
import json
import os
from pathlib import Path
import subprocess
import sys

import numpy as np


def load(path):
    return json.loads(path.read_text(encoding="utf8"))


def save(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False), encoding="utf8")


def classify(lib, samples):
    handle, score, flag = c.c_void_p(), c.c_float(), c.c_int()
    if lib.ten_vad_create(c.byref(handle), c.c_size_t(256), c.c_float(.5)):
        raise RuntimeError("ten_vad_create")
    try:
        for i in range(0, len(samples) - 255, 256):
            if lib.ten_vad_process(handle, c.c_void_p(samples.ctypes.data + i * 2),
                                   c.c_size_t(256), c.byref(score), c.byref(flag)):
                raise RuntimeError("ten_vad_process")
            yield score.value
    finally:
        lib.ten_vad_destroy(c.byref(handle))


def frame_scores(path, start):
    files = [path.with_suffix(s) for s in (".ten.npy", ".shift.npy")]
    if not all(p.exists() for p in files):
        lib = c.CDLL(str(Path("data/sidecar/ten-vad/ten_vad.dll").resolve()))
        data = subprocess.check_output([
            "ffmpeg", "-v", "error", "-ss", str(start), "-i", path.with_suffix(".mp4"),
            "-t", "700", "-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1",
        ])
        pcm = np.frombuffer(data, dtype="<i2")
        for file, shift in zip(files, [0, 128]):
            np.save(file, np.fromiter(classify(lib, pcm[shift:]), dtype="<f4"))
    return [np.load(p, allow_pickle=False) for p in files]


def align(path, spec):
    # Measured source-minus-reference offsets at 10, 70, ... 670 s.
    delta = np.asarray(spec["frames"]) / 30
    ticks = np.arange(len(delta)) * 60 + 10

    def timestamp(value, rate):
        return round(value - rate * np.interp(value / rate, ticks + delta, delta))

    def resample(values, step, phase=0):
        seconds = np.arange(len(values)) * step
        native = seconds + np.interp(seconds, ticks, delta)
        return np.interp(native, seconds + phase, values)

    # Keep raw, gain-preserving PCM separate from both audit tracks.
    pcm_root = Path(os.environ.get("INTERCUT_RELAY_PCM", path.parent))
    pcm_root.mkdir(parents=True, exist_ok=True)
    dest = pcm_root / (path.name + ".pcm")
    if not dest.is_file():
        audio = subprocess.check_output([
            "ffmpeg", "-v", "error", "-threads", "1", "-ss", str(spec["start"]),
            "-i", path.with_suffix(".mp4"), "-vn", "-t", "700", "-ac", "1",
            "-ar", "16000", "-f", "f32le", "pipe:1",
        ])
        samples = np.frombuffer(audio, "<f4")
        if len(samples) < 700 * 16000 - 512:
            raise ValueError(f"truncated audio for {path}")
        with dest.with_suffix(".pcm.part").open("wb") as output:
            for sec in range(700):
                t = np.arange(sec * 16000, (sec + 1) * 16000)
                v = t + np.interp(t, ticks * 16000, spec["frames"]) / 30 * 16000
                j = v.astype(int).clip(0, len(samples) - 2)
                w = v - j
                valid = (v >= 0) & (v < len(samples) - 1)
                np.where(valid, samples[j] * (1-w) + samples[j+1] * w, 0).astype("<f4").tofile(output)
        dest.with_suffix(".pcm.part").replace(dest)
    x = load(path.with_suffix(".json"))
    if x["Start"] != spec["start"] or x["Seconds"] != 700 or x["ID"] != path.name:
        raise ValueError(f"stale cache for {path}")
    for seg in x["Segments"]:
        for key in ("start", "end"):
            seg["source_" + key] = seg[key + "_ms"] = timestamp(seg[key + "_ms"], 1000)
    for key in ("Guard", "Audit"):
        for span in x[key]:
            for k in ("Start", "End"):
                span[k] = timestamp(span[k], 16000)
    x["RMS"] = resample(x["RMS"], .032).tolist()
    raw = np.fromfile(path.with_suffix(".rawsil"), dtype="<f4")
    if len(raw) != len(x["RMS"]):
        raise ValueError(f"truncated Silero track for {path}")
    centers = np.arange(len(raw)) * .032 + .016
    native = centers + np.interp(centers, ticks, delta)
    np.interp(native, centers, raw).astype("<f4").tofile(path.with_suffix(".sil"))
    scores, shifted = frame_scores(path, spec["start"])
    resample(scores, .016).astype("<f4").tofile(path.with_suffix(".probs"))
    # A second run shifted by half a hop is visible only to the audit.
    resample(shifted, .016, .008).astype("<f4").tofile(path.with_suffix(".audit"))
    save(path.with_suffix(".aligned"), x)


def main():
    root = Path(os.getenv("INTERCUT_RELAY_CORPUS", "data/work/corpus"))
    matches = load((root / "matches.json" if (root / "matches.json").is_file() else Path(__file__).with_name("matches.json")))
    for key in sys.argv[1:] or matches:
        case = matches[key]
        paths = []
        for ident, spec in case["streams"].items():
            path = root / ident
            if not path.with_suffix(".mp4").is_file():
                raise FileNotFoundError(path.with_suffix(".mp4"))
            save(path.with_suffix(".input"), dict(ID=ident, Start=spec["start"], Seconds=700))
            if not all(path.with_suffix(ext).is_file() for ext in (".json", ".rawsil")):
                paths.append(path)
        if paths:
            subprocess.run(["go", "run", "./scripts/relay-corpus", *paths],
                           env={**os.environ, "CGO_ENABLED": "0"}, check=True)
        for ident, spec in case["streams"].items():
            align(root / ident, spec)
        save(root / (key + ".case"), dict(IDs=list(case["streams"]),
             Start=case["start_ms"], End=case["end_ms"]))
        print(key, len(case["streams"]), "streams")


if __name__ == "__main__":
    main()
