package paint

import (
	"fmt"
	"strings"
	"testing"
)

// must fails the test on err, naming what failed and the context given (a stderr buffer).
func must(t testing.TB, err error, context ...any) {
	t.Helper()
	if err != nil {
		t.Fatal(append(context, fmt.Sprintf("error: %v", err))...)
	}
}

// got is a two-value call's value, the test failed on its error: got(os.Stat(path))(t).
func got[T any](value T, err error) func(testing.TB) T {
	return func(t testing.TB) T {
		t.Helper()
		must(t, err)
		return value
	}
}

func last2[A any](_ A, err error) error { return err }

// eq fails the test when got differs from want, naming the case (format, args), got and want.
func eq[T comparable](t testing.TB, got, want T, format string, args ...any) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %#v want %#v", fmt.Sprintf(format, args...), got, want)
	}
}

// has fails the test when got does not contain want.
func has(t testing.TB, got, want, format string, args ...any) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%s: got %q want it to contain %q", fmt.Sprintf(format, args...), got, want)
	}
}
