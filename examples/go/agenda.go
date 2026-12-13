package study

import (
	"context"
	"encoding/json"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
)

// AgendaPreview is an input to a calendar application. Keep the original
// weekday, periods, weeks and per-page coverage until the app has an explicit
// term anchor and bell schedule. Never turn an absent DueAt into midnight.
type AgendaPreview struct {
	TermRef string
	Classes []contracts.CampusResponse
	Courses []CourseAssignments
}

// CourseAssignments keeps the selected course even for an empty page.
type CourseAssignments struct {
	CourseRef string
	Pages     []contracts.AssignmentResponse
}

// ReadAgenda collects one term and the courses explicitly selected in the UI.
// An empty term or an omitted course list requires a unique authorized choice.
// On any error keep the previous app snapshot. This function does no writes.
func ReadAgenda(ctx context.Context, c *client.Client, term string, courses []string, maxPages int) (*AgendaPreview, error) {
	if len(courses) > 31 {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Select up to 31 courses per preview")
	}
	schedule := map[string]string{}
	if term != "" {
		schedule["resource_ref"] = term
	}
	first, err := client.Query(contracts.TimetableCapability, schedule)
	if err != nil {
		return nil, err
	}
	requests := []contracts.Invocation{first}
	if len(courses) == 0 {
		courses = []string{""}
	}
	seen := map[string]bool{}
	for _, course := range courses {
		if seen[course] || (course == "" && len(courses) > 1) {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Choose each course once")
		}
		seen[course] = true
		scope := map[string]string{}
		if course != "" {
			scope["course_ref"] = course
		}
		q, err := client.Query(contracts.AssignmentsCapability, scope)
		if err != nil {
			return nil, err
		}
		requests = append(requests, q)
	}
	sources, err := c.PrepareReads(ctx, requests)
	if err != nil {
		return nil, err
	}
	series, err := c.Agenda(ctx, sources, maxPages)
	if err != nil {
		return nil, err
	}
	invalid := contracts.Fail("RESPONSE_INCOMPLETE", "Agenda data did not match the selected sources")
	var selected contracts.CampusQuery
	if json.Unmarshal(sources[0].Input, &selected) != nil || selected.ResourceRef == "" {
		return nil, invalid
	}
	preview := &AgendaPreview{TermRef: selected.ResourceRef}
	for _, raw := range series[0].Pages {
		var page contracts.CampusResponse
		if json.Unmarshal(raw, &page) != nil {
			return nil, invalid
		}
		for _, meeting := range page.Data.Items {
			if meeting.ResourceRef != selected.ResourceRef || meeting.Ref == "" {
				return nil, invalid
			}
		}
		preview.Classes = append(preview.Classes, page)
	}
	for i, source := range series[1:] {
		var q contracts.AssignmentQuery
		if json.Unmarshal(sources[i+1].Input, &q) != nil || q.CourseRef == "" {
			return nil, invalid
		}
		group := CourseAssignments{CourseRef: q.CourseRef}
		for _, raw := range source.Pages {
			var page contracts.AssignmentResponse
			if json.Unmarshal(raw, &page) != nil {
				return nil, invalid
			}
			for _, task := range page.Data.Items {
				if task.CourseRef != q.CourseRef || task.AssignmentRef == "" {
					return nil, invalid
				}
			}
			group.Pages = append(group.Pages, page)
		}
		preview.Courses = append(preview.Courses, group)
	}
	return preview, nil
}
