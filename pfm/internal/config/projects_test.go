package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// doctor.ignoreProjects and projects.searchDirs are both lists of clean,
// distinct absolute paths: each loads, refuses a bad entry and round-trips.
func TestPathListKeysLoadValidateAndRoundTrip(t *testing.T) {
	keys := []struct {
		block, field, key string
		value             func(Config) []string
	}{
		{
			"doctor",
			"ignoreProjects",
			keyDoctorIgnoreProjects,
			func(c Config) []string { return c.Doctor.IgnoreProjects },
		},
		{"projects", "searchDirs", keyProjectsSearchDirs, func(c Config) []string { return c.Projects.SearchDirs }},
	}
	for _, key := range keys {
		for _, test := range []struct{ name, roots, err string }{
			{"valid", `"/work/old-project","/work/other"`, ""},
			{"explicit empty", "", ""},
			{"relative path", `"work/old-project"`, "[0] must be a clean absolute path"},
			{"nonclean path", `"/work/x/../old-project"`, "[0] must be a clean absolute path"},
			{"trailing slash", `"/work/old-project/"`, "[0] must be a clean absolute path"},
			{"duplicate", `"/work/old-project","/work/old-project"`, "[1] duplicate path"},
		} {
			t.Run(key.key+"/"+test.name, func(t *testing.T) {
				machine, err := loadTmuxConfig(t, `,"`+key.block+`":{"`+key.field+`":[`+test.roots+`]}`)
				if test.err != "" {
					if want := key.key + test.err; err == nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("error=%v, want one containing %q", err, want)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var want []string
				if err := json.Unmarshal([]byte("["+test.roots+"]"), &want); err != nil {
					t.Fatal(err)
				}
				if machine.Source(key.key) != SourceFile || !reflect.DeepEqual(key.value(machine), want) {
					t.Fatalf(
						"source=%s value=%#v, want file and %#v",
						machine.Source(key.key),
						key.value(machine),
						want,
					)
				}
				content, err := Marshal(machine, false)
				if err != nil {
					t.Fatal(err)
				}
				var document map[string]json.RawMessage
				var block map[string]json.RawMessage
				var got []string
				if err := json.Unmarshal(content, &document); err != nil {
					t.Fatalf("unmarshal %s: %v", content, err)
				}
				if err := json.Unmarshal(document[key.block], &block); err != nil {
					t.Fatalf("unmarshal %s block of %s: %v", key.block, content, err)
				}
				if err := json.Unmarshal(block[key.field], &got); err != nil {
					t.Fatalf("unmarshal %s of %s: %v", key.key, content, err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("marshalled %s=%#v, want %#v\n%s", key.key, got, want, content)
				}
			})
		}
	}
}

// doctor.ignorePlugins is a list of distinct plugin names, without their
// marketplace: it loads and round-trips, and a bad entry is refused.
func TestDoctorIgnorePluginsLoadsValidatesAndRoundTrips(t *testing.T) {
	const bad = "doctor.ignorePlugins[0] must be a plugin name, unpadded and without @marketplace"
	for _, test := range []struct{ name, names, err string }{
		{"valid", `"callmeter","thinking-harder"`, ""},
		{"empty", `""`, bad},
		{"padded", `" callmeter"`, bad},
		{"qualified", `"callmeter@professor"`, bad},
		{"repeated", `"callmeter","callmeter"`, "doctor.ignorePlugins[1] duplicate name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := loadTmuxConfig(t, `,"doctor":{"ignorePlugins":[`+test.names+`]}`)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("error=%v, want one containing %q", err, test.err)
				}
				return
			}
			want := []string{"callmeter", "thinking-harder"}
			if err != nil || !slices.Equal(got.Doctor.IgnorePlugins, want) ||
				got.Source(keyDoctorIgnorePlugins) != SourceFile {
				t.Fatalf("Load = %q from %q, %v", got.Doctor.IgnorePlugins, got.Source(keyDoctorIgnorePlugins), err)
			}
			if block := marshalDoctor(got); !reflect.DeepEqual(block["ignorePlugins"], want) {
				t.Fatalf("marshalled = %#v, want %q", block["ignorePlugins"], want)
			}
		})
	}
}
