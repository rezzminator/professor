package index

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestReadOpenCodeTextsKeepsWhoSaidWhat(t *testing.T) {
	for _, fixture := range openCodeStoreFixtures {
		t.Run(fixture.schema, func(t *testing.T) {
			root := t.TempDir()
			fixture.seed(t, root)
			mutateOpenCodeStore(t, root, "INSERT INTO "+fixture.answer)
			got, err := ReadOpenCodeTexts(context.Background(), root, []string{"ses_root", "ses_gone"})
			if err != nil {
				t.Fatal(err)
			}
			slices.SortFunc(got["ses_root"], func(a, b OpenCodeText) int { return strings.Compare(a.Text, b.Text) })
			want := map[string][]OpenCodeText{"ses_root": {
				{Text: "it holds"}, {User: true, Text: "now generalize"}, {User: true, Text: "prove the bound"},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("texts = %+v, want %+v", got, want)
			}
			if got, err := ReadOpenCodeTexts(context.Background(), root, nil); err != nil || len(got) != 0 {
				t.Errorf("no session asked for: %+v, %v", got, err)
			}
		})
	}
	if _, err := ReadOpenCodeTexts(
		context.Background(),
		t.TempDir(),
		[]string{"ses_root"},
	); !errors.Is(
		err,
		ErrNoOpenCodeStore,
	) {
		t.Errorf("missing store: err %v, want ErrNoOpenCodeStore", err)
	}
}
