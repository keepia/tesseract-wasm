# Measurements

Figures for `tesseract.wasm` with SHA-256
`8f7c639b3ddaecb446d150c0647837c5d8660635ea265f9d764e70d4ea03c5b0`
(wasi-sdk 35.0, `-O2`, SIMD on), measured with `make measure`
(`TestMeasure` in `measure_test.go`) under wazero v1.12.0, compiler backend.

**Machine:** Apple arm64 Mac, 10 cores, 16 GB, macOS, Go 1.27.5, shared with
other work. Production is Linux amd64 with 2 cores; these figures are only
indicative for it. Timings varied by up to about 2x between runs while the
machine was busy.

## Sizes

| File | Bytes |
|---|---|
| `tesseract.wasm` | 2,134,484 |
| `deu.traineddata` (tessdata_fast) | 1,525,436 |
| `eng.traineddata` (tessdata_fast) | 4,113,088 |

## Compile (wazero `CompileModule`, no compilation cache)

| | GOMAXPROCS=1 | GOMAXPROCS=2 |
|---|---|---|
| Compile time | 490 ms | 458 ms |
| Peak RSS of the test process, before → after compile | 6.5 → 71.3 MiB | 6.7 → 70.4 MiB |
| RSS after compile | 71.3 MiB | 70.4 MiB |

## Recognition

Pages are 2480 x 3508 pixels (A4 at 300 DPI), 8-bit gray, stride = width.
The text page has 45 lines of German and English text at 46 px (11 pt at
300 DPI), 296 words; all lines were recognised correctly. The noise page is
uniform random gray from a fixed seed (no text found). Each page runs in a
fresh instance; memory limit 1 GiB.

| | A4 text | A4 noise |
|---|---|---|
| Linear memory after `ocr_init` | 368 pages (23.0 MiB) | 368 pages (23.0 MiB) |
| Linear memory after the page | 735 pages (45.9 MiB) | 1559 pages (97.4 MiB) |
| `ocr_init` time | 40 ms | 40 ms |
| Seconds per page, GOMAXPROCS=1 | 16.2 s | 9.0 s |
| Seconds per page, GOMAXPROCS=2 | 16.2 s | 8.7 s |
| `keepia.progress` calls (incl. the start call) | 46 | 2 |
| Largest delay of a 10 ms ticker goroutine, GOMAXPROCS=1 | 40 ms | 30 ms |
| Largest delay of a 10 ms ticker goroutine, GOMAXPROCS=2 | 10 ms | 10 ms |

Process RSS while the noise page ran was 470–560 MiB. That figure includes
both rendered pages held by the test, the previous instance, and Go heap
slack from growing linear memory; it is not a per-instance figure. The
embedding app measures its own peak in its gate.

Linear memory never shrinks during an instance's life; a fresh instance per
document returns it.

## Worst case: pages with many tiny components

The A4 noise page is not the worst case. `TestMeasureWorstCase` runs
pathological 9 Mpx pages (3000 x 3000), GOMAXPROCS=1, each in a fresh
instance:

| Page | Linear memory after the page | Time |
|---|---|---|
| gray noise | 1607 pages (100.4 MiB) | 8.8 s |
| 3-px black/white checkerboard | 2137 pages (133.6 MiB) | 3.1 s |
| 2-px black/white checkerboard | 4118 pages (257.4 MiB) | 5.3 s |

A dithered or halftone scan resembles the checkerboards. Under a memory cap
below what the page needs the call traps: the 2-px page with a 192 MiB cap
ended with `wasm error: unreachable`, without a hang, and the host was not
affected. An embedder sizes the cap for its worst fixture or treats the trap
as "discard the instance". The second review of the first PR measured the
same three figures independently (100, 133 and 257 MiB) and saw the same
trap at 64, 48 and 32 MiB caps.

## Build options

| Variant | `tesseract.wasm` | A4 text, GOMAXPROCS=1 | A4 noise, GOMAXPROCS=1 |
|---|---|---|---|
| `-O2`, SIMD (shipped) | 2,134,484 B | 15.7–16.2 s | 8.4–9.0 s |
| `-O2`, no SIMD | 2,106,071 B | 66.3 s | 18.0 s |
| `-O3`, SIMD | 2,252,981 B | 33.6 s (run disturbed by load) | 18.2 s |

- **SIMD:** used (`-msimd128`, fixed-width SIMD is part of wazero's
  `CoreFeaturesV2`). It makes the text page about 4x faster: Tesseract's
  generic int8 matrix code auto-vectorises.
- **`-O3`:** larger and not faster in the run made; `-O2` stays.
- **C++ exceptions:** not needed. The build uses `-fno-exceptions` and the
  no-exceptions libc++; the one `throw` in libtesseract (an invalid dropout
  layer in a model) becomes `abort()`, which traps.
- **Threads:** none (no OpenMP, no `wasm32-wasip1-threads`); the module uses
  no atomics or shared memory.
- **wasm-opt:** not used.

## GOMAXPROCS

wazero does not preempt generated code asynchronously, but host calls
(`keepia.progress`, once per word) and memory growth give the Go scheduler a
chance to run. With GOMAXPROCS=1 the largest ticker delay was 40 ms, far
below the 5 s limit of the embedding app's plan, so no GOMAXPROCS raise is
indicated by these figures. The embedding app's gate repeats this on its own
target.
