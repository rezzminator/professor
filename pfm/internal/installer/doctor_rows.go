package installer

import (
	"fmt"
	"io"
)

// doctorRows prints the doctor rows that count, and counts them: each carries its level, FAIL or WARN, right after
// its subject, so the reader of `doctor: failures=N` finds the N rows. A row that counts nothing is printed as is.
type doctorRows struct {
	w                  io.Writer
	warnings, failures int
}

func (rows *doctorRows) fail(subject, format string, args ...any) {
	rows.failures++
	fmt.Fprintf(rows.w, "doctor: %s FAIL %s\n", subject, fmt.Sprintf(format, args...))
}

func (rows *doctorRows) warn(subject, format string, args ...any) {
	rows.warnings++
	fmt.Fprintf(rows.w, "doctor: %s WARN %s\n", subject, fmt.Sprintf(format, args...))
}

// add takes over what another check of the same report counted.
func (rows *doctorRows) add(warnings, failures int) {
	rows.warnings += warnings
	rows.failures += failures
}
