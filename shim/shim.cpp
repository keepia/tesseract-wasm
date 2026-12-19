// Shim between the embedding host and Tesseract. Plain C exports, 32-bit
// pointers (wasm32). See README.md, section "ABI", for the contract.
//
// The module is single threaded and has no file system: both traineddata
// files come from guest memory that the host fills through ocr_alloc.

#include <cerrno>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <new>
#include <string>
#include <vector>

#include <fcntl.h>
#include <unistd.h>

#include <tesseract/baseapi.h>
#include <tesseract/ocrclass.h>

#define OCR_EXPORT(name) extern "C" __attribute__((export_name(#name), used, visibility("default")))

// Host import: called once when each ocr_recognize starts (value -1) and
// then from Tesseract's progress monitor once per word (value 0..100, the
// percentage Tesseract reports). The host uses it as a test hook and as a
// cancellation point (it may close the module from inside the call).
extern "C" __attribute__((import_module("keepia"), import_name("progress"))) void
keepia_progress(int32_t page_or_step);

extern "C" char **environ;

namespace {

// Error codes returned by ocr_last_error(). Stable: the host maps them.
enum : int32_t {
  OCR_OK = 0,
  OCR_ERR_NOT_INITIALISED = 1, // ocr_recognize before a successful ocr_init
  OCR_ERR_BAD_ARGUMENT = 2,    // zero/negative size, stride < width, null pointer
  OCR_ERR_TOO_LARGE = 3,       // width, height or width*height above the caps, or overflow
  OCR_ERR_OUT_OF_BOUNDS = 4,   // the pixel buffer does not lie inside linear memory
  OCR_ERR_NO_MEMORY = 5,       // an allocation failed
  OCR_ERR_INIT_FAILED = 6,     // Tesseract could not load the language data
  OCR_ERR_RECOGNITION = 7,     // Tesseract's Recognize or GetUTF8Text failed
  OCR_ERR_ALREADY_INITIALISED = 8,
};

// Input caps. The embedding app clamps pages to its own, smaller pixel cap;
// these only keep arithmetic and Leptonica's limits safe.
constexpr int32_t kMaxSide = 32768;
constexpr uint64_t kMaxPixels = 64ull * 1024 * 1024; // 64 Mpx (8192 x 8192)

tesseract::TessBaseAPI *g_api = nullptr;
const char *g_eng = nullptr;
uint32_t g_eng_len = 0;
int32_t g_last_error = OCR_OK;
uint32_t g_result_len = 0;
char g_probe_buf[4096];

// FileReader for every language after the first: serves eng.traineddata
// from the second buffer. Nothing else can be read.
bool ReadFromMemory(const char *filename, std::vector<char> *data) {
  static const char kSuffix[] = "eng.traineddata";
  const size_t n = std::strlen(filename);
  const size_t k = sizeof(kSuffix) - 1;
  if (g_eng == nullptr || n < k || std::strcmp(filename + n - k, kSuffix) != 0) {
    return false;
  }
  // The character before the suffix (if any) must not be part of a longer
  // language name ("xeng"): only "/" or "+" or nothing.
  if (n > k) {
    const char c = filename[n - k - 1];
    if (c != '/' && c != '+') {
      return false;
    }
  }
  data->assign(g_eng, g_eng + g_eng_len);
  return true;
}

bool ProgressMonitor(tesseract::ETEXT_DESC *monitor, int, int, int, int) {
  keepia_progress(monitor->progress);
  return true;
}

bool InsideMemory(const void *p, uint64_t len) {
  const uint64_t start = reinterpret_cast<uintptr_t>(p);
  const uint64_t limit = static_cast<uint64_t>(__builtin_wasm_memory_size(0)) * 65536u;
  return start <= limit && len <= limit - start;
}

} // namespace

OCR_EXPORT(ocr_alloc) void *ocr_alloc(uint32_t n) {
  return std::malloc(n == 0 ? 1 : n);
}

OCR_EXPORT(ocr_free) void ocr_free(void *p) {
  std::free(p);
}

OCR_EXPORT(ocr_last_error) int32_t ocr_last_error() {
  return g_last_error;
}

OCR_EXPORT(ocr_result_len) uint32_t ocr_result_len() {
  return g_result_len;
}

