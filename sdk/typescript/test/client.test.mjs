import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, open, unlink, rmdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { Client, BridgeError } from "../dist/index.js";

const executable =
  process.env.SJTU_BRIDGE_TEST_EXE ??
  resolve("../../bin", process.platform === "win32" ? "sjtu.exe" : "sjtu");
const connection = process.env.SJTU_BRIDGE_TEST_CONNECTION;
const code = (expected) => (error) => error instanceof BridgeError && error.code === expected;

test("public session, scoped search, rejection and explicit close", async () => {
  const client = await Client.public({ executable });
  try {
    const [caps, svc] = await Promise.all([
      client.capabilities({ query: "课件" }),
      client.services({ limit: 1 }),
    ]);
    assert.ok(svc.total > 1 && caps.some((c) => c.id === "canvas.files.list" && !c.authorized));
    await assert.rejects(client.invoke("canvas.assignments.list", {}), code("PERMISSION_DENIED"));
    await assert.rejects(client.page("digital.mail.move", {}), code("INVALID_ARGUMENT"));
    await assert.rejects(client.capabilities({}, AbortSignal.abort()), code("CANCELED"));
    const active = client.capabilities();
    const controller = new AbortController();
    const queued = client.service("failed-grade-record", controller.signal);
    controller.abort();
    await assert.rejects(queued, code("CANCELED"));
    assert.ok((await active).length);
    await assert.rejects(
      client.invoke("public.calendars.list", { query: "x".repeat(262144) }),
      code("INVALID_ARGUMENT"),
    );
    assert.ok((await client.service("failed-grade-record")).id);
  } finally {
    client.close();
  }
  await assert.rejects(client.capabilities(), code("SESSION_CLOSED"));
  await assert.rejects(
    Client.open({ executable, connection: resolve("missing-connection") }),
    code("CONNECTION_NOT_FOUND"),
  );
});

test("an interrupted in-flight call closes the pipe without dispatching later requests", async () => {
  const client = await Client.public({ executable });
  const controller = new AbortController();
  const first = client.capabilities({}, controller.signal);
  const queued = client.service("failed-grade-record");
  controller.abort();
  await Promise.all([
    assert.rejects(first, code("CANCELED")),
    assert.rejects(queued, code("SESSION_CLOSED")),
  ]);
  await assert.rejects(client.capabilities(), code("SESSION_CLOSED"));
  client.close();
});

test(
  "two-source agenda, independent grants, pause, integrity and resume",
  { skip: !connection },
  async () => {
    const client = await Client.open({ executable, connection });
    const dir = await mkdtemp(join(tmpdir(), "sjtu-test-"));
    const path = join(dir, "partial");
    const file = await open(path, "wx+", 0o600);
    try {
      const term = {
        account_ref: "teaching:student:SYN0001",
        resource_ref: "teaching:term:2026:1",
        view: "schedule_v1",
        limit: 1,
      };
      const q = { account_ref: "canvas:user:7", course_ref: "canvas:course:1", view: "summary_v1", limit: 1 };
      const sources = [
        { capability: "learning.timetable.list", input: term },
        { capability: "canvas.assignments.list", input: q },
      ];
      assert.equal((await client.learningTimetableList(term)).data.items[0].title, "合成课程");
      assert.equal((await client.assignments(q)).data.items[0].due_at, null);
      const rows = [];
      for await (const page of client.pages(sources[1].capability, q)) rows.push(...page.data.items);
      assert.deepEqual(
        rows.map((row) => row.assignment_ref),
        ["canvas:assignment:10", "canvas:assignment:11"],
      );
      const prepared = await client.prepareReads(
        sources.map(({ capability }) => ({ capability, input: {} })),
      );
      assert.deepEqual(prepared, sources);
      const result = await client.agenda(prepared, 3);
      assert.equal(result[1].pages[1].data.items[0].title, "第二页合成标题");
      await assert.rejects(client.agenda(sources, 2), code("PAGE_LIMIT"));
      await assert.rejects(
        client.canvasAssignmentsList({ ...q, course_ref: "canvas:course:2" }),
        code("PERMISSION_DENIED"),
      );
      const request = () =>
        client.requestContent("canvas.files.content", { ...q, view: "content_v1", item_id: "7" });
      const d = await request();
      let checkpoint;
      await assert.rejects(
        client.download(d.ref, file, {
          onProgress(state) {
            checkpoint = state;
            return state.offset === 0;
          },
        }),
        code("CANCELED"),
      );
      assert.equal(checkpoint.offset, 262144);
      const next = await request();
      assert.notEqual(next.ref, d.ref);
      await file.write(Buffer.from([1]), 0, 1, 0);
      await assert.rejects(client.download(next.ref, file, { checkpoint }), code("OUTPUT_UNAVAILABLE"));
      await file.write(Buffer.from([0]), 0, 1, 0);
      await client.download(next.ref, file, { checkpoint });
      const got = await file.readFile();
      assert.equal(got.length, 262151);
      assert.ok(got.every((b, i) => b === i % 251));
    } finally {
      client.close();
      await file.close();
      await unlink(path);
      await rmdir(dir);
    }
  },
);
