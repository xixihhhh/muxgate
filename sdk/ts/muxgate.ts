/**
 * Zero-dependency TypeScript SDK for MuxGate v0.7.3.
 * Works in Node 20+, Deno, Bun, Edge Workers, and modern browsers using standard Fetch & Web Crypto APIs.
 */

export type Modality = "video" | "image" | "audio";
export type CachePolicy = "default" | "bypass" | "refresh" | "only";
export type JobStatus = "queued" | "running" | "mirroring" | "succeeded" | "failed" | "cancelled";
export type BatchStatus = "queued" | "running" | "completed" | "partial" | "failed";

export interface MuxGateOptions {
  baseUrl?: string;
  apiKey?: string;
  projectId?: string;
  fetch?: typeof globalThis.fetch;
}

export interface JobRequest {
  model?: string;
  modality?: Modality;
  prompt: string;
  negative_prompt?: string;
  seed?: number;
  duration_sec?: number;
  resolution?: string;
  aspect_ratio?: string;
  audio?: boolean;
  voice?: string;
  speed?: number;
  format?: string;
  count?: number;
  input_image_url?: string;
  reference_urls?: string[];
  reference_asset_ids?: string[];
  extra_params?: Record<string, unknown>;
  project_id?: string;
  cache?: CachePolicy;
  idempotency_key?: string;
  webhook_url?: string;
  webhook_secret?: string;
  fallback_models?: string[];
  max_cost_usd?: number;
  wait?: boolean;
}

export interface Asset {
  id: string;
  sha256: string;
  modality: Modality;
  content_type: string;
  extension: string;
  size_bytes: number;
  local_path?: string;
  url: string;
  s3_url?: string;
  source?: "generated" | "upload";
  filename?: string;
  project_id?: string;
  model?: string;
  provider?: string;
  prompt?: string;
  created_at: string;
}

export interface Job {
  id: string;
  project_id: string;
  batch_id?: string;
  status: JobStatus;
  mode: string;
  provider: string;
  model: string;
  modality: Modality;
  cache_key: string;
  cache_hit: boolean;
  vcr_replayed: boolean;
  fallback_used: boolean;
  dry_run: boolean;
  estimated_usd: number;
  cost_usd: number;
  saved_usd: number;
  assets?: Asset[];
  error?: string;
  error_code?: string;
  latency_ms?: number;
  created_at: string;
}

export interface EstimateRequest {
  model?: string;
  modality?: Modality;
  prompt?: string;
  duration_sec?: number;
  resolution?: string;
  aspect_ratio?: string;
  audio?: boolean;
  count?: number;
  compare?: boolean;
}

export type ModelLifecycleStatus = "active" | "legacy" | "deprecated";
export type ModelLicenseTier =
  | "commercial-api"
  | "open-weights-apache2"
  | "open-weights-community"
  | "local-demo";

export interface EstimateItem {
  model: string;
  provider: string;
  display_name: string;
  modality: Modality;
  estimated_usd: number;
  unit_price_usd: number;
  unit: string;
  multiplier: number;
  breakdown: string;
  configured: boolean;
  local: boolean;
  status?: ModelLifecycleStatus;
  license_tier?: ModelLicenseTier;
  replacement?: string;
  deprecation_note?: string;
  as_of?: string;
}

export interface EstimateResponse {
  primary: EstimateItem;
  comparisons?: EstimateItem[];
  currency: string;
  pricing_note?: string;
  status?: ModelLifecycleStatus;
  license_tier?: ModelLicenseTier;
  replacement?: string;
  deprecation_note?: string;
  warning?: string;
}

