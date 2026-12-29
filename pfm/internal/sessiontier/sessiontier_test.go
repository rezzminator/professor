package sessiontier

import (
	"os"
	"testing"
)

func TestReadReturnsWhatWasWritten(t *testing.T) {
	dir := t.TempDir()
	if got, err := ReadRecord(dir, "no-such-session"); err != nil || got != (Record{}) {
		t.Fatalf("an unrecorded session is the zero record and no error, got %+v, %v", got, err)
	}
	want := Record{Level: "high", Model: "claude-opus-5-5"}
	if err := WriteRecord(dir, "sess-1", want); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRecord(dir, "sess-1"); err != nil || got != want {
		t.Fatalf("Read = %+v, %v; want %+v", got, err, want)
	}
	if err := os.WriteFile(RecordPath(dir, "broken"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRecord(dir, "broken"); err == nil {
		t.Error("a record that cannot be parsed is an error, never an absent record")
	}
}

// Two ids name one model once a bracketed marker and a -YYYYMMDD date are dropped.
func TestSameModel(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{
		{"claude-opus-5-5", "claude-opus-5-5", true},
		{"claude-opus-5-5[1m]", "claude-opus-5-5", true},
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5", true},
		{"claude-haiku-4-5-20251001[1m]", "claude-haiku-4-5-20251001", true},
		{"claude-opus-5-5[200k]", "claude-opus-5-5", true},
		{"claude-opus-5-5", "claude-sonnet-5-5", false},
		{"claude-opus-5", "claude-opus-5-5", false},
		{"claude-haiku-4-5-2025100", "claude-haiku-4-5", false},
	} {
		if got := SameModel(test.a, test.b); got != test.want {
			t.Errorf("SameModel(%q, %q) = %v, want %v", test.a, test.b, got, test.want)
		}
	}
}
