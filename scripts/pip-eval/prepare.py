"""Install the pinned OpenCV Zoo model and optionally decode external test clips.

From the repository root (Git Bash):
  python scripts/pip-eval/prepare.py --model
  python scripts/pip-eval/prepare.py --folder /d/path/to/clips --official path/to/official.mp4
  CGO_ENABLED=0 go run ./scripts/pip-eval /d/path/to/clips
  INTERCUT_PIP_EVAL=D:/path/to/clips CGO_ENABLED=0 go test -count=1 -run TestPiPRealPresentation ./internal/live
"""
import argparse
import hashlib
from pathlib import Path
import subprocess
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
MODEL = "face_detection_yunet_2023mar.onnx"
ZOO = "opencv/opencv_zoo/main/models/face_detection_yunet/"


def install(name, url, digest):
    dest = ROOT / "data/models" / name
    dest.parent.mkdir(parents=True, exist_ok=True)
    if dest.exists():
        data = dest.read_bytes()
    else:
        with urllib.request.urlopen(url, timeout=30) as response:
            data = response.read()
    if hashlib.sha256(data).hexdigest() != digest:
        raise ValueError(f"Unexpected SHA-256 for {name}")
    if not dest.exists():
        dest.write_bytes(data)


def decode(path, output, start=0):
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-y",
                    "-ss", str(start), "-i", str(path), "-an", "-vf", "fps=5",
                    "-t", "4", "-pix_fmt", "nv12", "-f", "rawvideo", str(output)], check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--model", action="store_true")
    parser.add_argument("--folder", type=Path)
    parser.add_argument("--official", type=Path)
    parser.add_argument("--start", type=float, default=700)
    args = parser.parse_args()
    if args.model:
        install("face_detection_yunet_LICENSE", "https://raw.githubusercontent.com/" + ZOO + "LICENSE",
                "c83b8120c50ccbd4c4f96edf53141bdd566ebb8f8e9227e415326aa1b1aba958")
        install(MODEL, "https://media.githubusercontent.com/media/" + ZOO + MODEL,
                "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4")
    if args.folder:
        folder = args.folder.resolve()
        if not args.official or folder.is_relative_to(ROOT):
            parser.error("Pass an external folder and an official feed")
        decode(args.official, folder / "official.nv12", args.start)
        for path in sorted(folder.glob("P*.mp4")):
            shape = subprocess.check_output(["ffprobe", "-v", "error", "-select_streams", "v:0",
                                            "-show_entries", "stream=width,height", "-of", "csv=p=0",
                                            str(path)], text=True).strip()
            suffix = {"480,852": ".portrait.nv12", "852,480": ".nv12"}[shape]
            decode(path, path.with_suffix(suffix))


if __name__ == "__main__":
    main()