// Loads deu (first buffer) and eng (second buffer) with OEM_LSTM_ONLY. Both
// are copied during the call (deu by TessdataManager::LoadMemBuffer, eng by
// ReadFromMemory), so the host may free them once ocr_init returns.
OCR_EXPORT(ocr_init)
int32_t ocr_init(const char *deu, uint32_t deu_len, const char *eng, uint32_t eng_len) {
  if (g_api != nullptr) {
    return g_last_error = OCR_ERR_ALREADY_INITIALISED;
  }
  if (deu == nullptr || eng == nullptr || deu_len == 0 || eng_len == 0 ||
      deu_len > INT32_MAX || !InsideMemory(deu, deu_len) || !InsideMemory(eng, eng_len)) {
    return g_last_error = OCR_ERR_BAD_ARGUMENT;
  }
  g_eng = eng;
  g_eng_len = eng_len;

  auto *api = new (std::nothrow) tesseract::TessBaseAPI();
  if (api == nullptr) {
    return g_last_error = OCR_ERR_NO_MEMORY;
  }
  const int rc = api->Init(deu, static_cast<int>(deu_len), "deu+eng", tesseract::OEM_LSTM_ONLY,
                           nullptr, 0, nullptr, nullptr, false, ReadFromMemory);
  g_eng = nullptr;
  g_eng_len = 0;
  // Tesseract only warns when a language after the first fails to load, so
  // check that exactly deu and eng are loaded.
  std::vector<std::string> loaded;
  if (rc == 0) {
    api->GetLoadedLanguagesAsVector(&loaded);
  }
  if (rc != 0 || loaded.size() != 2 || loaded[0] != "deu" || loaded[1] != "eng") {
    delete api;
    return g_last_error = OCR_ERR_INIT_FAILED;
  }
  api->SetPageSegMode(tesseract::PSM_AUTO);
  // Runtime parameters, see README.md.
  // Do not retry low-confidence lines on an inverted image (white on
  // black text is rare in scanned mail and the retry doubles the work on
  // noise).
  api->SetVariable("invert_threshold", "0");
  g_api = api;
  return g_last_error = OCR_OK;
}

// Recognises one 8-bit gray page. Returns a malloc'ed, NUL-terminated UTF-8
// string (free it with ocr_free; its length without the NUL is
// ocr_result_len()), or 0 on error (see ocr_last_error()).
OCR_EXPORT(ocr_recognize)
char *ocr_recognize(const uint8_t *pixels, int32_t w, int32_t h, int32_t stride) {
  g_result_len = 0;
  keepia_progress(-1);
  if (g_api == nullptr) {
    g_last_error = OCR_ERR_NOT_INITIALISED;
    return nullptr;
  }
  if (pixels == nullptr || w <= 0 || h <= 0 || stride <= 0 || stride < w) {
    g_last_error = OCR_ERR_BAD_ARGUMENT;
    return nullptr;
  }
  if (w > kMaxSide || h > kMaxSide || stride > kMaxSide ||
      static_cast<uint64_t>(w) * static_cast<uint64_t>(h) > kMaxPixels) {
    g_last_error = OCR_ERR_TOO_LARGE;
    return nullptr;
  }
  // Last byte read: stride*(h-1) + w - 1. All factors are < 2^15, so this
  // fits in 64 bits without overflow.
  const uint64_t span = static_cast<uint64_t>(stride) * static_cast<uint64_t>(h - 1) +
                        static_cast<uint64_t>(w);
  if (!InsideMemory(pixels, span)) {
    g_last_error = OCR_ERR_OUT_OF_BOUNDS;
    return nullptr;
  }

  g_api->SetImage(pixels, w, h, 1, stride);
  tesseract::ETEXT_DESC monitor;
  monitor.progress_callback2 = ProgressMonitor;
  if (g_api->Recognize(&monitor) != 0) {
    g_api->Clear();
    g_last_error = OCR_ERR_RECOGNITION;
    return nullptr;
  }
  char *text = g_api->GetUTF8Text();
  g_api->Clear();
  if (text == nullptr) {
    g_last_error = OCR_ERR_RECOGNITION;
    return nullptr;
  }
  const size_t n = std::strlen(text);
  char *out = static_cast<char *>(std::malloc(n + 1));
  if (out == nullptr) {
    delete[] text;
    g_last_error = OCR_ERR_NO_MEMORY;
    return nullptr;
  }
  std::memcpy(out, text, n + 1);
  delete[] text;
  g_result_len = static_cast<uint32_t>(n);
  g_last_error = OCR_OK;
  return out;
}

// Sandbox self-test for the embedding app's tests.
//   mode 0: open("/"); 1 if that succeeded.
//   mode 1: open(path) where path is the NUL-terminated string the host
//           wrote into ocr_probe_buf(); 1 if that succeeded.
//   mode 2: the number of environment entries.
// Any other mode returns -1. Under a runtime with an empty FS config and
// no environment, modes 0-2 all return 0.
OCR_EXPORT(ocr_probe) int32_t ocr_probe(int32_t mode) {
  switch (mode) {
  case 0:
  case 1: {
    const char *path = "/";
    if (mode == 1) {
      g_probe_buf[sizeof(g_probe_buf) - 1] = '\0';
      path = g_probe_buf;
    }
    const int fd = open(path, O_RDONLY);
    if (fd < 0) {
      return 0;
    }
    close(fd);
    return 1;
  }
  case 2: {
    int32_t n = 0;
    for (char **e = environ; e != nullptr && *e != nullptr; ++e) {
      ++n;
    }
    return n;
  }
  default:
    return -1;
  }
}

// Address of the 4096-byte buffer that ocr_probe mode 1 reads its path from.
OCR_EXPORT(ocr_probe_buf) char *ocr_probe_buf() {
  return g_probe_buf;
}
