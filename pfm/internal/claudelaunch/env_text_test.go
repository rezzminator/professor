package claudelaunch

import "testing"

// A number or boolean reads as its text, a null is unset, and an object or list is an error.
func TestScalarEnvText(t *testing.T) {
	for _, test := range []struct {
		name   string
		value  any
		want   string
		set    bool
		failed bool
	}{
		{name: "string", value: "/logs", want: "/logs", set: true},
		{name: "empty string", value: "", set: true},
		{name: "number", value: float64(1.50), want: "1.5", set: true},
		{name: "boolean", value: false, want: "false", set: true},
		{name: "null", value: nil},
		{name: "object", value: map[string]any{}, failed: true},
		{name: "list", value: []any{}, failed: true},
	} {
		got, set, err := ScalarEnvText(test.value)
		if got != test.want || set != test.set || (err != nil) != test.failed {
			t.Errorf("%s: ScalarEnvText = %q, %t, %v; want %q, %t, failed %t",
				test.name, got, set, err, test.want, test.set, test.failed)
		}
	}
}
