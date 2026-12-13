export type JsonObject = Record<string, unknown>;
export interface CapabilitySummary extends JsonObject {
  id: string;
  title: string;
  description: string;
  authorized: boolean;
  operation: "read" | "write";
  delivery: "navigation" | "query";
  category: string;
  service: string;
  cli_command: string;
  mcp_tool: string;
}
export interface Capability extends CapabilitySummary {
  provider: string;
  task_group: string;
  contract_version: string;
  input_sources?: { parameter: string; capability: string; field: string; strip_prefix?: string }[];
  input_schema?: JsonObject;
  output_schema?: JsonObject;
}
export interface Filter {
  query?: string;
  category?: string;
  task_group?: string;
  service?: string;
}
export interface ServiceFilter extends Filter {
  offset?: number;
  limit?: number;
}
export interface ServiceEntry extends JsonObject {
  id: string;
  title: string;
  purpose: string;
  service: string;
  supported_capability_ids: string[];
  available_capabilities: CapabilitySummary[];
  destinations: Array<JsonObject & { title: string; url: string; kind: string }>;
  manual_limitations: string[];
}
export interface ServicePage {
  items: ServiceEntry[];
  total: number;
  offset: number;
  limit: number;
  next_offset: number | null;
  scope: string;
  revision: string;
  link_checked_this_call: boolean;
}
export interface Invocation {
  capability: string;
  input: object;
}
export interface Page<T = JsonObject> extends JsonObject {
  schema_version: string;
  request_id: string;
  data: { items: T[] };
  meta: JsonObject & {
    has_more: boolean;
    next_cursor: string | null;
    provider?: string;
    coverage?: string;
    fetched_at: string;
    unavailable_modules?: string[];
    stale?: boolean;
    completeness?: string;
  };
}
export interface AgendaSeries {
  capability: string;
  pages: Page[];
}
export interface Scope {
  account_ref: string;
  view: string;
  limit: number;
  cursor?: string;
}
export interface CourseQuery extends Scope {
  course_ref: string;
}
export interface CampusQuery extends Scope {
  resource_ref: string;
  begin?: string;
  end?: string;
  query?: string;
  states?: string[];
}
export interface Assignment {
  course_ref: string;
  assignment_ref: string;
  title?: string;
  due_at: string | null;
}
export interface CampusRecord extends JsonObject {
  record_ref: string;
  resource_ref: string;
  title: string;
  weekday?: string;
  periods?: string;
  weeks?: string;
  location?: string;
  academic?: JsonObject;
  student?: JsonObject;
  collaboration?: JsonObject;
}
export interface CanvasRecord extends JsonObject {
  ref: string;
  course_ref: string;
  title: string;
  due_at?: string;
  url: string;
}
export interface Content {
  ref: string;
  resume_id: string;
  version: string;
  size: number;
  chunk_size: number;
  name: string;
  mime_type: string;
  expires_at: string;
}
export interface Checkpoint {
  resume_id: string;
  offset: number;
  prefix_sha256: string;
}
export interface DownloadOptions {
  signal?: AbortSignal;
  checkpoint?: Checkpoint;
  /** Persist a checkpoint only after ensuring the corresponding bytes are durable. */
  onProgress?: (checkpoint: Checkpoint, total: number) => void | boolean | Promise<void | boolean>;
}
