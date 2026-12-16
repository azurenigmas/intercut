"""Render local QA files. Input CSV must be from the fixed starting order."""
import argparse
import concurrent.futures as pool
import csv
import json
import os
from pathlib import Path
import subprocess as sp
import wave

import numpy as np

parser = argparse.ArgumentParser()
parser.add_argument("csv", type=Path)
parser.add_argument("dest", type=Path)
parser.add_argument("--spec", type=Path, default=Path(__file__).with_name("matches.json"))
parser.add_argument("--corpus", type=Path, default=Path("data/work/corpus"))
parser.add_argument("--master", type=Path, required=True)
parser.add_argument("--group", action="append", default=[], help="case,start seconds,length seconds")
parser.add_argument("--baseline", type=Path)
parser.add_argument("--flags", type=Path)
parser.add_argument("--blind", action="store_true")
parser.add_argument("--audio-only", action="store_true")
args = parser.parse_args()
dest = args.dest
dest.mkdir(exist_ok=True, parents=True)
work = dest / "work"
work.mkdir(exist_ok=True)
spec = json.loads(args.spec.read_text("utf8"))
meta = {k: v for g in spec.values() for k, v in g["streams"].items()}
ff = ["ffmpeg", "-nostdin", "-v", "error", "-y", "-threads", "2"]
rate = 48000


def load(path):
    with path.open(encoding="utf-8-sig") as f:
        return list(csv.DictReader(f))


def native(k, t):
    x = meta[k]
    return x["start"] + t + np.interp(t, np.arange(len(x["frames"])) * 60 + 10, x["frames"]) / 30


def stereo(k):
    target = work / (k + ".stereo")
    if target.is_file() and target.stat().st_size == 700 * rate * 8:
        return
    raw = work / (k + ".raw")
    start = max(0, meta[k]["start"] - 5)
    sp.run(ff + ["-ss", str(start), "-i", args.corpus / (k + ".mp4"), "-vn", "-t", "710",
                 "-ar", str(rate), "-ac", "2", "-f", "f32le", raw], check=True)
    x = np.memmap(raw, "<f4", "r").reshape(-1, 2)
    with target.with_suffix(".part").open("wb") as f:
        for second in range(700):
            t = second + np.arange(rate) / rate
            v = (native(k, t) - start) * rate
            j = np.floor(v).astype(int).clip(0, len(x)-2)
            w = (v - j).astype("<f4")
            y = np.empty((rate, 2), dtype="<f4")
            for ch in (0, 1):
                y[:, ch] = x[j, ch] * (1-w) + x[j+1, ch] * w
            y[(v < 0) | (v >= len(x)-1)] = 0
            y.tofile(f)
    del x
    raw.unlink()
    target.with_suffix(".part").replace(target)
    print("decoded", k, flush=True)


def timeline(data, g, d):
    return [x for x in data if x["case"] == g and int(x["tier_s"]) == d]


def program(label, g, d):
    return work / f"{label}-{g}-{d}.f32"


def master(key):
    label, g, d = key
    data = sets[label]
    case = spec[g]
    path = program(*key)
    start = case["start_ms"] * 48
    end = case["end_ms"] * 48
    current = next(iter(case["streams"]))
    shots = [dict(Source=current, At=start)]
    for x in timeline(data, g, d):
        assert x["out"] == current
        current = x["in"]
        shots.append(dict(Source=current, At=int(x["audio_sample_48k"])))
    job = dict(Dir=str(work), Output=str(path), Start=start, End=end, Delay=d, Shots=shots)
    blob = json.dumps(job).encode()
    record = path.with_suffix(".json")
    if path.is_file() and record.is_file() and record.read_bytes() == blob and path.stat().st_size == (end-start)*8:
        return
    record.write_bytes(blob)
    sp.run([args.master], input=blob, check=True)
    assert path.stat().st_size == (end-start)*8
    print("master", *key, len(shots)-1, flush=True)


def pick():
    seen = set()
    def select(rows, n, reason):
        count = 0
        for x in rows:
            key = x["out"], x["in"], x["audio_sample_48k"]
            g = spec[x["case"]]
            sec = int(x["audio_sample_48k"]) / 48
            if key in seen or sec < g["start_ms"]+4000 or sec > g["end_ms"]-4000:
                continue
            seen.add(key)
            selected.append(("final", reason, x))
            count += 1
            if count == n:
                return
        raise ValueError(f"insufficient unique seams for {reason}")
    def risk(x):
        return max(float(x[k]) for k in ("ten_shifted", "silero_in", "silero_out"))
    select(sorted(data, key=risk, reverse=True), 10, "模型最高")
    if args.blind:
        return
    select(sorted(data, key=lambda x: int(x["lead_ms"])), 5, "靠近预留下限")
    select(sorted([x for x in data if int(x["lead_ms"]) > 600],
                  key=lambda x: -int(x["lead_ms"])), 5, "提前超过600ms")
    if args.flags:
        for i, z in enumerate(load(args.flags), 1):
            x = next(x for x in sets["base"] if x["case"] == z["窗口"] and x["tier_s"] == z["档"]
                     and x["in"] == z["入路"] and int(x["video_ms"])+int(x["lead_ms"]) == int(z["起声ms"]))
            selected.append(("base", f"原疑点{i:02}", x))
            selected.append(("final", f"同刻新版{i:02}", x))


