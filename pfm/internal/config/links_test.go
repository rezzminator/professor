package config

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestValidateLinkName(t *testing.T) {
	for _, row := range []struct {
		name string
		want string
	}{
		{"devbox", ""},
		{"mac-2", ""},
		{"seats", ""},
		{"", "link names cannot be empty"},
		{"bad:name", "link names cannot contain ':'"},
		{"dev box", "link names cannot contain whitespace"},
		{"dev\tbox", "link names cannot contain whitespace"},
		{"seat", `link names cannot be "seat": seat: addresses a durable seat`},
		{"SEAT", `link names cannot be "SEAT": seat: addresses a durable seat`},
	} {
		got := ""
		if err := ValidateLinkName(row.name); err != nil {
			got = err.Error()
		}
		if got != row.want {
			t.Errorf("ValidateLinkName(%q) = %q, want %q", row.name, got, row.want)
		}
	}
}

func TestValidateLinkHost(t *testing.T) {
	for _, row := range []struct {
		host string
		want string
	}{
		{"devbox", ""},
		{"user@10.0.0.2", ""},
		{"", "ssh host cannot be empty"},
		{"-oProxyCommand=x", `ssh host "-oProxyCommand=x" cannot start with '-'`},
		{"dev box", `ssh host "dev box" cannot contain whitespace`},
	} {
		got := ""
		if err := ValidateLinkHost(row.host); err != nil {
			got = err.Error()
		}
		if got != row.want {
			t.Errorf("ValidateLinkHost(%q) = %q, want %q", row.host, got, row.want)
		}
	}
}

func TestLoadLinks(t *testing.T) {
	devbox := Link{Host: "devbox", PFM: "/opt/pfm/bin/pfm", Self: "devbox", Protocol: 1, Version: "0.103.0-alpha"}
	for _, row := range []struct {
		name      string
		body      string
		wantSelf  string
		wantLinks map[string]Link
		wantErr   string
	}{
		{name: "unset", body: `{"version":2}`},
		{name: "null self, empty links", body: `{"version":2,"self":null,"links":{}}`, wantLinks: map[string]Link{}},
		{
			name:      "set",
			body:      `{"version":2,"self":"mac","links":{"devbox":{"host":"devbox","pfm":"/opt/pfm/bin/pfm","self":"devbox","protocol":1,"version":"0.103.0-alpha"}}}`,
			wantSelf:  "mac",
			wantLinks: map[string]Link{"devbox": devbox},
		},
		{name: "colon name", body: `{"version":2,"links":{"a:b":{"host":"h","pfm":"/p"}}}`, wantErr: "links.a:b: link names cannot contain ':'"},
		{name: "relative pfm", body: `{"version":2,"links":{"a":{"host":"h","pfm":"pfm"}}}`, wantErr: `links.a: pfm path "pfm" is not absolute`},
		{name: "seat self", body: `{"version":2,"self":"seat"}`, wantErr: `self: link names cannot be "seat"`},
		{name: "unknown link key", body: `{"version":2,"links":{"a":{"host":"h","pfm":"/p","port":22}}}`, wantErr: `unknown field "port"`},
	} {
		t.Run(row.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(row.body), 0o600); err != nil {
				t.Fatal(err)
			}
			loaded, err := Load(path, t.TempDir(), nil)
			if row.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), row.wantErr) {
					t.Fatalf("Load(%s) err = %v, want it to name %q", path, err, row.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Self != row.wantSelf || !reflect.DeepEqual(loaded.Links, row.wantLinks) {
				t.Fatalf(
					"Load(%s) = self %q links %#v, want %q %#v",
					path,
					loaded.Self,
					loaded.Links,
					row.wantSelf,
					row.wantLinks,
				)
			}
		})
	}
}

func TestWriteLinksKeepsOtherKeysAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte(`{"version":2,"theme":"mono","installPing":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	loaded, err := Load(path, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	links := map[string]Link{"devbox": {Host: "devbox", PFM: "/opt/pfm", Self: "dev", Protocol: 1, Version: "1.0.0"}}
	if err := WriteLinks(loaded, "mac", links); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Self != "mac" || !reflect.DeepEqual(again.Links, links) || again.Theme != "mono" || again.InstallPing {
		t.Fatalf(
			"after WriteLinks %s: self %q links %#v theme %q ping %t",
			path,
			again.Self,
			again.Links,
			again.Theme,
			again.InstallPing,
		)
	}
	if err := WriteLinks(again, "", nil); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(content, &top); err != nil {
		t.Fatal(err)
	}
	_, hasSelf := top[KeySelf]
	_, hasLinks := top[KeyLinks]
	if hasSelf || hasLinks || len(top) == 0 {
		t.Fatalf("%s keys %v: want self and links removed, every other key kept", path, slices.Sorted(maps.Keys(top)))
	}
	if err := WriteLinks(again, "", map[string]Link{"bad:name": {Host: "h", PFM: "/p"}}); err == nil ||
		err.Error() != "link bad:name: link names cannot contain ':'" {
		t.Fatalf("WriteLinks(bad:name) err = %v", err)
	}
}
