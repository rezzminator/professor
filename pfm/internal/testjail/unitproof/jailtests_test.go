package main

import (
	"fmt"
	"testing"
)

func TestReadJailTestsOfOneDirectory(t *testing.T) {
	out := t.TempDir()
	if names, err := readJailTests(out, "/co/a"); err == nil {
		t.Errorf("no list written: %q and no error, want an error", names)
	}
	writeFixture(t, jailTestsFile(out), "/co/a\tTestOne\n/co/a/b\tTestDeeper\n/co/ab\tTestBeside\n/co/a\tTestTwo\n")
	for dir, want := range map[string]string{"/co/a": `["TestOne" "TestTwo"]`, "/co/a/b": `["TestDeeper"]`, "/co": `[]`} {
		names, err := readJailTests(out, dir)
		if err != nil {
			t.Fatal(err)
		}
		expect(t, dir, fmt.Sprintf("%q", names), want)
	}
}