export interface ShotManifestShot {
  id: string;
  title?: string;
  source_uri: string;
  source_in_s: number;
  source_out_s: number;
  timeline_in_s: number;
  timeline_out_s: number;
  speed?: number;
  transition_in?: string | null;
  transition_out?: string | null;
  prompt?: string | null;
  hook?: string | null;
  score?: number | null;
  subtitles?: Array<{ start_s: number; end_s: number; text: string; speaker?: string; language?: string }>;
  model?: string;
  resolution?: string;
  audio?: boolean;
  seed?: number;
  reference_asset_ids?: string[];
  metadata?: Record<string, unknown>;
}

export interface ShotManifest {
  schema_version: "1.0";
  source_tool?: string;
  generated_at?: string;
  project_id?: string;
  title?: string;
  fps?: number;
  aspect_ratio?: string;
  tracks?: Array<Record<string, unknown>>;
  shots: ShotManifestShot[];
  metadata?: Record<string, unknown>;
}

export interface BatchItemRequest {
  id?: string;
  title?: string;
  request: JobRequest;
}

export interface BatchRequest {
  name?: string;
  project_id?: string;
  concurrency?: number;
  max_cost_usd?: number;
  default_model?: string;
  fallback_models?: string[];
  webhook_url?: string;
  webhook_secret?: string;
  wait?: boolean;
  items: BatchItemRequest[];
}

export interface ManifestBatchRequest {
  manifest: ShotManifest;
  name?: string;
  project_id?: string;
  model?: string;
  resolution?: string;
  audio?: boolean;
  concurrency?: number;
  max_cost_usd?: number;
  fallback_models?: string[];
  webhook_url?: string;
  webhook_secret?: string;
  cache?: CachePolicy;
  wait?: boolean;
}

export interface BatchItem {
  index: number;
  id: string;
  title?: string;
  job_id?: string;
  status: JobStatus;
  model?: string;
  provider?: string;
  cache_hit?: boolean;
  fallback_used?: boolean;
  estimated_usd: number;
  cost_usd: number;
  saved_usd: number;
  asset_url?: string;
  asset_id?: string;
  sha256?: string;
  error?: string;
  latency_ms?: number;
}

export interface Batch {
  id: string;
  name?: string;
  project_id: string;
  source: "batch" | "shot-manifest";
  status: BatchStatus;
  concurrency: number;
  max_cost_usd?: number;
  budget_tripped?: boolean;
  total: number;
  completed: number;
  succeeded: number;
  failed: number;
  cached: number;
  estimated_usd: number;
  cost_usd: number;
  saved_usd: number;
  items: BatchItem[];
  resolved_manifest?: ShotManifest;
  created_at: string;
  completed_at?: string;
  latency_ms?: number;
}

export interface ProjectRequest {
  id: string;
  name?: string;
  daily_limit_usd?: number;
  monthly_limit_usd?: number;
  per_job_limit_usd?: number;
  api_key?: string;
  webhook_url?: string;
  webhook_secret?: string;
}

export interface BudgetStatus {
  project_id?: string;
  daily_limit_usd: number;
  monthly_limit_usd: number;
  per_job_limit_usd: number;
  daily_spent_usd: number;
  monthly_spent_usd: number;
  total_spent_usd: number;
  reserved_usd: number;
  daily_remaining_usd: number;
  monthly_remaining_usd: number;
  saved_usd: number;
  cache_hits: number;
  cache_misses: number;
  cache_hit_rate: number;
  total_jobs: number;
  vcr_replays: number;
  dry_run_jobs: number;
  budget_rejections: number;
  fallback_recoveries: number;
}

export interface ProjectSummary {
  id: string;
  name: string;
  daily_limit_usd: number;
  monthly_limit_usd: number;
  per_job_limit_usd: number;
  has_api_key: boolean;
  webhook_url?: string;
  budget: BudgetStatus;
}

export interface ProviderStats {
  provider: string;
  configured: boolean;
  local: boolean;
  models_count: number;
  requests: number;
  succeeded: number;
  failed: number;
  cache_hits: number;
  success_rate_pct: number;
  p50_latency_ms: number;
  p95_latency_ms: number;
  avg_latency_ms: number;
  spend_usd: number;
  saved_usd: number;
  fallback_recoveries: number;
  fallbacks_triggered: number;
}

