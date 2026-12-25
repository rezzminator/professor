package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// zones is what one run writes down for its wrappers: the roots the rules are spelled against.
type zones struct {
	checkout string // the repository root, physical
	goroot   string
	systmp   string // the system temp directory, physical
}

func zonesPath(out string) string { return filepath.Join(out, "zones.tsv") }

func filesPath(out string) string { return filepath.Join(out, "files.z") }

// write stores the zones and the checkout's file list, NUL-separated and relative to it, in out.
func (z zones) write(out string, files []byte) error {
	if err := os.WriteFile(filesPath(out), files, 0o644); err != nil {
		return fmt.Errorf("write the checkout file list: %w", err)
	}
	rows := fmt.Sprintf("checkout\t%s\ngoroot\t%s\nsystmp\t%s\n", z.checkout, z.goroot, z.systmp)
	if err := os.WriteFile(zonesPath(out), []byte(rows), 0o644); err != nil {
		return fmt.Errorf("write the zones: %w", err)
	}
	return nil
}

func readZones(out string) (zones, error) {
	body, err := os.ReadFile(zonesPath(out))
	if err != nil {
		return zones{}, fmt.Errorf("read the zones: %w", err)
	}
	values := map[string]string{}
	for line := range strings.Lines(string(body)) {
		key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		values[key] = value
	}
	z := zones{checkout: values["checkout"], goroot: values["goroot"], systmp: values["systmp"]}
	if z.checkout == "" || z.goroot == "" || z.systmp == "" {
		return zones{}, fmt.Errorf("%s names no checkout, goroot or systmp", zonesPath(out))
	}
	return z, nil
}

// readFiles is the checkout's file list as absolute paths; an empty one is an error, never "no file".
func (z zones) readFiles(out string) (map[string]struct{}, error) {
	body, err := os.ReadFile(filesPath(out))
	if err != nil {
		return nil, fmt.Errorf("read the checkout file list: %w", err)
	}
	files := map[string]struct{}{}
	for rel := range bytes.SplitSeq(body, []byte{0}) {
		if len(rel) > 0 {
			files[z.checkout+"/"+string(rel)] = struct{}{}
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("the checkout file list %s is empty", filesPath(out))
	}
	return files, nil
}

// ancestors is every directory above path, the filesystem root last.
func ancestors(path string) []string {
	var found []string
	for parent := filepath.Dir(path); parent != path; path, parent = parent, filepath.Dir(parent) {
		found = append(found, parent)
	}
	return found
}

// allowRow is one row of the allow file: a glob whose `*` crosses `/`.
type allowRow struct {
	prefix string // the glob up to its first wildcard, the cheap test before the expression
	glob   *regexp.Regexp
	mode   string // r, rw or absent
}

func (row allowRow) matches(path string) bool {
	return strings.HasPrefix(path, row.prefix) && row.glob.MatchString(path)
}

func newAllowRow(glob, mode string) (allowRow, error) {
	pattern := strings.NewReplacer(`\*`, `.*`, `\?`, `.`).Replace(regexp.QuoteMeta(glob))
	compiled, err := regexp.Compile(`(?s)^` + pattern + `$`)
	if err != nil {
		return allowRow{}, err
	}
	prefix := glob
	if at := strings.IndexAny(glob, "*?"); at >= 0 {
		prefix = glob[:at]
	}
	return allowRow{prefix: prefix, glob: compiled, mode: mode}, nil
}

func (z zones) allowPath() string {
	return filepath.Join(z.checkout, "pfm", ".arch", "unit-proof-allow.txt")
}

// readAllow reads the allow file: `{glob}⇥{r|rw|absent}⇥{reason}`, a leading `{checkout}` or `{out}` standing
// for that root, a leading `{above}` for each directory above the checkout. An unreadable file, a mode it
// does not know, a missing reason or a `[…]` class, which the glob does not have, is an error.
func (z zones) readAllow(out string) ([]allowRow, error) {
	body, err := os.ReadFile(z.allowPath())
	if err != nil {
		return nil, fmt.Errorf("read the allow file: %w", err)
	}
	if strings.ContainsAny(z.checkout+out, "*?") {
		return nil, fmt.Errorf("the checkout %s or the out directory %s holds a glob character", z.checkout, out)
	}
	var rows []allowRow
	number := 0
	for line := range strings.Lines(string(body)) {
		number++
		line = strings.TrimSuffix(line, "\n")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || (parts[1] != "r" && parts[1] != "rw" && parts[1] != "absent") ||
			strings.TrimSpace(parts[2]) == "" || strings.Contains(parts[0], "[") {
			return nil, fmt.Errorf(
				"allow row without a reason or mode, or with a class, %s:%d: %s",
				z.allowPath(),
				number,
				line,
			)
		}
		globs := []string{strings.NewReplacer("{checkout}", z.checkout, "{out}", out).Replace(parts[0])}
		if rest, above := strings.CutPrefix(parts[0], "{above}"); above {
			// one row per directory above the checkout, the filesystem root last: a walk up from it passes
			// them all, however deep the checkout sits
			globs = globs[:0]
			for _, dir := range ancestors(z.checkout) {
				globs = append(globs, strings.TrimSuffix(dir, "/")+rest)
			}
		}
		for _, glob := range globs {
			row, err := newAllowRow(glob, parts[1])
			if err != nil {
				return nil, fmt.Errorf("allow row %s:%d: %w", z.allowPath(), number, err)
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}
