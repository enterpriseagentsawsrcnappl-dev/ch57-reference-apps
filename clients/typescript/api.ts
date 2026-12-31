// Typed client for contracts/openapi/eaip-task-api.openapi.yaml.
// Bearer tokens come from an injected provider (window.__EAIP_AUTH__.getAccessToken);
// they are never written to localStorage or sessionStorage.

export interface CreateTaskRequest {
  intent: string;
  input: Record<string, unknown>;
}

export type TaskStatus =
  | "PENDING"
  | "RUNNING"
  | "RETRYABLE"
  | "SUCCEEDED"
  | "DENIED"
  | "FAILED"
  | "NEEDS_RECONCILIATION";

export interface Task {
  task_id: string;
  status: TaskStatus;
  schema_version: 1;
  created_at: string;
}

export interface ApiError {
  code: string;
  message: string;
}

export class EAIPApiError extends Error {
  constructor(public readonly status: number, public readonly body: ApiError) {
    super(`${status} ${body.code}`);
    this.name = "EAIPApiError";
  }
}

export interface AuthBootstrap {
  getAccessToken(): Promise<string>;
}

declare global {
  interface Window {
    __EAIP_AUTH__?: AuthBootstrap;
  }
}

export interface TaskClientOptions {
  baseUrl: string;
  fetchImpl?: typeof fetch;
  auth?: AuthBootstrap;
}

export class TaskClient {
  private readonly baseUrl: string;
  private readonly fetchImpl: typeof fetch;
  private readonly auth: AuthBootstrap | undefined;

  constructor(options: TaskClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.fetchImpl = options.fetchImpl ?? fetch.bind(globalThis);
    this.auth = options.auth;
  }

  private async authorization(): Promise<string> {
    const provider = this.auth ?? (typeof window !== "undefined" ? window.__EAIP_AUTH__ : undefined);
    if (!provider) {
      throw new Error("EAIP auth bootstrap is not configured");
    }
    return `Bearer ${await provider.getAccessToken()}`;
  }

  private async send<T>(method: "GET" | "POST", path: string, init: {
    body?: unknown;
    headers?: Record<string, string>;
  } = {}): Promise<T> {
    const headers: Record<string, string> = {
      Accept: "application/json",
      Authorization: await this.authorization(),
      ...init.headers,
    };
    if (init.body !== undefined) {
      headers["Content-Type"] = "application/json";
    }
    const response = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: init.body === undefined ? undefined : JSON.stringify(init.body),
    });
    const payload = (await response.json().catch(() => ({ code: "invalid_response", message: "" }))) as
      | T
      | ApiError;
    if (!response.ok) {
      throw new EAIPApiError(response.status, payload as ApiError);
    }
    return payload as T;
  }

  /** POST /v1/tasks. The idempotency key must be stable across retries of the same request. */
  createTask(request: CreateTaskRequest, idempotencyKey: string, traceparent?: string): Promise<Task> {
    if (idempotencyKey.length < 8 || idempotencyKey.length > 128) {
      throw new RangeError("Idempotency-Key must be 8 to 128 characters");
    }
    const headers: Record<string, string> = { "Idempotency-Key": idempotencyKey };
    if (traceparent) {
      headers.traceparent = traceparent;
    }
    return this.send<Task>("POST", "/v1/tasks", { body: request, headers });
  }

  /** GET /v1/tasks/{taskId}. A task outside the caller's tenant returns 404. */
  getTask(taskId: string): Promise<Task> {
    return this.send<Task>("GET", `/v1/tasks/${encodeURIComponent(taskId)}`);
  }
}
