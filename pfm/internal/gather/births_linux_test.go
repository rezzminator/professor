//go:build linux

package gather

import (
	"encoding/binary"
	"testing"
)

func TestEntriesTellTheDistanceOnlyWhereItIsConstant(t *testing.T) {
	entry := func(name string, next uint64) []byte {
		raw := make([]byte, 32)
		binary.NativeEndian.PutUint64(raw[8:], next)
		binary.NativeEndian.PutUint16(raw[16:], 32)
		copy(raw[19:], name)
		return raw
	}
	listing := func(entries ...[]byte) (all []byte) {
		for _, one := range entries {
			all = append(all, one...)
		}
		return all
	}
	for _, test := range []struct {
		name     string
		listing  []byte
		distance int64
		constant bool
		cut      bool
	}{
		{
			"as proc numbers them", listing(entry("self", 257), entry("1", 266), entry("8", 1258), entry("1000", 1259)),
			258, true, false,
		},
		{"another numbering", listing(entry("1", 266), entry("8", 1258), entry("1001", 1259)), 0, false, false},
		{"one process", listing(entry("self", 257), entry("1", 266)), 0, false, false},
		{"none", nil, 0, false, false},
		{"cut short", listing(entry("1", 266))[:20], 0, false, true},
	} {
		entries, err := parseEntries(test.listing)
		if (err != nil) != test.cut {
			t.Fatalf("%s: %v", test.name, err)
		}
		if distance, constant := distanceOf(entries); constant != test.constant || distance != test.distance {
			t.Fatalf("%s: distance %d, constant %t", test.name, distance, constant)
		}
	}
}
