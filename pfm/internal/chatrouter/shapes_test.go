package chatrouter

import (
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
)

func TestCallResultIsPfmsDeliveryVerdict(t *testing.T) {
	for _, test := range []struct {
		data string
		want pfmcall.Result
	}{
		{`{"to":"w1","delivery":"delivered"}`, pfmcall.Result{Status: "delivered", Message: "delivered to w1"}},
		{`{"to":"w1","delivery":"queued"}`, pfmcall.Result{Status: "queued", Message: "queued to w1"}},
		{
			`{"to":"w1","delivery":"failed","reason":"chat ended"}`,
			pfmcall.Result{Status: "error", Code: 6, Message: "not delivered to w1: chat ended"},
		},
		{
			`{"to":"w1","delivery":"queued","reason":"it is closed"}`,
			pfmcall.Result{Status: "queued", Message: "queued to w1: it is closed"},
		},
	} {
		got, err := CallResult([]byte(test.data))
		if err != nil || got != test.want {
			t.Fatalf("CallResult(%s) = %+v, %v; want %+v", test.data, got, err, test.want)
		}
	}
}
