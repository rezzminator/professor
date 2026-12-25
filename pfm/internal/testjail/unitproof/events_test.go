package main

import (
	"fmt"
	"slices"
	"testing"
)

func TestEventsOfAStream(t *testing.T) {
	out := t.TempDir()
	writeFixture(t, out+"/tests.json", `# a line of go build
{"Action":"start","Package":"`+modulePath+`"}
{"Action":"pass","Package":"`+modulePath+`","Test":"TestRoot"}
{"Action":"fail","Package":"`+modulePath+`/internal/b","Test":"TestB/one/two"}
{"Action":"output","Package":"`+modulePath+`/internal/b","Test":"TestB/one","Output":"why\n"}
{"Action":"fail","Package":"`+modulePath+`/internal/b","Test":"TestB"}
{"Action":"fail","Package":"`+modulePath+`/internal/b"}
{"Action":"output","Package":"`+modulePath+`/internal/a","Output":"panic: at init\n"}
{"Action":"fail","Package":"`+modulePath+`/internal/a"}
{"Action":"skip","Package":"`+modulePath+`/internal/c","Test":"TestC"}`) // no newline at the end
	v := &verdict{
		out:      out,
		outputs:  map[testKey][]string{},
		status:   map[testKey]string{},
		packages: map[string]string{},
	}
	if err := v.readEvents(); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprintf("%d %v %v %q", v.events, v.status, v.packages, v.outputs)
	expect(t, "events", got, `5 map[{. TestRoot}:pass {internal/b TestB}:fail {internal/c TestC}:skip] `+
		`map[internal/a:fail internal/b:fail] map[{"internal/a" "(package)"}:["panic: at init\n"] {"internal/b" "TestB"}:["why\n"]]`)
	if failed := v.failing(); !slices.Equal(failed, []testKey{{"internal/b", "TestB"}, {"internal/a", wholeBinary}}) {
		t.Errorf("failing %v", failed)
	}
}
