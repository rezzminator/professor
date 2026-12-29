// Command breaks writes, for each statement on the changed lines of a Go file, a copy of the file with that one
// statement broken: a condition negated, a loop left at once, a call or an assignment never made, a value
// replaced by its type's zero or, for a literal, by its neighbour. scripts/check/breaks.py builds each copy over
// the original and asks the changed tests whether they notice.
//
//	breaks OUT < [{"path": "/abs/file.go", "lines": [[from, to], …]}, …]
//
// It prints one JSON line a statement, {"path", "line", "what", "file"}; a statement it knows no break for has no
// "file". A file that does not parse ends it with exit 1.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// zeroFunc is added to every copy: its call keeps the names and imports of the value it replaces in use.
const zeroFunc = "\nfunc checkBreakZero[T any](T) (zero T) { return zero }\n"

type source struct {
	Path  string   `json:"path"`
	Lines [][2]int `json:"lines"`
}

type broken struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	What string `json:"what"`
	File string `json:"file,omitempty"`
}

// edit replaces the bytes from from to to.
type edit struct {
	from, to int
	text     string
}

type file struct {
	source
	text  []byte
	set   *token.FileSet
	found []found
}

type found struct {
	line  int
	what  string
	edits []edit
}

func main() {
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "breaks:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	var sources []source
	if err := json.NewDecoder(os.Stdin).Decode(&sources); err != nil {
		return err
	}
	print, number := json.NewEncoder(os.Stdout), 0
	for _, one := range sources {
		text, err := os.ReadFile(one.Path)
		if err != nil {
			return err
		}
		this := &file{source: one, text: text, set: token.NewFileSet()}
		tree, err := parser.ParseFile(this.set, one.Path, text, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		this.look(tree)
		sort.SliceStable(this.found, func(a, b int) bool { return this.found[a].line < this.found[b].line })
		for _, statement := range this.found {
			row := broken{Path: one.Path, Line: statement.line, What: statement.what}
			if len(statement.edits) > 0 {
				number++
				row.File = filepath.Join(out, fmt.Sprintf("break-%d.go", number))
				if err := os.WriteFile(row.File, this.with(statement.edits), 0o600); err != nil {
					return err
				}
			}
			if err := print.Encode(row); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *file) with(edits []edit) []byte {
	sort.Slice(edits, func(a, b int) bool { return edits[a].from < edits[b].from })
	var out strings.Builder
	at := 0
	for _, one := range edits {
		out.Write(f.text[at:one.from])
		out.WriteString(one.text)
		at = one.to
	}
	out.Write(f.text[at:])
	return []byte(out.String() + zeroFunc)
}

func (f *file) at(pos token.Pos) int { return f.set.Position(pos).Offset }

func (f *file) say(node ast.Node) string { return string(f.text[f.at(node.Pos()):f.at(node.End())]) }

// changed says whether a line from the first to the last of a stretch is one of the changed ones.
func (f *file) changed(from, to token.Pos) bool {
	first, last := f.set.Position(from).Line, f.set.Position(to).Line
	for _, lines := range f.Lines {
		if first <= lines[1] && last >= lines[0] {
			return true
		}
	}
	return false
}

func (f *file) add(node ast.Node, what string, edits ...edit) {
	f.found = append(f.found, found{line: f.set.Position(node.Pos()).Line, what: what, edits: edits})
}

func (f *file) wrap(node ast.Node, before, after string) []edit {
	from, to := f.at(node.Pos()), f.at(node.End())
	return []edit{{from, from, before}, {to, to, after}}
}

func (f *file) never(node ast.Node, what string) {
	f.add(node, what, f.wrap(node, "if false { ", " }")...)
}

func (f *file) look(tree *ast.File) {
	listed := map[ast.Node]bool{} // statements of a block: a statement may follow them
	ast.Inspect(tree, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.BlockStmt:
			f.list(listed, node.List)
		case *ast.CaseClause:
			f.list(listed, node.Body)
			if len(node.List) > 0 && f.changed(node.Case, node.Colon) {
				f.add(node, "the case changed")
			}
		case *ast.CommClause:
			f.list(listed, node.Body)
		case *ast.IfStmt:
			if f.changed(node.Pos(), node.Body.Lbrace) {
				f.add(node, "condition negated", f.wrap(node.Cond, "!(", ")")...)
			}
		case *ast.ForStmt:
			f.loop(node, node.Body)
		case *ast.RangeStmt:
			f.loop(node, node.Body)
		case *ast.ReturnStmt:
			if len(node.Results) > 0 && f.changed(node.Pos(), node.End()) {
				f.add(node, "another value returned", f.others(node.Results)...)
			}
		case *ast.ExprStmt:
			if listed[node] && f.changed(node.Pos(), node.End()) {
				f.never(node, "call left out")
			}
		case *ast.GoStmt, *ast.DeferStmt, *ast.SendStmt, *ast.IncDecStmt:
			if listed[node] && f.changed(node.Pos(), node.End()) {
				f.never(node, "statement left out")
			}
		case *ast.AssignStmt:
			if f.changed(node.Pos(), node.End()) {
				f.assign(node, listed[node])
			}
		case *ast.ValueSpec:
			if len(node.Values) > 0 && f.changed(node.Pos(), node.End()) {
				f.add(node, "another value declared", f.others(node.Values)...)
			}
		}
		return true
	})
}

func (f *file) list(listed map[ast.Node]bool, statements []ast.Stmt) {
	for _, statement := range statements {
		listed[statement] = true
	}
}

func (f *file) loop(node ast.Stmt, body *ast.BlockStmt) {
	if f.changed(node.Pos(), body.Lbrace) {
		at := f.at(body.Lbrace) + 1
		f.add(node, "loop left at once", edit{at, at, " if true { break };"})
	}
}

func (f *file) assign(node *ast.AssignStmt, listed bool) {
	if node.Tok != token.DEFINE {
		if listed {
			f.never(node, "assignment left out")
		} else {
			f.add(node, "assignment in a statement's head")
		}
		return
	}
	if !listed {
		return // the head of an if, for or switch, whose own break stands for it
	}
	var after strings.Builder
	for _, name := range node.Lhs {
		if text := f.say(name); text != "_" {
			fmt.Fprintf(&after, "; %s = checkBreakZero(%s)", text, text)
		}
	}
	at := f.at(node.End())
	f.add(node, "value emptied", edit{at, at, after.String()})
}

// others gives each expression another value of its type; nil stays, its type unknown here.
func (f *file) others(values []ast.Expr) []edit {
	var edits []edit
	for _, value := range values {
		from, to := f.at(value.Pos()), f.at(value.End())
		if literal, ok := value.(*ast.BasicLit); ok {
			edits = append(edits, edit{from, to, neighbour(literal)})
			continue
		}
		switch f.say(value) {
		case "nil":
		case "true":
			edits = append(edits, edit{from, to, "false"})
		case "false":
			edits = append(edits, edit{from, to, "true"})
		default:
			edits = append(edits, f.wrap(value, "checkBreakZero(", ")")...)
		}
	}
	return edits
}

func neighbour(literal *ast.BasicLit) string {
	switch literal.Kind {
	case token.STRING:
		text, err := strconv.Unquote(literal.Value)
		if err != nil {
			return literal.Value
		}
		return strconv.Quote(text + "-broken")
	case token.CHAR:
		return "(" + literal.Value + " ^ 1)"
	default:
		return "(" + literal.Value + " + 1)"
	}
}
