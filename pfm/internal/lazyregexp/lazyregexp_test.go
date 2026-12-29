package lazyregexp_test

import (
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

func TestPatternAnswersAsItsCompiledForm(t *testing.T) {
	pattern := lazyregexp.MustCompile(`(?P<key>\w+)=(\d+)`)
	made := lazyregexp.MustCompileFunc(func() string { return `\d+` })
	for _, tc := range []struct {
		call      string
		got, want any
	}{
		{"String", pattern.String(), `(?P<key>\w+)=(\d+)`},
		{"MatchString", pattern.MatchString("a=1"), true},
		{"MatchString of no match", pattern.MatchString("a="), false},
		{"FindStringSubmatch", pattern.FindStringSubmatch("x a=1 b=22"), []string{"a=1", "a", "1"}},
		{"ReplaceAllString", pattern.ReplaceAllString("a=1 b=22", "$key"), "a b"},
		{"FindSubmatchIndex", pattern.FindSubmatchIndex([]byte("x a=1")), []int{2, 5, 2, 3, 4, 5}},
		{"MustCompileFunc", made.FindString("b=22"), "22"},
		{"Regexp", pattern.Regexp().FindString("b=22"), "b=22"},
	} {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s = %#v, want %#v", tc.call, tc.got, tc.want)
		}
	}
}

func TestMalformedPatternPanicsWhereATestDeclaresIt(t *testing.T) {
	defer func() {
		if got, want := recover(), "regexp: Compile(`(`): error parsing regexp: missing closing ): `(`"; got != want {
			t.Errorf("panic = %v, want %q", got, want)
		}
	}()
	lazyregexp.MustCompile("(")
}
