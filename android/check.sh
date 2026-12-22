#!/usr/bin/env bash
# Offline checks after Gradle and JVM fixture dependencies have been cached.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOWORK=off
go test ./cmd/android-probe ./internal/content ./internal/align
testdir=android/app/src/test
bash "$testdir/check-room-resolver.sh"
bash "$testdir/check-analysis.sh"
pkg=com/azurenigmas/intercut/media
mkdir -p build/android/pcm
javac -encoding UTF-8 -d build/android/pcm \
    android/app/src/main/java/$pkg/PcmMaster.java "$testdir/java/$pkg/PcmMasterCheck.java"
java -cp build/android/pcm com.azurenigmas.intercut.media.PcmMasterCheck
cd android
bash gradlew --max-workers=3 -Pkotlin.compiler.execution.strategy=in-process \
    -Pkotlin.incremental=false :app:assembleDebug "$@"
