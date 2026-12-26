import test from "node:test";
import assert from "node:assert/strict";
import { spawn, execFileSync } from "node:child_process";
import { createServer } from "node:http";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createHmac } from "node:crypto";
import { MuxGateClient, MuxGateError, verifyWebhookSignature } from "./muxgate.ts";

function getFreePort(): Promise<number> {
  return new Promise((res, rej) => {
    const srv = createServer();
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      if (!addr || typeof addr === "string") return rej(new Error("no port"));
      const port = addr.port;
      srv.close(() => res(port));
    });
  });
}

async function waitHealthy(url: string, timeoutMs = 10000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`${url}/healthz`);
      if (r.ok) return;
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 80));
  }
  throw new Error(`muxgate failed to start at ${url}`);
}

test("verifyWebhookSignature validates constant-time HMAC-SHA256", async () => {
  const secret = "whsec_ts_test_020";
  const body = JSON.stringify({ event: "media.job.succeeded", id: "mgj_123" });
  const sig = "sha256=" + createHmac("sha256", secret).update(body).digest("hex");

  assert.equal(await verifyWebhookSignature(secret, body, sig), true);
  assert.equal(await verifyWebhookSignature("wrong", body, sig), false);
  assert.equal(await verifyWebhookSignature(secret, body, "sha256=deadbeef"), false);
});

test("MuxGateClient TypeScript SDK live integration against muxgate dry-run", async () => {
  const workDir = mkdtempSync(join(tmpdir(), "muxgate-ts-sdk-"));
  const binPath = join(workDir, "muxgate-test-bin");
  const repoRoot = resolve(import.meta.dirname, "../..");

  execFileSync("go", ["build", "-o", binPath, "./cmd/muxgate"], { cwd: repoRoot });

  const port = await getFreePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const proc = spawn(binPath, ["serve", "--mode", "dry-run", "--addr", `127.0.0.1:${port}`, "--data-dir", join(workDir, "data")], {
    env: { ...process.env, MUXGATE_API_KEY: "mg_ts_secret" },
    stdio: "ignore",
  });

  try {
    await waitHealthy(baseUrl);
    const client = new MuxGateClient({ baseUrl, apiKey: "mg_ts_secret", projectId: "ts-studio" });

    // Health + OpenAPI 3.1
    const health = await client.health();
    assert.equal(health.status, "ok");
    const spec = await client.openapi();
    assert.ok(spec.includes("openapi: 3.1.0"));

    // Create project
    const proj = await client.createProject({
      id: "ts-studio",
      name: "TS Studio",
      daily_limit_usd: 25,
      monthly_limit_usd: 250,
      per_job_limit_usd: 5,
    });
    assert.equal(proj.id, "ts-studio");

    // Start SSE stream & confirm connected event
    const ac = new AbortController();
    const stream = client.streamEvents({ projectId: "ts-studio", signal: ac.signal });
    const first = await stream.next();
    assert.equal(first.done, false);
    assert.equal(first.value?.event, "connected");
    ac.abort();

    // Upload reference asset twice -> SHA-256 deduplication
    const fakePng = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 1, 2, 3, 4, 5]);
    const up1 = await client.uploadAssetBytes(fakePng, { filename: "ref.png", contentType: "image/png", modality: "image" });
    assert.ok(up1.id.startsWith("asset_"));
    assert.equal(up1.deduplicated, false);
    const up2 = await client.uploadAssetBytes(fakePng, { filename: "ref2.png", contentType: "image/png", modality: "image" });
    assert.equal(up2.id, up1.id);
    assert.equal(up2.deduplicated, true);

    // Submit shot-manifest.json batch with duplicate shot -> cache hit + resolved manifest
    const batch = await client.submitManifestBatch({
      model: "seedance-2.5",
      resolution: "1080p",
      audio: true,
      concurrency: 2,
      max_cost_usd: 5,
      wait: true,
      manifest: {
        schema_version: "1.0",
        source_tool: "clipforge",
        title: "TS SDK Manifest",
        fps: 30,
        aspect_ratio: "16:9",
        shots: [
          { id: "s1", title: "Shot 1", source_uri: "", source_in_s: 0, source_out_s: 5, timeline_in_s: 0, timeline_out_s: 5, prompt: "Neon alley reflection", reference_asset_ids: [up1.id] },
          { id: "s2", title: "Shot 2", source_uri: "", source_in_s: 0, source_out_s: 5, timeline_in_s: 5, timeline_out_s: 10, prompt: "Neon alley reflection", reference_asset_ids: [up1.id] },
        ],
      },
    });
    assert.equal(batch.status, "completed");
    assert.equal(batch.cached, 1);
    assert.ok(batch.saved_usd > 0);

    const resolved = await client.getResolvedManifest(batch.id);
    assert.equal(resolved.shots.length, 2);
    assert.ok(resolved.shots[0].source_uri.startsWith("/assets/"));

    // Provider telemetry + budget + asset purge
    const stats = await client.getProviderStats();
    assert.ok(stats.data.some((p) => p.provider === "seedance" && p.requests >= 2));

    const budget = await client.getBudget("ts-studio");
    assert.equal(budget.project_id, "ts-studio");
    assert.ok(budget.saved_usd > 0);

    const del = await client.deleteAsset(up1.id);
    assert.equal(del.deleted, true);

    // Auth error check
    const unauth = new MuxGateClient({ baseUrl });
    await assert.rejects(() => unauth.listProjects(), (err: unknown) => err instanceof MuxGateError && err.status === 401);
  } finally {
    proc.kill("SIGTERM");
    await new Promise((r) => setTimeout(r, 150));
    rmSync(workDir, { recursive: true, force: true });
  }
});
