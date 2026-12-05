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
	box "github.com/sagernet/sing-box"
	boxconstant "github.com/sagernet/sing-box/constant"
	_ "github.com/sagernet/sing-box/include"
)

//export ThroneVersion
func ThroneVersion() *C.char {
	return C.CString(boxconstant.Version)
}

//export ThroneKernelLinked
func ThroneKernelLinked() C.int {
	_ = box.New
	return 1
}

func main() {}
