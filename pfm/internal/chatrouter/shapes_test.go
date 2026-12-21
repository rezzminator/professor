package chatrouter

import (
	"reflect"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/link"
)

func TestListingKeepsThisMachinesLiveChatsInPfmsShape(t *testing.T) {
	data := `{"chats":[` +
		`{"address":"w1","session_id":"s1","name":"w1","state":"busy","directory":"/h/app"},` +
		`{"address":"c2","session_id":"s2","name":"","state":"waiting","directory":"/h/app/sub"},` +
		`{"address":"w3","session_id":"s3","name":"w3","state":"ended","directory":"/h/app"},` +
		`{"address":"w4","session_id":"s4","name":"w4","state":"idle","directory":"/h/app"},` +
		`{"address":"w5","session_id":"s5","name":"w5","state":"idle","directory":"/elsewhere"}]}`
	rows, err := Listing([]byte(data), "mac", "/h", func(dir string) bool { return strings.HasPrefix(dir, "/h/app") })
	want := []link.Chat{
		{Machine: "mac", Name: "w1", Session: "s1", State: "working", Dir: "~/app"},
		{Machine: "mac", Name: "c2", Session: "s2", State: "blocked", Dir: "~/app/sub"},
		{Machine: "mac", Name: "w4", Session: "s4", State: "idle", Dir: "~/app"},
	}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("Listing = %+v, %v\nwant %+v", rows, err, want)
	}
	if _, err := Listing([]byte("not json"), "mac", "", nil); err == nil ||
		err.Error() != "read crosschat ls --json: invalid character 'o' in literal null (expecting 'u')" {
		t.Fatalf("Listing(malformed) error = %v", err)
	}
}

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
	} {
		got, err := CallResult([]byte(test.data))
		if err != nil || got != test.want {
			t.Fatalf("CallResult(%s) = %+v, %v; want %+v", test.data, got, err, test.want)
		}
	}
}
