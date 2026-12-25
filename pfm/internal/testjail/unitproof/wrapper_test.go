package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPartsOfAPackage(t *testing.T) {
	for _, tc := range []struct {
		table, pkg string
		parts      int
		err        string
	}{
		{splitPackages, "internal/installer", 6, ""},
		{splitPackages, "internal/hookentry", 4, ""},
		{splitPackages, "internal/doctor", 4, ""},
		{splitPackages, "internal/chat", 4, ""},
		{splitPackages, "internal/index", 1, ""},
		{"", "internal/installer", 1, ""},
		{" a=2  b=12 ", "b", 12, ""},
		{"a=many", "a", 0, "UNIT_PROOF_SHARDS: a=many is no {package}={parts}"},
		{"other:3 a=3", "a", 0, "UNIT_PROOF_SHARDS: other:3 is no {package}={parts}"},
		{"a=3 other=0", "a", 0, "UNIT_PROOF_SHARDS: other=0 is no {package}={parts}"},
		{"a=99999999999999999999", "a", 0, `UNIT_PROOF_SHARDS: a=99999999999999999999: strconv.Atoi: parsing "99999999999999999999": value out of range`},
	} {
		parts, err := partsOf(tc.table, tc.pkg)
		text := ""
		if err != nil {
			text = err.Error()
		}
		if parts != tc.parts || text != tc.err {
			t.Errorf("partsOf(%q, %s) = %d, %q; want %d, %q", tc.table, tc.pkg, parts, text, tc.parts, tc.err)
		}
	}
}

func TestALaterErrorKeepsTheFirst(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "pkg#1")
	if err := errors.Join(keepPartError(file, "first"), keepPartError(file, "later")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "first\nlater\n" {
		t.Fatalf("errors file = %q, %v; want both lines", got, err)
	}
}
