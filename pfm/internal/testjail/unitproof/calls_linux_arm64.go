package main

import "golang.org/x/sys/unix"

const (
	nativeArch   = unix.AUDIT_ARCH_AARCH64
	foreignCalls = 0 // one numbering
)

// platformCalls are the calls only this architecture still has: none, its table began with the *at forms.
var platformCalls = map[int32]traced{}
