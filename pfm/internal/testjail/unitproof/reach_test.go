package main

import (
	"os"
	"strings"
	"testing"
)

// asks is one call with one path, spelled as the call spells it.
func asks(name, dir, path string, mode access) request {
	return request{name: name, paths: []asked{{dir: dir, path: path, mode: mode}}}
}

func TestCallsBecomeReachRows(t *testing.T) {
	f := newProofFixture(t)
	pkgdir, srv, tmp := f.checkout+"/pfm/internal/x", "/srv", f.systmp
	own := func() request {
		return request{name: "execve", paths: []asked{{path: f.binary}}, argv: []string{f.binary}}
	}
	unix := func(name, dir, path string) request {
		return request{name: name, peer: path, unix: true, paths: []asked{{dir: dir, path: path, mode: writes}}}
	}
	dead := asks("openat", "", "/etc/hostname", reads)
	dead.alive = func() bool { return false }
	deadMkdir := asks("mkdirat", "", tmp+"/j7", writes)
	deadMkdir.alive = dead.alive
	twice := asks("renameat", "", srv+"/a", writes)
	twice.paths = append(twice.paths, asked{path: srv + "/b", mode: writes})
	herdr := func() request {
		return request{
			name: "execve", paths: []asked{{path: "/opt/herdr/bin/herdr"}},
			argv: []string{"/opt/herdr/bin/herdr", "integration", "install"},
		}
	}
	for _, tc := range []struct {
		name  string
		calls []request
		want  string // kind target count rows
		looks string // paths of the checkout asked for
	}{
		{"the binary's own exec is no row", []request{own()}, "", ""},
		{"its second exec is", []request{own(), own()}, "exec\tx.test\t1\n", ""},
		{"a started program is its words, counted", []request{own(), herdr(), herdr()}, "exec\therdr integration install\t2\n", ""},
		{
			"a program of no words is its path",
			[]request{own(), {name: "execve", paths: []asked{{path: "/bin/x"}}, argv: []string{}}},
			"exec\t/bin/x\t1\n", "",
		},
		{
			"a program is cut at 200 characters",
			[]request{own(), {name: "execve", paths: []asked{{path: "/a"}}, argv: []string{"/a", strings.Repeat("é", 300)}}},
			"exec\ta " + strings.Repeat("é", 198) + "\t1\n", "",
		},
		{"a foreign read and write", []request{
			asks("openat", "", "/etc/hostname", reads), asks("openat", "", "/etc/hostname", writes),
			asks("newfstatat", "", "/etc/hostname", reads),
		}, "read\t/etc/hostname\t2\nwrite\t/etc/hostname\t1\n", ""},
		{"both ends of a rename", []request{twice}, "write\t/srv/a\t1\nwrite\t/srv/b\t1\n", ""},
		{
			"a relative path starts from the directory it is given",
			[]request{asks("openat", srv, "../etc/./hostname", reads), asks("unlinkat", srv+"/d", "x", writes)},
			"read\t/etc/hostname\t1\nwrite\t/srv/d/x\t1\n", "",
		},
		{
			"an absolute path is cleaned before it is judged",
			[]request{asks("openat", "", "/sys/../etc//hostname", reads)},
			"read\t/etc/hostname\t1\n", "",
		},
		{"a relative chdir is no path, an absolute one is", []request{
			asks("chdir", srv, "dddd", reads), asks("chdir", "", "/srv/x", reads),
		}, "read\t/srv/x\t1\n", ""},
		{"an open of an empty path looks nothing up, a stat names its directory", []request{
			asks("openat", srv, "", reads), asks("open", srv, "", reads), asks("openat2", srv, "", reads),
			asks("newfstatat", srv, "", reads), asks("open_tree", srv, "", reads),
		}, "read\t/srv\t2\n", ""},
		{
			"a call of no path names its directory",
			[]request{{name: "utimensat", paths: []asked{{dir: srv, void: true, mode: writes}}}},
			"write\t/srv\t1\n", "",
		},
		{
			"the checkout's paths asked for",
			[]request{
				asks("openat", "", pkgdir+"/x.go", reads), asks("openat", "", f.checkout+"/pfm.config.json", reads),
				asks("openat", pkgdir, "[vdso]", reads), asks("openat", pkgdir+"/"+unnamedStep, "deep", reads),
				asks("openat", "", srv+"/"+unnamedStep+"/deep", reads), asks("openat", pkgdir, "a\nb", reads),
			},
			"read\t/srv/…/deep\t1\nread\t{checkout}/pfm.config.json\t1\n" +
				"read\t{checkout}/pfm/internal/x/a b\t1\nread\t{checkout}/pfm/internal/x/…/deep\t1\n",
			"?\npfm.config.json\npfm/internal/x/[vdso]\npfm/internal/x/x.go\n",
		},
		{"a file of the run's own", []request{asks("openat", "", f.out+"/tests.json", reads)}, "read\t{out}/tests.json\t1\n", ""},
		{"a directory testjail makes is the run's", []request{
			asks("openat", "", tmp+"/j41/early", reads), asks("mkdirat", "", tmp+"/j41", writes),
			asks("openat", "", tmp+"/j41/u7/a", writes), asks("openat", tmp+"/j41", "b", reads),
			asks("mkdir", "", tmp+"/u7", writes), asks("mkdir", "", tmp+"/pfm-jail-home-1", writes),
			asks("mkdir", "", tmp+"/pfm-jail-engine-sync-1", writes), asks("mkdir", "", tmp+"/installer-proc-1", writes),
			asks("openat", "", tmp+"/j411/a", writes), unix("bind", "", tmp+"/j41/s"), unix("connect", tmp+"/j41", "s"),
		}, "read\t{systmp}/j41/early\t1\nwrite\t{systmp}/j411/a\t1\n", ""},
		{"any other is not", []request{
			asks("mkdirat", "", tmp+"/tmux-1000", writes), asks("mkdirat", "", tmp+"/j", writes),
			asks("mkdirat", "", tmp+"/j4x", writes), asks("mkdirat", "", tmp+"/d/j4", writes),
			asks("openat", "", tmp+"/tmux-1000/x", reads), asks("mkdirat", "", srv+"/j4", writes),
		}, "read\t{systmp}/tmux-1000/x\t1\nwrite\t/srv/j4\t1\nwrite\t{systmp}/d/j4\t1\nwrite\t{systmp}/j\t1\n" +
			"write\t{systmp}/j4x\t1\nwrite\t{systmp}/tmux-1000\t1\n", ""},
		{"one that was there before is not", []request{
			asks("mkdirat", "", tmp+"/j99", writes), asks("openat", "", tmp+"/j99/x", reads),
		}, "read\t{systmp}/j99/x\t1\nwrite\t{systmp}/j99\t1\n", ""},
		{"a terminal is the binary's own only once it opened the master", []request{
			asks("openat", "", "/dev/pts/3", writes), asks("newfstatat", "", "/dev/ptmx", reads),
			asks("openat", "", "/dev/pts/3", writes), asks("openat", "", "/dev/ptmx", writes),
			asks("openat", "", "/dev/pts/3", writes), asks("openat", "", "/dev/tty", writes),
		}, "write\t/dev/pts/3\t2\nwrite\t/dev/tty\t1\n", ""},
		{"sockets", []request{
			{name: "connect"},
			{name: "connect", peer: "192.0.2.1:80"},
			{name: "bind", peer: "@abstract"},
			unix("connect", "", tmp+"/tmux-1000/default"), unix("bind", pkgdir, "s"),
		}, "socket\t{systmp}/tmux-1000/default\t1\nsocket\t192.0.2.1:80\t1\nsocket\t@abstract\t1\n" +
			"socket\t{checkout}/pfm/internal/x/s\t1\n", ""},
		{"a task killed inside its call ran nothing", []request{
			dead, deadMkdir, asks("openat", "", tmp+"/j7/x", reads),
		}, "read\t{systmp}/j7/x\t1\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFixture(t, tmp+"/j99/there", "")
			j, err := newJudge(f.out, pkgdir, f.binary)
			if err != nil {
				t.Fatal(err)
			}
			for i := range tc.calls {
				r := &tc.calls[i]
				if r.alive == nil {
					r.alive = func() bool { return true }
				}
				switch r.name {
				case "execve":
					j.exec(r)
				case "connect", "bind":
					j.socket(r)
				default:
					j.call(r)
				}
			}
			if err := j.write("s"); err != nil {
				t.Fatal(err)
			}
			var rows strings.Builder
			for line := range strings.Lines(readFixture(t, f.out+"/reach/s.tsv")) {
				rows.WriteString(line[:strings.LastIndexByte(line, '\t')] + "\n")
			}
			expect(t, "rows", rows.String(), strings.ReplaceAll(tc.want, "{systmp}", tmp))
			expect(t, "checkout paths", readFixture(t, f.out+"/reads/s.tsv"), tc.looks)
		})
	}
}

