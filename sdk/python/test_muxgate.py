import hashlib
import hmac
import json
import os
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
from pathlib import Path

from muxgate import MuxGateClient, MuxGateError, verify_webhook_signature


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


class TestMuxGatePythonSDK(unittest.TestCase):
    def test_verify_webhook_signature(self) -> None:
        secret = "whsec_py_test_020"
        body = json.dumps({"event": "media.batch.completed", "id": "mgb_1"}).encode("utf-8")
        sig = "sha256=" + hmac.new(secret.encode("utf-8"), body, hashlib.sha256).hexdigest()

        self.assertTrue(verify_webhook_signature(secret, body, sig))
        self.assertTrue(verify_webhook_signature(secret, body.decode("utf-8"), sig))
        self.assertFalse(verify_webhook_signature("wrong-secret", body, sig))
        self.assertFalse(verify_webhook_signature(secret, body, "sha256=0000"))

    def test_live_sdk_end_to_end(self) -> None:
        repo_root = Path(__file__).resolve().parents[2]
        tmp = tempfile.mkdtemp(prefix="muxgate-py-sdk-")
        bin_path = Path(tmp) / "muxgate-py-test"
        proc = None
        try:
            subprocess.run(
                ["go", "build", "-o", str(bin_path), "./cmd/muxgate"],
                cwd=str(repo_root),
                check=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            port = _free_port()
            base_url = f"http://127.0.0.1:{port}"
            env = {**os.environ, "MUXGATE_API_KEY": "mg_py_admin"}
            proc = subprocess.Popen(
                [str(bin_path), "serve", "--mode", "dry-run", "--addr", f"127.0.0.1:{port}", "--data-dir", str(Path(tmp) / "data")],
                env=env,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )

            client = MuxGateClient(base_url=base_url, api_key="mg_py_admin", project_id="py-studio")
            deadline = time.time() + 10
            while time.time() < deadline:
                try:
                    if client.health().get("status") == "ok":
                        break
                except Exception:
                    time.sleep(0.08)
            else:
                self.fail("muxgate server did not become healthy")

            # OpenAPI 3.1 check
            self.assertIn("openapi: 3.1.0", client.openapi())

            # Unauthorized check
            unauth = MuxGateClient(base_url=base_url)
            with self.assertRaises(MuxGateError) as ctx:
                unauth.list_projects()
            self.assertEqual(ctx.exception.status, 401)

            # Create project
            proj = client.create_project("py-studio", name="Python Studio", daily_limit_usd=20.0, monthly_limit_usd=200.0, per_job_limit_usd=5.0)
            self.assertEqual(proj["id"], "py-studio")

            # SSE stream check
            events = list(client.iter_events(project_id="py-studio", max_events=1))
            self.assertEqual(len(events), 1)
            self.assertEqual(events[0]["event"], "connected")

            # Asset upload + dedup + delete
            sample = b"\x89PNG\r\n\x1a\n" + b"muxgate-py-ref"
            up1 = client.upload_asset(sample, filename="ref.png", content_type="image/png", modality="image")
            self.assertTrue(up1["id"].startswith("asset_"))
            self.assertFalse(up1["deduplicated"])
            up2 = client.upload_asset(sample, filename="ref_dup.png", content_type="image/png", modality="image")
            self.assertEqual(up2["id"], up1["id"])
            self.assertTrue(up2["deduplicated"])

            # Alternate URL forms share a reference role. A first frame is a different input.
            j1 = client.submit_job("Orbital product hero shot", model="seedance-2.5", duration_sec=5, resolution="1080p", audio=True, reference_asset_ids=[up1["id"]], wait=True)
            j2 = client.submit_job("Orbital product hero shot", model="seedance-2.5", duration_sec=5, resolution="1080p", audio=True, reference_urls=[up1["url"]], wait=True)
            self.assertFalse(j1["cache_hit"])
            self.assertTrue(j2["cache_hit"])
            self.assertGreater(j2["saved_usd"], 0)
            first_frame = client.submit_job("Orbital product hero shot", model="seedance-2.5", duration_sec=5, resolution="1080p", audio=True, input_image_url=up1["url"], wait=True)
            self.assertFalse(first_frame["cache_hit"])
            self.assertNotEqual(first_frame["cache_key"], j2["cache_key"])

            # Submit shot-manifest.json batch + fetch resolved manifest
            manifest = {
                "schema_version": "1.0",
                "source_tool": "hotclip",
                "title": "Python Spot",
                "fps": 30,
                "aspect_ratio": "16:9",
                "shots": [
                    {"id": "sh-1", "title": "Intro", "source_uri": "", "source_in_s": 0, "source_out_s": 5, "timeline_in_s": 0, "timeline_out_s": 5, "prompt": "Mountain mist drone shot"},
                    {"id": "sh-2", "title": "Repeat", "source_uri": "", "source_in_s": 0, "source_out_s": 5, "timeline_in_s": 5, "timeline_out_s": 10, "prompt": "Mountain mist drone shot"},
                ],
            }
            batch = client.submit_manifest_batch(manifest, model="seedance-2.5", resolution="1080p", concurrency=2, max_cost_usd=5.0, wait=True)
            self.assertEqual(batch["status"], "completed")
            self.assertEqual(batch["cached"], 1)
            resolved = client.get_resolved_manifest(batch["id"])
            self.assertTrue(resolved["shots"][0]["source_uri"].startswith("/assets/"))

            # Telemetry & delete asset
            stats = client.get_provider_stats()
            self.assertTrue(any(p["provider"] == "seedance" and p["requests"] >= 4 for p in stats["data"]))
            deleted = client.delete_asset(up1["id"])
            self.assertTrue(deleted["deleted"])
        finally:
            if proc is not None:
                proc.terminate()
                try:
                    proc.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    proc.kill()
            shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
