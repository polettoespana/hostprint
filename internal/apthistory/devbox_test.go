//go:build devbox

package apthistory

import (
	"testing"

	"github.com/polettoespana/hostprint/internal/devboxtest"
)

// TestParseDevbox parses the real history.log captured on the development
// machine (private data, see devboxtest).
func TestParseDevbox(t *testing.T) {
	txs := parseFile(t, devboxtest.Path(t, "apt", "history.log"))
	if len(txs) != 82 {
		t.Fatalf("want 82 transactions, got %d", len(txs))
	}
	big := 0
	for _, tx := range txs {
		if !tx.HasEnd {
			t.Errorf("tx %s without End-Date", tx.Start)
		}
		if len(tx.Install) > big {
			big = len(tx.Install)
		}
	}
	if big < 1000 {
		t.Errorf("long Install line not parsed: max %d installs", big)
	}
}