export interface WebhookDelivery {
  id: string;
  event: string;
  target_url: string;
  job_id?: string;
  batch_id?: string;
  project_id: string;
  signed: boolean;
  signature?: string;
  status: "pending" | "retrying" | "delivered" | "failed";
  attempts: number;
  max_attempts: number;
  status_code?: number;
  error?: string;
  latency_ms?: number;
  created_at: string;
}

export interface AssetUploadResponse {
  id: string;
  sha256: string;
  url: string;
  deduplicated: boolean;
  asset: Asset;
}

export interface SSEEvent {
  id?: string;
  event: string;
  data: unknown;
}

export class MuxGateError extends Error {
  status: number;
  code: string;
  details: unknown;

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message);
    this.name = "MuxGateError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

/**
 * Constant-time HMAC-SHA256 verification for `X-MuxGate-Signature-256: sha256=<hex>` headers.
 */
export async function verifyWebhookSignature(
  secret: string,
  payload: string | Uint8Array,
  signatureHeader: string,
): Promise<boolean> {
  if (!secret || !signatureHeader || !signatureHeader.startsWith("sha256=")) {
    return false;
  }
  const enc = new TextEncoder();
  const key = await globalThis.crypto.subtle.importKey(
    "raw",
    enc.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const raw = typeof payload === "string" ? enc.encode(payload) : payload;
  const sigBuf = await globalThis.crypto.subtle.sign("HMAC", key, raw);
  const hex = Array.from(new Uint8Array(sigBuf))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
  const expected = "sha256=" + hex;
  if (expected.length !== signatureHeader.length) {
    return false;
  }
  let diff = 0;
  for (let i = 0; i < expected.length; i++) {
    diff |= expected.charCodeAt(i) ^ signatureHeader.charCodeAt(i);
  }
  return diff === 0;
}

function bytesToBase64(bytes: Uint8Array): string {
  if (typeof Buffer !== "undefined") {
    return Buffer.from(bytes).toString("base64");
  }
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

export class MuxGateClient {
  private baseUrl: string;
  private apiKey?: string;
  private projectId?: string;
  private fetchImpl: typeof globalThis.fetch;

  constructor(opts: MuxGateOptions = {}) {
    this.baseUrl = (opts.baseUrl ?? "http://127.0.0.1:8787").replace(/\/+$/, "");
    this.apiKey = opts.apiKey;
    this.projectId = opts.projectId;
    this.fetchImpl = opts.fetch ?? globalThis.fetch;
  }

  private buildHeaders(extra?: Record<string, string>, projectOverride?: string): Record<string, string> {
    const h: Record<string, string> = {};
    if (this.apiKey) {
      h["Authorization"] = `Bearer ${this.apiKey}`;
    }
    const proj = projectOverride ?? this.projectId;
    if (proj) {
      h["X-MuxGate-Project"] = proj;
    }
    if (extra) {
      Object.assign(h, extra);
    }
    return h;
  }

  private async requestJSON<T>(
    method: string,
    path: string,
    opts?: { body?: unknown; headers?: Record<string, string>; projectId?: string },
  ): Promise<T> {
    const headers = this.buildHeaders(opts?.headers, opts?.projectId);
    let bodyStr: string | undefined;
    if (opts?.body !== undefined) {
      headers["Content-Type"] = "application/json";
      bodyStr = JSON.stringify(opts.body);
    }
    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: bodyStr,
    });
    const text = await res.text();
    let parsed: Record<string, unknown> | undefined;
    try {
      parsed = text ? (JSON.parse(text) as Record<string, unknown>) : undefined;
    } catch {
      parsed = undefined;
    }
    if (!res.ok) {
      const errObj = (parsed?.error ?? {}) as Record<string, unknown>;
      throw new MuxGateError(
        res.status,
        String(errObj.code ?? "http_error"),
        String(errObj.message ?? (text || `HTTP ${res.status}`)),
        errObj,
      );
    }
    return parsed as T;
  }

  async health(): Promise<Record<string, unknown>> {
    return this.requestJSON("GET", "/healthz");
  }

  async openapi(): Promise<string> {
    const res = await this.fetchImpl(`${this.baseUrl}/openapi.yaml`);
    if (!res.ok) {
      throw new MuxGateError(res.status, "openapi_error", `HTTP ${res.status}`);
    }
    return res.text();
  }

  async estimate(req: EstimateRequest): Promise<EstimateResponse> {
    return this.requestJSON("POST", "/v1/media/estimate", { body: req });
  }

  async submitJob(req: JobRequest, opts?: { idempotencyKey?: string; projectId?: string }): Promise<Job> {
    const headers: Record<string, string> = {};
    if (opts?.idempotencyKey) {
      headers["Idempotency-Key"] = opts.idempotencyKey;
    }
    return this.requestJSON("POST", "/v1/media/jobs", {
      body: req,
      headers,
      projectId: opts?.projectId ?? req.project_id,
    });
  }

  async getJob(id: string): Promise<Job> {
    return this.requestJSON("GET", `/v1/media/jobs/${encodeURIComponent(id)}`);
  }

  async listJobs(params?: { limit?: number; status?: JobStatus; modality?: Modality; projectId?: string }): Promise<{ total: number; data: Job[] }> {
    const q = new URLSearchParams();
    if (params?.limit) q.set("limit", String(params.limit));
    if (params?.status) q.set("status", params.status);
    if (params?.modality) q.set("modality", params.modality);
    if (params?.projectId) q.set("project", params.projectId);
    const qs = q.toString() ? `?${q.toString()}` : "";
    return this.requestJSON("GET", `/v1/media/jobs${qs}`, { projectId: params?.projectId });
  }

  async cancelJob(id: string): Promise<Job> {
    return this.requestJSON("DELETE", `/v1/media/jobs/${encodeURIComponent(id)}`);
  }

  async submitBatch(req: BatchRequest): Promise<Batch> {
    return this.requestJSON("POST", "/v1/media/batches", {
      body: req,
      projectId: req.project_id,
    });
  }

  async submitManifestBatch(req: ManifestBatchRequest): Promise<Batch> {
    return this.requestJSON("POST", "/v1/media/batches/from-manifest", {
      body: req,
      projectId: req.project_id,
    });
  }

  async listBatches(params?: { limit?: number; status?: BatchStatus; projectId?: string }): Promise<{ total: number; data: Batch[] }> {
    const q = new URLSearchParams();
    if (params?.limit) q.set("limit", String(params.limit));
    if (params?.status) q.set("status", params.status);
    if (params?.projectId) q.set("project", params.projectId);
    const qs = q.toString() ? `?${q.toString()}` : "";
    return this.requestJSON("GET", `/v1/media/batches${qs}`, { projectId: params?.projectId });
  }

  async getBatch(id: string): Promise<Batch> {
    return this.requestJSON("GET", `/v1/media/batches/${encodeURIComponent(id)}`);
  }

  async getResolvedManifest(batchId: string): Promise<ShotManifest> {
    return this.requestJSON("GET", `/v1/media/batches/${encodeURIComponent(batchId)}/manifest`);
  }

  async uploadAssetBytes(
    bytes: Uint8Array,
    opts?: { filename?: string; contentType?: string; modality?: Modality; prompt?: string; projectId?: string },
  ): Promise<AssetUploadResponse> {
    return this.requestJSON("POST", "/v1/assets/upload", {
      body: {
        data_base64: bytesToBase64(bytes),
        filename: opts?.filename,
        content_type: opts?.contentType,
        modality: opts?.modality,
        prompt: opts?.prompt,
        project_id: opts?.projectId,
      },
      projectId: opts?.projectId,
    });
  }

  async listAssets(params?: {
    q?: string;
    modality?: Modality;
    model?: string;
    source?: "upload" | "generated";
    projectId?: string;
    limit?: number;
  }): Promise<{ total: number; data: Asset[] }> {
    const q = new URLSearchParams();
    if (params?.q) q.set("q", params.q);
    if (params?.modality) q.set("modality", params.modality);
    if (params?.model) q.set("model", params.model);
    if (params?.source) q.set("source", params.source);
    if (params?.projectId) q.set("project", params.projectId);
    if (params?.limit) q.set("limit", String(params.limit));
    const qs = q.toString() ? `?${q.toString()}` : "";
    return this.requestJSON("GET", `/v1/assets${qs}`, { projectId: params?.projectId });
  }

  async deleteAsset(id: string): Promise<{ deleted: boolean; id: string }> {
    return this.requestJSON("DELETE", `/v1/assets/${encodeURIComponent(id)}`);
  }

  async createProject(req: ProjectRequest): Promise<ProjectSummary> {
    return this.requestJSON("POST", "/v1/projects", { body: req });
  }

  async listProjects(): Promise<{ total: number; data: ProjectSummary[] }> {
    return this.requestJSON("GET", "/v1/projects");
  }

  async getBudget(projectId?: string): Promise<BudgetStatus> {
    const qs = projectId ? `?project=${encodeURIComponent(projectId)}` : "";
    return this.requestJSON("GET", `/v1/budget${qs}`, { projectId });
  }

  async getProviderStats(): Promise<{ mode: string; summary: Record<string, unknown>; data: ProviderStats[] }> {
    return this.requestJSON("GET", "/v1/providers/stats");
  }

  async listWebhookDeliveries(params?: {
    limit?: number;
    event?: string;
    status?: string;
    projectId?: string;
  }): Promise<{ total: number; data: WebhookDelivery[] }> {
    const q = new URLSearchParams();
    if (params?.limit) q.set("limit", String(params.limit));
    if (params?.event) q.set("event", params.event);
    if (params?.status) q.set("status", params.status);
    if (params?.projectId) q.set("project", params.projectId);
    const qs = q.toString() ? `?${q.toString()}` : "";
    return this.requestJSON("GET", `/v1/webhooks/deliveries${qs}`, { projectId: params?.projectId });
  }

  async *streamEvents(opts?: { projectId?: string; signal?: AbortSignal }): AsyncGenerator<SSEEvent> {
    const qs = opts?.projectId ? `?project=${encodeURIComponent(opts.projectId)}` : "";
    const res = await this.fetchImpl(`${this.baseUrl}/v1/events${qs}`, {
      method: "GET",
      headers: this.buildHeaders({ Accept: "text/event-stream" }, opts?.projectId),
      signal: opts?.signal,
    });
    if (!res.ok || !res.body) {
      throw new MuxGateError(res.status, "sse_error", `SSE failed with HTTP ${res.status}`);
    }
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        let sep: number;
        while ((sep = buffer.indexOf("\n\n")) !== -1) {
          const frame = buffer.slice(0, sep);
          buffer = buffer.slice(sep + 2);
          let id: string | undefined;
          let event = "message";
          const dataLines: string[] = [];
          for (const line of frame.split("\n")) {
            if (line.startsWith(":") || line === "") continue;
            if (line.startsWith("id:")) id = line.slice(3).trim();
            else if (line.startsWith("event:")) event = line.slice(6).trim();
            else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
          }
          if (dataLines.length > 0) {
            const raw = dataLines.join("\n");
            let parsed: unknown = raw;
            try {
              parsed = JSON.parse(raw);
            } catch {
              // keep raw string
            }
            yield { id, event, data: parsed };
          }
        }
      }
    } finally {
      reader.releaseLock();
    }
  }
}
