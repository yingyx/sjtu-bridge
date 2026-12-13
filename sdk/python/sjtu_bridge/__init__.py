"""Application-scoped SJTU Bridge client. Use as a context manager."""

from __future__ import annotations

import base64
import binascii
import copy
import hashlib
import os
import re
from dataclasses import dataclass
from pathlib import Path
from typing import Any, BinaryIO, Callable, Iterator, TypedDict, cast

from ._session import BridgeError, Session
from .models import (
    AgendaSeries,
    AssignmentPage,
    CampusPage,
    CanvasPage,
    Capability,
    Object,
    Page,
    ServiceEntry,
    ServicePage,
)

__all__ = [
    "Client",
    "BridgeError",
    "Checkpoint",
    "Content",
    "Invocation",
    "Scope",
    "CourseQuery",
    "CampusQuery",
    "AgendaSeries",
    "AssignmentPage",
    "CampusPage",
    "CanvasPage",
    "Capability",
    "Page",
    "ServiceEntry",
    "ServicePage",
]


class Invocation(TypedDict):
    capability: str
    input: Object


class _OptionalScope(TypedDict, total=False):
    cursor: str


class Scope(_OptionalScope):
    account_ref: str
    view: str
    limit: int


class CourseQuery(Scope):
    course_ref: str


class _Filters(TypedDict, total=False):
    begin: str
    end: str
    query: str
    states: list[str]


class CampusQuery(Scope, _Filters):
    resource_ref: str


@dataclass(frozen=True)
class Content:
    ref: str
    resume_id: str
    version: str
    size: int
    chunk_size: int
    name: str
    mime_type: str
    expires_at: str

    @classmethod
    def _parse(cls, data: Object, ref: str | None = None) -> Content:
        try:
            value = cls(**{name: data[name] for name in cls.__annotations__})
            if (
                (ref is not None and value.ref != ref)
                or value.chunk_size != 262144
                or not re.fullmatch("[0-9a-f]{64}", value.ref)
                or not re.fullmatch("[0-9a-f]{64}", value.resume_id)
                or type(value.size) is not int
                or not 0 <= value.size <= 1 << 30
                or not value.version
            ):
                raise ValueError
            return value
        except (ValueError, TypeError, KeyError):
            raise BridgeError("RESPONSE_INCOMPLETE", "Invalid content descriptor") from None


@dataclass(frozen=True)
class Checkpoint:
    resume_id: str
    offset: int
    prefix_sha256: str


