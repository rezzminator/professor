package hookentry

import (
	"regexp"
	"strings"
)

const (
	// pcmGuardMaxPath bounds a path a program builds: no kernel takes a longer one.
	pcmGuardMaxPath = 4096
	// pcmGuardMaxReceiver bounds how far back an attribute's receiver is read; a longer one is no path read.
	pcmGuardMaxReceiver = 1024
)

// pcmGuardPySource is one python program, split into statements once, and what each of its names is bound
// to once read, so names built from names are each followed once. charge counts that work (pcmGuardBudget).
type pcmGuardPySource struct {
	code       string
	statements []string
	// flat is the statements with their inner newlines flattened: a bracketed one may span lines
	// (def f(\n p):), so each binder is counted there too.
	flat   string
	bound  map[pcmGuardPyName][]string
	charge func(int) bool
}

type pcmGuardPyName struct {
	name  string
	depth int
}

func pcmGuardPyRead(code string, charge func(int) bool) *pcmGuardPySource {
	statements := pcmGuardStatements(pcmGuardPyDecomment(code))
	flat := strings.ReplaceAll(strings.Join(statements, "\x00"), "\n", " ")
	return &pcmGuardPySource{
		code: code, statements: statements, flat: strings.ReplaceAll(flat, "\x00", "\n"),
		bound: map[pcmGuardPyName][]string{}, charge: charge,
	}
}

// pcmGuardPyBinding follows name to the value of its one binding.
func pcmGuardPyBinding(py *pcmGuardPySource, name string, depth int) (string, bool) {
	values, ok := pcmGuardPyBindings(py, name, depth)
	if !ok || len(values) != 1 {
		return "", false
	}
	return values[0], true
}

// pcmGuardPyBindings follows name to the value of each of its bindings. Every
// way python binds a name counts, over-counted rather than missed; a binding
// other than `name = value`, or none, leaves it unread.
func pcmGuardPyBindings(py *pcmGuardPySource, name string, depth int) ([]string, bool) {
	at := pcmGuardPyName{name, depth}
	values, known := py.bound[at]
	if !known {
		values = pcmGuardPyBound(py, name, depth)
		py.bound[at] = values
	}
	return values, len(values) > 0
}

// pcmGuardPyBound reads what pcmGuardPyBindings remembers, none when unread.
func pcmGuardPyBound(py *pcmGuardPySource, name string, depth int) []string {
	if !py.charge(pcmGuardNameCost * len(py.code)) {
		return nil
	}
	quoted := regexp.QuoteMeta(name)
	word := regexp.MustCompile(`\b` + quoted + `\b`)
	assigned := 0
	var rhs []string
	for _, stmt := range py.statements {
		eqs := pcmGuardAssigns(stmt)
		if len(eqs) == 0 {
			continue
		}
		lhs := stmt[:eqs[len(eqs)-1]]
		hits := len(word.FindAllStringIndex(lhs, -1))
		assigned += hits
		if hits == 1 && len(eqs) == 1 && strings.TrimSpace(lhs) == name {
			rhs = append(rhs, stmt[eqs[0]+1:])
		}
	}
	// Text-wide, an assignment the statement split may have missed still counts.
	bound := max(assigned, len(pcmGuardBinder(pcmGuardPyAssign, quoted).FindAllStringIndex(py.code, -1)))
	for _, binder := range pcmGuardPyBinders {
		re := pcmGuardBinder(binder, quoted)
		bound += max(len(re.FindAllStringIndex(py.code, -1)), len(re.FindAllStringIndex(py.flat, -1)))
	}
	if bound == 0 || bound != len(rhs) {
		return nil
	}
	values := make([]string, 0, len(rhs))
	for _, each := range rhs {
		value, ok := pcmGuardPyValue(py, each, depth+1)
		if !ok {
			return nil
		}
		values = append(values, value)
	}
	return values
}
