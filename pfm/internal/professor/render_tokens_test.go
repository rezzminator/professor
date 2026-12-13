package professor

import "testing"

func TestSubstituteTokensOnePass(t *testing.T) {
	for range 100 {
		got, count := substituteTokens([]byte("{OWNER}PROJECT_NAME} {PROJECT_NAME}"), map[string]string{
			"OWNER": "{", "PROJECT_NAME": "Acme",
		})
		if string(got) != "{PROJECT_NAME} Acme" || count != 2 {
			t.Fatalf("substituteTokens() = %q, %d; want %q, 2", got, count, "{PROJECT_NAME} Acme")
		}
	}
}
