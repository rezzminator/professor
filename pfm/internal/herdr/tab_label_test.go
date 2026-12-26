package herdr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Lone pane takes the label; same label or shared tab (ErrTabNotSole) is left; bad get/rename errors.
func TestLabelSoleTab(t *testing.T) {
	for _, test := range []struct {
		name, tab, label string
		panes            int
		refuse           string
		wantMethods      []string
		wantErr          string
		answer           string
		wantIs           error
	}{
		{"a sole-pane tab takes the label", "w1:t1", "1", 1, "", []string{"tab.get", "tab.rename:Fix It"}, "", "", nil},
		{"a tab already labelled is left alone", "w1:t1", "Fix It", 1, "", []string{"tab.get"}, "", "", nil},
		{"a shared tab keeps its label", "w1:t1", "1", 2, "", []string{"tab.get"}, "not alone", "", ErrTabNotSole},
		{
			"a tab.get answering another tab is an error", "w1:t1", "1", 1, "",
			[]string{"tab.get"},
			"tab.get for w1:t1 returned tab w1:t9", "w1:t9", nil,
		},
		{"no tab labels nothing", "", "1", 1, "", nil, "", "", nil},
		{
			"an unreadable tab is an error", "w1:t1", "1", 1, "tab.get",
			[]string{"tab.get"},
			"read: herdr refused tab.get", "", nil,
		},
		{
			"a refused relabel is an error", "w1:t1", "1", 1, "tab.rename",
			[]string{"tab.get", "tab.rename:Fix It"},
			`relabel "Fix It": herdr refused tab.rename`, "", nil,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var mu sync.Mutex
			var methods []string
			socket := serve(t, func(line string) string {
				var req struct {
					ID     string `json:"id"`
					Method string `json:"method"`
					Params struct {
						Tab   string `json:"tab_id"`
						Label string `json:"label"`
					} `json:"params"`
				}
				if err := json.Unmarshal([]byte(line), &req); err != nil {
					return `{"ok":false,"error":{"code":"bad_request","message":"decode"}}`
				}
				mu.Lock()
				if req.Method == "tab.rename" {
					methods = append(methods, req.Method+":"+req.Params.Label)
				} else {
					methods = append(methods, req.Method)
				}
				mu.Unlock()
				if req.Params.Tab != test.tab {
					return fmt.Sprintf(`{"id":%q,"ok":false,"error":{"code":"tab_not_found","message":"x"}}`, req.ID)
				}
				if req.Method == test.refuse {
					return fmt.Sprintf(`{"id":%q,"ok":false,"error":{"code":"invalid_params","message":"no"}}`, req.ID)
				}
				if req.Method == "tab.get" {
					answer := test.tab
					if test.answer != "" {
						answer = test.answer
					}
					return fmt.Sprintf(
						`{"id":%q,"ok":true,"result":{"type":"tab_info",`+
							`"tab":{"tab_id":%q,"label":%q,"pane_count":%d}}}`,
						req.ID, answer, test.label, test.panes,
					)
				}
				return fmt.Sprintf(`{"id":%q,"ok":true,"result":{"type":"ok"}}`, req.ID)
			})
			var seq uint64
			err := LabelSoleTab(context.Background(), socket, test.tab, "Fix It", func() uint64 { seq++; return seq })
			if test.wantErr == "" && err != nil ||
				test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("err = %v, want %q", err, test.wantErr)
			}
			if test.wantIs != nil && !errors.Is(err, test.wantIs) {
				t.Fatalf("err = %v, want errors.Is %v", err, test.wantIs)
			}
			mu.Lock()
			defer mu.Unlock()
			eqSlice(t, methods, test.wantMethods, "requests")
		})
	}
}

// A corrupt record never blocks the label: named in the reporter log, read as empty, replaced.
func TestACorruptTabLabelRecordIsNamedAndReplaced(t *testing.T) {
	dir := t.TempDir()
	socket, tab := "/fake/herdr.sock", "w1:t1"
	path := filepath.Join(dir, fmt.Sprintf("tab-%x", sha256.Sum256([]byte(socket+"\x00"+tab)))) + ".json"
	must(t, os.WriteFile(path, []byte("{torn"), 0o600))
	var renamed []string
	call := func(_ context.Context, _ string, lines ...[]byte) ([]json.RawMessage, error) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Label string `json:"label"`
			} `json:"params"`
		}
		if err := json.Unmarshal(lines[0], &req); err != nil {
			return nil, err
		}
		if req.Method == "tab.rename" {
			renamed = append(renamed, req.Params.Label)
			return []json.RawMessage{json.RawMessage(`{"type":"ok"}`)}, nil
		}
		info := `{"type":"tab_info","tab":{"tab_id":"w1:t1","label":"1","pane_count":1}}`
		return []json.RawMessage{json.RawMessage(info)}, nil
	}
	var seq uint64
	must(t, writeSoleTabLabel(
		context.Background(), socket, dir, tab, "Fix It", true, func() uint64 { seq++; return seq }, call,
	), "label over a corrupt record")
	eqSlice(t, renamed, []string{"Fix It"}, "renames, want [Fix It")
	if record, err := readTabLabel(path); err != nil || record.Base != "Fix It" {
		t.Fatalf("record %s after the label = %+v, %v; want base Fix It", path, record, err)
	}
	records, err := RecentErrors(dir, time.Time{})
	want := "decode tab label " + path + ": invalid character 't' looking for beginning of object key string; read as empty"
	if err != nil || len(records) != 1 || records[0].Session != tabLabelLogSession || records[0].Message != want {
		t.Fatalf("reporter log = %+v, %v; want one %q record %q", records, err, tabLabelLogSession, want)
	}
}

// Marks off: a SoleNamer tab follows its name bare, a user's Herdr label standing, blinker still reading.
func TestTabStatusOffStillNamesASoleNamersTab(t *testing.T) {
	for _, sole := range []bool{false, true} {
		f, dir := newTabStatusFixture(), t.TempDir()
		f.label = "6"
		d := tabObservation("blocked")
		d.Mode, d.SoleNamer, d.UserKnown = TabStatusOff, sole, true
		for _, step := range []struct{ user, name, want string }{
			{"", "LAB", "LAB"}, {"", "LABBER", "LABBER"}, {"Mine", "Later", "Mine"},
		} {
			if step.user != "" {
				f.label = step.user
			}
			before := f.label
			d.Name = step.name
			must(t, last3(reconcileTab(context.Background(), "endpoint", dir, d, 0, f.call)))
			want := step.want
			if !sole {
				want = before
			}
			eq(t, f.label, want, "sole namer %t, chat %q: the tab reads", sole, step.name)
		}
		painter := &indicatorPainter{socket: "endpoint", lockDir: dir, stderr: &bytes.Buffer{}, call: f.call}
		if _, err := painter.paintTabs(
			context.Background(),
			[]TabDecoration{d},
			0,
			true,
		); err != nil ||
			painter.hasTabs != sole {
			t.Fatalf("sole namer %t: the blinker goes on = %t, %v", sole, painter.hasTabs, err)
		}
	}
}
