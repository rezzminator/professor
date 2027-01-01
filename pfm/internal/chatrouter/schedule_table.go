package chatrouter

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	scheduleTimeLayout  = "2006-01-02 15:04"
	schedulePromptRunes = 60
)

// scheduleMoment is a time crosschat wrote, to the minute; "-" stays.
func scheduleMoment(text string) string {
	moment, err := time.ParseInLocation(ScheduleTime, text, time.Local)
	if err != nil {
		if text == "" {
			return "-"
		}
		return text
	}
	return moment.Format(scheduleTimeLayout)
}

func schedulePromptColumn(prompt string) string {
	flat := strings.Join(strings.Fields(prompt), " ")
	runes := []rune(flat)
	if len(runes) <= schedulePromptRunes {
		return flat
	}
	return string(runes[:schedulePromptRunes-1]) + "…"
}

// WriteScheduleTable prints the aligned table; a schedule whose last fire
// failed carries one indented line saying so beneath its row.
func WriteScheduleTable(out io.Writer, rows []ScheduleRow) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(out, "no schedules")
		return err
	}
	var table strings.Builder
	writer := tabwriter.NewWriter(&table, 0, 0, 2, ' ', 0)
	fmt.Fprintln(writer, "ID\tCHAT\tEVERY\tNEXT\tLAST\tUNSEEN\tPROMPT")
	for index := range rows {
		row := &rows[index]
		every := row.Every
		if every == "" {
			every = "once"
		}
		fmt.Fprintf(writer, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", row.ID, row.To, every,
			scheduleMoment(row.Next), scheduleMoment(row.LastAt), row.Unseen, schedulePromptColumn(row.Body))
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("render schedule table: %w", err)
	}
	lines := strings.Split(strings.TrimRight(table.String(), "\n"), "\n")
	var rendered strings.Builder
	rendered.WriteString(lines[0] + "\n")
	for index := range rows {
		rendered.WriteString(lines[index+1] + "\n")
		if row := &rows[index]; row.LastError != "" {
			fmt.Fprintf(&rendered, "  last fire failed %s: %s\n", scheduleMoment(row.LastAt), row.LastError)
		}
	}
	if _, err := io.WriteString(out, rendered.String()); err != nil {
		return fmt.Errorf("write schedule table: %w", err)
	}
	return nil
}
