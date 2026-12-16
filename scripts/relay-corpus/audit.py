"""Read raw Silero probabilities near both sides of each recorded seam.

Run from repository root after prepare.py and a detailed TestRelayCorpus.
This uses the local 512-sample Silero model, shifted by half a hop, without
the segment hangover used by the online guard. No probabilities feed back
into the director.
"""
import csv
import os
import json
from pathlib import Path
import re
import subprocess
import sys

import numpy as np
import onnxruntime as ort

root = Path(os.getenv("INTERCUT_RELAY_CORPUS", "data/work/corpus"))


def measure(session, ident, spec):
    path = root / (ident + ".silero.npy")
    if path.is_file():
        return np.load(path, allow_pickle=False)
    data = subprocess.check_output([
        "ffmpeg", "-v", "error", "-ss", str(spec["start"]), "-i", root / (ident + ".mp4"),
        "-t", "700", "-vn", "-ac", "1", "-ar", "16000", "-f", "f32le", "pipe:1",
    ])
    pcm = np.frombuffer(data, dtype="<f4")
    h = c = np.zeros((2, 1, 64), dtype=np.float32)
    scores = []
    for i in range(256, len(pcm) - 511, 512):
        p, h, c = session.run(None, dict(x=pcm[None, i:i+512], h=h, c=c))
        scores.append(p[0, 0])
    delta = np.asarray(spec["frames"]) / 30
    ticks = np.arange(len(delta)) * 60 + 10
    # Interpolate native frame centres onto the shared 32 ms clock.
    times = np.arange(len(scores)) * .032 + .016
    aligned = np.interp(times + np.interp(times, ticks, delta), times + .016, scores)
    np.save(path, aligned)
    return aligned


def report(path, scores):
    rows = {k: [] for k in (12, 30, 60)}
    holds = {k: [] for k in rows}
    seams = []
    for line in path.read_text(encoding="utf8").splitlines():
        if line.startswith("=== RUN   TestRelayCorpus/"):
            case = line.strip().split("/")[1:]
            tier = case[-1]
        if "holds=[" in line:
            holds[int(tier)].extend(map(int, line.split("holds=[")[1].split("]")[0].split()))
        m = re.search(r": (\d+) (\w+)>(\w+) lead=(\d+) risk=(\w+) audit=([\d.]+) audio=(\d+)", line)
        if m:
            video, a, b, lead, flag, ten, sample = m.groups()
            i = int(sample) // (48 * 32)
            sides = [float(scores[x][i-1:i+2].mean()) for x in (a, b)]
            rows[int(tier)].append(max(sides))
            seams.append(["/".join(case[:-1]), tier, video, sample, a, b, lead, flag,
                          ten, *[round(x, 5) for x in sides]])
    for d, row in rows.items():
        x = np.asarray(row)
        if not len(x) or not holds[d]:
            raise ValueError(f"missing detail for {d} s in {path}")
        print(path.name, d, len(x), ">=.50", sum(x >= .5), ">=.70", sum(x >= .7),
              "P50/P95/max", np.round(np.percentile(x, [50, 95, 100]), 3),
              "hold_s", np.round(np.percentile(holds[d], [50, 95, 100]) / 1000, 2))
    with path.with_suffix(".seams.csv").open("w", encoding="utf-8-sig", newline="") as output:
        writer = csv.writer(output)
        writer.writerow(["case", "tier_s", "video_ms", "audio_sample_48k", "out", "in",
                         "lead_ms", "silero_span", "ten_shifted", "silero_out", "silero_in"])
        writer.writerows(seams)


if __name__ == "__main__":
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = 1
    session = ort.InferenceSession("data/models/silero_vad.onnx", opts)
    specs = json.loads((root / "matches.json" if (root / "matches.json").is_file() else Path(__file__).with_name("matches.json")).read_text(encoding="utf8"))
    scores = {k: measure(session, k, spec) for case in specs.values()
              for k, spec in case["streams"].items()}
    for name in sys.argv[1:]:
        report(Path(name), scores)
