# Reproducible build of tesseract.wasm.
#
# Every input is pinned: the base image by digest, every download by
# SHA-256 (ADD --checksum fails the build on any mismatch). The pins are
# also listed in SOURCES at the repository root; keep both in step.
#
# Use scripts/build.sh (or `make wasm`) instead of calling this directly.
# The output stage writes tesseract.wasm, deu.traineddata and
# eng.traineddata to the --output directory.

# debian:trixie-slim (multi-arch index), 2026-12-18
FROM debian:trixie-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747 AS base

# Host tools differ by build host architecture. The output does not: the
# wasm is a cross-compile and the CI checks amd64 against the committed file.

FROM base AS tools-amd64
ADD --checksum=sha256:92848e3c1e3ba924d88489232ab916af7e7ff143ae9dd5f0e437ee0ba4e88d72 \
    https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-35/wasi-sdk-35.0-x86_64-linux.tar.gz /dl/wasi-sdk.tar.gz
ADD --checksum=sha256:0a00a79ae6bf9f829d9b88a9b1a770db7a5d6fc188cc18cdec698916ec9c257a \
    https://github.com/Kitware/CMake/releases/download/v4.5.2/cmake-4.5.2-linux-x86_64.tar.gz /dl/cmake.tar.gz
ADD --checksum=sha256:5749cbc4e668273514150a80e387a957f933c6ed3f5f11e03fb30955e2bbead6 \
    https://github.com/ninja-build/ninja/releases/download/v1.13.2/ninja-linux.zip /dl/ninja.zip

FROM base AS tools-arm64
ADD --checksum=sha256:9f80f1cf1a9fcbcd205a9ac1f0a73b3e979b1f21a91838969429a4fd6401c76d \
    https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-35/wasi-sdk-35.0-arm64-linux.tar.gz /dl/wasi-sdk.tar.gz
ADD --checksum=sha256:293b43e1be5c99147cdbe5eac3b217991df9da70657f45f04bf017d809faf553 \
    https://github.com/Kitware/CMake/releases/download/v4.5.2/cmake-4.5.2-linux-aarch64.tar.gz /dl/cmake.tar.gz
ADD --checksum=sha256:fd2cacc8050a7f12a16a2e48f9e06fca5c14fc4c2bee2babb67b58be17a607fc \
    https://github.com/ninja-build/ninja/releases/download/v1.13.2/ninja-linux-aarch64.zip /dl/ninja.zip

FROM tools-${TARGETARCH} AS tools
RUN mkdir -p /opt/wasi-sdk /opt/cmake /opt/ninja \
 && tar -xzf /dl/wasi-sdk.tar.gz -C /opt/wasi-sdk --strip-components=1 \
 && tar -xzf /dl/cmake.tar.gz -C /opt/cmake --strip-components=1 \
 && cd /opt/ninja && /opt/cmake/bin/cmake -E tar xf /dl/ninja.zip \
 && chmod 0755 /opt/ninja/ninja \
 && rm -rf /dl
ENV PATH=/opt/cmake/bin:/opt/ninja:/opt/wasi-sdk/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

FROM tools AS sources
# Tesseract 5.5.5 (GitHub tag archive)
ADD --checksum=sha256:b02cf6f37cfc95be5bf7e4b2d39e51997b1ac41f7beb4e2bd16777bb67561c79 \
    https://github.com/tesseract-ocr/tesseract/archive/refs/tags/5.5.5.tar.gz /src/tesseract.tar.gz
# Leptonica 1.87.0 (release asset)
ADD --checksum=sha256:c73363397f96eb1295602bf44d708a994ad42046c791bf03ea0505d829bdb6a7 \
    https://github.com/DanBloomberg/leptonica/releases/download/1.87.0/leptonica-1.87.0.tar.gz /src/leptonica.tar.gz
# tessdata_fast at commit 87416418657359cb625c412a48b6e1d6d41c29bd
ADD --checksum=sha256:19d219bbb6672c869d20a9636c6816a81eb9a71796cb93ebe0cb1530e2cdb22d \
    https://raw.githubusercontent.com/tesseract-ocr/tessdata_fast/87416418657359cb625c412a48b6e1d6d41c29bd/deu.traineddata /src/deu.traineddata
ADD --checksum=sha256:7d4322bd2a7749724879683fc3912cb542f19906c83bcc1a52132556427170b2 \
    https://raw.githubusercontent.com/tesseract-ocr/tessdata_fast/87416418657359cb625c412a48b6e1d6d41c29bd/eng.traineddata /src/eng.traineddata

FROM sources AS build
COPY build/ /work/build/
COPY shim/ /work/shim/
RUN bash /work/build/build.sh

FROM scratch AS out
COPY --from=build /out/ /
