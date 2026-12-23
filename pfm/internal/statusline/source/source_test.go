package source

import "testing"

func TestAnswerDecodesOnlyAFetchedValue(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        int
		good        bool
		err         string
	}{
		{name: "fetched", value: "7", want: 7, good: true},
		{name: "none yet"},
		{name: "null on the wire", value: "null"},
		{name: "another shape", value: `"x"`, good: true, err: "json: cannot unmarshal string into Go value of type int"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, text := 0, ""
			good, err := Answer{Value: []byte(tc.value)}.Decode(&got)
			if err != nil {
				text = err.Error()
			}
			if got != tc.want || good != tc.good || text != tc.err {
				t.Fatalf("decode %q = %d, %t, %q; want %d, %t, %q", tc.value, got, good, text, tc.want, tc.good, tc.err)
			}
		})
	}
}

func TestSocketSitsInTheStateDirectory(t *testing.T) {
	if got, want := Socket("/home/x"), "/home/x/.local/state/pfm/statusline-source.sock"; got != want {
		t.Fatalf("Socket = %q, want %q", got, want)
	}
}
