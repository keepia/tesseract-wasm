package tesseract_test

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	tesseract "github.com/keepia/tesseract-wasm"
)

// Error codes of ocr_last_error (shim/shim.cpp).
const (
	errOK             = 0
	errNotInitialised = 1
	errBadArgument    = 2
	errTooLarge       = 3
	errOutOfBounds    = 4
	errInitFailed     = 6
	errAlreadyInit    = 8
)

// memoryLimitPages caps linear memory in the tests (64 KiB pages): 1 GiB.
const memoryLimitPages = 16384

var cache = sync.OnceValue(func() wazero.CompilationCache { return wazero.NewCompilationCache() })

// engine is one sandboxed module instance, set up the way the embedding app
// does it: empty FS config, no env, no args, memory limit, closed when the
// context ends.
type engine struct {
	rt  wazero.Runtime
	mod api.Module
	// progress runs inside the keepia.progress host import.
	progress func(ctx context.Context, step int32)
}

type engineOptions struct {
	closeOnContextDone bool
	fs                 wazero.FSConfig
	env                map[string]string
	memoryLimitPages   uint32 // 0: memoryLimitPages
}

func defaultOptions() engineOptions {
	return engineOptions{closeOnContextDone: true, fs: wazero.NewFSConfig()}
}

func newEngine(ctx context.Context, t testing.TB, o engineOptions) *engine {
	t.Helper()
	limit := uint32(memoryLimitPages)
	if o.memoryLimitPages != 0 {
		limit = o.memoryLimitPages
	}
	cfg := wazero.NewRuntimeConfigCompiler().
		WithCoreFeatures(api.CoreFeaturesV2).
		WithMemoryLimitPages(limit).
		WithCloseOnContextDone(o.closeOnContextDone).
		WithCompilationCache(cache())
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	e := &engine{rt: rt}
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	_, err := rt.NewHostModuleBuilder(tesseract.ImportModuleHost).
		NewFunctionBuilder().
		WithFunc(func(ctx context.Context, step int32) {
			if e.progress != nil {
				e.progress(ctx, step)
			}
		}).
		Export("progress").
		Instantiate(ctx)
	if err != nil {
		t.Fatalf("host module: %v", err)
	}
	compiled, err := rt.CompileModule(ctx, tesseract.Wasm())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	mc := wazero.NewModuleConfig().
		WithName("tesseract").
		WithStartFunctions("_initialize").
		WithFSConfig(o.fs)
	for k, v := range o.env {
		mc = mc.WithEnv(k, v)
	}
	mod, err := rt.InstantiateModule(ctx, compiled, mc)
	if err != nil {
		t.Fatalf("instantiate: %v", err)
	}
	e.mod = mod
	return e
}

func (e *engine) call(ctx context.Context, t testing.TB, name string, args ...uint64) uint64 {
	t.Helper()
	res, err := e.mod.ExportedFunction(name).Call(ctx, args...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res) == 0 {
		return 0
	}
	return res[0]
}

// put copies b into a fresh guest buffer and returns its address.
func (e *engine) put(ctx context.Context, t testing.TB, b []byte) uint32 {
	t.Helper()
	p := uint32(e.call(ctx, t, "ocr_alloc", uint64(len(b))))
	if p == 0 {
		t.Fatalf("ocr_alloc(%d) returned 0", len(b))
	}
	if !e.mod.Memory().Write(p, b) {
		t.Fatalf("write %d bytes at %#x out of range", len(b), p)
	}
	return p
}

func (e *engine) init(ctx context.Context, t testing.TB) {
	t.Helper()
	if rc := e.initWith(ctx, t, tesseract.Deu(), tesseract.Eng()); rc != 0 {
		t.Fatalf("ocr_init = %d, last error %d", rc, e.call(ctx, t, "ocr_last_error"))
	}
}

// initWith calls ocr_init with the given buffers (freed afterwards) and
// returns its result.
func (e *engine) initWith(ctx context.Context, t testing.TB, deuData, engData []byte) int32 {
	t.Helper()
	deu := e.put(ctx, t, deuData)
	eng := e.put(ctx, t, engData)
	rc := int32(e.call(ctx, t, "ocr_init", uint64(deu), uint64(len(deuData)), uint64(eng), uint64(len(engData))))
	e.call(ctx, t, "ocr_free", uint64(deu))
	e.call(ctx, t, "ocr_free", uint64(eng))
	return rc
}

// recognize runs ocr_recognize on a gray image and returns the text, or the
// error code when the shim reports one. err is the call's error (a trap or a
// closed module).
func (e *engine) recognize(ctx context.Context, t testing.TB, g *image.Gray) (text string, code int32, err error) {
	t.Helper()
	w, h := g.Rect.Dx(), g.Rect.Dy()
	p := e.put(ctx, t, g.Pix)
	defer func() {
		if err == nil {
			e.call(ctx, t, "ocr_free", uint64(p))
		}
	}()
	return e.recognizeRaw(ctx, t, p, int32(w), int32(h), int32(g.Stride))
}

