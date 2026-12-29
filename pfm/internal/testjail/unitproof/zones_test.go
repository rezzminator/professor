package main

import (
	"os"
	"strings"
	"testing"
)

// Each file a wrapper reads back is an error when it is missing, empty or malformed, never an empty rule set.
func TestRunFilesThatCannotBeReadAreErrors(t *testing.T) {
	for _, tc := range []struct {
		name, file, body, want string // body "" removes the file
	}{
		{"no zones", "{out}/zones.tsv", "", "read the zones: open {out}/zones.tsv: no such file or directory"},
		{
			"zones without a root", "{out}/zones.tsv", "checkout\t/co\ngoroot\t\nsystmp\t/t\n",
			"{out}/zones.tsv names no checkout, goroot or systmp",
		},
		{"no file list", "{out}/files.z", "", "read the checkout file list: open {out}/files.z: no such file or directory"},
		{"an empty file list", "{out}/files.z", "\x00", "the checkout file list {out}/files.z is empty"},
		{"no allow file", "{allow}", "", "read the allow file: open {allow}: no such file or directory"},
		{"a row without a reason", "{allow}", "# x\n/x\tr\t\n", "allow row without a reason or mode, or with a class, {allow}:2: /x\tr\t"},
		{"a row of an unknown mode", "{allow}", "/x\tw\twhy\n", "allow row without a reason or mode, or with a class, {allow}:1: /x\tw\twhy"},
		{"a row of two cells", "{allow}", "/x\tr\n", "allow row without a reason or mode, or with a class, {allow}:1: /x\tr"},
		{"a class", "{allow}", "/[ab]\tr\twhy\n", "allow row without a reason or mode, or with a class, {allow}:1: /[ab]\tr\twhy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProofFixture(t)
			spell := strings.NewReplacer("{out}", f.out, "{allow}", f.checkout+"/pfm/.arch/unit-proof-allow.txt")
			if tc.body == "" {
				if err := os.Remove(spell.Replace(tc.file)); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFixture(t, spell.Replace(tc.file), tc.body)
			}
			_, err := newJudge(f.out, f.checkout+"/pfm/internal/x", f.binary)
			if err == nil {
				t.Fatal("no error")
			}
			expect(t, "error", err.Error(), spell.Replace(tc.want))
		})
	}
}

func TestZonesReadBackAsWritten(t *testing.T) {
	want, out := zones{checkout: "/co", goroot: "/go", systmp: "/t"}, t.TempDir()
	if err := want.write(out, []byte("a b\x00c\x00")); err != nil {
		t.Fatal(err)
	}
	got, err := readZones(out)
	if err != nil || got != want {
		t.Fatalf("zones %+v, %v; want %+v", got, err, want)
	}
	files, err := got.readFiles(out)
	_, spaced := files["/co/a b"]
	_, plain := files["/co/c"]
	if err != nil || len(files) != 2 || !spaced || !plain {
		t.Fatalf("files %v, %v; want /co/a b and /co/c", files, err)
	}
}

func TestAllowRootsWithAGlobCharacterAreRefused(t *testing.T) {
	t.Parallel()
	f := newProofFixture(t)
	_, err := (zones{checkout: f.checkout}).readAllow("/o?")
	want := "the checkout " + f.checkout + " or the out directory /o? holds a glob character"
	if err == nil || err.Error() != want {
		t.Fatalf("readAllow = %v, want %q", err, want)
	}
}
