//! Typed local SJTU Bridge client. A connected session uses a one-shot helper
//! then a direct private stream. Public sessions own their local child process.
//! Operations are never implicitly replayed after interruption.
#![forbid(unsafe_code)]
mod content;
mod session;
pub use content::{Checkpoint, Content};

use serde::{de::DeserializeOwned, Deserialize, Serialize};
use serde_json::{json, Map, Value};
use session::Session;
use std::{collections::HashSet, fmt, path::Path, time::Duration};

#[derive(Debug, Deserialize)]
pub struct Error {
    pub code: String,
    pub message: String,
    pub retryable: bool,
    pub request_id: Option<String>,
}

impl Error {
    fn new(code: &str, message: &str) -> Self {
        Self {
            code: code.into(),
            message: message.into(),
            retryable: false,
            request_id: None,
        }
    }
    fn malformed() -> Self {
        Self::new("RESPONSE_INCOMPLETE", "Invalid Bridge response")
    }
}
impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.code, self.message)
    }
}
impl std::error::Error for Error {}
pub type Result<T> = std::result::Result<T, Error>;

#[derive(Serialize, Deserialize, Clone)]
pub struct Invocation {
    pub capability: String,
    pub input: Value,
}

impl Invocation {
    pub fn new(id: impl Into<String>, input: Value) -> Self {
        Self {
            capability: id.into(),
            input,
        }
    }
}

#[derive(Deserialize)]
pub struct InputSource {
    pub parameter: String,
    pub capability: String,
    pub field: String,
    pub strip_prefix: Option<String>,
}

#[derive(Deserialize)]
pub struct Capability {
    pub id: String,
    pub title: String,
    pub authorized: bool,
    pub operation: String,
    pub delivery: String,
    #[serde(default)]
    pub input_sources: Vec<InputSource>,
    pub input_schema: Option<Value>,
    pub output_schema: Option<Value>,
    #[serde(flatten)]
    pub metadata: Map<String, Value>,
}

#[derive(Deserialize)]
pub struct ServiceEntry {
    pub id: String,
    pub title: String,
    pub purpose: String,
    pub service: String,
    pub supported_capability_ids: Vec<String>,
    pub available_capabilities: Vec<Capability>,
    pub destinations: Vec<Value>,
    pub manual_limitations: Vec<String>,
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}

#[derive(Deserialize)]
pub struct ServicePage {
    pub items: Vec<ServiceEntry>,
    pub total: usize,
    pub offset: usize,
    pub limit: usize,
    pub next_offset: Option<usize>,
    pub scope: String,
    pub revision: String,
    pub link_checked_this_call: bool,
}

#[derive(Deserialize)]
pub struct Page<T = Value> {
    pub schema_version: String,
    pub request_id: String,
    pub data: Data<T>,
    pub meta: Meta,
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}
#[derive(Deserialize)]
pub struct Data<T> {
    pub items: Vec<T>,
}
#[derive(Deserialize)]
pub struct Meta {
    pub has_more: bool,
    pub next_cursor: Option<String>,
    pub fetched_at: String,
    pub coverage: Option<String>,
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}
#[derive(Deserialize)]
pub struct AgendaSeries {
    pub capability: String,
    pub pages: Vec<Page>,
}

#[derive(Serialize)]
pub struct Scope<'a> {
    pub account_ref: &'a str,
    pub view: &'a str,
    pub limit: u32,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub cursor: Option<&'a str>,
}

#[derive(Serialize)]
pub struct CourseQuery<'a> {
    #[serde(flatten)]
    pub scope: Scope<'a>,
    pub course_ref: &'a str,
}
#[derive(Serialize)]
pub struct CampusQuery<'a> {
    #[serde(flatten)]
    pub scope: Scope<'a>,
    pub resource_ref: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub begin: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub end: Option<&'a str>,
}
#[derive(Deserialize)]
pub struct Assignment {
    pub course_ref: String,
    pub assignment_ref: String,
    pub title: Option<String>,
    pub due_at: Option<String>,
}
#[derive(Deserialize)]
pub struct CampusRecord {
    pub resource_ref: String,
    pub record_ref: String,
    pub title: String,
    pub weekday: Option<String>,
    pub periods: Option<String>,
    pub weeks: Option<String>,
    pub location: Option<String>,
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}
#[derive(Deserialize)]
pub struct CanvasRecord {
    pub course_ref: String,
    #[serde(rename = "ref")]
    pub item_ref: String,
    pub title: String,
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}

fn parse<T: DeserializeOwned>(value: Value) -> Result<T> {
    serde_json::from_value(value).map_err(|_| Error::malformed())
}

pub struct Client {
    session: Session,
}

