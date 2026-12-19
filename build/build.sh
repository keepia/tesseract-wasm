#!/usr/bin/env bash
# Builds tesseract.wasm inside the container of build/Dockerfile.
# Inputs: /src/*.tar.gz, /src/*.traineddata (checksummed by the Dockerfile),
# /work/shim. Output: /out/tesseract.wasm, /out/deu.traineddata,
# /out/eng.traineddata.
#
# Determinism: fixed paths (/b), SOURCE_DATE_EPOCH, -ffile-prefix-map,
# LC_ALL=C/TZ=UTC, no timestamps or host paths in the output, a single
# link step with an explicit object order. Parallel compilation does not
# change the bytes (each object is compiled on its own).
set -euo pipefail

export LC_ALL=C TZ=UTC
# A fixed value (2025-11-26T00:00:00Z); any constant works. Nothing in the
# output depends on it today (the only __DATE__/__TIME__ is in an MSVC-only
# branch of Leptonica); it is set so that no input can embed the build time.
export SOURCE_DATE_EPOCH=1764115200
umask 022

SDK=/opt/wasi-sdk
B=/b
JOBS="${JOBS:-$(nproc)}"
# SIMD=1 adds -msimd128 (wazero CoreFeaturesV2 includes fixed-width SIMD).
SIMD="${SIMD:-1}"
OPT="${OPT:--O2}"

mkdir -p "$B/src" /out

# --- sources ---------------------------------------------------------------
tar -xzf /src/tesseract.tar.gz -C "$B/src"
tar -xzf /src/leptonica.tar.gz -C "$B/src"
mv "$B/src/tesseract-5.5.5" "$B/src/tesseract"
mv "$B/src/leptonica-1.87.0" "$B/src/leptonica"

# The only `throw` in libtesseract (a model with an invalid dropout layer).
# The module is built without C++ exceptions, so it becomes a trap (abort).
DROPOUT="$B/src/tesseract/src/lstm/dropout.cpp"
sed -i \
  -e 's|#include <stdexcept> // for std::invalid_argument|#include <cstdlib>   // for std::abort|' \
  -e 's|    throw std::invalid_argument(|    tprintf("%s\\n",|' \
  -e 's|"Invalid dropout layer. The rate must be in \[0, 1), the dimension 0, 1 or 2.");|"Invalid dropout layer. The rate must be in [0, 1), the dimension 0, 1 or 2.");\n    std::abort();|' \
  "$DROPOUT"
grep -q 'std::abort();' "$DROPOUT"
if grep -q 'throw' "$DROPOUT"; then
  echo "dropout.cpp patch did not apply" >&2
  exit 1
fi

# src/viewer/svutil.cpp is empty when GRAPHICS_DISABLED is set (all code is
# inside #ifndef GRAPHICS_DISABLED), but it includes socket headers that
# WASI preview 1 does not have. Leave it out of the source list.
SRCLIST="$B/src/tesseract/cmake/SourceLists.cmake"
sed -i -e "/^    src\/viewer\/svutil.cpp$/d" "$SRCLIST"
if grep -q "svutil.cpp" "$SRCLIST"; then
  echo "SourceLists.cmake patch did not apply" >&2
  exit 1
fi

# --- flags -----------------------------------------------------------------
# Only wasm features that wazero v1.12 supports in CoreFeaturesV2. -mcpu=mvp
# turns everything off; the rest is enabled one by one.
FEATURES="-mcpu=mvp -mmutable-globals -msign-ext -mnontrapping-fptoint -mbulk-memory -mmultivalue"
if [ "$SIMD" = 1 ]; then
  FEATURES="$FEATURES -msimd128"
fi
COMMON="$OPT $FEATURES -ffile-prefix-map=$B/=./ -fno-exceptions \
  -ffunction-sections -fdata-sections \
  -D_WASI_EMULATED_SIGNAL -D_WASI_EMULATED_PROCESS_CLOCKS -D_WASI_EMULATED_MMAN -D_WASI_EMULATED_GETPID"

