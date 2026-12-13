package contracts

// InputSource describes where a caller can look up a missing identifier. It
// neither requires an extra lookup nor confers the source capability's grant.
// Field starts at a data.items[] entry. Dots descend into objects and [] denotes
// an element chosen from an array on that same record.
type InputSource struct {
	Parameter   string `json:"parameter"`
	Capability  string `json:"capability"`
	Field       string `json:"field"`
	StripPrefix string `json:"strip_prefix,omitempty"`
}

func inputSources(id string) []InputSource {
	var out []InputSource
	_, canvas := CanvasRules(id)
	if (canvas && id != "canvas.courses.list") || id == AssignmentsCapability {
		out = append(out, InputSource{Parameter: "course_ref", Capability: "canvas.courses.list", Field: "course_ref"})
	}
	link := func(parameter, capability, field, prefix string) {
		out = append(out, InputSource{parameter, capability, field, prefix})
	}
	switch id {
	case CalendarEventsCapability:
		link("resource_ref", CalendarListCapability, "record_ref", "")
	case PanInfoCapability, PanContentCapability:
		link("path", PanFilesCapability, "digital.file.path", "")
	case MailMessageCapability:
		link("item_id", MailSearchCapability, "digital.mail.id", "")
	case MailAttachmentCapability:
		link("item_id", MailMessageCapability, "digital.mail.id", "")
		link("part", MailMessageCapability, "digital.mail.attachments[].part", "")
	case ShuiyuanTopicCapability, ShuiyuanPostsCapability:
		link("item_id", ShuiyuanTopicsCapability, "digital.forum.topic_id", "")
	case CanvasFileContent, "canvas.files.get":
		link("item_id", "canvas.files.list", "ref", "canvas:file:")
	case CanvasRecordingContent, "canvas.recordings.transcript", "canvas.recordings.slides":
		link("item_id", "canvas.recordings.list", "ref", "canvas:recording:")
	case "canvas.announcements.get":
		link("item_id", "canvas.announcements.list", "ref", "canvas:announcement:")
	case "canvas.submissions.get", "canvas.submissions.feedback", "canvas.assignments.get":
		link("item_id", AssignmentsCapability, "assignment_ref", "canvas:assignment:")
	case "canvas.modules.items":
		link("module_id", "canvas.modules.list", "ref", "canvas:module:")
	case "canvas.pages.get":
		link("item_id", "canvas.pages.list", "ref", "canvas:page:")
	case "canvas.discussions.get":
		link("item_id", "canvas.discussions.list", "ref", "canvas:discussion:")
	case "canvas.quizzes.get":
		link("item_id", "canvas.quizzes.list", "ref", "canvas:quiz:")
	}
	return out
}

// AgendaSource limits automatic client-side collection to schedule inputs.
// It is also a display filter. Each lookup still requires its own grant.
func AgendaSource(id string) bool {
	switch id {
	case "public.calendars.list",
		TimetableCapability, TimetableTermsCapability, TimetableSupplementCapability,
		ExamsCapability, CalendarListCapability, CalendarEventsCapability, MeetingCalendarCapability,
		PortalTasksCapability, ActivityRegistrationsCapability, AssignmentsCapability,
		"canvas.courses.list", "canvas.calendar.list", "canvas.todo.list", "canvas.quizzes.list":
		return true
	}
	return false
}
