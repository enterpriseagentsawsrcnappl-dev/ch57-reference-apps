import type { ApiErrorBody } from './types';

/** Error raised for any non-2xx answer. `code` and `message` come from the {code, message} envelope when present. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

function describe(status: number, body: unknown): ApiError {
  const envelope = body as Partial<ApiErrorBody> | null;
  if (envelope && typeof envelope.code === 'string' && typeof envelope.message === 'string') {
    return new ApiError(status, envelope.code, envelope.message);
  }
  // FastAPI validation errors (422) arrive as {detail: [...]}; keep the status as the code.
  return new ApiError(status, 'http_error', `Request failed with HTTP ${status}`);
}

/** Calls the API on the same origin (the Vite/preview proxy forwards it). Throws ApiError on failure. */
export async function apiRequest<T>(
  path: string,
  init: { method?: string; headers?: Record<string, string>; body?: unknown } = {},
): Promise<T> {
  const headers: Record<string, string> = { accept: 'application/json', ...(init.headers ?? {}) };
  let body: string | undefined;
  if (init.body !== undefined) {
    headers['content-type'] = 'application/json';
    body = JSON.stringify(init.body);
  }
  const res = await fetch(path, { method: init.method ?? 'GET', headers, body });
  const text = await res.text();
  const parsed = text ? (JSON.parse(text) as unknown) : null;
  if (!res.ok) throw describe(res.status, parsed);
  return parsed as T;
}

export const apiGet = <T>(path: string) => apiRequest<T>(path);
export const apiPost = <T>(path: string, body?: unknown) => apiRequest<T>(path, { method: 'POST', body });
