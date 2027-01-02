"""Zero-dependency Python 3.9+ SDK for MuxGate v0.7.3.

Uses only Python's standard library (urllib, json, base64, hmac, hashlib).
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import json
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any, Dict, Iterator, List, Optional, Union


class MuxGateError(Exception):
    """Raised when the MuxGate HTTP gateway returns a non-2xx error response."""

    def __init__(self, status: int, code: str, message: str, payload: Optional[Dict[str, Any]] = None) -> None:
        super().__init__(message)
        self.status = status
        self.code = code
        self.payload = payload or {}


def verify_webhook_signature(secret: str, payload: Union[bytes, str], signature_header: str) -> bool:
    """Verify an X-MuxGate-Signature-256 (`sha256=<hex>`) header in constant time."""
    if not secret or not signature_header or not signature_header.startswith("sha256="):
        return False
    raw = payload.encode("utf-8") if isinstance(payload, str) else payload
    digest = hmac.new(secret.encode("utf-8"), raw, hashlib.sha256).hexdigest()
    return hmac.compare_digest(f"sha256={digest}", signature_header)


class MuxGateClient:
    """Zero-dependency HTTP & SSE client for the MuxGate Async Multimodal Media Gateway."""

    def __init__(
        self,
        base_url: str = "http://127.0.0.1:8787",
        api_key: Optional[str] = None,
        project_id: Optional[str] = None,
        timeout: float = 30.0,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.api_key = api_key
        self.project_id = project_id
        self.timeout = timeout

    def _headers(
        self,
        extra: Optional[Dict[str, str]] = None,
        project_id: Optional[str] = None,
    ) -> Dict[str, str]:
        headers: Dict[str, str] = {"User-Agent": "muxgate-python-sdk/0.7.3"}
        if self.api_key:
            headers["Authorization"] = f"Bearer {self.api_key}"
        proj = project_id or self.project_id
        if proj:
            headers["X-MuxGate-Project"] = proj
        if extra:
            headers.update(extra)
        return headers

    def _request_json(
        self,
        method: str,
        path: str,
        body: Optional[Any] = None,
        extra_headers: Optional[Dict[str, str]] = None,
        project_id: Optional[str] = None,
    ) -> Any:
        headers = self._headers(extra_headers, project_id)
        data: Optional[bytes] = None
        if body is not None:
            headers["Content-Type"] = "application/json"
            data = json.dumps(body).encode("utf-8")
        req = urllib.request.Request(f"{self.base_url}{path}", data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read().decode("utf-8")
                return json.loads(raw) if raw else {}
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", errors="replace")
            try:
                parsed = json.loads(raw)
                err = parsed.get("error", {}) if isinstance(parsed, dict) else {}
            except Exception:
                err = {}
            raise MuxGateError(
                status=exc.code,
                code=str(err.get("code", "http_error")),
                message=str(err.get("message", raw or f"HTTP {exc.code}")),
                payload=err if isinstance(err, dict) else {},
            ) from None

    # ---- System & Spec ----

    def health(self) -> Dict[str, Any]:
        return self._request_json("GET", "/healthz")

    def openapi(self) -> str:
        req = urllib.request.Request(f"{self.base_url}/openapi.yaml", method="GET")
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            return resp.read().decode("utf-8")

    # ---- Jobs & Estimation ----

    def estimate(self, **kwargs: Any) -> Dict[str, Any]:
        return self._request_json("POST", "/v1/media/estimate", body=kwargs)

    def submit_job(
        self,
        prompt: str,
        model: str = "seedance-2.5",
        *,
        idempotency_key: Optional[str] = None,
        project_id: Optional[str] = None,
        **kwargs: Any,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {"model": model, "prompt": prompt, **kwargs}
        extra: Dict[str, str] = {}
        if idempotency_key:
            extra["Idempotency-Key"] = idempotency_key
        return self._request_json(
            "POST",
            "/v1/media/jobs",
            body=payload,
            extra_headers=extra,
            project_id=project_id or payload.get("project_id"),
        )

    def get_job(self, job_id: str) -> Dict[str, Any]:
        return self._request_json("GET", f"/v1/media/jobs/{urllib.parse.quote(job_id, safe='')}")

    def list_jobs(
        self,
        *,
        limit: Optional[int] = None,
        status: Optional[str] = None,
        modality: Optional[str] = None,
        project_id: Optional[str] = None,
    ) -> Dict[str, Any]:
        params = {k: str(v) for k, v in [("limit", limit), ("status", status), ("modality", modality), ("project", project_id)] if v is not None}
        qs = f"?{urllib.parse.urlencode(params)}" if params else ""
        return self._request_json("GET", f"/v1/media/jobs{qs}", project_id=project_id)

    def cancel_job(self, job_id: str) -> Dict[str, Any]:
        return self._request_json("DELETE", f"/v1/media/jobs/{urllib.parse.quote(job_id, safe='')}")

    # ---- Batches & shot-manifest.json v1.0 ----

    def submit_batch(self, items: List[Dict[str, Any]], *, project_id: Optional[str] = None, **kwargs: Any) -> Dict[str, Any]:
        payload = {"items": items, **kwargs}
        if project_id:
            payload["project_id"] = project_id
        return self._request_json("POST", "/v1/media/batches", body=payload, project_id=project_id)

    def submit_manifest_batch(self, manifest: Dict[str, Any], *, project_id: Optional[str] = None, **kwargs: Any) -> Dict[str, Any]:
        payload: Dict[str, Any] = {"manifest": manifest, **kwargs}
        if project_id:
            payload["project_id"] = project_id
        return self._request_json("POST", "/v1/media/batches/from-manifest", body=payload, project_id=project_id)

    def list_batches(self, *, limit: Optional[int] = None, status: Optional[str] = None, project_id: Optional[str] = None) -> Dict[str, Any]:
        params = {k: str(v) for k, v in [("limit", limit), ("status", status), ("project", project_id)] if v is not None}
        qs = f"?{urllib.parse.urlencode(params)}" if params else ""
        return self._request_json("GET", f"/v1/media/batches{qs}", project_id=project_id)

    def get_batch(self, batch_id: str) -> Dict[str, Any]:
        return self._request_json("GET", f"/v1/media/batches/{urllib.parse.quote(batch_id, safe='')}")

    def get_resolved_manifest(self, batch_id: str) -> Dict[str, Any]:
        return self._request_json("GET", f"/v1/media/batches/{urllib.parse.quote(batch_id, safe='')}/manifest")

    # ---- Reference Asset Vault ----

    def upload_asset(
        self,
        data: Union[bytes, str, Path],
        *,
        filename: Optional[str] = None,
        content_type: Optional[str] = None,
        modality: Optional[str] = None,
        prompt: Optional[str] = None,
        project_id: Optional[str] = None,
    ) -> Dict[str, Any]:
        if isinstance(data, (str, Path)):
            p = Path(data)
            raw = p.read_bytes()
            filename = filename or p.name
        else:
            raw = data
        payload: Dict[str, Any] = {
            "data_base64": base64.b64encode(raw).decode("ascii"),
        }
        if filename:
            payload["filename"] = filename
        if content_type:
            payload["content_type"] = content_type
        if modality:
            payload["modality"] = modality
        if prompt:
            payload["prompt"] = prompt
        if project_id:
            payload["project_id"] = project_id
        return self._request_json("POST", "/v1/assets/upload", body=payload, project_id=project_id)

    def list_assets(
        self,
        *,
        q: Optional[str] = None,
        modality: Optional[str] = None,
        model: Optional[str] = None,
        source: Optional[str] = None,
        project_id: Optional[str] = None,
        limit: Optional[int] = None,
    ) -> Dict[str, Any]:
        params = {
            k: str(v)
            for k, v in [("q", q), ("modality", modality), ("model", model), ("source", source), ("project", project_id), ("limit", limit)]
            if v is not None
        }
        qs = f"?{urllib.parse.urlencode(params)}" if params else ""
        return self._request_json("GET", f"/v1/assets{qs}", project_id=project_id)

    def delete_asset(self, asset_id: str) -> Dict[str, Any]:
        return self._request_json("DELETE", f"/v1/assets/{urllib.parse.quote(asset_id, safe='')}")

    # ---- Multi-Project Tenants & Budgets ----

    def create_project(
        self,
        project_id: str,
        *,
        name: Optional[str] = None,
        daily_limit_usd: float = 0.0,
        monthly_limit_usd: float = 0.0,
        per_job_limit_usd: float = 0.0,
        api_key: Optional[str] = None,
        webhook_url: Optional[str] = None,
        webhook_secret: Optional[str] = None,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {
            "id": project_id,
            "name": name or project_id,
            "daily_limit_usd": daily_limit_usd,
            "monthly_limit_usd": monthly_limit_usd,
            "per_job_limit_usd": per_job_limit_usd,
        }
        if api_key:
            payload["api_key"] = api_key
        if webhook_url:
            payload["webhook_url"] = webhook_url
        if webhook_secret:
            payload["webhook_secret"] = webhook_secret
        return self._request_json("POST", "/v1/projects", body=payload)

    def list_projects(self) -> Dict[str, Any]:
        return self._request_json("GET", "/v1/projects")

    def get_budget(self, project_id: Optional[str] = None) -> Dict[str, Any]:
        qs = f"?project={urllib.parse.quote(project_id, safe='')}" if project_id else ""
        return self._request_json("GET", f"/v1/budget{qs}", project_id=project_id)

    # ---- Telemetry, Webhooks & Live SSE ----

    def get_provider_stats(self) -> Dict[str, Any]:
        return self._request_json("GET", "/v1/providers/stats")

    def list_webhook_deliveries(
        self,
        *,
        limit: Optional[int] = None,
        event: Optional[str] = None,
        status: Optional[str] = None,
        project_id: Optional[str] = None,
    ) -> Dict[str, Any]:
        params = {k: str(v) for k, v in [("limit", limit), ("event", event), ("status", status), ("project", project_id)] if v is not None}
        qs = f"?{urllib.parse.urlencode(params)}" if params else ""
        return self._request_json("GET", f"/v1/webhooks/deliveries{qs}", project_id=project_id)

    def iter_events(self, *, project_id: Optional[str] = None, max_events: Optional[int] = None) -> Iterator[Dict[str, Any]]:
        qs = f"?project={urllib.parse.quote(project_id, safe='')}" if project_id else ""
        req = urllib.request.Request(
            f"{self.base_url}/v1/events{qs}",
            headers=self._headers({"Accept": "text/event-stream"}, project_id),
            method="GET",
        )
        emitted = 0
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            ev_id: Optional[str] = None
            ev_type = "message"
            data_lines: List[str] = []
            for raw_line in resp:
                line = raw_line.decode("utf-8", errors="replace").rstrip("\r\n")
                if line == "":
                    if data_lines:
                        raw_data = "\n".join(data_lines)
                        try:
                            parsed: Any = json.loads(raw_data)
                        except Exception:
                            parsed = raw_data
                        yield {"id": ev_id, "event": ev_type, "data": parsed}
                        emitted += 1
                        if max_events is not None and emitted >= max_events:
                            return
                    ev_id = None
                    ev_type = "message"
                    data_lines = []
                elif line.startswith(":"):
                    continue
                elif line.startswith("id:"):
                    ev_id = line[3:].strip()
                elif line.startswith("event:"):
                    ev_type = line[6:].strip()
                elif line.startswith("data:"):
                    data_lines.append(line[5:].strip())
