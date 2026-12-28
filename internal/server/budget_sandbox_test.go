package server

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

// Run the same offline rules the page uses. No browser, network or npm dependencies.
func TestBudgetSandboxMatchesGateway(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is needed to run the browser sandbox")
	}
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "budget-sandbox.html"))
	if err != nil {
		t.Fatal(err)
	}
	_, code, ok := strings.Cut(string(page), `<script id="protocol">`)
	if !ok {
		t.Fatal("missing protocol script")
	}
	code, _, _ = strings.Cut(code, "</script>")
	probe := `
const assert = require("node:assert/strict");
const s = fresh();
const snapshots = [];
function capture() {
  snapshots.push({csv: exportLedger(s, "csv"), json: exportLedger(s, "json")});
}
capture();
s.limit = 40;
assert.deepEqual(prompts.map(p => submit(s, "a", p).status), [202,409,409,409,409,409]);
assert.equal(submit(s, "a", prompts[0]).status, 200);
assert.equal(submit(s, "b", prompts[0]).status, 402);
s.frozen = true;
assert.equal(submit(s, "a", prompts[0]).status, 503);
assert.equal(s.jobs.length, 1);
capture();
console.log(JSON.stringify({endpoints, snapshots}));`
	cmd := exec.Command(node, "-")
	cmd.Stdin = strings.NewReader(code + "\n" + probe)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sandbox failed: %v\n%s", err, out)
	}
	var check struct {
		Endpoints []string
		Snapshots []struct{ CSV, JSON string }
	}
	if err := json.Unmarshal(out, &check); err != nil || len(check.Endpoints) != 7 || len(check.Snapshots) != 2 {
		t.Fatalf("unexpected sandbox results: %s", out)
	}
	e := newHTTPTestEngine(t, media.ModeDryRun, adminConfig)
	call := operatingAPI(t, New(e).Handler())
	call("POST", "/v1/admin/freeze", "admin0", "", 200)
	for _, route := range check.Endpoints {
		rr := call("POST", route, "admin0", "{}", 503)
		if !strings.Contains(rr.Body.String(), "service_frozen") {
			t.Fatalf("wrong response on frozen route %s", route)
		}
	}
	for i, sample := range check.Snapshots {
		var ledger struct{ Data []store.SpendEntry }
		if err := json.Unmarshal([]byte(sample.JSON), &ledger); err != nil || len(ledger.Data) != i {
			t.Fatalf("unexpected ledger: %s", sample.JSON)
		}
		for _, row := range ledger.Data {
			if row.CostUSD != .4 || row.ProjectID != "studio" || row.SavedUSD != 0 {
				t.Fatalf("unexpected spend: %+v", row)
			}
			if err := e.Store().RecordSpend(row); err != nil {
				t.Fatal(err)
			}
		}
		for format, want := range map[string]string{"csv": sample.CSV, "json": sample.JSON} {
			rr := call("GET", "/v1/ledger/export?format="+format, "admin0", "", 200)
			if !bytes.Equal(rr.Body.Bytes(), []byte(want)) {
				t.Fatalf("%s export differs from gateway\n%s\n%s", format, want, rr.Body)
			}
		}
	}
}
