"""Typed views of the common response fields. Additional fields are preserved."""

from __future__ import annotations

from typing import Any, TypedDict

Object = dict[str, Any]


class InputSource(TypedDict, total=False):
    parameter: str
    capability: str
    field: str
    strip_prefix: str


class CapabilitySummary(TypedDict):
    id: str
    title: str
    description: str
    authorized: bool
    operation: str
    delivery: str
    category: str
    service: str
    cli_command: str
    mcp_tool: str


class Capability(CapabilitySummary, total=False):
    provider: str
    task_group: str
    contract_version: str
    input_sources: list[InputSource]
    input_schema: Object
    output_schema: Object


class ServiceEntry(TypedDict):
    id: str
    title: str
    purpose: str
    service: str
    supported_capability_ids: list[str]
    available_capabilities: list[CapabilitySummary]
    destinations: list[Object]
    manual_limitations: list[str]


class ServicePage(TypedDict):
    items: list[ServiceEntry]
    total: int
    offset: int
    limit: int
    next_offset: int | None
    scope: str
    revision: str
    link_checked_this_call: bool


class _PageDetails(TypedDict, total=False):
    provider: str
    coverage: str
    unavailable_modules: list[str]
    stale: bool
    completeness: str
    sources: list[Object]
    timezone: str


class PageMeta(_PageDetails):
    fetched_at: str
    has_more: bool
    next_cursor: str | None


class _Envelope(TypedDict):
    schema_version: str
    request_id: str
    meta: PageMeta


class _Data(TypedDict):
    items: list[Object]


class Page(_Envelope):
    data: _Data


class AgendaSeries(TypedDict):
    capability: str
    pages: list[Page]


class _Title(TypedDict, total=False):
    title: str


class Assignment(_Title):
    course_ref: str
    assignment_ref: str
    due_at: str | None


class _Assignments(TypedDict):
    items: list[Assignment]


class AssignmentPage(_Envelope):
    data: _Assignments


class _Meeting(TypedDict, total=False):
    weekday: str
    periods: str
    weeks: str
    location: str
    academic: Object
    student: Object
    collaboration: Object


class CampusRecord(_Meeting):
    resource_ref: str
    record_ref: str
    title: str


class _CampusData(TypedDict):
    items: list[CampusRecord]


class CampusPage(_Envelope):
    data: _CampusData


class _DueDate(TypedDict, total=False):
    due_at: str


class CanvasRecord(_DueDate):
    course_ref: str
    ref: str
    title: str
    url: str


class _CanvasData(TypedDict):
    items: list[CanvasRecord]


class CanvasPage(_Envelope):
    data: _CanvasData
