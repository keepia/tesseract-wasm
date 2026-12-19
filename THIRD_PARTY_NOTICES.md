# Third-party notices

This repository's own code (build scripts, shim, Go package, tests) is under
the Apache License 2.0 (`LICENSE`).

The files distributed with it are:

| File | SHA-256 |
|---|---|
| `tesseract.wasm` | `8f7c639b3ddaecb446d150c0647837c5d8660635ea265f9d764e70d4ea03c5b0` |
| `deu.traineddata` | `19d219bbb6672c869d20a9636c6816a81eb9a71796cb93ebe0cb1530e2cdb22d` |
| `eng.traineddata` | `7d4322bd2a7749724879683fc3912cb542f19906c83bcc1a52132556427170b2` |

`tesseract.wasm` is built by `build/Dockerfile` from the pinned sources in
`SOURCES`. The list below names everything that is linked into it. It was
taken from the link map of the build (`wasm-ld -Map`): the shim, Tesseract,
Leptonica, and from the wasi-sdk 35.0 sysroot `crt1-reactor.o`, `libc.a`,
`libwasi-emulated-process-clocks.a`, `libc++.a`, `libc++abi.a` (the
no-exceptions variant) and `libclang_rt.builtins.a`. The exact licence texts
are in `licenses/`.

## Components in `tesseract.wasm`

| Component | Version | Licence (SPDX) | Source | Licence text |
|---|---|---|---|---|
| Tesseract OCR (`libtesseract`, LSTM engine only) | 5.5.5 | Apache-2.0 | https://github.com/tesseract-ocr/tesseract/tree/5.5.5 | `licenses/tesseract-LICENSE.txt` |
| Leptonica (`libleptonica`, no image codec libraries) | 1.87.0 | BSD-2-Clause (Leptonica licence) | https://github.com/DanBloomberg/leptonica/tree/1.87.0 | `licenses/leptonica-LICENSE.txt` |
| wasi-libc (the libc, incl. `crt1-reactor.o` and `libwasi-emulated-process-clocks`) | wasi-sdk 35.0, commit `1b72a152edb329d7b8400d03d5db85ede3dd13ac` | Apache-2.0 WITH LLVM-exception OR Apache-2.0 OR MIT | https://github.com/WebAssembly/wasi-libc/tree/1b72a152edb329d7b8400d03d5db85ede3dd13ac | `licenses/wasi-libc-LICENSE.txt`, `licenses/wasi-libc-LICENSE-APACHE-LLVM.txt`, `licenses/wasi-libc-LICENSE-APACHE.txt`, `licenses/wasi-libc-LICENSE-MIT.txt` |
| — wasi-libc portion: cloudlibc (22 files, listed in `licenses/wasi-libc-cloudlibc-FILES.txt`) | same | BSD-2-Clause | `libc-bottom-half/cloudlibc/` | `licenses/wasi-libc-cloudlibc-LICENSE.txt` |
| — wasi-libc portion: musl | same | MIT | `libc-top-half/musl/` | `licenses/wasi-libc-musl-COPYRIGHT.txt` |
| — musl files with their own notices (20 files: Sun Microsystems/FreeBSD msun math, Arm Limited math, `qsort.c`) | same | permissive notices ("freely granted, provided that this notice is preserved"); MIT | `libc-top-half/musl/src/math/`, `src/stdlib/qsort.c` | `licenses/wasi-libc-musl-file-notices.txt` (headers verbatim, with the file list) |
| — wasi-libc portion: dlmalloc 2.8.6 | same | CC0-1.0 | `dlmalloc/` | `licenses/dlmalloc-NOTICE.txt`, `licenses/CC0-1.0.txt` |
| libc++ | LLVM 23.1.6, commit `5b10d2d74929eae78912771222c9855af97496f4` | Apache-2.0 WITH LLVM-exception; legacy code also NCSA and MIT | https://github.com/llvm/llvm-project/tree/5b10d2d74929eae78912771222c9855af97496f4/libcxx | `licenses/llvm-libcxx-LICENSE.txt` |
| libc++abi | same | Apache-2.0 WITH LLVM-exception; legacy code also NCSA and MIT | …/libcxxabi | `licenses/llvm-libcxxabi-LICENSE.txt` |
| compiler-rt builtins (`libclang_rt.builtins`) | same | Apache-2.0 WITH LLVM-exception; legacy code also NCSA and MIT | …/compiler-rt | `licenses/llvm-compiler-rt-LICENSE.txt` |

Not linked (checked in the link map): wasi-libc's `fts/` (BSD-3-Clause) and
`emmalloc/`, musl's TRE regex code (BSD-2-Clause), Leptonica's `rbtree.c`
(CC0-derived), libunwind, and every external image library (libpng, libjpeg,
libtiff, giflib, libwebp, openjpeg, zlib). Leptonica's own readers and writers
for uncompressed formats (BMP, PNM, SPIX) and its PDF/PS writers are linked
because Tesseract references them; the shim never calls them (it passes raw
pixels to `TessBaseAPI::SetImage`). Leptonica's `bmf.c` is linked too and
carries its embedded bitmap font data from `src/bmfdata.h`: about 37 KB of
base64 glyph bitmaps, which `bmf.c` describes as renderings of the
Palatino-Roman typeface in nine sizes produced with GhostScript. The file is
under Leptonica's own licence header and upstream declares no other licence
for it. The shim never reaches `bmfCreate`.

The build patches two sources and adds stubs (see `build/build.sh` and
`build/wasi-compat.h`): the one `throw` in Tesseract's
`src/lstm/dropout.cpp` becomes `std::abort()`; `src/viewer/svutil.cpp`
(empty with `GRAPHICS_DISABLED`) is left out; Leptonica's calls to `mkstemp`
and `system` return -1.

## Language data

| File | Source | Licence (SPDX) | Licence text |
|---|---|---|---|
| `deu.traineddata`, `eng.traineddata` | https://github.com/tesseract-ocr/tessdata_fast at commit `87416418657359cb625c412a48b6e1d6d41c29bd` | Apache-2.0 | `licenses/tessdata_fast-LICENSE.txt` |

Neither Tesseract 5.5.5 nor tessdata_fast ships a `NOTICE` file.

## Build tools (not distributed, not linked)

wasi-sdk 35.0 (clang 23.1.6, wasm-ld), CMake 4.5.2, Ninja 1.13.2 and the
`debian:trixie-slim` base image run only inside the build container.
