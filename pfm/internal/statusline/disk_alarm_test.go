package statusline

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/diskspace"
)

func fakeVolume(t *testing.T, volume diskspace.Volume, err error) *[]string {
	t.Helper()
	var asked []string
	previous := diskspace.Of
	diskspace.Of = func(path string) (diskspace.Volume, error) {
		asked = append(asked, path)
		return volume, err
	}
	t.Cleanup(func() { diskspace.Of = previous })
	return &asked
}

func TestRenderFirstRowStartsWithTheDiskAlarmUnderTheFloor(t *testing.T) {
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	payload := []byte(`{"model":{"display_name":"Fable"},"transcript_path":` + strconv.Quote(transcript) + `}`)
	for _, testcase := range []struct {
		name   string
		volume diskspace.Volume
		prefix string
	}{
		{"one byte under", diskspace.Volume{Free: diskspace.Floor - 1}, "⚠ disk 24 GB free"},
		{"small volume", diskspace.Volume{Free: 18 << 30}, "⚠ disk 18 GB free"},
		{"at the floor", diskspace.Volume{Free: diskspace.Floor}, ""},
		{"large volume", diskspace.Volume{Free: 400 << 30}, ""},
	} {
		asked := fakeVolume(t, testcase.volume, nil)
		got, err := Render(context.Background(), payload, Runtime{Home: t.TempDir(), Columns: 120})
		if err != nil {
			t.Fatal(err)
		}
		first := strings.SplitN(got, "\n", 2)[0]
		if len(*asked) != 1 || (*asked)[0] != transcript {
			t.Errorf("%s: sized %v, want the transcript path", testcase.name, *asked)
		}
		if testcase.prefix == "" {
			plain := ansi.Strip(first)
			if strings.Contains(plain, "disk") || strings.HasPrefix(plain, " ") || strings.HasPrefix(plain, "│") {
				t.Errorf("%s: first row %q draws an alarm or separator", testcase.name, first)
			}
			continue
		}
		if want := reset + red + testcase.prefix + reset + sep; !strings.HasPrefix(first, want) {
			t.Errorf("%s: first row %q, want it to start with %q", testcase.name, first, want)
		}
	}
}

func TestDiskAlarmFallsBackAndNamesASizingFailure(t *testing.T) {
	asked := fakeVolume(t, diskspace.Volume{}, nil)
	for _, testcase := range []struct {
		runtime Runtime
		want    string
	}{
		{Runtime{ConfigDir: "/cfg", Home: "/srv/owner"}, "/cfg"},
		{Runtime{Home: "/srv/owner"}, "/srv/owner"},
	} {
		*asked = nil
		if got := diskAlarm(testcase.runtime, input{}); got != red+"⚠ disk 0 GB free"+reset {
			t.Errorf("alarm = %q", got)
		}
		if len(*asked) != 1 || (*asked)[0] != testcase.want {
			t.Errorf("sized %v, want [%s]", *asked, testcase.want)
		}
	}
	fakeVolume(t, diskspace.Volume{}, errors.New("statfs failed"))
	var warn bytes.Buffer
	if got := diskAlarm(Runtime{Home: "/srv/owner", Warn: &warn}, input{}); got != "" {
		t.Errorf("alarm on a sizing failure = %q, want none", got)
	}
	if want := "statusline: disk space of /srv/owner: statfs failed\n"; warn.String() != want {
		t.Errorf("warning = %q, want %q", warn.String(), want)
	}
}
