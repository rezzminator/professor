package link

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestEachKeepsLinkOrderAndEachFailure(t *testing.T) {
	links := []Named{
		{Name: "a", Link: config.Link{Host: "ha"}},
		{Name: "b", Link: config.Link{Host: "hb"}},
		{Name: "c", Link: config.Link{Host: "hc"}},
	}
	release := make(chan struct{})
	outcomes := Each(context.Background(), clock.NewFake(time.Unix(0, 0)), time.Minute, links,
		func(_ context.Context, name string, link config.Link) (string, error) {
			if name == "a" {
				<-release // a answers only once c has: no link waits on another
			}
			if name == "c" {
				close(release)
			}
			if name == "b" {
				return "", errors.New("b down")
			}
			return link.Host, nil
		})
	got := make([]string, len(outcomes))
	for index, outcome := range outcomes {
		got[index] = outcome.Link + "=" + outcome.Value
		if outcome.Err != nil {
			got[index] += " " + outcome.Err.Error()
		}
	}
	if want := []string{"a=ha", "b= b down", "c=hc"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Each = %q, want %q", got, want)
	}
}

func TestListChats(t *testing.T) {
	rows := []struct {
		all  bool
		want string
	}{
		{
			all:  false,
			want: "PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--repo' '.professor'",
		},
		{
			all:  true,
			want: "PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--all'",
		},
	}
	for _, row := range rows {
		var command string
		client, _ := fakeSSH(func(_, remote string) (deps.RunResult, error) {
			command = remote
			return deps.RunResult{
				Stdout: []byte(
					`{"protocol":1,"self":"devbox","chats":[{"name":"builder","session":"abc","state":"idle","address":"seat:7"},{"name":"old","session":"def","state":"idle"}],"stderr":"warn\n"}`,
				),
			}, nil
		})
		got, err := client.ListChats(context.Background(), "dev", devbox, row.all, ".professor")
		want := Listing{
			Chats: []Chat{
				{Machine: "dev", Name: "builder", Session: "abc", State: "idle", Address: "dev:seat:7"},
				{Machine: "dev", Name: "old", Session: "def", State: "idle"}, // a linked pfm without addresses
			},
			Stderr: "warn\n",
		}
		if err != nil || !reflect.DeepEqual(got, want) || command != row.want {
			t.Fatalf(
				"ListChats(all=%v) = (%#v, %v) running %q, want %#v running %q",
				row.all,
				got,
				err,
				command,
				want,
				row.want,
			)
		}
	}
}
