import { createHash } from "node:crypto";
import type { FileHandle } from "node:fs/promises";
import { BridgeError, Session } from "./session.js";
import type {
  AgendaSeries,
  Assignment,
  CampusQuery,
  CampusRecord,
  CanvasRecord,
  Capability,
  Content,
  CourseQuery,
  DownloadOptions,
  Filter,
  Invocation,
  JsonObject,
  Page,
  Scope,
  ServiceFilter,
  ServiceEntry,
  ServicePage,
} from "./types.js";
export { BridgeError } from "./session.js";
export type * from "./types.js";

export interface OpenOptions {
  /** Absolute path to a trusted sjtu executable. */
  executable: string;
  timeoutMs?: number;
}

function interrupted(signal?: AbortSignal): void {
  if (signal?.aborted) throw new BridgeError("CANCELED", "Download canceled");
}

function descriptor(d: Content, ref?: string): Content {
  if (
    !d ||
    (ref !== undefined && ref !== d.ref) ||
    !/^[a-f0-9]{64}$/.test(d.ref) ||
    !/^[a-f0-9]{64}$/.test(d.resume_id) ||
    !Number.isSafeInteger(d.size) ||
    d.size < 0 ||
    d.size > 2 ** 30 ||
    d.chunk_size !== 262144 ||
    !d.version
  ) {
    throw new BridgeError("RESPONSE_INCOMPLETE", "Invalid content descriptor");
  }
  return d;
}

/** One reusable local session. No shell, automatic retries, account selection or vault access. */
export class Client {
  readonly #session: Session;
  private constructor(session: Session) {
    this.#session = session;
  }

  static async open(options: OpenOptions & { connection: string }): Promise<Client> {
    if (!options.connection) throw new BridgeError("CLIENT_UNAUTHORIZED", "Connection path required");
    return new Client(await Session.start(options.executable, options.connection, options.timeoutMs));
  }
  static async public(options: OpenOptions): Promise<Client> {
    return new Client(await Session.start(options.executable, null, options.timeoutMs));
  }
  close(): void {
    this.#session.close();
  }
  capabilities(filter: Filter = {}, signal?: AbortSignal): Promise<Capability[]> {
    return this.#session.request("capabilities", filter, signal);
  }
  services(filter: ServiceFilter = {}, signal?: AbortSignal): Promise<ServicePage> {
    return this.#session.request("services", filter, signal);
  }
  service(id: string, signal?: AbortSignal): Promise<ServiceEntry> {
    return this.#session.request("service", { id }, signal);
  }
  invoke<T = JsonObject>(capability: string, input: object, signal?: AbortSignal): Promise<T> {
    return this.#session.request("invoke", { capability, input }, signal);
  }
  page<T = JsonObject>(capability: string, input: object, signal?: AbortSignal): Promise<Page<T>> {
    return this.#session.request("page", { capability, input }, signal);
  }

  /** A thrown error after the first page means the preceding pages are partial. */
  async *pages<T = JsonObject>(
    capability: string,
    input: object,
    options: { maxPages?: number; signal?: AbortSignal } = {},
  ): AsyncGenerator<Page<T>> {
    const max = options.maxPages ?? 64;
    if (!Number.isInteger(max) || max < 1 || max > 256)
      throw new BridgeError("INVALID_ARGUMENT", "Invalid page budget");
    const query: JsonObject = structuredClone(input) as JsonObject;
    const seen = new Set<string>();
    if (query.cursor !== undefined) {
      if (typeof query.cursor !== "string" || !query.cursor)
        throw new BridgeError("INVALID_ARGUMENT", "Invalid initial cursor");
      seen.add(query.cursor);
    }
    for (let i = 0; i < max; ++i) {
      const page = await this.page<T>(capability, query, options.signal);
      const next = page.meta.next_cursor;
      if (
        page.meta.has_more !== (next !== null) ||
        (next !== null && (typeof next !== "string" || !next || seen.has(next)))
      ) {
        throw new BridgeError("RESPONSE_INCOMPLETE", "Invalid or repeated cursor");
      }
      yield page;
      if (next === null) return;
      seen.add(next);
      query.cursor = next;
    }
    throw new BridgeError("PAGE_LIMIT", "More pages remain");
  }

