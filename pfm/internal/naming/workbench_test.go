package naming

import "testing"

func TestWorkbenchPrefix(t *testing.T) {
	for _, tc := range []struct{ title, want string }{{"Scribe", "SCRIBE"}, {"Lab 2", "LAB2"}, {"§§", "WORKBENCH"}, {"étude ２", "ÉTUDE２"}} {
		t.Run(tc.title, func(t *testing.T) {
			if got := WorkbenchPrefix(tc.title); got != tc.want {
				t.Fatalf("WorkbenchPrefix(%q) = %q, want %q", tc.title, got, tc.want)
			}
		})
	}
}

func TestNextNumbered(t *testing.T) {
	if got := NextNumbered(
		"_SCRIBE",
		[]string{"_SCRIBE.1", "_SCRIBE.3", "_SCRIBE.10x"},
	); got != "_SCRIBE.2" {
		t.Fatalf("NextNumbered = %q, want _SCRIBE.2", got)
	}
	// A chat numbered PREFIX:1, from before crosschat reserved the colon, still holds 1.
	if got := NextNumbered("_SCRIBE", []string{"_SCRIBE:1", "_SCRIBE.2"}); got != "_SCRIBE.3" {
		t.Fatalf("NextNumbered over a :n name = %q, want _SCRIBE.3", got)
	}
}

func TestNumberedPrefix(t *testing.T) {
	for name, want := range map[string]string{
		"_SCRIBE.1": "_SCRIBE", "A.12": "A", "_SCRIBE.0": "", "_SCRIBE.01": "", "_SCRIBE.x": "", "_SCRIBE": "",
		".1": "", "": "", "v1.2.3": "v1.2", "my.proj.1": "my.proj", "_SCRIBE:1": "_SCRIBE", ":1": "",
	} {
		if got, ok := NumberedPrefix(name); got != want || ok != (want != "") {
			t.Errorf("NumberedPrefix(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
}
