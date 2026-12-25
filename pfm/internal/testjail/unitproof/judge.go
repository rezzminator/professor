package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// access is what a call does with a path.
type access byte

const (
	reads  access = 'r'
	writes access = 'w'
)

// ruling is one path's standing under the rules.
type ruling byte

const (
	reaches  ruling = iota // outside every zone
	allowed                // inside one, for the rest of the run
	ifAbsent               // allowed only while nothing is there: looked up again at every call
)

// ownedName is the directories testjail makes directly under the system temp directory (os.MkdirTemp: a
// prefix, then digits): its short roots (j), the unit net (u) and the jail homes (testjail.go, unitnet.go),
// plus the empty process table the installer's TestMain makes before testjail.Run and removes after it
// (internal/installer/testmain_test.go). Any other directory a traced task makes there is not the run's:
// in a sterile fence it would be new, and owning it would hide the host reach a lived-in machine shows.
var ownedName = regexp.MustCompile(`^(j|u|pfm-jail-home-|pfm-jail-engine-sync-|installer-proc-)\d+$`)

var (
	ownDescriptor = regexp.MustCompile(`^/(self|thread-self)/fd/\d+$`) // under the process filesystem's root
	ownTerminal   = regexp.MustCompile(`^/dev/pts/\d+$`)
)

// shortcut: once a run opened the master, every /dev/pts/N is taken for its own pair (the number cannot be
// read at the open's notification); pair them when a test is found reaching a foreign terminal.
const terminalMaster = "/dev/ptmx"

// kernelMappings are the entries of the process's own memory map the Go CPU profiler (the test profile) opens
// as files to read their build id: the kernel's own are no files, so the open is a name in the package
// directory, not a path.
var kernelMappings = []string{"[vdso]", "[vsyscall]", "[vvar]", "[vvar_vclock]"}

// unnamedStep stands for one directory too deep to name, under the nearest directory above it that has a name.
const unnamedStep = "…"

// asked is one path a call names.
type asked struct {
	dir  string // the directory a relative or empty path starts from
	path string // as the call spells it
	mode access
	void bool // the call passes no path at all: it names dir
}

type pathMode struct {
	path string
	mode access
}

// judge holds one traced process's rules and what it reached.
type judge struct {
	zones
	out, pkgdir, binary string
	proc                string // the process filesystem's root
	files, dirs         map[string]struct{}
	readExact           map[string]struct{}
	readRoots           []string
	allow               []allowRow
	owned               map[string]struct{} // the run-made directories, by path
	ownTerminals        bool                // it opened the pseudo-terminal master: its /dev/pts/N are its own pair
	memo                map[pathMode]ruling
	looked              map[string]struct{} // every path of the checkout it asked for, relative, `?` for an unnamed one
	started             bool                // its own first exec went by
	reach               map[reachKey]*reachRow
	blind               int // calls that could not be judged
	firstBlind          string
}

func newJudge(out, pkgdir, binary string) (*judge, error) {
	z, err := readZones(out)
	if err != nil {
		return nil, err
	}
	j := &judge{
		zones: z, out: out, pkgdir: pkgdir, binary: binary, proc: processRoot,
		dirs: map[string]struct{}{}, readExact: map[string]struct{}{}, owned: map[string]struct{}{},
		memo: map[pathMode]ruling{}, looked: map[string]struct{}{}, reach: map[reachKey]*reachRow{},
	}
	if j.files, err = z.readFiles(out); err != nil {
		return nil, err
	}
	if j.allow, err = z.readAllow(out); err != nil {
		return nil, err
	}
	for file := range j.files {
		for _, dir := range ancestors(file) {
			if _, known := j.dirs[dir]; known {
				break
			}
			j.dirs[dir] = struct{}{}
		}
	}
	j.readRoots = []string{z.goroot, j.proc, "/sys", "/dev", filepath.Dir(filepath.Dir(binary))}
	for _, exact := range []string{"/etc/localtime", "/etc/nsswitch.conf", "/etc/passwd", z.systmp} {
		j.readExact[exact] = struct{}{}
	}
	for _, root := range append([]string{testProfiles(j.out), z.checkout}, j.readRoots...) {
		for _, dir := range ancestors(root) {
			j.readExact[dir] = struct{}{}
		}
	}
	return j, nil
}

