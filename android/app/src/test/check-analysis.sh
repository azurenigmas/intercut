#!/usr/bin/env bash
# Git Bash + JDK 17. Offline JVM checks only. android.jar is a compile-time stub.
set -euo pipefail
cd "$(dirname "$0")/../../../.."
work=build/android-analysis
mkdir -p "$work"

for lib in "${KOTLIN_LIB:-}" "${GRADLE_USER_HOME:-$HOME/.gradle}"/wrapper/dists/gradle-9.*/*/*/lib; do
    [[ -d "$lib" ]] || continue
    stdlib=("$lib"/kotlin-stdlib-[0-9]*.jar)
    compiler=("$lib"/kotlin-compiler-*.jar)
    if [[ -f "${stdlib[0]}" && -f "${compiler[0]}" ]]; then
        runtime=$(cygpath -m "${stdlib[0]}")
        break
    fi
done
: "${runtime:?Set KOTLIN_LIB to a local Kotlin compiler lib directory}"

jar=${ANDROID_JAR:-}
if [[ -z "$jar" ]]; then
    platform=$(awk '$1=="compileSdk" && $2=="=" {print $3; exit}' android/app/build.gradle.kts)
    local_sdk=""
    if [[ -f android/local.properties ]]; then
        local_sdk=$(sed -n 's/^sdk\.dir=//p' android/local.properties | tr -d '\r' | sed -E 's/\\(.)/\1/g')
    fi
    for sdk in "$local_sdk" "${ANDROID_HOME:-}" "${ANDROID_SDK_ROOT:-}" "${LOCALAPPDATA:-}/Android/Sdk"; do
        [[ -n "$sdk" ]] || continue
        candidate="$(cygpath -u "$sdk")/platforms/android-$platform/android.jar"
        if [[ -f "$candidate" ]]; then
            jar=$candidate
            break
        fi
    done
fi
if [[ -z "$jar" || ! -f "$(cygpath -u "$jar")" ]]; then
    echo "Set ANDROID_JAR to an installed Android platform's android.jar" >&2
    exit 1
fi

main=android/app/src/main/java/com/azurenigmas/intercut/media
test=android/app/src/test/java/com/azurenigmas/intercut/media
data_main=android/app/src/main/java/com/azurenigmas/intercut/data
data_test=android/app/src/test/java/com/azurenigmas/intercut/data
eng_main=android/app/src/main/java/com/azurenigmas/intercut/engine
eng_test=android/app/src/test/java/com/azurenigmas/intercut/engine
coroutines=("$lib"/kotlinx-coroutines-core-jvm-*.jar)
json_jar="build/resolver/json.jar"
extra_cp="$runtime;$(cygpath -m "$jar");$(cygpath -m "${coroutines[0]}");$(cygpath -m "$json_jar")"
export MSYS2_ARG_CONV_EXCL="*"
rm -rf "$work/java" && mkdir -p "$work/java"
javac -d "$work/java" "$main/LiveCrossfader.java"
java -XX:TieredStopAtLevel=1 -cp "$(cygpath -m "$lib")/*" org.jetbrains.kotlin.cli.jvm.K2JVMCompiler \
    -no-stdlib -no-reflect -classpath "$extra_cp;$work/java" \
    "$main/PlaybackGate.kt" "$test/PlaybackGateCheck.kt" "$main/AnalysisDecoder.kt" "$main/FlvTap.kt" "$main/TsTap.kt" \
    "$test/AnalysisDecoderCheck.kt" "$test/FlvTapCheck.kt" "$test/TsTapCheck.kt" \
    "$main/AudioTimeline.kt" "$main/SpeechActivityTracker.kt" \
    "$eng_main/DirectorModels.kt" "$eng_main/RelayDirector.kt" "$eng_main/TimelineExporter.kt" "$eng_test/RelayAndVadCheck.kt" \
    "$data_main/KplScheduleClient.kt" "$data_test/KplScheduleCheck.kt" -d "$work/test.jar"
for suite in PlaybackGateCheck AnalysisDecoderCheck FlvTapCheck TsTapCheck; do
    java -Xmx32m -cp "$extra_cp;$work/java;$work/test.jar" "com.azurenigmas.intercut.media.${suite}Kt"
done
java -Xmx32m -cp "$extra_cp;$work/java;$work/test.jar" "com.azurenigmas.intercut.data.KplScheduleCheckKt"
java -Xmx32m -cp "$extra_cp;$work/java;$work/test.jar" "com.azurenigmas.intercut.engine.RelayAndVadCheckKt"
