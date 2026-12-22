package link

import (
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

func TestParseAddress(t *testing.T) {
	devbox := config.Link{Host: "devbox", PFM: "/opt/pfm"}
	cfg := config.LinkConfig{Self: "laptop", Links: map[string]config.Link{"devbox": devbox}}
	rows := []struct {
		target   string
		wantLink string
		wantChat string
		wantErr  string
	}{
		{target: "builder", wantChat: "builder"},
		{target: "devbox:builder", wantLink: "devbox", wantChat: "builder"},
		{target: "devbox:seat:abc", wantLink: "devbox", wantChat: "seat:abc"},
		{target: "seat:abc", wantChat: "seat:abc"},
		{target: "SEAT:abc", wantChat: "SEAT:abc"},
		{target: "/tmp/sock:1", wantChat: "/tmp/sock:1"},
		{target: "fix: the tests", wantChat: "fix: the tests"},
		{target: "two words:x", wantChat: "two words:x"},
		{target: "mac:builder", wantChat: "mac:builder"},
		{target: "COSMOS:x", wantChat: "COSMOS:x"},
		{target: "laptop:BLOG", wantChat: "BLOG"},
		{target: "laptop:", wantChat: "laptop:"},
		{target: "devbox:", wantChat: "devbox:", wantErr: "devbox:: no chat after the link name"},
	}
	for _, row := range rows {
		got, err := ParseAddress(cfg, row.target)
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if got.Link != row.wantLink || got.Chat != row.wantChat || gotErr != row.wantErr {
			t.Errorf(
				"ParseAddress(%q) = (%q, %q, %q), want (%q, %q, %q)",
				row.target,
				got.Link,
				got.Chat,
				gotErr,
				row.wantLink,
				row.wantChat,
				row.wantErr,
			)
		}
		if row.wantLink != "" && (got.Remote != devbox || got.String() != row.target) {
			t.Errorf(
				"ParseAddress(%q) = remote %#v string %q, want %#v and the target back",
				row.target,
				got.Remote,
				got.String(),
				devbox,
			)
		}
	}
}

func TestSeatIsNoLinkName(t *testing.T) {
	handle := strings.TrimSuffix(naming.SeatPrefix, ":")
	want := `link names cannot be "seat": seat: addresses a durable seat`
	if err := config.ValidateLinkName(handle); err == nil || err.Error() != want {
		t.Fatalf("ValidateLinkName(%q) = %v, want %q", handle, err, want)
	}
}
