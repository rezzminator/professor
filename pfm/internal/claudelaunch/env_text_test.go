package claudelaunch

import (
	"encoding/json"
	"math"
	"testing"
)

// A number reads as JavaScript's String of it (one beyond float64 keeps its own text), a boolean as its text, a null
// is unset, and an object or list is an error naming no value.
func TestScalarEnvText(t *testing.T) {
	for _, test := range []struct {
		name   string
		value  any
		want   string
		set    bool
		failed string
	}{
		{name: "string", value: "/logs", want: "/logs", set: true},
		{name: "empty string", value: "", set: true},
		{name: "number", value: float64(1.50), want: "1.5", set: true},
		{name: "million", value: float64(1000000), want: "1000000", set: true},
		{name: "exponent from 1e21", value: float64(1e21), want: "1e+21", set: true},
		{name: "exponent below 1e-6", value: float64(1e-7), want: "1e-7", set: true},
		{name: "negative zero", value: math.Copysign(0, -1), want: "0", set: true},
		{name: "kept number", value: json.Number("1.50"), want: "1.5", set: true},
		{name: "kept negative zero", value: json.Number("-0"), want: "0", set: true},
		{name: "kept number beyond float64", value: json.Number("1e400"), want: "1e400", set: true},
		{name: "boolean", value: false, want: "false", set: true},
		{name: "null", value: nil},
		{name: "object", value: map[string]any{}, failed: "env value is an object or a list"},
		{name: "list", value: []any{}, failed: "env value is an object or a list"},
	} {
		got, set, err := ScalarEnvText(test.value)
		failed := ""
		if err != nil {
			failed = err.Error()
		}
		if got != test.want || set != test.set || failed != test.failed {
			t.Errorf("%s: ScalarEnvText = %q, %t, %v; want %q, %t, error %q",
				test.name, got, set, err, test.want, test.set, test.failed)
		}
	}
}
