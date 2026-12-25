package main

import (
	"encoding/binary"
	"testing"
)

func TestSocketAddressesAsRows(t *testing.T) {
	family := func(number uint16, rest ...byte) []byte {
		return append(binary.NativeEndian.AppendUint16(nil, number), rest...)
	}
	six := func(address ...byte) []byte { // port 80, no flow, the address, no scope
		return family(10, append(append([]byte{0, 80, 0, 0, 0, 0}, address...), 0, 0, 0, 0)...)
	}
	for _, tc := range []struct {
		name       string
		body       []byte
		peer, path string
	}{
		{"unset again", family(0, 0, 0), "", ""},
		{"IPv4", family(2, 0, 80, 192, 0, 2, 1, 0, 0), `{sa_family=AF_INET, sin_port=htons(80), sin_addr=inet_addr("192.0.2.1")}`, ""},
		{"every address", family(2, 31, 144, 0, 0, 0, 0), `{sa_family=AF_INET, sin_port=htons(8080), sin_addr=inet_addr("0.0.0.0")}`, ""},
		{"IPv4 loopback", family(2, 0, 80, 127, 9, 9, 9), "", ""},
		{"IPv4 cut short", family(2, 0, 80, 127), "{sa_family=2, 5 bytes}", ""},
		{"IPv6 loopback", six(0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1), "", ""},
		{"IPv4 loopback as IPv6", six(0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 255, 127, 0, 0, 1), "", ""},
		{
			"IPv6", six(0x20, 1, 0xd, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1),
			`{sa_family=AF_INET6, sin6_port=htons(80), inet_pton(AF_INET6, "2001:db8::1")}`, "",
		},
		{"a unix path", family(1, []byte("/s/default\x00junk")...), "/s/default", "/s/default"},
		{"a unix path to the end", family(1, []byte("/s")...), "/s", "/s"},
		{"an abstract name", family(1, []byte("\x00name\x00\x00")...), "@name", ""},
		{"an unnamed one", family(1), "{sa_family=1, 2 bytes}", ""},
		{"netlink", family(16, 0, 0, 1, 2), "{sa_family=16, 6 bytes}", ""},
	} {
		if peer, path := peerOf(tc.body); peer != tc.peer || path != tc.path {
			t.Errorf("%s: %q, %q; want %q, %q", tc.name, peer, path, tc.peer, tc.path)
		}
	}
}
