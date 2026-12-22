#!/usr/bin/env bash
# Git Bash + JDK 17. Run without arguments for offline fixtures after dependency setup.
# Optional: --tiers https://www.huya.com/660002 https://live.bilibili.com/23908644
set -euo pipefail
cd "$(dirname "$0")/../../../.."
work=build/resolver
mkdir -p "$work"
json="$work/json.jar"
checksum=dfb7bae2f404cfe0b72b4d23944698cb716b7665171812a0a4d0f5926c0fac79
if [[ ! -f "$json" ]]; then
    curl -fsSL --retry 2 --max-time 15 -o "$json" \
        https://repo.maven.apache.org/maven2/com/vaadin/external/google/android-json/0.0.20131108.vaadin1/android-json-0.0.20131108.vaadin1.jar
fi
echo "$checksum  $json" | sha256sum -c -
# Reuse an installed Kotlin compiler with coroutines. No Gradle task or Android device needed.
for lib in "${KOTLIN_LIB:-}" "${GRADLE_USER_HOME:-$HOME/.gradle}"/wrapper/dists/gradle-9.*/*/*/lib; do
    [[ -d "$lib" ]] || continue
    stdlib=("$lib"/kotlin-stdlib-[0-9]*.jar)
    coroutines=("$lib"/kotlinx-coroutines-core-jvm-*.jar)
    if [[ -f "${stdlib[0]}" && -f "${coroutines[0]}" ]]; then
        cp="$json;$(cygpath -m "${stdlib[0]}");$(cygpath -m "${coroutines[0]}")"
        break
    fi
done
: "${cp:?Set KOTLIN_LIB to a local Kotlin compiler lib directory with coroutines}"
main=android/app/src/main/java/com/azurenigmas/intercut
test=android/app/src/test/java/com/azurenigmas/intercut
export MSYS2_ARG_CONV_EXCL="*"
java -XX:TieredStopAtLevel=1 -cp "$(cygpath -m "$lib")/*" org.jetbrains.kotlin.cli.jvm.K2JVMCompiler \
    -no-stdlib -no-reflect -classpath "$cp" "$main/data/RoomResolver.kt" "$main/engine/DirectorModels.kt" \
    "$test/data/RoomResolverCheck.kt" -d "$work/test.jar"
java -cp "$cp;$work/test.jar" com.azurenigmas.intercut.data.RoomResolverCheckKt "$@"
