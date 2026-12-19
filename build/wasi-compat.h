/* Force-included when compiling Leptonica for wasm32-wasip1.
 *
 * WASI preview 1 has no processes and no temporary files. Leptonica calls
 * system() only in callSystemDebug() (debug display helpers, disabled by
 * default through LeptDebugOK) and mkstemp() only in l_makeTempFilename()
 * (a debug/file-output helper). Tesseract reaches neither. These stubs make
 * those paths fail cleanly; Leptonica already handles the -1 results.
 */
#ifndef KEEPIA_WASI_COMPAT_H
#define KEEPIA_WASI_COMPAT_H
#include <errno.h>
#include <stdlib.h>
static inline int keepia_mkstemp_unsupported(char *tmpl) {
  (void)tmpl;
  errno = ENOTSUP;
  return -1;
}
static inline int keepia_system_unsupported(const char *cmd) {
  (void)cmd;
  errno = ENOTSUP;
  return -1;
}
#define mkstemp(t) keepia_mkstemp_unsupported(t)
#define system(c) keepia_system_unsupported(c)
#endif