impl Client {
    pub fn open(exe: impl AsRef<Path>, connection: impl AsRef<Path>) -> Result<Self> {
        Self::open_timeout(exe, connection, Duration::from_secs(30))
    }
    pub fn open_timeout(
        exe: impl AsRef<Path>,
        connection: impl AsRef<Path>,
        timeout: Duration,
    ) -> Result<Self> {
        Ok(Self {
            session: Session::start(exe.as_ref(), Some(connection.as_ref()), timeout)?,
        })
    }
    pub fn public(exe: impl AsRef<Path>) -> Result<Self> {
        Ok(Self {
            session: Session::start(exe.as_ref(), None, Duration::from_secs(30))?,
        })
    }
    pub fn close(&mut self) {
        self.session.close()
    }
    pub fn capabilities(&mut self, filter: Value) -> Result<Vec<Capability>> {
        parse(self.session.request("capabilities", filter)?)
    }
    pub fn services(&mut self, filter: Value) -> Result<ServicePage> {
        parse(self.session.request("services", filter)?)
    }
    pub fn prepare_reads(&mut self, requests: &[Invocation]) -> Result<Vec<Invocation>> {
        parse(
            self.session
                .request("prepare", json!({"requests":requests}))?,
        )
    }
    pub fn service(&mut self, id: &str) -> Result<ServiceEntry> {
        parse(self.session.request("service", json!({"id":id}))?)
    }
    pub fn invoke(&mut self, capability: &str, input: Value) -> Result<Value> {
        self.session
            .request("invoke", json!({"capability":capability,"input":input}))
    }
    pub fn page(&mut self, capability: &str, input: Value) -> Result<Page> {
        self.typed_page(capability, input)
    }
    fn typed_page<T: DeserializeOwned>(
        &mut self,
        capability: &str,
        input: Value,
    ) -> Result<Page<T>> {
        let value = self
            .session
            .request("page", json!({"capability":capability,"input":input}))?;
        let page: Page<T> = parse(value)?;
        if page.meta.has_more != page.meta.next_cursor.is_some()
            || page.meta.next_cursor.as_deref() == Some("")
        {
            return Err(Error::malformed());
        }
        Ok(page)
    }
    /// Consume to exhaustion and check every Result before committing an export.
    pub fn pages<'a>(
        &'a mut self,
        capability: &str,
        input: Value,
        max_pages: usize,
    ) -> Result<Pages<'a>> {
        if !input.is_object() || !(1..=256).contains(&max_pages) {
            return Err(Error::new(
                "INVALID_ARGUMENT",
                "Invalid page input or budget",
            ));
        }
        let mut seen = HashSet::new();
        if let Some(cursor) = input.get("cursor") {
            let cursor = cursor
                .as_str()
                .filter(|s| !s.is_empty())
                .ok_or_else(|| Error::new("INVALID_ARGUMENT", "Invalid initial cursor"))?;
            seen.insert(cursor.to_owned());
        }
        Ok(Pages {
            api: self,
            capability: capability.to_owned(),
            query: input,
            remaining: max_pages,
            seen,
            done: false,
        })
    }
    pub fn agenda(
        &mut self,
        sources: &[Invocation],
        max_pages: usize,
    ) -> Result<Vec<AgendaSeries>> {
        parse(
            self.session
                .request("agenda", json!({"sources":sources,"max_pages":max_pages}))?,
        )
    }
    pub fn assignments(&mut self, q: &CourseQuery<'_>) -> Result<Page<Assignment>> {
        self.typed_page("canvas.assignments.list", json!(q))
    }
    pub fn courses(&mut self, q: &Scope<'_>) -> Result<Page<CanvasRecord>> {
        self.typed_page("canvas.courses.list", json!(q))
    }
    pub fn canvas_todo(&mut self, q: &CourseQuery<'_>) -> Result<Page<CanvasRecord>> {
        self.typed_page("canvas.todo.list", json!(q))
    }
    pub fn timetable(&mut self, q: &CampusQuery<'_>) -> Result<Page<CampusRecord>> {
        self.typed_page("learning.timetable.list", json!(q))
    }
    pub fn terms(&mut self, q: &CampusQuery<'_>) -> Result<Page<CampusRecord>> {
        self.typed_page("learning.timetable.terms", json!(q))
    }
    pub fn exams(&mut self, q: &CampusQuery<'_>) -> Result<Page<CampusRecord>> {
        self.typed_page("learning.exams.list", json!(q))
    }
    pub fn registrations(&mut self, q: &CampusQuery<'_>) -> Result<Page<CampusRecord>> {
        self.typed_page("development.activities.registrations", json!(q))
    }
    pub fn calendar_events(&mut self, q: &CampusQuery<'_>) -> Result<Page<CampusRecord>> {
        self.typed_page("digital.calendar.events", json!(q))
    }
}

pub struct Pages<'a> {
    api: &'a mut Client,
    capability: String,
    query: Value,
    remaining: usize,
    seen: HashSet<String>,
    done: bool,
}
impl Iterator for Pages<'_> {
    type Item = Result<Page>;
    fn next(&mut self) -> Option<Self::Item> {
        if self.done {
            return None;
        }
        self.done = true;
        if self.remaining == 0 {
            return Some(Err(Error::new("PAGE_LIMIT", "More pages remain")));
        }
        self.remaining -= 1;
        let page = match self.api.page(&self.capability, self.query.clone()) {
            Ok(p) => p,
            Err(e) => return Some(Err(e)),
        };
        if let Some(next) = &page.meta.next_cursor {
            if !self.seen.insert(next.clone()) {
                return Some(Err(Error::malformed()));
            }
            self.query["cursor"] = Value::String(next.clone());
            self.done = false;
        }
        Some(Ok(page))
    }
}
