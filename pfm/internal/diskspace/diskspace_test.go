package diskspace

import "testing"

func TestVolumeLowAtTheFloor(t *testing.T) {
	for _, testcase := range []struct {
		name string
		free int64
		want bool
	}{
		{"one byte under", Floor - 1, true},
		{"at the floor", Floor, false},
		{"one byte over", Floor + 1, false},
	} {
		if got := (Volume{Free: testcase.free}).Low(); got != testcase.want {
			t.Errorf("%s: Low with %d bytes free = %v, want %v", testcase.name, testcase.free, got, testcase.want)
		}
	}
}

func TestGBRoundsDown(t *testing.T) {
	for bytes, want := range map[int64]string{
		0: "0 GB", 18 << 30: "18 GB", Floor - 1: "24 GB", Floor: "25 GB", 18<<30 + 1<<29: "18 GB",
	} {
		if got := GB(bytes); got != want {
			t.Errorf("GB(%d) = %q, want %q", bytes, got, want)
		}
	}
}

func TestOfSizesAPathNotYetThere(t *testing.T) {
	dir := t.TempDir()
	known, err := Of(dir)
	if err != nil {
		t.Fatal(err)
	}
	missing, err := Of(dir + "/not/yet/written.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if known.Device != missing.Device || known.Total <= 0 || known.Total != missing.Total {
		t.Errorf("missing path volume = %+v, want the volume of %s: %+v", missing, dir, known)
	}
}
