package examples

import (
	"os"
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
)

// TestTheConfluenceMigrationDeploys compiles the Confluence migration example as a
// deploy would: every import connector task names the connector, the reads keep their
// answer, and the runs keep none (ADR-draft-wiki-import-connector).
func TestTheConfluenceMigrationDeploys(t *testing.T) {
	src, err := os.ReadFile("confluence-migration/confluence-migration.bpmn")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compiler.Parse(1, 1, strings.NewReader(string(src))); err != nil {
		t.Fatalf("the example does not deploy: %v", err)
	}
	for _, op := range []string{"preview-import", "run-import", "get-connector", "release-import"} {
		if !strings.Contains(string(src), `operation="`+op+`"`) {
			t.Errorf("the example no longer shows %s", op)
		}
	}
	// The gateways stop by default: neither a real run nor a cut-over without a yes.
	for _, gw := range []string{`id="freigegeben" name="Freigegeben?" default="f_abgebrochen"`, `id="umstellen_gw" name="Umstellen?" default="f_ohne"`} {
		if !strings.Contains(string(src), gw) {
			t.Errorf("a gateway no longer defaults to stopping: %s", gw)
		}
	}
}