TOOLCHAIN="$SDK/share/cmake/wasi-sdk-p1.cmake"
CMAKE_COMMON=(
  -G Ninja
  -DCMAKE_TOOLCHAIN_FILE="$TOOLCHAIN"
  -DWASI_SDK_PREFIX="$SDK"
  -DCMAKE_BUILD_TYPE=Release
  -DCMAKE_C_FLAGS_RELEASE="-DNDEBUG"
  -DCMAKE_CXX_FLAGS_RELEASE="-DNDEBUG"
  -DCMAKE_C_FLAGS="$COMMON"
  -DCMAKE_CXX_FLAGS="$COMMON"
  -DBUILD_SHARED_LIBS=OFF
  -DCMAKE_INSTALL_PREFIX="$B/prefix"
)

# --- Leptonica: no image codecs at all -------------------------------------
cmake -S "$B/src/leptonica" -B "$B/build-leptonica" "${CMAKE_COMMON[@]}" \
  -DCMAKE_C_FLAGS="$COMMON -include /work/build/wasi-compat.h" \
  -DSW_BUILD=OFF -DBUILD_PROG=OFF \
  -DENABLE_ZLIB=OFF -DENABLE_PNG=OFF -DENABLE_GIF=OFF -DENABLE_JPEG=OFF \
  -DENABLE_TIFF=OFF -DENABLE_WEBP=OFF -DENABLE_OPENJPEG=OFF
ninja -C "$B/build-leptonica" -j "$JOBS" install

# --- Tesseract: library only, LSTM only, no threads ------------------------
cmake -S "$B/src/tesseract" -B "$B/build-tesseract" "${CMAKE_COMMON[@]}" \
  -DLeptonica_DIR="$B/prefix/lib/cmake/leptonica" \
  -DLEPT_TIFF_RESULT=1 \
  -DSW_BUILD=OFF -DOPENMP_BUILD=OFF -DGRAPHICS_DISABLED=ON -DDISABLED_LEGACY_ENGINE=ON \
  -DBUILD_TRAINING_TOOLS=OFF -DBUILD_TESTS=OFF -DENABLE_LTO=OFF -DFAST_FLOAT=ON \
  -DENABLE_NATIVE=OFF -DDISABLE_TIFF=ON -DDISABLE_ARCHIVE=ON -DDISABLE_CURL=ON \
  -DINSTALL_CONFIGS=OFF -DENABLE_UNITY_BUILD=OFF -DENABLE_PRECOMPILED_HEADERS=OFF \
  -DENABLE_CCACHE=OFF -DENABLE_NINJA_POOL=OFF
ninja -C "$B/build-tesseract" -j "$JOBS" libtesseract

# --- shim and link -------------------------------------------------------
TESS_LIB="$(find "$B/build-tesseract" -name 'libtesseract*.a' | sort | head -n 1)"
LEPT_LIB="$(find "$B/prefix/lib" -name 'libleptonica*.a' | sort | head -n 1)"
test -f "$TESS_LIB"
test -f "$LEPT_LIB"

mkdir -p "$B/build-shim"
cp -R /work/shim "$B/src/shim"
# shellcheck disable=SC2086
"$SDK/bin/clang++" --target=wasm32-wasip1 --sysroot="$SDK/share/wasi-sysroot" \
  $COMMON -std=c++17 -DNDEBUG \
  -I"$B/src/tesseract/include" -I"$B/build-tesseract/include" \
  -c "$B/src/shim/shim.cpp" -o "$B/build-shim/shim.o"

# shellcheck disable=SC2086
"$SDK/bin/clang++" --target=wasm32-wasip1 --sysroot="$SDK/share/wasi-sysroot" \
  $COMMON -mexec-model=reactor \
  "$B/build-shim/shim.o" "$TESS_LIB" "$LEPT_LIB" \
  -lwasi-emulated-signal -lwasi-emulated-process-clocks -lwasi-emulated-mman -lwasi-emulated-getpid \
  -Wl,--gc-sections -Wl,--strip-all -Wl,-z,stack-size=1048576 \
  -o /out/tesseract.wasm

cp /src/deu.traineddata /src/eng.traineddata /out/
chmod 0644 /out/*
(cd /out && sha256sum tesseract.wasm deu.traineddata eng.traineddata)
