// Response shapes of the ch57 API (app/main.py). Field names match the Pydantic models.

export type ArtifactKey = 'threat_model' | 'architecture' | 'eval_suite' | 'runbook';

export interface ArtifactOut {
  path: string | null;
  present: boolean;
  bytes: number;
  problem: string | null;
}

export interface EvaluationOut {
  suite: string;
  template: string;
  cases: number;
  metrics: Record<string, number>;
  gate_passed: Record<string, boolean>;
  passed: boolean;
  failed_cases: string[];
}

export interface AppCheckOut {
  id: string;
  name: string;
  template: string;
  passed: boolean;
  problems: string[];
  artifacts: Record<ArtifactKey, ArtifactOut>;
  evaluation: EvaluationOut | null;
}

export interface CheckOut {
  passed: boolean;
  checked_at: string;
  apps: AppCheckOut[];
}

export interface AppOut {
  id: string;
  name: string;
  template: string;
  description: string;
  status: string;
  eval_suite: string;
  check_status: 'passing' | 'failing' | 'not_checked';
  last_check: { passed: boolean; problems: string[]; checked_at: string } | null;
  artifacts: Record<ArtifactKey, ArtifactOut>;
}

export interface ApiErrorBody {
  code: string;
  message: string;
}

export interface OpenApiSchemaRef {
  $ref?: string;
  type?: string;
  items?: OpenApiSchemaRef;
}

export interface OpenApiOperation {
  summary?: string;
  description?: string;
  tags?: string[];
  requestBody?: { content?: Record<string, { schema?: OpenApiSchemaRef }> };
  responses?: Record<string, { description?: string; content?: Record<string, { schema?: OpenApiSchemaRef }> }>;
}

export interface OpenApiDocument {
  info?: { title?: string; version?: string };
  paths?: Record<string, Partial<Record<'get' | 'post' | 'put' | 'patch' | 'delete', OpenApiOperation>>>;
}
