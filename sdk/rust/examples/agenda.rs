use serde_json::json;
use sjtu_bridge::{Client, Invocation};
use std::{env, error::Error};

fn main() -> Result<(), Box<dyn Error>> {
    let mut args = env::args_os().skip(1);
    let exe = args
        .next()
        .ok_or("expected an absolute sjtu executable path")?;
    let connection = args.next().ok_or("expected an absolute connection path")?;
    let mut client = Client::open(exe, connection)?;
    // Supply resource_ref and course_ref here if a picker is needed.
    let sources = client.prepare_reads(&[
        Invocation::new("learning.timetable.list", json!({})),
        Invocation::new("canvas.assignments.list", json!({})),
    ])?;
    let series = client.agenda(&sources, 64)?;
    let [schedule, course] = series.as_slice() else {
        return Err("missing source".into());
    };
    let classes: usize = schedule.pages.iter().map(|p| p.data.items.len()).sum();
    let mut tasks = 0;
    let mut undated = 0;
    for item in course.pages.iter().flat_map(|p| &p.data.items) {
        tasks += 1;
        if item.get("due_at").ok_or("missing due_at")?.is_null() {
            undated += 1;
        }
    }
    println!("classes={classes} assignments={tasks} undated={undated}");
    Ok(())
}
