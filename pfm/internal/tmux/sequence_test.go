package tmux

import (
	"reflect"
	"strings"
	"testing"
)

func TestSequencesCarriesCommandsInAsFewInvocationsAsFit(t *testing.T) {
	half := strings.Repeat("x", sequenceBytes/2-len("set a ")-1)
	for _, test := range []struct {
		name     string
		commands [][]string
		want     [][]string
	}{
		{"none", nil, nil},
		{"one", [][]string{{"set", "a", "1"}}, [][]string{{"set", "a", "1"}}},
		{"joined", [][]string{{"set", "a", "1"}, {"set", "b", "2"}}, [][]string{{"set", "a", "1", ";", "set", "b", "2"}}},
		{
			"a trailing semicolon is the value's",
			[][]string{{"set", "a", "x;"}, {"set", "b", ";y"}},
			[][]string{{"set", "a", `x\;`, ";", "set", "b", ";y"}},
		},
		{
			"exactly full",
			[][]string{{"set", "a", half}, {"set", "b", half}},
			[][]string{{"set", "a", half, ";", "set", "b", half}},
		},
		{
			"one byte past full",
			[][]string{{"set", "a", half}, {"set", "b", half + "x"}},
			[][]string{{"set", "a", half}, {"set", "b", half + "x"}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Sequences(test.commands); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Sequences() = %q, want %q", got, test.want)
			}
		})
	}
}
