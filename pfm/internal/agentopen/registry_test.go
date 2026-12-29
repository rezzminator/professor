package agentopen

import "testing"

func TestParseAgentsKeepsAnOddPidAsTextAndRejectsAMalformedRegistry(t *testing.T) {
	agents, err := ParseAgents([]byte(`[{"sessionId":"a","pid":9},{"sessionId":"b","pid":"nine"}]`))
	if err != nil || len(agents) != 2 || agents[0].PID != 9 || agents[1].PID != 0 || agents[1].PIDText != "nine" {
		t.Fatalf("ParseAgents = %+v, %v; want both rows, the odd pid unknown as text nine", agents, err)
	}
	if _, err := ParseAgents([]byte("not-json")); err == nil {
		t.Fatal("malformed registry parsed successfully")
	}
}
