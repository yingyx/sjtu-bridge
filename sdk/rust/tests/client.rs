use serde_json::json;
use sjtu_bridge::{
    CampusQuery, CanvasAssignmentsListQuery, Client, CourseQuery, Invocation,
    LearningTimetableListQuery, Result, Scope,
};
use std::{env, io::Cursor, path::PathBuf};

fn exe() -> PathBuf {
    env::var_os("SJTU_BRIDGE_TEST_EXE")
        .map(PathBuf::from)
        .unwrap_or_else(|| {
            PathBuf::from(env!("CARGO_MANIFEST_DIR"))
                .join("../../bin")
                .join(if cfg!(windows) { "sjtu.exe" } else { "sjtu" })
        })
}
#[test]
fn public_and_closed_sessions() -> Result<()> {
    let mut client = Client::public(exe())?;
    let caps = client.capabilities(json!({"query":"课件"}))?;
    assert!(caps
        .iter()
        .any(|c| c.id == "canvas.files.list" && !c.authorized));
    assert!(client.services(json!({"limit":1}))?.total > 1);
    assert_eq!(
        client
            .invoke("canvas.assignments.list", json!({}))
            .unwrap_err()
            .code,
        "PERMISSION_DENIED"
    );
    assert_eq!(
        client
            .invoke("public.calendars.list", json!({"query":"x".repeat(262144)}))
            .unwrap_err()
            .code,
        "INVALID_ARGUMENT"
    );
    assert_eq!(
        client.service("failed-grade-record")?.id,
        "failed-grade-record"
    );
    client.close();
    assert_eq!(
        client.capabilities(json!({})).err().unwrap().code,
        "SESSION_CLOSED"
    );
    assert_eq!(
        Client::open(exe(), exe().with_file_name("missing-connection"))
            .err()
            .unwrap()
            .code,
        "CONNECTION_NOT_FOUND"
    );
    Ok(())
}

#[test]
#[ignore = "requires isolated test Broker"]
fn connected_agenda_and_content() -> Result<()> {
    let mut c = Client::open(
        exe(),
        env::var_os("SJTU_BRIDGE_TEST_CONNECTION").expect("test connection"),
    )?;
    let term = CampusQuery {
        scope: Scope {
            account_ref: "teaching:student:SYN0001",
            view: "schedule_v1",
            limit: 1,
            cursor: None,
        },
        resource_ref: "teaching:term:2026:1",
        begin: None,
        end: None,
    };
    let q = CourseQuery {
        scope: Scope {
            account_ref: "canvas:user:7",
            view: "summary_v1",
            limit: 1,
            cursor: None,
        },
        course_ref: "canvas:course:1",
    };
    let sources = [
        Invocation::new("learning.timetable.list", json!(term)),
        Invocation::new("canvas.assignments.list", json!(q)),
    ];
    let timetable = c.learning_timetable_list(&LearningTimetableListQuery {
        account_ref: term.scope.account_ref.into(),
        resource_ref: term.resource_ref.into(),
        view: term.scope.view.into(),
        limit: term.scope.limit.into(),
        cursor: None,
    })?;
    assert_eq!(timetable.data.items[0].title, "合成课程");
    assert!(c.assignments(&q)?.data.items[0].due_at.is_none());
    let pages = c
        .pages("canvas.assignments.list", json!(q), 2)?
        .collect::<Result<Vec<_>>>()?;
    assert_eq!(pages.len(), 2);
    assert_eq!(
        pages[1].data.items[0]["assignment_ref"],
        "canvas:assignment:11"
    );
    let defaults = sources
        .each_ref()
        .map(|s| Invocation::new(&s.capability, json!({})));
    let prepared = c.prepare_reads(&defaults)?;
    assert_eq!(json!(sources), json!(prepared));
    let results = c.agenda(&prepared, 3)?;
    assert_eq!(results[1].pages[1].data.items[0]["title"], "第二页合成标题");
    assert_eq!(c.agenda(&sources, 2).err().unwrap().code, "PAGE_LIMIT");
    let outside = CanvasAssignmentsListQuery {
        account_ref: q.scope.account_ref.into(),
        course_ref: "canvas:course:2".into(),
        view: q.scope.view.into(),
        limit: q.scope.limit.into(),
        cursor: None,
    };
    assert_eq!(
        c.canvas_assignments_list(&outside).err().unwrap().code,
        "PERMISSION_DENIED"
    );
    let request = json!({"account_ref":"canvas:user:7","course_ref":"canvas:course:1","view":"content_v1","limit":1,"item_id":"7"});
    let d = c.request_content("canvas.files.content", request.clone())?;
    let mut state = None;
    let mut output = Cursor::new(Vec::new());
    assert_eq!(
        c.download(&d.reference, &mut output, &mut state, |cp, _| cp.offset
            == 0)
            .err()
            .unwrap()
            .code,
        "CANCELED"
    );
    assert_eq!(state.as_ref().unwrap().offset, 262144);
    let next = c.request_content("canvas.files.content", request)?;
    assert_ne!(next.reference, d.reference);
    output.get_mut()[0] = 1;
    assert_eq!(
        c.download(&next.reference, &mut output, &mut state, |_, _| true)
            .err()
            .unwrap()
            .code,
        "OUTPUT_UNAVAILABLE"
    );
    output.get_mut()[0] = 0;
    c.download(&next.reference, &mut output, &mut state, |_, _| true)?;
    let raw = output.into_inner();
    assert_eq!(raw.len(), 262151);
    assert!(raw
        .iter()
        .enumerate()
        .all(|(i, b)| usize::from(*b) == i % 251));
    Ok(())
}