class Client:
    def __init__(self, executable: str | Path, connection: str | Path, *, timeout: float = 30):
        if not connection:
            raise BridgeError("CLIENT_UNAUTHORIZED", "Connection file required")
        self._session = Session(Path(executable), Path(connection), timeout)

    @classmethod
    def public(cls, executable: str | Path, *, timeout: float = 30) -> Client:
        """Select public-only operation explicitly. No connection fallback."""
        instance = cls.__new__(cls)
        instance._session = Session(Path(executable), None, timeout)
        return instance

    def close(self) -> None:
        self._session.close()

    def __enter__(self) -> Client:
        return self

    def __exit__(self, *_: Any) -> None:
        self.close()

    def capabilities(
        self, query: str = "", *, category: str = "", task_group: str = "", service: str = ""
    ) -> list[Capability]:
        params = dict(query=query, category=category, task_group=task_group, service=service)
        return self._session.request("capabilities", params, list[Capability])

    def services(
        self,
        query: str = "",
        *,
        category: str = "",
        task_group: str = "",
        service: str = "",
        offset: int = 0,
        limit: int = 10,
    ) -> ServicePage:
        params = dict(
            query=query, category=category, task_group=task_group, service=service, offset=offset, limit=limit
        )
        return self._session.request("services", params, ServicePage)

    def service(self, service_id: str) -> ServiceEntry:
        return self._session.request("service", {"id": service_id}, ServiceEntry)

    def invoke(self, capability: str, inputs: Object) -> Object:
        return self._session.request("invoke", {"capability": capability, "input": inputs}, Object)

    def page(self, capability: str, inputs: Object) -> Page:
        return self._session.request("page", {"capability": capability, "input": inputs}, Page)

    def pages(self, capability: str, inputs: Object, *, max_pages: int = 64) -> Iterator[Page]:
        """Stop early for previews. Errors invalidate a complete export."""
        if type(max_pages) is not int or not 1 <= max_pages <= 256:
            raise BridgeError("INVALID_ARGUMENT", "Invalid page budget")
        query = copy.deepcopy(inputs)
        seen = set()
        if "cursor" in query:
            if not isinstance(query["cursor"], str) or not query["cursor"]:
                raise BridgeError("INVALID_ARGUMENT", "Invalid initial cursor")
            seen.add(query["cursor"])
        for _ in range(max_pages):
            value = self.page(capability, query)
            cursor = value["meta"]["next_cursor"]
            if value["meta"]["has_more"] is not (cursor is not None) or (
                cursor is not None and (not isinstance(cursor, str) or not cursor or cursor in seen)
            ):
                raise BridgeError("RESPONSE_INCOMPLETE", "Invalid or repeated cursor")
            yield value
            if cursor is None:
                return
            seen.add(cursor)
            query["cursor"] = cursor
        raise BridgeError("PAGE_LIMIT", "More pages remain")

    def prepare_reads(self, requests: list[Invocation]) -> list[Invocation]:
        """Resolve only unambiguous scope fields using one fresh discovery."""
        return self._session.request("prepare", {"requests": requests}, list[Invocation])

    def agenda(self, sources: list[Invocation], *, max_pages: int = 64) -> list[AgendaSeries]:
        """Collect explicit schedule sources fully or raise without returning partial data."""
        return self._session.request(
            "agenda", {"sources": sources, "max_pages": max_pages}, list[AgendaSeries]
        )

    def assignments(self, q: CourseQuery) -> AssignmentPage:
        return cast(AssignmentPage, self.page("canvas.assignments.list", dict(q)))

    def courses(self, q: Scope) -> CanvasPage:
        return cast(CanvasPage, self.page("canvas.courses.list", dict(q)))

    def canvas_todo(self, q: CourseQuery) -> CanvasPage:
        return cast(CanvasPage, self.page("canvas.todo.list", dict(q)))

    def timetable(self, q: CampusQuery) -> CampusPage:
        return cast(CampusPage, self.page("learning.timetable.list", dict(q)))

    def terms(self, q: CampusQuery) -> CampusPage:
        return cast(CampusPage, self.page("learning.timetable.terms", dict(q)))

    def exams(self, q: CampusQuery) -> CampusPage:
        return cast(CampusPage, self.page("learning.exams.list", dict(q)))

    def registrations(self, q: CampusQuery) -> CampusPage:
        return cast(CampusPage, self.page("development.activities.registrations", dict(q)))

    def calendar_events(self, q: CampusQuery) -> CampusPage:
        return cast(CampusPage, self.page("digital.calendar.events", dict(q)))

    def request_content(self, capability: str, inputs: Object) -> Content:
        return Content._parse(
            self._session.request("content.request", {"capability": capability, "input": inputs}, Object)
        )

    def describe_content(self, ref: str) -> Content:
        return Content._parse(self._session.request("content.describe", {"ref": ref}, Object), ref)

    def read_content_chunk(self, d: Content, offset: int, length: int) -> bytes:
        if not 0 <= offset <= d.size or not 1 <= length <= d.chunk_size:
            raise BridgeError("INVALID_ARGUMENT", "Invalid content range")
        params = dict(ref=d.ref, version=d.version, offset=offset, length=length)
        result = self._session.request("content.read", params, Object)
        try:
            chunk = base64.b64decode(result["data"], validate=True)
            if len(chunk) != min(length, d.size - offset):
                raise ValueError
            return chunk
        except (ValueError, TypeError, KeyError, binascii.Error):
            raise BridgeError("RESPONSE_INCOMPLETE", "Invalid content range") from None

    def download(
        self,
        ref: str,
        output: BinaryIO,
        *,
        checkpoint: Checkpoint | None = None,
        progress: Callable[[Checkpoint, int], bool | None] | None = None,
    ) -> Content:
        """Start with an empty private seekable binary file. Return False from
        progress to pause. Keep the checkpoint and the matching output together."""
        d = self.describe_content(ref)
        if checkpoint and checkpoint.resume_id != d.resume_id:
            raise BridgeError("CONTENT_CHANGED", "Start a fresh download")
        offset = checkpoint.offset if checkpoint else 0
        h = hashlib.sha256()
        try:
            if offset < 0 or offset > d.size or output.seek(0, os.SEEK_END) != offset or output.seek(0) != 0:
                raise ValueError
            remaining = offset
            while remaining:
                block = output.read(min(remaining, 32768))
                if not block or len(block) > remaining:
                    raise ValueError
                h.update(block)
                remaining -= len(block)
            if checkpoint and h.hexdigest() != checkpoint.prefix_sha256:
                raise ValueError
        except (OSError, ValueError, TypeError):
            raise BridgeError("OUTPUT_UNAVAILABLE", "Cannot verify partial output") from None
        while True:
            state = Checkpoint(d.resume_id, offset, h.hexdigest())
            if progress and progress(state, d.size) is False:
                raise BridgeError("CANCELED", "Download paused")
            if offset == d.size and d.size:
                return d
            chunk = self.read_content_chunk(d, offset, max(1, min(d.chunk_size, d.size - offset)))
            if not d.size:
                return d
            try:
                if output.write(chunk) != len(chunk):
                    raise ValueError
            except (OSError, ValueError):
                raise BridgeError("OUTPUT_UNAVAILABLE", "Cannot write complete chunk") from None
            h.update(chunk)
            offset += len(chunk)
