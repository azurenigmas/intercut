"""Regenerate the small KPL luma patches from the local official KPL recording."""
from pathlib import Path
import subprocess

root = Path(__file__).resolve().parents[1]
src, = (root / 'data/samples').glob('*KPL*第一局*.mp4')
# Official media seconds and rectangles after normalizing to 426x240.
patches = {
    'povTitle': (763, 164, 14, 95, 9),
    'povPanel': (763, 24, 201, 38, 27),
    'versus': (780, 205, 3, 16, 9),
    'leftScore': (780, 77, 1, 18, 16),
    'rightScore': (780, 331, 1, 18, 16),
    'draftFull': (552, 191, 203, 44, 33),
    'desk': (1610, 176, 176, 68, 46),
    'reviewVS': (1860, 205, 25, 17, 12),
    'replayHUD': (1950, 117, 0, 15, 14),
    'replayRight': (1950, 290, 0, 16, 14),
    'draft': (360, 190, 198, 43, 10),
    'draftVS': (360, 205, 184, 16, 10),
    'pick': (360, 203, 231, 20, 9),
    'win': (1860, 12, 20, 70, 21),
    'loss': (1860, 343, 20, 72, 21),
    'result': (1820, 81, 6, 53, 7),
    'resultWin': (1820, 13, 20, 50, 20),
    'resultLoss': (1820, 13, 69, 50, 20),
    'replay': (1950, 340, 0, 69, 18),
    'mvp': (1950, 193, 218, 40, 22),
    'studio': (0, 385, 25, 33, 9),
    'arena': (360, 380, 22, 42, 17),
}
frames = {}
out = bytearray()
for name, (sec, x, y, w, h) in patches.items():
    if sec not in frames:
        frames[sec] = subprocess.check_output([
            'ffmpeg', '-v', 'error', '-ss', str(sec), '-i', str(src), '-an',
            '-frames:v', '1', '-vf', 'scale=426:240:flags=area,format=gray',
            '-threads:v', '1', '-f', 'rawvideo', 'pipe:1'])
    out += bytes([len(name)]) + name.encode() + x.to_bytes(2, 'little') + bytes([y, w, h])
    for row in range(y, y+h):
        start = row*426+x
        out += frames[sec][start:start+w]
(root / 'internal/content/kpl.ncc').write_bytes(out)
