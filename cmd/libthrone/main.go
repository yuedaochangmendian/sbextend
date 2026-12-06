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

// ThroneVersion returns the kernel version as a NUL-terminated C string.
//
// The pointer refers to a process-wide static buffer owned by this library: the
// caller must NOT free it, and it stays valid until the next ThroneVersion call
// (which replaces it). This keeps the C side allocation-free and avoids the
// per-call leak of returning a fresh C.CString with no documented deallocator.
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

//export ThroneKernelLinked
func ThroneKernelLinked() C.int {
	_ = box.New
	return 1
}

func main() {}
