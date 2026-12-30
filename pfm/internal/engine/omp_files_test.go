package engine

import "testing"

func TestOMPFileIDReadsOMPsOwnNamesOnly(t *testing.T) {
	const id = "0192e4a0-0000-7000-8000-00000000000a"
	for path, want := range map[string]string{
		"/r/sessions/-orchard/2026-05-04T03-02-01-000Z_" + id + ".jsonl": id,
		"2026-05-04T03-02-01-000Z_older_id.jsonl":                        "older_id",
		"/r/sessions/-orchard/2026-05-04T03-02-01-000Z_x/Picker.jsonl":   "",
		"2026-05-04T03-02-01-000Z_" + id + ".jsonl.bak":                  "",
		id + ".jsonl": "",
	} {
		if got, ok := OMPFileID(path); got != want || ok != (want != "") {
			t.Errorf("OMPFileID(%s) = %q, %t; want %q", path, got, ok, want)
		}
	}
}