func (e *engine) recognizeRaw(ctx context.Context, t testing.TB, p uint32, w, h, stride int32) (string, int32, error) {
	t.Helper()
	res, err := e.mod.ExportedFunction("ocr_recognize").Call(ctx, uint64(p), api.EncodeI32(w), api.EncodeI32(h), api.EncodeI32(stride))
	if err != nil {
		return "", 0, err
	}
	out := uint32(res[0])
	if out == 0 {
		return "", int32(e.call(ctx, t, "ocr_last_error")), nil
	}
	n := uint32(e.call(ctx, t, "ocr_result_len"))
	b, ok := e.mod.Memory().Read(out, n+1)
	if !ok {
		t.Fatalf("result %#x+%d out of range", out, n)
	}
	if b[n] != 0 {
		t.Fatalf("result not NUL-terminated")
	}
	text := string(b[:n])
	e.call(ctx, t, "ocr_free", uint64(out))
	return text, errOK, nil
}

var faceOnce = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(goregular.TTF) })

// renderPage draws lines of black text on a white gray page. sizePx is the
// font size in pixels (46 px is 11 pt at 300 DPI).
func renderPage(t testing.TB, w, h int, sizePx float64, lines []string) *image.Gray {
	t.Helper()
	f, err := faceOnce()
	if err != nil {
		t.Fatalf("parse font: %v", err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: sizePx, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		t.Fatalf("face: %v", err)
	}
	defer face.Close()
	g := image.NewGray(image.Rect(0, 0, w, h))
	draw.Draw(g, g.Rect, image.White, image.Point{}, draw.Src)
	d := &font.Drawer{Dst: g, Src: image.Black, Face: face}
	lineHeight := int(sizePx * 1.6)
	y := int(sizePx * 3)
	for _, line := range lines {
		if y+lineHeight > h {
			break
		}
		d.Dot = fixed.P(int(sizePx*3), y)
		d.DrawString(line)
		y += lineHeight
	}
	return g
}

// noisePage is uniform random gray noise from a fixed seed.
func noisePage(w, h int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range g.Pix {
		g.Pix[i] = uint8(r.Uint32())
	}
	return g
}

var sampleLines = []string{
	"Rechnungsbetrag: 1.234,56 EUR",
	"Prüfung der Unterlagen bis Freitag",
	"Please pay this invoice within 14 days.",
	"Registered Trademark™ of Example Ltd.",
}

func TestRecognizeGermanAndEnglish(t *testing.T) {
	ctx := context.Background()
	e := newEngine(ctx, t, defaultOptions())
	e.init(ctx, t)
	g := renderPage(t, 1700, 700, 46, sampleLines)
	text, code, err := e.recognize(ctx, t, g)
	if err != nil || code != errOK {
		t.Fatalf("recognize: err %v, code %d", err, code)
	}
	// "™" is the English-only signal: the deu model alone reads it as a
	// quote, so the test fails when eng is not really loaded.
	for _, want := range []string{"Rechnungsbetrag", "Prüfung", "invoice", "Trademark™"} {
		if !strings.Contains(text, want) {
			t.Errorf("text does not contain %q:\n%s", want, text)
		}
	}
}

// TestInitReturnsErrorCodes covers ocr_init's error paths on one instance:
// bad arguments give code 2 and leave the instance uninitialised, broken
// language data gives 6 (Tesseract itself only warns when the second
// language fails to load), a second ocr_init gives 8, and the instance still
// recognises afterwards.
func TestInitReturnsErrorCodes(t *testing.T) {
	ctx := context.Background()
	e := newEngine(ctx, t, defaultOptions())
	deuData, engData := tesseract.Deu(), tesseract.Eng()
	deu := e.put(ctx, t, deuData)
	eng := e.put(ctx, t, engData)
	junkData := make([]byte, 4096)
	for i := range junkData {
		junkData[i] = byte(i * 7)
	}
	junk := e.put(ctx, t, junkData)
	memSize := e.mod.Memory().Size()
	deuLen, engLen, junkLen := uint32(len(deuData)), uint32(len(engData)), uint32(len(junkData))

	cases := []struct {
		name                     string
		deu, deuLen, eng, engLen uint32
		want                     int32
	}{
		{"null deu", 0, deuLen, eng, engLen, errBadArgument},
		{"null eng", deu, deuLen, 0, engLen, errBadArgument},
		{"zero deu length", deu, 0, eng, engLen, errBadArgument},
		{"zero eng length", deu, deuLen, eng, 0, errBadArgument},
		{"deu past end of memory", memSize - 8, 100, eng, engLen, errBadArgument},
		{"eng past end of memory", deu, deuLen, eng, memSize, errBadArgument},
		{"deu length above int32", deu, 1 << 31, eng, engLen, errBadArgument},
		{"broken eng", deu, deuLen, junk, junkLen, errInitFailed},
		{"broken deu", junk, junkLen, eng, engLen, errInitFailed},
		{"valid", deu, deuLen, eng, engLen, errOK},
		{"second init", deu, deuLen, eng, engLen, errAlreadyInit},
	}
	for _, c := range cases {
		res, err := e.mod.ExportedFunction("ocr_init").Call(ctx, uint64(c.deu), uint64(c.deuLen), uint64(c.eng), uint64(c.engLen))
		if err != nil {
			t.Fatalf("%s: call failed (trap?): %v", c.name, err)
		}
		if rc := int32(res[0]); rc != c.want {
			t.Errorf("%s: ocr_init = %d, want %d", c.name, rc, c.want)
		}
		if last := int32(e.call(ctx, t, "ocr_last_error")); last != c.want {
			t.Errorf("%s: ocr_last_error = %d, want %d", c.name, last, c.want)
		}
	}

	g := renderPage(t, 1700, 300, 46, sampleLines[:1])
	text, code, err := e.recognize(ctx, t, g)
	if err != nil || code != errOK || !strings.Contains(text, "Rechnungsbetrag") {
		t.Fatalf("after the error cases: err %v, code %d, text %q", err, code, text)
	}
}

func TestProgressCalledAtStartAndFromMonitor(t *testing.T) {
	ctx := context.Background()
	e := newEngine(ctx, t, defaultOptions())
	e.init(ctx, t)
	var steps []int32
	e.progress = func(_ context.Context, step int32) { steps = append(steps, step) }
	g := renderPage(t, 1700, 700, 46, sampleLines)
	if _, code, err := e.recognize(ctx, t, g); err != nil || code != errOK {
		t.Fatalf("recognize: err %v, code %d", err, code)
	}
	if len(steps) < 2 || steps[0] != -1 {
		t.Fatalf("progress steps = %v, want -1 first and monitor calls after it", steps)
	}
	if slices.Contains(steps[1:], -1) {
		t.Errorf("start marker -1 seen more than once: %v", steps)
	}
	for _, s := range steps[1:] {
		if s < 0 || s > 100 {
			t.Errorf("monitor step %d outside 0..100", s)
		}
	}
}

func TestProbeSandbox(t *testing.T) {
	ctx := context.Background()
	hostFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(hostFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	probe := func(e *engine, mode int32, path string) int32 {
		if path != "" {
			buf := uint32(e.call(ctx, t, "ocr_probe_buf"))
			if !e.mod.Memory().Write(buf, append([]byte(path), 0)) {
				t.Fatal("probe buffer out of range")
			}
		}
		return int32(e.call(ctx, t, "ocr_probe", api.EncodeI32(mode)))
	}

	e := newEngine(ctx, t, defaultOptions())
	if got := probe(e, 0, ""); got != 0 {
		t.Errorf("ocr_probe(0) open(\"/\") = %d, want 0", got)
	}
	if got := probe(e, 1, hostFile); got != 0 {
		t.Errorf("ocr_probe(1) open(%q) = %d, want 0", hostFile, got)
	}
	if got := probe(e, 2, ""); got != 0 {
		t.Errorf("ocr_probe(2) environment entries = %d, want 0", got)
	}

	// Positive control: the same probes see a mounted directory and an
	// environment entry, so a zero above means "sandboxed", not "broken".
	open := defaultOptions()
	open.fs = wazero.NewFSConfig().WithDirMount(filepath.Dir(hostFile), "/")
	open.env = map[string]string{"KEEPIA_PROBE": "1"}
	c := newEngine(ctx, t, open)
	if got := probe(c, 0, ""); got != 1 {
		t.Errorf("control: ocr_probe(0) with / mounted = %d, want 1", got)
	}
	if got := probe(c, 1, "/secret.txt"); got != 1 {
		t.Errorf("control: ocr_probe(1) of a mounted file = %d, want 1", got)
	}
	if got := probe(c, 2, ""); got != 1 {
		t.Errorf("control: ocr_probe(2) with one env entry = %d, want 1", got)
	}
}

func TestImportsAllowList(t *testing.T) {
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithCompilationCache(cache()))
	defer rt.Close(ctx)
	compiled, err := rt.CompileModule(ctx, tesseract.Wasm())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range compiled.ImportedFunctions() {
		mod, name, _ := f.Import()
		got = append(got, mod+"."+name)
	}
	slices.Sort(got)
	allow := tesseract.Imports()
	if !slices.IsSorted(allow) {
		t.Errorf("Imports() is not sorted: %v", allow)
	}
	for _, g := range got {
		if !slices.Contains(allow, g) {
			t.Errorf("module imports %s, which is not in the allow-list", g)
		}
	}
	for _, a := range allow {
		if !slices.Contains(got, a) {
			t.Errorf("allow-list has %s, which the module does not import (remove it)", a)
		}
	}
	if n := len(compiled.ImportedMemories()); n != 0 {
		t.Errorf("module imports %d memories, want 0", n)
	}
}

// TestCompilesWithCoreFeaturesV2Only shows that the module uses no wasm
// feature outside wazero's CoreFeaturesV2 (no threads/atomics, no exception
// handling, no tail calls, no relaxed SIMD: those are experimental flags).
func TestCompilesWithCoreFeaturesV2Only(t *testing.T) {
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithCoreFeatures(api.CoreFeaturesV2))
	defer rt.Close(ctx)
	if _, err := rt.CompileModule(ctx, tesseract.Wasm()); err != nil {
		t.Fatalf("module needs features outside CoreFeaturesV2: %v", err)
	}
}

