# libthrone

`cmd/libthrone` links the whole flrone kernel (this sing-box fork, including the
`include` registries selected by the build tags) into a C shared library, exposing a
tiny C ABI that a C/C++/JNI consumer (Throne) can load with `dlopen`/`LoadLibrary`.

The package is cgo-only (`//go:build cgo`), so it builds only with `CGO_ENABLED=1`
and a working C compiler.

## Build

```
make libthrone
```

The target runs, with the repository tags from `release/DEFAULT_BUILD_TAGS_OTHERS`:

```
CGO_ENABLED=1 go build -buildmode=c-shared -trimpath \
  -tags "$(cat release/DEFAULT_BUILD_TAGS_OTHERS)" \
  -ldflags "-X 'github.com/sagernet/sing-box/constant.Version=$(VERSION)' \
    $(cat release/LDFLAGS) -s -w -buildid=" \
  -o build/libthrone.so ./cmd/libthrone
```

Outputs:

* `build/libthrone.so` - the shared library. On Windows `go build -buildmode=c-shared`
  writes a PE/COFF DLL under this same name on purpose, so scripts and the
  `ThroneVersion`/`ThroneKernelLinked` names stay identical on every platform.
* `build/libthrone.h` - the cgo-generated header, written next to `-o`.

`/build/` is listed in `.gitignore`, so **neither artifact is committed** and the
generated header cannot drift in the tree. `make libthrone` requires `go` and `cc`
on `PATH` (on Windows without GNU make installed, run `mingw32-make libthrone` and
put a MinGW-w64/LLVM-MinGW `gcc` on `PATH` or in `CC`); `VERSION` can be overridden
from the command line
(`make libthrone VERSION=1.2.3`), which also avoids the network call
(`cmd/internal/read_tag`).

Cross-compiling needs the target C toolchain in `CC` too, e.g. Android arm64:

```
GOOS=android GOARCH=arm64 CGO_ENABLED=1 \
  CC=$ANDROID_NDK/toolchains/llvm/prebuilt/<host>/bin/aarch64-linux-android23-clang \
  make libthrone LIBTHRONE_OUT=build/android-arm64/libthrone.so
```

## C ABI

The generated header declares:

```c
extern char* ThroneVersion(void);
extern int ThroneKernelLinked(void);
```

### `char *ThroneVersion(void)`

Returns `constant.Version` as linked into the library (release builds pin it with
`-ldflags -X 'github.com/sagernet/sing-box/constant.Version=...'`), as a UTF-8,
NUL-terminated C string. `NULL` is returned only if the allocation fails.

### `int ThroneKernelLinked(void)`

Returns `1`. The body references `box.New`, which forces the linker to retain the
kernel package, so a successful `-buildmode=c-shared` link proves the fork (with the
registries pulled in by `include` and the selected tags) was actually compiled and
linked. It is a link/ABI probe, not a feature probe: it does not report which build
tags are enabled.

## Ownership / free contract

* **The caller must never free what the library returns.** Nothing in this ABI
  transfers ownership: `ThroneVersion` returns a pointer into a process-wide static
  buffer owned by the library, and no allocator crosses the ABI boundary. There is
  deliberately no `ThroneFree` because there is no per-call allocation to release.
* The pointer stays valid until the next `ThroneVersion` call, which frees and
  replaces the buffer. A caller that keeps the string across calls, or shares it
  between threads, must copy it first (`strdup`/`malloc`+`memcpy`).
* Calls are serialized by a mutex, but that only protects the buffer swap: a pointer
  returned to one thread can be freed by a later call from another thread. Treat the
  value as a borrow, not as storage.
* If a future entry point returns caller-owned memory it must export a matching free
  function and document it here; do not add one without an allocation.

## Verification

`.github/workflows/libthrone.yml` builds the library with `make libthrone` on a
runner with gcc, checks the generated header and the dynamic symbols, and runs
`cmd/libthrone/testdata/abi_smoke.c`, which loads the library, calls both functions,
and checks the contract above (non-empty version across repeated calls, linked == 1,
no free on the caller side).

Locally:

```
make libthrone VERSION=dev
gcc -Wall -Wextra -o build/abi_smoke cmd/libthrone/testdata/abi_smoke.c -ldl
./build/abi_smoke build/libthrone.so
```