// A row's last cell shows the first call that made it, on one line.
func TestARowSamplesItsCall(t *testing.T) {
	for _, tc := range []struct {
		call request
		want string
	}{
		{asks("openat", "", "/etc/hostname", reads), `openat("/etc/hostname", read)`},
		{asks("unlinkat", "/srv", "a\tb", writes), `unlinkat(</srv>, "a\tb", write)`},
		{request{name: "utimensat", paths: []asked{{dir: "/srv", void: true, mode: writes}}}, `utimensat(</srv>, NULL, write)`},
		{request{name: "execve", paths: []asked{{path: "/bin/x"}}, argv: []string{"x", "y z"}}, `execve("/bin/x", ["x" "y z"])`},
		{request{name: "connect", peer: "192.0.2.1:80"}, `connect(192.0.2.1:80)`},
		{
			request{name: "bind", peer: "/s", unix: true, paths: []asked{{path: "/s", mode: writes}}}, `bind("/s")`,
		},
		{asks("openat", "", "/"+strings.Repeat("a", 400), reads), `openat("/` + strings.Repeat("a", 291)},
	} {
		expect(t, tc.call.name, tc.call.text(), tc.want)
	}
}

func TestACallThatCannotBeJudgedIsAnError(t *testing.T) {
	var j judge
	if err := j.err(); err != nil {
		t.Fatalf("no blind call: %v", err)
	}
	j.fail("openat: %v", os.ErrPermission)
	j.fail("stat: lost")
	expect(t, "error", j.err().Error(), "2 calls could not be judged, first openat: permission denied")
}
