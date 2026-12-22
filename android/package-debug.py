"""Bundle the QA APK, matching editable Android project and Go probe inputs."""
from datetime import datetime
from hashlib import sha256
from pathlib import Path
import shutil
import zipfile

root = Path(__file__).resolve().parent.parent
apk = root / "android/app/build/outputs/apk/debug/app-debug.apk"
with zipfile.ZipFile(apk) as app:
    assert app.testzip() is None
    assert app.read("assets/roster.example.json") == (root / "internal/ui/shell/roster.example.json").read_bytes()
    assert app.read("lib/arm64-v8a/libintercut.so")[:4] == b"\x7fELF"

out = root / "dist" / datetime.now().strftime("Intercut-Android-%Y%m%d-%H%M%S")
out.mkdir(parents=True, exist_ok=False)
shutil.copy2(apk, out / "Intercut-debug.apk")
source = out / "source"
for entry in ["android/app/src", "android/gradle", "cmd/android-probe", "internal/content", "internal/align"]:
    shutil.copytree(root / entry, source / entry)
for entry in [
    "android/gradlew", "android/gradlew.bat", "android/gradle.properties",
    "android/build.gradle.kts", "android/settings.gradle.kts", "android/app/build.gradle.kts",
    "android/app/proguard-rules.pro", "android/check.sh", "android/frame-stats.py",
    "android/package-debug.py", "go.mod", "go.sum", "internal/ui/shell/roster.example.json",
    "LICENSE", "ANDROID-HANDOFF.md", "docs/android-design-system.md", "docs/android.md",
]:
    target = source / entry
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(root / entry, target)
(out / "SHA256SUMS").write_bytes((sha256(apk.read_bytes()).hexdigest() + "  Intercut-debug.apk\n").encode("ascii"))
archive = shutil.make_archive(str(out), "zip", out.parent, out.name)
with zipfile.ZipFile(archive) as bundle:
    assert bundle.testzip() is None
    assert bundle.read(out.name + "/Intercut-debug.apk") == apk.read_bytes()
print(out)
