package index

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// OpenCodeText is one text of a session as its window draws it: a prompt's
// (User) or an answer's.
type OpenCodeText struct {
	User bool
	Text string
}

// ReadOpenCodeTexts reads the prompt, answer and reasoning texts of the
// sessions ids names from root's store, keyed by session: what tells two
// windows apart whose titles are the same, and whether a message landed. A
// session with no text is absent; a missing store is ErrNoOpenCodeStore.
func ReadOpenCodeTexts(ctx context.Context, root string, ids []string) (map[string][]OpenCodeText, error) {
	texts := make(map[string][]OpenCodeText, len(ids))
	if len(ids) == 0 {
		return texts, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	err := queryOpenCodeStore(ctx, root, `
SELECT p.session_id, COALESCE(CASE WHEN json_valid(m.data) THEN m.data ->> '$.role' END, ''),
       COALESCE(CASE WHEN json_valid(p.data) THEN p.data ->> '$.text' END, '')
  FROM part p JOIN message m ON m.id = p.message_id
 WHERE p.session_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args, func(rows *sql.Rows) error {
		var id, role, text string
		if err := rows.Scan(&id, &role, &text); err != nil {
			return fmt.Errorf("scan opencode session text: %w", err)
		}
		if text != "" {
			texts[id] = append(texts[id], OpenCodeText{User: role == "user", Text: text})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return texts, nil
}