func under(p, root string) bool {
	return strings.HasPrefix(p, root) && (len(p) == len(root) || p[len(root)] == '/')
}

// isOwned reports a path in a directory the run made under the system temp directory.
func (j *judge) isOwned(p string) bool {
	if !under(p, j.systmp) || len(p) == len(j.systmp) {
		return false
	}
	rest := p[len(j.systmp)+1:]
	if end := strings.IndexByte(rest, '/'); end >= 0 {
		rest = rest[:end]
	}
	_, own := j.owned[p[:len(j.systmp)+1+len(rest)]]
	return own
}

// rule judges one path by the zones alone; memoized by allows, so it reads nothing that changes but owned
// and ownTerminals, which only ever turn a reach, never memoized, into an allowed path.
func (j *judge) rule(p string, mode access) ruling {
	switch {
	case p == "/dev/null" || p == terminalMaster || under(p, testProfiles(j.out)),
		// /proc/self/fd/N names a file this process already opened, judged at that open
		under(p, j.proc) && ownDescriptor.MatchString(p[len(j.proc):]),
		j.ownTerminals && ownTerminal.MatchString(p),
		mode == reads && path.Dir(p) == j.pkgdir && slices.Contains(kernelMappings, path.Base(p)):
		return allowed
	}
	absent := false
	for _, row := range j.allow {
		switch {
		case (mode == writes && row.mode != "rw") || !row.matches(p):
		case row.mode == "absent":
			absent = true
		default:
			return allowed
		}
	}
	if mode == reads && j.readable(p) {
		return allowed
	}
	if absent {
		return ifAbsent
	}
	return reaches
}

func (j *judge) readable(p string) bool {
	for _, set := range []map[string]struct{}{j.files, j.dirs, j.readExact} {
		if _, in := set[p]; in {
			return true
		}
	}
	// the one glob of the built-in zones, `*` crossing `/`
	return strings.HasPrefix(p, "/etc/ld.so.") ||
		slices.ContainsFunc(j.readRoots, func(root string) bool { return under(p, root) })
}

// allows judges one absolute path, clean, and writes down a path of the checkout as asked for.
func (j *judge) allows(p string, mode access) bool {
	if j.isOwned(p) {
		return true
	}
	key := pathMode{p, mode}
	verdict, known := j.memo[key]
	if !known {
		if under(p, j.checkout) {
			j.look(p)
		}
		if verdict = j.rule(p, mode); verdict != reaches {
			j.memo[key] = verdict
		}
	}
	return verdict == allowed || (verdict == ifAbsent && nothingAt(p))
}

// look writes down a path of the checkout; one with no name of its own is `?`.
func (j *judge) look(p string) {
	rel, err := filepath.Rel(j.checkout, p)
	if err != nil || strings.Contains(rel, "\n") || slices.Contains(strings.Split(rel, "/"), unnamedStep) {
		rel = "?"
	}
	j.looked[rel] = struct{}{}
}

// nothingAt reports that nothing, not even a dangling link, is at p; a look that failed any other way is no
// proof of absence.
func nothingAt(p string) bool {
	_, err := os.Lstat(p)
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// show spells a path for a row, the run's own roots as their tokens.
func (j *judge) show(p string) string {
	for _, root := range []struct{ path, token string }{{j.out, "{out}"}, {j.checkout, "{checkout}"}} {
		if under(p, root.path) {
			return root.token + p[len(root.path):]
		}
	}
	return p
}

// target is the absolute path a names, "" when it names none: every open refuses an empty path before it
// looks anything up.
func (a asked) target(call string) string {
	switch {
	case a.void || a.path == "":
		if !a.void && strings.HasPrefix(call, "open") && !strings.HasPrefix(call, "open_") {
			return ""
		}
		return a.dir
	case a.path[0] == '/':
		return path.Clean(a.path)
	default:
		return path.Join(a.dir, a.path)
	}
}
