#!/usr/bin/env bash
# Requires local KPL recordings, USB/wireless adb and an idle debug session.
cd "$(dirname "$0")/../../../.." || exit 1
set -euo pipefail
: "${ANDROID_SERIAL:?Choose the QA device}"
(cd android && bash gradlew --max-workers=3 -Pkotlin.compiler.execution.strategy=in-process -Pkotlin.incremental=false :app:assembleDebug :app:assembleDebugAndroidTest "$@")
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
adb install -r android/app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
set -e
mkdir -p build/android
for lane in ref sig weak; do
    case "$lane" in
        ref) files=(data/samples/*第一局.mp4); start=900; rate=48000 ;;
        sig) files=(data/samples/*可温\ 1.mp4); start=800; rate=44100 ;;
        weak) files=(data/samples/*时间\ 1.mp4); start=800; rate=48000 ;;
    esac
    [[ ${#files[@]} == 1 ]]
    file=build/android/audio-$lane.flv
    ffmpeg -v error -nostdin -y -ss "$start" -i "${files[0]}" -t 30 -vn -ac 2 -ar "$rate" -c:a aac -b:a 160k -f flv "$file"
    base64 "$file" | adb shell "run-as com.azurenigmas.intercut.debug sh -c 'base64 -d > cache/audio-$lane.flv'"
    [[ $(sha256sum "$file" | cut -c1-64) == $(adb shell run-as com.azurenigmas.intercut.debug sha256sum "cache/audio-$lane.flv" | cut -c1-64) ]] || exit 1
    echo "$lane OK"
done
result=$(adb shell am instrument -w com.azurenigmas.intercut.debug.test/com.azurenigmas.intercut.media.AudioCheck)
printf '%s\n' "$result"
grep -q 'AudioCheck PASS' <<< "$result"
