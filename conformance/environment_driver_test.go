package conformance

import (
	"strings"
	"testing"
)

// TestEnvironmentStepsCarryEveryKindOfValue: the driver sets an environment value of
// every JSON kind, a value that starts nothing leaves the instance where it is, the
// replay of the log agrees with the live run, and a value that is not JSON is the
// step's error (ADR-draft-environment-values-conditional-start).
func TestEnvironmentStepsCarryEveryKindOfValue(t *testing.T) {
	model, err := modelsFS.ReadFile("models/conditional-start.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(t.TempDir(), model, "", EnvironmentStart("stock", "12"), []Step{
		SetEnvironment("open", "true"),
		SetEnvironment("mode", `"eco"`),
		SetEnvironment("site", `{"floors": [1, 2]}`),
		Complete("reorder"),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(res.Golden(), "state: completed") {
		t.Fatalf("result = %s, want a completed instance", res.Golden())
	}

	_, err = Run(t.TempDir(), model, "", EnvironmentStart("stock", "12"), []Step{SetEnvironment("open", "{")})
	if err == nil || !strings.Contains(err.Error(), "environment open={") {
		t.Fatalf("a value that is not JSON = %v, want the step's error", err)
	}
	if got := SetEnvironment("open", "true").describe(); got != "environment open=true" {
		t.Fatalf("describe = %q", got)
	}
}
