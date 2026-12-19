// Package tesseract embeds a WebAssembly build of the Tesseract 5 OCR engine
// (LSTM only, no image codecs, no threads, no file system) and the German and
// English tessdata_fast language models.
//
// The package has no dependencies. It only hands out the bytes; the caller
// instantiates the module in a sandboxed WebAssembly runtime (for example
// wazero) with an empty file system configuration and no environment. The
// module's ABI is described in README.md.
//
// The embedded files are built by build/Dockerfile from the pinned sources
// in SOURCES; CI checks that a fresh build reproduces tesseract.wasm byte for
// byte.
package tesseract

import (
	_ "embed"
)

// Versions of the components compiled into tesseract.wasm and of the
// embedded language data.
const (
	TesseractVersion = "5.5.5"
	LeptonicaVersion = "1.87.0"
	WASISDKVersion   = "35.0"
	// TessdataFastCommit is the commit of github.com/tesseract-ocr/tessdata_fast
	// that deu.traineddata and eng.traineddata come from.
	TessdataFastCommit = "87416418657359cb625c412a48b6e1d6d41c29bd"
)

// ImportModuleHost is the module name of the single host function the module
// imports, keepia.progress(i32). See README.md.
const ImportModuleHost = "keepia"

//go:embed tesseract.wasm
var wasm []byte

//go:embed deu.traineddata
var deu []byte

//go:embed eng.traineddata
var eng []byte

// Wasm returns the WebAssembly module. The slice is shared: do not modify it.
func Wasm() []byte { return wasm }

// Deu returns the German tessdata_fast model. The slice is shared: do not
// modify it.
func Deu() []byte { return deu }

// Eng returns the English tessdata_fast model. The slice is shared: do not
// modify it.
func Eng() []byte { return eng }

// imports is the complete list of functions the module imports, as
// "module.name". A runtime must provide exactly these; the test
// TestImportsAllowList fails if the module imports anything else.
var imports = []string{
	"keepia.progress",
	"wasi_snapshot_preview1.clock_time_get",
	"wasi_snapshot_preview1.environ_get",
	"wasi_snapshot_preview1.environ_sizes_get",
	"wasi_snapshot_preview1.fd_close",
	"wasi_snapshot_preview1.fd_fdstat_get",
	"wasi_snapshot_preview1.fd_fdstat_set_flags",
	"wasi_snapshot_preview1.fd_filestat_get",
	"wasi_snapshot_preview1.fd_prestat_dir_name",
	"wasi_snapshot_preview1.fd_prestat_get",
	"wasi_snapshot_preview1.fd_read",
	"wasi_snapshot_preview1.fd_readdir",
	"wasi_snapshot_preview1.fd_seek",
	"wasi_snapshot_preview1.fd_write",
	"wasi_snapshot_preview1.path_create_directory",
	"wasi_snapshot_preview1.path_filestat_get",
	"wasi_snapshot_preview1.path_open",
	"wasi_snapshot_preview1.path_readlink",
	"wasi_snapshot_preview1.path_remove_directory",
	"wasi_snapshot_preview1.path_unlink_file",
	"wasi_snapshot_preview1.poll_oneoff",
	"wasi_snapshot_preview1.proc_exit",
}

// Imports returns the allow-list of the module's imports ("module.name"),
// sorted. It is a new slice on every call.
func Imports() []string {
	out := make([]string, len(imports))
	copy(out, imports)
	return out
}
