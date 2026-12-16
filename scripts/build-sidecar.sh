#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

commit=4d40f91e
src=data/work/sherpa-onnx
build=data/work/sherpa-onnx-build
dest=data/sidecar/runtime/bin
if [[ ! -d "$src/.git" ]]; then
  git clone --filter=blob:none --no-checkout https://github.com/k2-fsa/sherpa-onnx.git "$src"
fi
if [[ "$(git -C "$src" rev-parse --short=8 HEAD 2>/dev/null || true)" != "$commit" ]]; then
  git -C "$src" checkout --detach "$commit"
fi
file="$src/sherpa-onnx/csrc/offline-websocket-server-impl.cc"
if ! rg -q 'server_.listen\(asio::ip::tcp::endpoint\(asio::ip::address_v4::loopback\(\), port\)\);' "$file"; then
  rg -q 'server_.listen\(asio::ip::tcp::v4\(\), port\);' "$file"
  sed -i 's/server_\.listen(asio::ip::tcp::v4(), port);/server_.listen(asio::ip::tcp::endpoint(asio::ip::address_v4::loopback(), port));/' "$file"
fi
cmake_path="${INTERCUT_CMAKE:-cmake}"
if ! command -v "$cmake_path" >/dev/null 2>&1; then
  cmake_path="/c/Program Files (x86)/Microsoft Visual Studio/2022/BuildTools/Common7/IDE/CommonExtensions/Microsoft/CMake/CMake/bin/cmake.exe"
fi
"$cmake_path" -S "$src" -B "$build" -G "Visual Studio 17 2022" -A x64 \
  -DBUILD_SHARED_LIBS=OFF -DSHERPA_ONNX_ENABLE_C_API=OFF \
  -DSHERPA_ONNX_ENABLE_BINARY=ON -DSHERPA_ONNX_ENABLE_WEBSOCKET=ON \
  -DSHERPA_ONNX_ENABLE_PORTAUDIO=OFF -DSHERPA_ONNX_ENABLE_TTS=OFF \
  -DSHERPA_ONNX_ENABLE_SPEAKER_DIARIZATION=OFF -DSHERPA_ONNX_BUILD_C_API_EXAMPLES=OFF \
  -DSHERPA_ONNX_USE_PRE_INSTALLED_ONNXRUNTIME_IF_AVAILABLE=OFF
"$cmake_path" --build "$build" --config Release --target sherpa-onnx-offline-websocket-server --parallel 6
exe="$(find "$build" -name sherpa-onnx-offline-websocket-server.exe -print -quit)"
test -n "$exe"
mkdir -p "$dest"
cp "$exe" "$dest/"
cp data/sidecar/sherpa-onnx/bin/onnxruntime{,_providers_shared}.dll "$dest/"
git -C "$src" diff -- sherpa-onnx/csrc/offline-websocket-server-impl.cc

