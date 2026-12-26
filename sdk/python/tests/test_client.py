import io
import os
import unittest
from pathlib import Path

from sjtu_bridge import BridgeError, Client

EXE = Path(
    os.environ.get(
        "SJTU_BRIDGE_TEST_EXE",
        Path(__file__).resolve().parents[3] / "bin" / ("sjtu.exe" if os.name == "nt" else "sjtu"),
    )
)
CONNECTION = os.environ.get("SJTU_BRIDGE_TEST_CONNECTION")


class SDKTests(unittest.TestCase):
    def test_public_and_closed_sessions(self):
        with Client.public(EXE) as c:
            self.assertTrue(
                any(not v["authorized"] and v["id"] == "canvas.files.list" for v in c.capabilities("课件"))
            )
            self.assertGreater(c.services(limit=1)["total"], 1)
            with self.assertRaisesRegex(BridgeError, "PERMISSION_DENIED"):
                c.invoke("canvas.assignments.list", {})
            with self.assertRaisesRegex(BridgeError, "INVALID_ARGUMENT"):
                c.invoke("public.calendars.list", {"query": "x" * 262144})
            self.assertEqual(c.service("failed-grade-record")["id"], "failed-grade-record")
        with self.assertRaisesRegex(BridgeError, "SESSION_CLOSED"):
            c.capabilities()
        with self.assertRaisesRegex(BridgeError, "CONNECTION_NOT_FOUND"):
            Client(EXE, Path("missing-connection").resolve())

    @unittest.skipUnless(CONNECTION, "requires isolated test Broker")
    def test_connected_agenda_and_content(self):
        with Client(EXE, CONNECTION) as c:
            term = dict(
                account_ref="teaching:student:SYN0001",
                resource_ref="teaching:term:2026:1",
                view="schedule_v1",
                limit=1,
            )
            q = dict(account_ref="canvas:user:7", course_ref="canvas:course:1", view="summary_v1", limit=1)
            sources = [
                {"capability": "learning.timetable.list", "input": term},
                {"capability": "canvas.assignments.list", "input": q},
            ]
            self.assertEqual(c.learning_timetable_list(term)["data"]["items"][0]["title"], "合成课程")
            self.assertIsNone(c.assignments(q)["data"]["items"][0]["due_at"])
            pages = list(c.pages(sources[1]["capability"], q))
            self.assertEqual(
                [p["data"]["items"][0]["assignment_ref"] for p in pages],
                ["canvas:assignment:10", "canvas:assignment:11"],
            )
            self.assertNotIn("cursor", q)
            prepared = c.prepare_reads([{"capability": s["capability"], "input": {}} for s in sources])
            self.assertEqual(prepared, sources)
            self.assertEqual(
                c.agenda(prepared, max_pages=3)[1]["pages"][1]["data"]["items"][0]["title"], "第二页合成标题"
            )
            with self.assertRaisesRegex(BridgeError, "PAGE_LIMIT"):
                c.agenda(sources, max_pages=2)
            with self.assertRaisesRegex(BridgeError, "PERMISSION_DENIED"):
                c.canvas_assignments_list(dict(q, course_ref="canvas:course:2"))

            def request():
                return c.request_content("canvas.files.content", dict(q, view="content_v1", item_id="7"))

            dst, checkpoints = io.BytesIO(), []
            first = request()
            with self.assertRaisesRegex(BridgeError, "CANCELED"):
                c.download(first.ref, dst, progress=lambda cp, size: checkpoints.append(cp) or not cp.offset)
            cp = checkpoints[-1]
            self.assertEqual(cp.offset, 262144)
            renewed = request()
            self.assertNotEqual(first.ref, renewed.ref)
            dst.seek(0)
            dst.write(b"\x01")
            with self.assertRaisesRegex(BridgeError, "OUTPUT_UNAVAILABLE"):
                c.download(renewed.ref, dst, checkpoint=cp)
            dst.seek(0)
            dst.write(b"\x00")
            c.download(renewed.ref, dst, checkpoint=cp)
            self.assertEqual(dst.getvalue(), bytes(i % 251 for i in range(262151)))
