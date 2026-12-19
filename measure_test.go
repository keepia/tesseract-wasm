package tesseract_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	tesseract "github.com/keepia/tesseract-wasm"
)

// TestMeasure prints the figures of docs/measurements.md. It is skipped
// unless TESSERACT_WASM_MEASURE=1, and it asserts nothing: it uses wall
// clock time and a ticker, which the other tests never do.
//
//	TESSERACT_WASM_MEASURE=1 GOMAXPROCS=1 go test -run TestMeasure -v -count=1
func TestMeasure(t *testing.T) {
	if os.Getenv("TESSERACT_WASM_MEASURE") != "1" {
		t.Skip("set TESSERACT_WASM_MEASURE=1")
	}
	ctx := context.Background()
	t.Logf("GOOS/GOARCH %s/%s, NumCPU %d, GOMAXPROCS %d", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.GOMAXPROCS(0))
	t.Logf("tesseract.wasm %d bytes, deu.traineddata %d bytes, eng.traineddata %d bytes",
		len(tesseract.Wasm()), len(tesseract.Deu()), len(tesseract.Eng()))

	// Compile first, in a runtime without a cache, so the peak RSS of the
	// process is the compile's (plus the test binary's baseline).
	rssBase := currentRSS(t)
	maxBase := maxRSS()
	start := time.Now()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithCoreFeatures(api.CoreFeaturesV2))
	if _, err := rt.CompileModule(ctx, tesseract.Wasm()); err != nil {
		t.Fatal(err)
	}
	compileTime := time.Since(start)
	runtime.GC()
	t.Logf("compile: %v; peak RSS before %s, after %s; RSS before %s, after compile %s",
		compileTime.Round(time.Millisecond), mib(maxBase), mib(maxRSS()), mib(rssBase), mib(currentRSS(t)))
	_ = rt.Close(ctx)

	text := renderPage(t, 2480, 3508, 46, a4Lines())
	noise := noisePage(2480, 3508)
	for _, page := range []struct {
		name string
		img  []byte
	}{
		{"A4 text", text.Pix},
		{"A4 noise", noise.Pix},
	} {
		e := newEngine(ctx, t, defaultOptions())
		startInit := time.Now()
		e.init(ctx, t)
		initTime := time.Since(startInit)
		pagesInit := e.mod.Memory().Size() / 65536

		var calls int
		e.progress = func(context.Context, int32) { calls++ }
		stop := make(chan struct{})
		maxGap := make(chan time.Duration)
		go func() {
			tk := time.NewTicker(10 * time.Millisecond)
			defer tk.Stop()
			last := time.Now()
			var worst time.Duration
			for {
				select {
				case <-stop:
					maxGap <- worst
					return
				case now := <-tk.C:
					if d := now.Sub(last); d > worst {
						worst = d
					}
					last = now
				}
			}
		}()
		p := e.put(ctx, t, page.img)
		startRec := time.Now()
		out, code, err := e.recognizeRaw(ctx, t, p, 2480, 3508, 2480)
		recTime := time.Since(startRec)
		close(stop)
		gap := <-maxGap
		if err != nil || code != errOK {
			t.Fatalf("%s: err %v code %d", page.name, err, code)
		}
		t.Logf("%s: init %v, %d pages (%s) after init; recognize %v, %d pages (%s) after; %d progress calls; %d chars; largest ticker gap %v; process RSS %s",
			page.name, initTime.Round(time.Millisecond), pagesInit, mib(int64(pagesInit)*65536),
			recTime.Round(time.Millisecond), e.mod.Memory().Size()/65536, mib(int64(e.mod.Memory().Size())),
			calls, len(out), gap.Round(time.Millisecond), mib(currentRSS(t)))
		if page.name == "A4 text" {
			words := strings.Fields(out)
			t.Logf("A4 text: %d words recognised, first line %q", len(words), firstLine(out))
		}
		_ = e.rt.Close(ctx)
		debug.FreeOSMemory()
	}
}

func a4Lines() []string {
	base := []string{
		"Rechnungsbetrag: 1.234,56 EUR fällig am 15. Januar",
		"Prüfung der Unterlagen durch die Buchhaltung",
		"Please pay this invoice within fourteen days.",
		"Sehr geehrte Damen und Herren, anbei erhalten Sie",
		"the signed contract and the delivery note for March.",
		"Kundennummer 4711, Bestellnummer 0815-2026",
		"Mit freundlichen Grüßen, Ihre Verwaltung",
	}
	var out []string
	for i := 0; i < 45; i++ {
		out = append(out, base[i%len(base)])
	}
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// maxRSS is the peak resident set size of this process in bytes.
func maxRSS() int64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return -1
	}
	if runtime.GOOS == "darwin" {
		return int64(ru.Maxrss) // bytes
	}
	return int64(ru.Maxrss) * 1024 // KiB on Linux
}

// currentRSS asks ps for this process's resident set size, in bytes.
func currentRSS(t testing.TB) int64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Logf("ps: %v", err)
		return -1
	}
	kib, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return -1
	}
	return kib * 1024
}

func mib(b int64) string {
	return fmt.Sprintf("%.1f MiB", float64(b)/(1024*1024))
}
