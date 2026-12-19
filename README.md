# tesseract-wasm

The [Tesseract](https://github.com/tesseract-ocr/tesseract) 5 OCR engine
compiled to WebAssembly (WASI preview 1), with the German and English
[tessdata_fast](https://github.com/tesseract-ocr/tessdata_fast) models,
embedded in a Go package.

- LSTM engine only, single threaded, no C++ exceptions.
- No image decoders: the module takes raw 8-bit gray pixels. The caller
  renders or decodes the page outside (for example with PDFium).
- No file system access: the language models come from memory.
- Reproducible: `build/Dockerfile` builds `tesseract.wasm` from pinned
  sources (`SOURCES`), and CI checks that a fresh build is byte-identical to
  the committed file.

The Go package has no dependencies. It hands out the bytes; you run the
module in a WebAssembly runtime such as [wazero](https://wazero.io).

| | |
|---|---|
| Tesseract | 5.5.5 |
| Leptonica | 1.87.0 |
| wasi-sdk | 35.0 (clang 23.1.6) |
| tessdata_fast | commit `87416418657359cb625c412a48b6e1d6d41c29bd` |
| `tesseract.wasm` | 2,134,484 bytes |
| `deu.traineddata` / `eng.traineddata` | 1,525,436 / 4,113,088 bytes |

Figures (compile time, memory, seconds per page): `docs/measurements.md`.

## Use from Go

```go
import (
	"github.com/keepia/tesseract-wasm"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

cfg := wazero.NewRuntimeConfigCompiler().
	WithCloseOnContextDone(true).     // ctx cancel/deadline stops the module
	WithMemoryLimitPages(16384)       // 1 GiB cap on linear memory
rt := wazero.NewRuntimeWithConfig(ctx, cfg)
defer rt.Close(ctx)
wasi_snapshot_preview1.MustInstantiate(ctx, rt)
rt.NewHostModuleBuilder(tesseract.ImportModuleHost).
	NewFunctionBuilder().
	WithFunc(func(ctx context.Context, step int32) { /* progress / cancel point */ }).
	Export("progress").
	Instantiate(ctx)

compiled, _ := rt.CompileModule(ctx, tesseract.Wasm())
mod, _ := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().
	WithStartFunctions("_initialize"). // reactor module: no _start
	WithFSConfig(wazero.NewFSConfig())) // empty: no preopened directories
	// no WithEnv, no WithArgs; stdout/stderr are discarded by default
```

Then copy `tesseract.Deu()` and `tesseract.Eng()` into guest memory
(`ocr_alloc` + `Memory().Write`), call `ocr_init`, and call `ocr_recognize`
for each page. `tesseract_test.go` is a complete, runnable example.

Use a fresh instance per document: linear memory never shrinks, and a
cancelled or trapped instance is closed.

## ABI

All exports are plain C functions; pointers are 32-bit guest addresses.

| Export | Signature | Meaning |
|---|---|---|
| `_initialize` | `() -> ()` | WASI reactor initialisation; call once (wazero: `WithStartFunctions("_initialize")`). |
| `ocr_alloc` | `(n u32) -> ptr` | `malloc(n)` (n = 0 allocates 1 byte); 0 if out of memory. |
| `ocr_free` | `(ptr) -> ()` | `free`. Takes only pointers returned by `ocr_alloc` or `ocr_recognize`, each exactly once. It does not validate: a double free or any other pointer leaves the heap undefined. |
| `ocr_init` | `(deu_ptr, deu_len, eng_ptr, eng_len u32) -> i32` | Loads `deu+eng` (LSTM only) from the two buffers. 0 = ok, otherwise an error code (also in `ocr_last_error`). Both buffers are copied; free them afterwards. Can be called once per instance. Fails unless the two buffers load as languages named `deu` and `eng` (the check is by name, not by content: swapped buffers are not detected). |
| `ocr_recognize` | `(pixels ptr, w, h, stride i32) -> ptr` | Recognises one 8-bit gray page (one byte per pixel, rows `stride` bytes apart, `stride >= w`). Returns a NUL-terminated UTF-8 string allocated with `malloc`, or 0 on error (see `ocr_last_error`). |
| `ocr_result_len` | `() -> u32` | Length in bytes, without the NUL, of the last result of `ocr_recognize` (0 after an error). A global of the last call: read it before the next call (single-threaded, one call at a time). |
| `ocr_last_error` | `() -> i32` | Error code of the last `ocr_init` / `ocr_recognize`. |
| `ocr_probe` | `(mode i32) -> i32` | Sandbox self-test for the embedding app's tests: mode 0 opens `/` and returns 1 on success; mode 1 opens the NUL-terminated path the host wrote into `ocr_probe_buf()` and returns 1 on success; mode 2 returns the number of environment entries. Other modes: -1. Under an empty FS config and no environment all three return 0. |
| `ocr_probe_buf` | `() -> ptr` | Address of the 4096-byte path buffer for `ocr_probe(1)`. |

Contract for the host:

- One call at a time. Do not call any export from inside the
  `keepia.progress` import: the module is not reentrant, and the outer call
  then traps.
- After any error returned by a `Call` (a trap, a closed module, a context
  error), discard the instance and do not call it again. The runtime does not
  close a trapped module by itself, and its heap may be inconsistent: after a
  trap at the memory cap, for example, the next `ocr_alloc` returns 0.
  An error code from `ocr_last_error` (with a normal return) is not such an
  error; the instance stays usable.

Import: `keepia.progress(step i32)`. Called with -1 once when each
`ocr_recognize` starts, before any recognition work, and then from
Tesseract's progress monitor once per word with Tesseract's percentage
(0..100). Layout analysis does not report progress. The host may use it as a
cancellation point: cancelling the context inside the call (with
`WithCloseOnContextDone`) closes the module when the call returns, and
`ocr_recognize` fails with `sys.ExitError` code `ExitCodeContextCanceled`.

Error codes:

| Code | Name | When |
|---|---|---|
| 0 | OK | |
| 1 | NOT_INITIALISED | `ocr_recognize` before a successful `ocr_init` |
| 2 | BAD_ARGUMENT | zero/negative size or stride, `stride < w`, null pointer; for `ocr_init` an empty language buffer or one outside linear memory |
| 3 | TOO_LARGE | `w`, `h` or `stride` above 32768, or `w*h` above 64 Mpx |
| 4 | OUT_OF_BOUNDS | the pixel buffer (`stride*(h-1)+w` bytes) does not lie in linear memory |
| 5 | NO_MEMORY | an allocation failed |
| 6 | INIT_FAILED | Tesseract could not load both languages |
| 7 | RECOGNITION | Tesseract's `Recognize` or `GetUTF8Text` failed |
| 8 | ALREADY_INITIALISED | second `ocr_init` |

### Tesseract parameters

- Page segmentation `PSM_AUTO` (full pages with columns, no OSD).
- `invert_threshold = 0`: low-confidence lines are not retried on an inverted
  image. White-on-black text is rare in scanned documents, and the retry
  doubles the work on noise.
- Resolution is not set: Tesseract estimates it from the text size, so any
  rendering DPI works (300 DPI recommended; 46 px glyphs for 11 pt).
- Everything else is Tesseract's default for `OEM_LSTM_ONLY` (the models'
  word lists are used).

### Limits

- Input: 8-bit gray only; `w`, `h`, `stride` ≤ 32768, `w*h` ≤ 64 Mpx. The
  embedding app should clamp pages to its own, smaller pixel cap.
- Memory: about 23 MiB after `ocr_init` and 46 MiB after an A4 text page at
  300 DPI. Pages with many tiny connected components need far more: at 9 Mpx
  (3000 x 3000), linear memory after the page was 100 MiB for gray noise,
  134 MiB for a 3-px checkerboard and 257 MiB for a 2-px checkerboard
  (dithered or halftone scans look like that); see `docs/measurements.md`.
  Set a memory limit in the runtime. Below what a page needs, the call traps
  (`wasm error: unreachable`; measured with the 2-px page at a 192 MiB cap):
  contained in the sandbox, no hang, the host is untouched. Size the cap for
  the worst page you must read, or treat the trap as "discard the instance"
  and go on with a fresh one.
- Speed: about 16 s per dense A4 page at 300 DPI on one core of an arm64 Mac
  (indicative).

## Imports allow-list

`tesseract.Imports()` lists every function the module imports;
`TestImportsAllowList` fails if the module imports anything else. Besides
`keepia.progress` they are WASI preview 1 functions that wasi-libc, libc++
and Leptonica reference:

| Import | Why it is linked |
|---|---|
| `fd_write`, `fd_seek`, `fd_close`, `fd_fdstat_get`, `fd_fdstat_set_flags`, `fd_filestat_get`, `fd_read` | stdio (Tesseract's diagnostics go to stderr, which the host discards) and file I/O in libc |
| `fd_prestat_get`, `fd_prestat_dir_name` | wasi-libc's preopen discovery at start (finds none) |
| `path_open`, `path_filestat_get`, `path_readlink`, `path_create_directory`, `path_remove_directory`, `path_unlink_file`, `fd_readdir` | `fopen`/`open` in Tesseract and Leptonica (debug and file paths the shim never uses), libc++ `std::filesystem` (Tesseract checks `TESSDATA_PREFIX`), Leptonica's directory helpers, and `ocr_probe` |
| `environ_get`, `environ_sizes_get` | `getenv` and `ocr_probe(2)` |
| `clock_time_get` | `clock()`/`time()` |
| `poll_oneoff` | `nanosleep` in libc++ |
| `proc_exit` | `exit`/`abort` |

With an empty FS config there are no preopened directories, so every
`path_*` call fails: WASI preview 1 has no ambient file system and no
sockets.

## Security notes

- The pixels are untrusted input. `ocr_recognize` validates sizes, stride,
  overflow and bounds and returns an error code instead of reading outside
  the buffer; anything that still goes wrong inside Tesseract traps in the
  sandbox (wasm bounds checks) rather than corrupting the host.
- Run the module only in a sandboxed runtime: empty FS config (no
  directory mounts), no environment variables, no arguments, a memory limit,
  and `WithCloseOnContextDone(true)` with a deadline. `ocr_probe` lets the
  embedding app's tests verify that.
- One instance per document; do not reuse an instance after a trap, a
  cancelled call or any other error from a `Call`.
- The module contains no image codecs (no libpng, libjpeg, libtiff, giflib,
  libwebp, openjpeg, zlib). Leptonica's own BMP/PNM/SPIX readers and PDF/PS
  writers are linked because Tesseract references them, but the shim only
  passes raw pixels to `SetImage` and never reads a file or an encoded image.

## Reproduce the build

Requirements: Docker with BuildKit (Docker 23 or later).

```sh
make wasm     # scripts/build.sh out && copy the results into the package
make verify   # rebuild without cache and cmp against the committed files
```

`scripts/build.sh [OUTDIR]` runs `docker build` on `build/Dockerfile`
(default platform `linux/amd64`; `PLATFORM=linux/arm64` gives the same bytes)
and prints the SHA-256 of the results. The Dockerfile pins the base image by
digest and checks every download with `ADD --checksum`; `SOURCES` lists the
same pins. `build/build.sh` runs inside the container with fixed paths,
`SOURCE_DATE_EPOCH`, `-ffile-prefix-map`, `LC_ALL=C`/`TZ=UTC`, and a single
explicit link step, so parallel compilation does not change the output.

The Tesseract source is GitHub's tag archive
(`archive/refs/tags/5.5.5.tar.gz`), because Tesseract publishes no release
tarball. Its SHA-256 is pinned and checked, but GitHub does not formally
guarantee that tag archives stay byte-identical. If GitHub ever regenerates
it, the build fails at the checksum rather than building something else.

To update a component, change the URL and checksum in both
`build/Dockerfile` and `SOURCES`, rebuild with `make wasm`, run the tests,
update `THIRD_PARTY_NOTICES.md`, `docs/measurements.md` and the version
constants in `tesseract.go`, and check the link map for new components.

## Licences

This repository is under the Apache License 2.0 (`LICENSE`). Everything
compiled into `tesseract.wasm`, and the language data, is listed with
version, SPDX identifier and source in `THIRD_PARTY_NOTICES.md`; the exact
licence texts are in `licenses/`: Tesseract and tessdata_fast (Apache-2.0),
Leptonica (BSD-2-Clause style), wasi-libc (Apache-2.0 WITH LLVM-exception /
Apache-2.0 / MIT, with cloudlibc under BSD-2-Clause, musl under MIT plus
per-file Sun/FreeBSD/Arm notices, dlmalloc under CC0-1.0), and libc++,
libc++abi and compiler-rt (Apache-2.0 WITH LLVM-exception, legacy NCSA/MIT).
The list was made from the build's link map; repeat that check when a pin
changes.
