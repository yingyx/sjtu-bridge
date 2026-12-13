// Use the installed package or build it locally with npm run build.
import { Client } from "sjtu-bridge";

const [executable, connection] = process.argv.slice(2);
if (!executable || !connection) throw new Error("usage: node agenda.mjs ABSOLUTE_SJTU ABSOLUTE_CONNECTION");

const client = await Client.open({ executable, connection });
try {
  // If the app has a picker, pass {resource_ref: term} and {course_ref: course}.
  const sources = await client.prepareReads([
    { capability: "learning.timetable.list", input: {} },
    { capability: "canvas.assignments.list", input: {} },
  ]);
  const [schedule, course] = await client.agenda(sources, 64);
  const classes = schedule.pages.flatMap((page) => page.data.items);
  const tasks = course.pages.flatMap((page) => page.data.items);
  const undated = tasks.filter((task) => task.due_at === null);
  console.log(`classes=${classes.length} assignments=${tasks.length} undated=${undated.length}`);
} finally {
  client.close();
}
