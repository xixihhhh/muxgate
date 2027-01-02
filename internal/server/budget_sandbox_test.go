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
const muse = estimateCatalogClip("muse-video-2", 5, "720p", true);
assert.equal(muse.estimated_usd, 0.4);
assert.equal(muse.status, "active");
const magi25 = estimateCatalogClip("magi-2.5", 5, "1080p", true);
assert.equal(magi25.upstream_model, "sand-ai/magi-2.5/text-to-video");
assert.equal(magi25.status, "active");
const wan3 = estimateCatalogClip("wan-3.0", 5, "720p", false);
assert.equal(wan3.upstream_model, "wan3.0-video");
const hw = estimateCatalogClip("happywan", 45, "1080p", true);
assert.equal(hw.upstream_model, "happywan");
assert.equal(hw.estimated_usd, 4.8938);
assert.equal(hw.status, "active");
const hwPrime = estimateCatalogClip("happywan-prime", 45, "720p", true);
assert.equal(hwPrime.upstream_model, "happywan-prime");
assert.equal(hwPrime.estimated_usd, 5.3438);
const localLtx = estimateCatalogClip("comfyui/ltx-2", 5, "1080p", true);
assert.equal(localLtx.estimated_usd, 0);
assert.equal(localLtx.license_tier, "open-weights-community");
const ltx25Fast = estimateCatalogClip("ltx-2.5-fast", 10, "1440p", true);
assert.equal(ltx25Fast.upstream_model, "fal-ai/ltx-2.5/text-to-video/fast");
assert.equal(ltx25Fast.estimated_usd, 0.66);
assert.equal(ltx25Fast.license_tier, "open-weights-community");
const ltx25Pro = estimateCatalogClip("ltx-2.5-pro", 8, "1080p", true);
assert.equal(ltx25Pro.upstream_model, "fal-ai/ltx-2.5/text-to-video/pro");
assert.equal(ltx25Pro.estimated_usd, 0.648);
assert.equal(ltx25Pro.license_tier, "open-weights-community");
const localLtx25 = estimateCatalogClip("comfyui/ltx-2.5", 5, "1440p", true);
assert.equal(localLtx25.estimated_usd, 0);
assert.equal(localLtx25.license_tier, "open-weights-community");
const magi2 = estimateCatalogClip("magi-2", 5, "720p", true);
assert.equal(magi2.license_tier, "open-weights-apache2");
const sora = estimateCatalogClip("sora-2", 4, "720p", false);
assert.equal(sora.status, "deprecated");
assert.equal(sora.replacement, "seedance-2.6");
assert.ok(sora.warning.includes("2026-09-24"));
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