def audio(label, g, d, frame, count):
    at = frame - spec[g]["start_ms"]*48
    assert at >= 0
    buf = np.fromfile(program(label, g, d), dtype="<f4", offset=at*8, count=count*2)
    assert len(buf) == count*2 and np.isfinite(buf).all()
    return buf


def clips():
    with (dest / "listening-checklist.csv").open("w", encoding="utf-8-sig", newline="") as f:
        w = csv.writer(f)
        w.writerow("文件,类别,版本,窗口,档,对齐秒,切出,切入,出原片秒,入原片秒,提前毫秒,TEN错相,Silero出,Silero入,敏感整段,样本峰值dBFS,听审结论,波形频谱结论".split(","))
        for i, (label, reason, x) in enumerate(selected, 1):
            g, d, at = x["case"], int(x["tier_s"]), int(x["audio_sample_48k"])
            name = f"{i:02}-{label}-{g}-{d}-{at//48}.wav"
            pcm = audio(label, g, d, at-4*rate, 8*rate)
            with wave.open(str(dest / name), "wb") as out:
                out.setparams((2, 2, rate, 0, "NONE", "none"))
                out.writeframes(np.round(pcm.clip(-1, 1)*32767).astype("<i2").tobytes())
            a, b = x["out"], x["in"]
            values = [x[k] for k in ("lead_ms", "ten_shifted", "silero_out", "silero_in", "silero_span")]
            if reason.startswith("同刻新版") and x not in data:
                a = next(iter(spec[g]["streams"]))
                for event in timeline(data, g, d):
                    if int(event["audio_sample_48k"]) <= at:
                        a = event["in"]
                b = a
                values = ["原切点已撤销", "", "", "", ""]
            w.writerow([name, reason, label, g, d, round(at/rate, 5), a, b,
                        round(native(a, at/rate), 4), round(native(b, at/rate), 4),
                        *values, round(20*np.log10(max(1e-10, np.max(abs(pcm)))), 2), "", ""])


data = load(args.csv)
sets = {"final": data}
if args.baseline:
    sets["base"] = load(args.baseline)
selected = []
pick()
groups = [s.split(",") for s in args.group]
tasks = {(label, x["case"], int(x["tier_s"])) for label, _, x in selected}
tasks.update(("final", g, d) for g, _, _ in groups for d in (12, 30, 60))
needed = {k for _, g, _ in tasks for k in spec[g]["streams"]}
with pool.ThreadPoolExecutor(4) as ex:
    list(ex.map(stereo, sorted(needed)))
    list(ex.map(master, sorted(tasks)))
clips()
if args.audio_only:
    raise SystemExit

def timecode(frame):
    cs = round(frame * 100 / 30)
    return f"0:{cs//6000:02}:{cs//100%60:02}.{cs%100:02}"