func TestHostileInputReturnsError(t *testing.T) {
	ctx := context.Background()
	e := newEngine(ctx, t, defaultOptions())

	// Before ocr_init.
	small := e.put(ctx, t, make([]byte, 16))
	if _, code, err := e.recognizeRaw(ctx, t, small, 4, 4, 4); err != nil || code != errNotInitialised {
		t.Fatalf("before init: err %v, code %d, want code %d", err, code, errNotInitialised)
	}
	e.init(ctx, t)

	memSize := int64(e.mod.Memory().Size())
	cases := []struct {
		name         string
		p            uint32
		w, h, stride int32
		want         int32
	}{
		{"zero width", small, 0, 4, 4, errBadArgument},
		{"zero height", small, 4, 0, 4, errBadArgument},
		{"negative width", small, -4, 4, 4, errBadArgument},
		{"negative height", small, 4, -1, 4, errBadArgument},
		{"stride below width", small, 4, 4, 3, errBadArgument},
		{"zero stride", small, 4, 4, 0, errBadArgument},
		{"null pixels", 0, 4, 4, 4, errBadArgument},
		{"w*h overflows 32 bits", small, 65536, 65536, 65536, errTooLarge},
		{"w*h overflows int32", small, 46341, 46341, 46341, errTooLarge},
		{"max int32 sides", small, 1<<31 - 1, 1<<31 - 1, 1<<31 - 1, errTooLarge},
		{"area above cap", small, 16384, 8192, 16384, errTooLarge},
		{"buffer past end of memory", uint32(memSize - 8), 4, 4, 4, errOutOfBounds},
		{"stride*h past end of memory", small, 1000, 30000, 30000, errOutOfBounds},
	}
	for _, c := range cases {
		_, code, err := e.recognizeRaw(ctx, t, c.p, c.w, c.h, c.stride)
		if err != nil {
			t.Fatalf("%s: call failed (trap?): %v", c.name, err)
		}
		if code != c.want {
			t.Errorf("%s: code %d, want %d", c.name, code, c.want)
		}
	}

	// The instance still works after the rejected calls.
	g := renderPage(t, 1700, 300, 46, sampleLines[:1])
	text, code, err := e.recognize(ctx, t, g)
	if err != nil || code != errOK || !strings.Contains(text, "Rechnungsbetrag") {
		t.Fatalf("after hostile input: err %v, code %d, text %q", err, code, text)
	}
}

// TestCancelDuringRecognition cancels the context from inside the progress
// hook at the start of a noise page. The call must end with the module
// closed (context canceled) and Tesseract must not report any further
// progress. There are no timers: if the cancellation does not work, the
// call runs to the end and the test fails on its result.
func TestCancelDuringRecognition(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newEngine(ctx, t, defaultOptions())
	e.init(ctx, t)

	var calls, afterCancel int
	e.progress = func(_ context.Context, step int32) {
		calls++
		if calls == 1 {
			cancel()
			return
		}
		afterCancel++
	}
	g := noisePage(2480, 3508)
	p := e.put(ctx, t, g.Pix)
	_, code, err := e.recognizeRaw(ctx, t, p, 2480, 3508, 2480)
	if err == nil {
		t.Fatalf("recognize finished (code %d) although the context was canceled", code)
	}
	var exit *sys.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != sys.ExitCodeContextCanceled {
		t.Fatalf("err = %v, want exit code %d (context canceled)", err, sys.ExitCodeContextCanceled)
	}
	if afterCancel != 0 {
		t.Errorf("%d progress calls after cancel, want 0", afterCancel)
	}
	if !e.mod.IsClosed() {
		t.Errorf("module not closed after cancel")
	}
}