  /** Fill only unambiguous scope fields and granted limits, without reading campus data. */
  prepareReads(requests: readonly Invocation[], signal?: AbortSignal): Promise<Invocation[]> {
    return this.#session.request("prepare", { requests }, signal);
  }
  agenda(sources: readonly Invocation[], maxPages = 64, signal?: AbortSignal): Promise<AgendaSeries[]> {
    return this.#session.request("agenda", { sources, max_pages: maxPages }, signal);
  }
  assignments(q: CourseQuery, signal?: AbortSignal) {
    return this.page<Assignment>("canvas.assignments.list", q, signal);
  }
  courses(q: Scope, signal?: AbortSignal) {
    return this.page<CanvasRecord>("canvas.courses.list", q, signal);
  }
  canvasTodo(q: CourseQuery, signal?: AbortSignal) {
    return this.page<CanvasRecord>("canvas.todo.list", q, signal);
  }
  timetable(q: CampusQuery, signal?: AbortSignal) {
    return this.page<CampusRecord>("learning.timetable.list", q, signal);
  }
  terms(q: CampusQuery, signal?: AbortSignal) {
    return this.page<CampusRecord>("learning.timetable.terms", q, signal);
  }
  exams(q: CampusQuery, signal?: AbortSignal) {
    return this.page<CampusRecord>("learning.exams.list", q, signal);
  }
  registrations(q: CampusQuery, signal?: AbortSignal) {
    return this.page<CampusRecord>("development.activities.registrations", q, signal);
  }
  calendarEvents(q: CampusQuery, signal?: AbortSignal) {
    return this.page<CampusRecord>("digital.calendar.events", q, signal);
  }

  async requestContent(capability: string, input: object, signal?: AbortSignal): Promise<Content> {
    return descriptor(await this.#session.request("content.request", { capability, input }, signal));
  }
  async describeContent(ref: string, signal?: AbortSignal): Promise<Content> {
    return descriptor(await this.#session.request("content.describe", { ref }, signal), ref);
  }
  async readContentChunk(d: Content, offset: number, length: number, signal?: AbortSignal): Promise<Buffer> {
    descriptor(d);
    if (
      !Number.isSafeInteger(offset) ||
      offset < 0 ||
      offset > d.size ||
      !Number.isSafeInteger(length) ||
      length <= 0 ||
      length > d.chunk_size
    ) {
      throw new BridgeError("INVALID_ARGUMENT", "Invalid content range");
    }
    const { data } = await this.#session.request<{ data: string }>(
      "content.read",
      { ref: d.ref, version: d.version, offset, length },
      signal,
    );
    const bytes = Buffer.from(data, "base64");
    if (bytes.length !== Math.min(length, d.size - offset) || bytes.toString("base64") !== data) {
      throw new BridgeError("RESPONSE_INCOMPLETE", "Content range truncated");
    }
    return bytes;
  }

  /** Use a private, exclusively owned read/write file, never append mode. A
   * changed object, authorization or Broker requires a new empty target. */
  async download(ref: string, file: FileHandle, options: DownloadOptions = {}): Promise<Content> {
    const d = await this.describeContent(ref, options.signal);
    const initial = options.checkpoint && { ...options.checkpoint };
    if (initial && initial.resume_id !== d.resume_id)
      throw new BridgeError("CONTENT_CHANGED", "Start a fresh download");
    let offset = initial?.offset ?? 0;
    const badFile = () => new BridgeError("OUTPUT_UNAVAILABLE", "Cannot verify or write partial output");
    const info = await file.stat().catch(() => {
      throw badFile();
    });
    if (!info.isFile() || info.size !== offset || offset < 0 || offset > d.size) throw badFile();
    const hash = createHash("sha256");
    const buf = Buffer.alloc(32768);
    try {
      for (let pos = 0; pos < offset; ) {
        interrupted(options.signal);
        const { bytesRead } = await file.read(buf, 0, Math.min(buf.length, offset - pos), pos).catch(() => {
          throw badFile();
        });
        if (!bytesRead) throw badFile();
        hash.update(buf.subarray(0, bytesRead));
        pos += bytesRead;
      }
    } finally {
      buf.fill(0);
    }
    if (initial && initial.prefix_sha256 !== hash.copy().digest("hex")) throw badFile();
    for (;;) {
      interrupted(options.signal);
      const checkpoint = { resume_id: d.resume_id, offset, prefix_sha256: hash.copy().digest("hex") };
      if ((await options.onProgress?.(checkpoint, d.size)) === false)
        throw new BridgeError("CANCELED", "Download paused");
      interrupted(options.signal);
      if (offset === d.size && d.size > 0) return d;
      const chunk = await this.readContentChunk(
        d,
        offset,
        Math.max(1, Math.min(d.chunk_size, d.size - offset)),
        options.signal,
      );
      interrupted(options.signal);
      if (!d.size) return d;
      const { bytesWritten } = await file.write(chunk, 0, chunk.length, offset).catch(() => {
        throw badFile();
      });
      if (bytesWritten !== chunk.length) throw badFile();
      hash.update(chunk);
      offset += bytesWritten;
    }
  }
}
