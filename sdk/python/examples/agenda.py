"""Run with the trusted executable and private connection paths as arguments."""

import sys

from sjtu_bridge import Client


def preview(client: Client, term: str = "", course: str = "") -> tuple[int, int, int]:
    """Choose term/course in the app if more than one is authorized."""
    sources = client.prepare_reads(
        [
            {"capability": "learning.timetable.list", "input": {"resource_ref": term} if term else {}},
            {"capability": "canvas.assignments.list", "input": {"course_ref": course} if course else {}},
        ]
    )
    timetable, assignments = client.agenda(sources, max_pages=64)
    classes = sum(len(p["data"]["items"]) for p in timetable["pages"])
    tasks = [task for p in assignments["pages"] for task in p["data"]["items"]]
    return classes, len(tasks), sum(t["due_at"] is None for t in tasks)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("usage: agenda.py ABSOLUTE_SJTU ABSOLUTE_CONNECTION")
    with Client(sys.argv[1], sys.argv[2]) as bridge:
        classes, tasks, undated = preview(bridge)
        print(f"classes={classes} assignments={tasks} undated={undated}")
