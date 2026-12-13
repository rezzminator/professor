package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// derivedFromType is the record a Claude session opens with when another
// session begot it; a /clear successor's names its predecessor via "clear".
const (
	derivedFromType = "derived-from"
	derivedViaClear = "clear"
)

// FileClearedFrom is the session the Claude transcript at path was cleared
// from: its derived-from record's session via "clear", "" when it names none.
// A file that cannot be read is an error.
func FileClearedFrom(path string) (string, error) {
	cleared := ""
	_, _, err := ReadLines(path, 0, func(line []byte, complete bool) {
		if cleared != "" || !complete || !bytes.Contains(line, []byte(derivedFromType)) {
			return
		}
		var record struct {
			Type     string `json:"type"`
			Sessions []struct {
				ID  string `json:"id"`
				Via string `json:"via"`
			} `json:"sessions"`
		}
		if json.Unmarshal(line, &record) != nil || record.Type != derivedFromType {
			return
		}
		for _, session := range record.Sessions {
			if session.Via == derivedViaClear && session.ID != "" {
				cleared = session.ID
				return
			}
		}
	})
	if err != nil {
		return "", fmt.Errorf("read transcript %q for the session it was cleared from: %w", path, err)
	}
	return cleared, nil
}
