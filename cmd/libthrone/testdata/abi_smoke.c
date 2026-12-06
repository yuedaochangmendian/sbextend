/*
 * ABI smoke test for the generated libthrone C API (build/libthrone.h).
 *
 * It loads the shared object the same way a real consumer does, calls the
 * exported functions, and checks the contract documented in cmd/libthrone:
 *
 *   - ThroneVersion() returns a non-empty NUL-terminated string, and keeps
 *     doing so across repeated calls (the library frees and replaces its
 *     static buffer). The caller must NOT free the pointer.
 *   - ThroneKernelLinked() returns 1, proving the kernel package is linked.
 *
 * Build (POSIX):  gcc -o build/libthrone_abi_smoke abi_smoke.c -ldl
 * Run:            ./build/libthrone_abi_smoke build/libthrone.so
 * Windows (mingw): gcc -o build/libthrone_abi_smoke.exe abi_smoke.c
 *                  ./build/libthrone_abi_smoke.exe build/libthrone.so
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
typedef HMODULE lib_handle;
static lib_handle open_lib(const char *path) { return LoadLibraryA(path); }
static void *load_symbol(lib_handle handle, const char *name) {
  return (void *)GetProcAddress(handle, name);
}
static const char *load_error(void) { return "LoadLibrary/GetProcAddress failed"; }
#else
#include <dlfcn.h>
typedef void *lib_handle;
static lib_handle open_lib(const char *path) { return dlopen(path, RTLD_NOW); }
static void *load_symbol(lib_handle handle, const char *name) {
  return dlsym(handle, name);
}
static const char *load_error(void) { return dlerror(); }
#endif

typedef char *(*throne_version_fn)(void);
typedef int (*throne_linked_fn)(void);

static int check_version(throne_version_fn version) {
  char *value = version();
  char *copy;
  char *second;
  size_t length;

  if (value == NULL) {
    fprintf(stderr, "FAIL: ThroneVersion() returned NULL\n");
    return 1;
  }
  length = strlen(value);
  if (length == 0) {
    fprintf(stderr, "FAIL: ThroneVersion() returned an empty string\n");
    return 1;
  }
  printf("ThroneVersion=%s\n", value);

  /* The buffer is only valid until the next call: copy it first. */
  copy = (char *)malloc(length + 1);
  if (copy == NULL) {
    fprintf(stderr, "FAIL: out of memory\n");
    return 1;
  }
  memcpy(copy, value, length + 1);

  second = version();
  if (second == NULL || strcmp(second, copy) != 0) {
    fprintf(stderr, "FAIL: ThroneVersion() differs across calls\n");
    free(copy);
    return 1;
  }
  free(copy);
  return 0;
}

int main(int argc, char **argv) {
  const char *path = argc > 1 ? argv[1] : "build/libthrone.so";
  lib_handle handle;
  throne_version_fn version;
  throne_linked_fn linked;
  int result;

  handle = open_lib(path);
  if (handle == NULL) {
    fprintf(stderr, "FAIL: cannot load %s: %s\n", path, load_error());
    return 1;
  }

  version = (throne_version_fn)load_symbol(handle, "ThroneVersion");
  linked = (throne_linked_fn)load_symbol(handle, "ThroneKernelLinked");
  if (version == NULL || linked == NULL) {
    fprintf(stderr, "FAIL: exported symbol missing: %s\n", load_error());
    return 1;
  }

  result = check_version(version);
  if (result != 0) {
    return result;
  }

  if (linked() != 1) {
    fprintf(stderr, "FAIL: ThroneKernelLinked() != 1\n");
    return 1;
  }
  printf("ThroneKernelLinked=1\n");
  printf("OK\n");
  return 0;
}
