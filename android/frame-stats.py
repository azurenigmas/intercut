"""Read frame timing from adb shell dumpsys gfxinfo PACKAGE framestats via stdin."""
import csv
from collections import Counter
from math import ceil
import sys

times = []
rates = Counter()
header = None
for row in csv.reader(sys.stdin):
    if not row:
        continue
    if row[0] == "Flags":
        header = row
    elif header and row[0] == "0":
        frame = dict(zip(header, row))
        duration = (int(frame["FrameCompleted"]) - int(frame["IntendedVsync"])) / 1e6
        interval = int(frame["FrameInterval"])
        if interval > 0 and 0 < duration < 1e9:
            rates[round(1e9 / interval)] += 1
            times.append(duration)

if not times:
    sys.exit("No completed frames")
times.sort()
for pct in [50, 95, 99, 100]:
    print(f"P{pct}={times[ceil(len(times)*pct/100)-1]:.3f}ms", end=" ")
print(f"n={len(times)} frames>=8.3ms={sum(t >= 8.3 for t in times)}")
print("FrameInterval frequencies (Hz)", rates.most_common())
