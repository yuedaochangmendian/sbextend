//go:build cgo

// Package main builds the flrone kernel fork as a C shared library (libthrone.so).
// It links the whole sing-box kernel (via include registries) so the android arm64
// c-shared build validates the complete fork, including reality/xhttp/encryption.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"sync"
	"unsafe"

	box "github.com/sagernet/sing-box"
	boxconstant "github.com/sagernet/sing-box/constant"
	_ "github.com/sagernet/sing-box/include"
)

var (
	throneVersionAccess sync.Mutex
	throneVersionBuffer *C.char
)

// ThroneVersion returns the kernel version as a UTF-8, NUL-terminated C string.
//
// The value is github.com/sagernet/sing-box/constant.Version as linked into the
// shared object (release builds pin it with
// -ldflags "-X github.com/sagernet/sing-box/constant.Version=...").
//
// Ownership: the pointer refers to a process-wide static buffer owned by this
// library. The caller must NOT free it and must not pass it to free()/C.free;
// no allocation crosses the ABI. It stays valid until the next ThroneVersion
// call (which frees and replaces it), so a C caller that keeps the string
// across calls, or shares it between threads, must copy it first. Calls are
// serialized by a mutex, but that only protects the buffer swap: a pointer
// returned to one thread may be freed by a later call from another thread.
// NULL is returned only if the allocation fails.
//
//export ThroneVersion
func ThroneVersion() *C.char {
	throneVersionAccess.Lock()
	defer throneVersionAccess.Unlock()
	if throneVersionBuffer != nil {
		C.free(unsafe.Pointer(throneVersionBuffer))
	}
	throneVersionBuffer = C.CString(boxconstant.Version)
	return throneVersionBuffer
}

// ThroneKernelLinked returns 1 and exists to keep the kernel linked into the
// shared object. Referencing box.New forces the linker to retain the box
// package, so a successful c-shared link proves the kernel (with the include
// registries pulled in by this package and the tags of the build) was actually
// compiled and linked, rather than an empty C shim.
//
// It is a link/ABI probe, not a feature probe: it does not report which build
// tags (with_quic, with_xhttp, ...) are enabled.
//
//export ThroneKernelLinked
func ThroneKernelLinked() C.int {
	_ = box.New
	return 1
}

func main() {}