def render(task):
    g, start, span, d = task
    length = span * 30
    name = f"{g}-{start}-{d}s"
    target = dest / (name+".mp4")
    current = next(iter(spec[g]["streams"]))
    boundaries = []
    since = spec[g]["start_ms"]/1000
    for x in timeline(data, g, d):
        when = int(x["video_ms"]) / 1000
        frame = round((when-start)*30)
        if frame >= length:
            break
        if frame > 0:
            boundaries.append((frame, current, since))
        current = x["in"]
        since = when
    boundaries.append((length, current, since))
    # Use a separate absolute frame index for every cut and anchor.
    lines = ["""[Script Info]
ScriptType: v4.00+
PlayResX: 960
PlayResY: 540
[V4+ Styles]
Format: Name,Fontname,Fontsize,PrimaryColour,SecondaryColour,OutlineColour,BackColour,Bold,Italic,Underline,StrikeOut,ScaleX,ScaleY,Spacing,Angle,BorderStyle,Outline,Shadow,Alignment,MarginL,MarginR,MarginV,Encoding
Style: Default,Consolas,18,&H00FFFFFF,&H000000FF,&H500A1018,&H500A1018,-1,0,0,0,100,100,0,0,3,3,0,7,12,12,12,1
[Events]
Format: Layer,Start,End,Style,Name,MarginL,MarginR,MarginV,Effect,Text"""]
    parts = []
    prev = 0
    for end, k, entered in boundaries:
        for a in range(prev, end, 15):
            b = min(end, a+15)
            t = start+a/30
            label = f" {d}s | {g}  T+{t:06.1f} | {k} | {max(0,t-entered):05.1f}s "
            lines.append(f"Dialogue: 0,{timecode(a)},{timecode(b)},Default,,0,0,0,,{label}")
        anchors = [(t-start)*30 for t in range(10, 700, 60) if prev < (t-start)*30 < end]
        for b in anchors+[end]:
            t0, t1 = native(k, start+prev/30), native(k, start+b/30)
            parts.append((k, t0, t1, b-prev))
            prev = b
    (work/(name+".ass")).write_text("\n".join(lines)+"\n", encoding="utf8")
    log = work/(name+".timeline.json")
    log.write_text(json.dumps(dict(shots=boundaries, parts=parts)), encoding="utf8")
    temp = work/(name+".mp4")
    cmd = ff + ["-f", "rawvideo", "-pix_fmt", "yuv420p", "-s", "960x540", "-r", "30", "-i", "pipe:0",
                "-ss", str(start-spec[g]["start_ms"]/1000), "-t", str(span), "-f", "f32le", "-ar", "48000",
                "-ac", "2", "-i", program("final",g,d).name, "-vf", "ass="+name+".ass",
                "-c:v", "libx264", "-threads", "3", "-preset", "veryfast", "-crf", "20",
                "-af", "volume=-1.25dB", "-c:a", "aac", "-b:a", "256k", "-movflags", "+faststart", temp.name]
    with sp.Popen(cmd, cwd=work, stdin=sp.PIPE) as encoder:
        for k, t0, t1, count in parts:
            speed = count/30/(t1-t0)
            filt = (f"setpts=(PTS-STARTPTS)*{speed:.10f},fps=30,scale=960:540:force_original_aspect_ratio=decrease,"
                    "pad=960:540:(ow-iw)/2:(oh-ih)/2,format=yuv420p")
            grab = ff + ["-ss", f"{t0:.7f}", "-i", args.corpus/(k+".mp4"), "-an", "-vf", filt,
                         "-frames:v", str(count), "-c:v", "rawvideo", "-threads", "1", "-f", "rawvideo", "pipe:1"]
            with sp.Popen(grab, stdout=sp.PIPE) as dec:
                size = 0
                while chunk := dec.stdout.read(1048576):
                    size += len(chunk)
                    encoder.stdin.write(chunk)
                if dec.wait() or size != count*960*540*3//2:
                    raise RuntimeError((name, k, t0, count, size))
        encoder.stdin.close()
        if encoder.wait():
            raise RuntimeError(name)
    probe = json.loads(sp.check_output(["ffprobe", "-v", "error", "-show_streams", "-of", "json", temp]))
    video, sound = probe["streams"]
    assert int(video["nb_frames"]) == length and abs(float(sound["duration"])-span) < .05
    (work/(name+".probe.json")).write_text(json.dumps(probe, indent=2), encoding="utf8")
    temp.replace(target)
    print("verified", name, length, flush=True)


jobs = [(g, int(start), int(duration), d) for g, start, duration in groups for d in (12, 30, 60)]
with pool.ThreadPoolExecutor(3) as ex:
    list(ex.map(render, jobs))
with (dest/"compare-notes.md").open("w", encoding="utf8") as f:
    print("# 三档同步对照\n\n左上角为档位、窗口与对齐秒、分 P 代号、已驻留秒。T+ 是对齐轴秒数。下表为片内秒和切入源。\n", file=f)
    for g, begin, dur in groups:
        print(f"## {g} 窗口 {begin}–{int(begin)+int(dur)} 秒\n",file=f)
        for d in (12,30,60):
            name = f"{g}-{begin}-{d}s"
            shots = json.loads((work/(name+".timeline.json")).read_text())["shots"]
            events = "，".join(f"{a/30:.2f}s {item[1]}" for a,item in zip([0]+[v[0] for v in shots],shots))
            print(f"- [{d} 秒档]({name}.mp4)　{events}", file=f)
        print(file=f)
    print("每个边界 WAV 以声音交接中心前后各四秒取样。模型最高按两路 Silero 和 TEN 错相值的最大值，从可取满八秒的切点去重排序。原疑点与同刻新版用相同节目时钟对照。请复核句首、尾音、同源声、重复信息和响度。未播放。",file=f)
