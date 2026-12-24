package paths

import "testing"

func TestGlobalTemplateDirsOfAClone(t *testing.T) {
	for _, row := range []struct{ got, want string }{
		{GlobalTemplatesDir("/clone"), "/clone/templates/global"},
		{GlobalScriptsDir("/clone"), "/clone/templates/global/scripts"},
	} {
		if row.got != row.want {
			t.Errorf("got %q, want %q", row.got, row.want)
		}
	}
}
