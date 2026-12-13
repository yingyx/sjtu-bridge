import { randomBytes, timingSafeEqual } from "node:crypto";
import { createConnection, type Socket } from "node:net";
import { execFile, spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { isAbsolute } from "node:path";
import { TextDecoder } from "node:util";

const MAX_RESPONSE = (1 << 20) + 8192;
const MAX_REQUEST = 256 << 10;
type Frame = {
  v: number;
  id: number;
  result?: unknown;
  error?: {
    code: string;
    message: string;
    retryable: boolean;
    request_id?: string;
  };
};

export class BridgeError extends Error {
  constructor(
    readonly code: string,
    message: string,
    readonly retryable = false,
    readonly requestId?: string,
  ) {
    super(message);
    this.name = "BridgeError";
  }
}

const malformed = () => new BridgeError("RESPONSE_INCOMPLETE", "Invalid SDK response");
const closed = () => new BridgeError("SESSION_CLOSED", "Open a new Bridge session");
const canceled = () => new BridgeError("CANCELED", "Request canceled");

interface Job extends Waiting {
  method: string;
  payload: string;
}

interface Waiting {
  id: number;
  resolve: (value: unknown) => void;
  reject: (error: BridgeError) => void;
  release: () => void;
}

const unavailable = () => new BridgeError("BROKER_UNAVAILABLE", "Local Bridge session unavailable");

function attach(executable: string, connection: string, proof: Buffer, timeout: number): Promise<string> {
  return new Promise((resolve, reject) => {
    const child = execFile(
      executable,
      ["sdk", "attach", "--connection", connection],
      { windowsHide: true, shell: false, timeout, maxBuffer: 4096, encoding: "utf8" },
      (error, stdout) => {
        if (error) {
          reject(error.killed ? new BridgeError("TIMEOUT", "SDK handshake timed out") : unavailable());
          return;
        }
        try {
          const reply = JSON.parse(stdout);
          if (reply?.v !== 1 || reply.id !== 0 || "error" in reply === "result" in reply) throw malformed();
          if (
            reply.error &&
            typeof reply.error.code === "string" &&
            typeof reply.error.message === "string"
          ) {
            const e = reply.error;
            reject(new BridgeError(e.code, e.message, e.retryable, e.request_id));
            return;
          }
          const path = reply.result.endpoint;
          if (
            typeof path !== "string" ||
            (process.platform === "win32"
              ? !/^\\\\\.\\pipe\\sjtu-bridge-sdk-[0-9a-f]{64}$/.test(path)
              : !isAbsolute(path) || !/\/s-[0-9a-f]{16}$/.test(path))
          )
            throw malformed();
          resolve(path);
        } catch {
          reject(malformed());
        }
      },
    );
    child.stdin?.on("error", () => reject(unavailable())).end(proof);
  });
}

/** One in-flight request per private stream. Killing a session on interruption
 * avoids misattributing late results. No operation is retried. */
export class Session {
  #child?: ChildProcessWithoutNullStreams;
  #socket?: Socket;
  #waiting?: Waiting;
  #ended = false;
  #timeout: number;
  #sequence = 0;
  #parts: Buffer[] = [];
  #length = 0;
  #queue: Job[] = [];

  private constructor(executable: string, connection: string | null, timeoutMs: number) {
    if (
      !isAbsolute(executable) ||
      (connection !== null && !isAbsolute(connection)) ||
      (process.platform === "win32" && !executable.toLowerCase().endsWith(".exe")) ||
      !Number.isInteger(timeoutMs) ||
      timeoutMs < 1 ||
      timeoutMs > 120_000
    ) {
      throw new BridgeError("INVALID_ARGUMENT", "Use trusted absolute paths and a timeout of 1–120000 ms");
    }
    this.#timeout = timeoutMs;
  }

  async #open(executable: string, connection: string | null): Promise<void> {
    const stopped = () => this.#abort(unavailable());
    if (connection !== null) {
      const proof = randomBytes(64);
      const endpoint = await attach(executable, connection, proof, this.#timeout);
      const socket = (this.#socket = createConnection({ path: endpoint }));
      socket.on("error", stopped).on("close", stopped).on("end", stopped);
      let received = 0;
      socket.on("data", (chunk: Buffer) => {
        if (received === 32) {
          this.#receive(chunk);
          return;
        }
        if (
          chunk.length > 32 - received ||
          !timingSafeEqual(chunk, proof.subarray(received, received + chunk.length))
        ) {
          proof.fill(0);
          this.#abort(unavailable());
          return;
        }
        received += chunk.length;
        if (received === 32) socket.write(proof.subarray(32), () => proof.fill(0));
      });
      return;
    }
    try {
      this.#child = spawn(executable, ["sdk", "serve", "--public"], { windowsHide: true, shell: false });
    } catch {
      throw unavailable();
    }
    this.#child.on("error", stopped).on("close", stopped);
    this.#child.stdin.on("error", stopped);
    this.#child.stderr.on("error", stopped).resume();
    this.#child.stdout
      .on("error", stopped)
      .on("end", stopped)
      .on("data", (chunk: Buffer) => this.#receive(chunk));
  }

  static async start(executable: string, connection: string | null, timeoutMs = 30_000): Promise<Session> {
    const session = new Session(executable, connection, timeoutMs);
    const started = performance.now();
    try {
      await session.#open(executable, connection);
      session.#timeout = Math.max(1, timeoutMs - (performance.now() - started));
      const hello = (await session.#greeting()) as { mode?: string };
      if (hello?.mode !== (connection === null ? "public" : "connected")) throw malformed();
      session.#timeout = timeoutMs;
      return session;
    } catch (error) {
      session.close();
      throw error;
    }
  }

  #receive(chunk: Buffer): void {
    if (this.#ended) return;
    const entry = this.#waiting;
    const end = chunk.indexOf(10);
    this.#length += chunk.length;
    if (!entry || this.#length > MAX_RESPONSE + 1 || (end >= 0 && end !== chunk.length - 1)) {
      this.#abort(malformed());
      return;
    }
    this.#parts.push(chunk);
    if (end < 0) return;
    const bytes = Buffer.concat(this.#parts, this.#length);
    this.#length = 0;
    this.#parts = [];
    let reply: Frame;
    try {
      const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
      reply = JSON.parse(text, (_, value) => {
        if (
          typeof value === "number" &&
          (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))
        )
          throw malformed();
        return value;
      });
      if (
        reply?.v !== 1 ||
        reply.id !== entry.id ||
        "result" in reply === "error" in reply ||
        (reply.error !== undefined &&
          (typeof reply.error.code !== "string" || typeof reply.error.message !== "string"))
      )
        throw malformed();
    } catch {
      this.#abort(malformed());
      return;
    } finally {
      bytes.fill(0);
    }
    this.#waiting = undefined;
    entry.release();
    const error = reply.error;
    if (error) entry.reject(new BridgeError(error.code, error.message, error.retryable, error.request_id));
    else entry.resolve(reply.result);
    this.#dispatch();
  }

  #abort(error: BridgeError): void {
    if (this.#ended) return;
    this.#ended = true;
    const entry = this.#waiting;
    this.#waiting = undefined;
    this.#parts = [];
    entry?.release();
    entry?.reject(error);
    for (const job of this.#queue.splice(0)) {
      job.release();
      job.reject(closed());
    }
    this.#socket?.destroy();
    if (!this.#child) return;
    this.#child.stdin.destroy();
    this.#child.stdout.destroy();
    this.#child.stderr.destroy();
    if (this.#child.exitCode === null && !this.#child.killed) this.#child.kill();
  }

  #greeting(): Promise<unknown> {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(
        () => this.#abort(new BridgeError("TIMEOUT", "SDK handshake timed out")),
        this.#timeout,
      );
      this.#waiting = {
        id: 0,
        resolve,
        reject,
        release() {
          clearTimeout(timer);
        },
      };
    });
  }

  #dispatch(): void {
    while (!this.#waiting && !this.#ended) {
      const job = this.#queue.shift();
      if (!job) return;
      const id = this.#sequence + 1;
      const frame =
        '{"v":1,"id":' + id + ',"method":' + JSON.stringify(job.method) + ',"params":' + job.payload + "}\n";
      if (Buffer.byteLength(frame) > MAX_REQUEST + 1) {
        job.release();
        job.reject(new BridgeError("INVALID_ARGUMENT", "SDK request exceeds 256 KiB"));
        continue;
      }
      this.#sequence = job.id = id;
      this.#waiting = job;
      (this.#socket ?? this.#child!.stdin).write(frame);
    }
  }

  async request<T>(method: string, params: object, signal?: AbortSignal): Promise<T> {
    if (this.#ended) throw closed();
    if (signal?.aborted) throw canceled();
    if (this.#queue.length + (this.#waiting ? 1 : 0) >= 32)
      throw new BridgeError("RATE_LIMITED", "SDK queue full");
    let payload: string;
    try {
      payload = JSON.stringify(params, (_, value) => {
        if (
          typeof value === "number" &&
          (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))
        )
          throw malformed();
        return value;
      });
      if (!payload.startsWith("{") || Buffer.byteLength(payload) > MAX_REQUEST) throw malformed();
    } catch {
      throw new BridgeError("INVALID_ARGUMENT", "Expected bounded JSON input");
    }
    // A queued call has no ID and can be removed immediately. Interrupting
    // an in-flight call closes the pipe so its response cannot be reused.
    return new Promise<T>((resolve, reject) => {
      const cancel = (error: BridgeError) => {
        if (this.#waiting === job) {
          this.#abort(error);
          return;
        }
        const i = this.#queue.indexOf(job);
        if (i < 0) return;
        this.#queue.splice(i, 1);
        job.release();
        job.reject(error);
      };
      const abort = () => cancel(canceled());
      const timer = setTimeout(
        () => cancel(new BridgeError("TIMEOUT", "SDK request timed out")),
        this.#timeout,
      );
      const job: Job = {
        id: 0,
        method,
        payload,
        resolve: (value) => resolve(value as T),
        reject,
        release() {
          clearTimeout(timer);
          signal?.removeEventListener("abort", abort);
        },
      };
      this.#queue.push(job);
      signal?.addEventListener("abort", abort, { once: true });
      if (signal?.aborted) abort();
      else this.#dispatch();
    });
  }

  close(): void {
    this.#abort(closed());
  }
}
