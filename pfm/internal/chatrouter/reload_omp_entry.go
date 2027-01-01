package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
)

// OMPReloadEntry is `pfm internal omp-reload`, pfm's side of the professor plugin's omp/reload.ts:
// `read WORDS` prints the words typed after /pfm:reload as an order, `moved SESSION HOME CACHE HIDE` records what
// the chat runs on now, `shown SESSION` lists a hidden conversation again, since it was resumed.
func (verbs Verbs) OMPReloadEntry(args []string, stdout, stderr io.Writer) int {
	var err error
	switch {
	case len(args) == 2 && args[0] == "read":
		var order OMPOrder
		if order, err = verbs.readOMPReload(args[1]); err == nil {
			err = json.NewEncoder(stdout).Encode(order)
		}
	case len(args) == 5 && args[0] == "moved":
		err = verbs.OMPMoved(context.Background(), args[1], args[2], args[3], args[4])
	case len(args) == 2 && args[0] == "shown":
		_, err = verbs.LedgerUnkill(context.Background(), args[1])
	default:
		fmt.Fprintln(
			stderr,
			"usage: pfm internal omp-reload read WORDS | moved SESSION HOME CACHE HIDE | shown SESSION",
		)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func (verbs Verbs) readOMPReload(typed string) (OMPOrder, error) {
	words, err := cmdparse.SplitShellWords(typed)
	if err != nil {
		return OMPOrder{}, err
	}
	request, err := ParseReload(words)
	if err != nil {
		return OMPOrder{}, err
	}
	if request.Socket != "" || request.Pane != "" {
		return OMPOrder{}, errors.New("--sock and --pane name another chat: they are for a shell")
	}
	return verbs.OMPOrder(request)
}
