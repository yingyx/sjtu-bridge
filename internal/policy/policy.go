// Package policy contains the reviewed installation-default allowlist.
package policy

import "github.com/yingyx/sjtu-bridge/contracts"

// ExecutableRead checks reviewed MVP metadata, not caller authorization. It
// never enables writes or approval workflows, even with a valid app grant.
func ExecutableRead(c contracts.Capability) bool {
	if c.Credentials == nil || c.ContractVersion != "1" || !c.IsReadOnly() || c.Reversibility != contracts.NotApplicable {
		return false
	}
	switch c.DataClass {
	case contracts.PersonalData:
		if contracts.IsStorageQuery(c.ID) || contracts.IsAcademicCapability(c.ID) || contracts.IsAcmoj(c.ID) || contracts.IsDigitalRead(c.ID) || contracts.IsStudentRecordCapability(c.ID) || contracts.IsCollaborationCapability(c.ID) {
			known, ok := contracts.PersonalMetadata(c.ID)
			return ok && c.Provider == known.Provider && c.ExecutionRule == contracts.GrantExecution && c.Delivery == contracts.QueryDelivery && len(c.Credentials) == 1 && c.Credentials[0] == known.Credentials[0]
		}
		provider := ""
		switch c.ID {
		case contracts.SecondClassSummaryCapability:
			provider = "dekt"
		case contracts.ActivityDetailCapability:
			provider = "activity"
		case contracts.TimetableCapability:
			provider = "teaching"
		case contracts.MailCapability:
			provider = "sjtumail"
		case contracts.ActivityCapability, contracts.ActivityTypesCapability, contracts.ActivityCalendarCapability, contracts.ActivityCountsCapability, contracts.ActivityRegistrationsCapability, contracts.ActivityCollectionsCapability:
			provider = "activity"
		case contracts.SecondClassHonorsCapability, contracts.SecondClassPracticeCapability, contracts.SecondClassEducationCapability:
			provider = "dekt"
		case contracts.ElectricityBalanceCapability, contracts.ElectricityHistoryCapability:
			provider = "electric"
		case contracts.BathBindingCapability, contracts.BathDevicesCapability, contracts.BathUsageCapability:
			provider = "bath"
		case contracts.PanQuotaCapability:
			provider = "pan"
		}
		if provider != "" {
			return c.Provider == provider && c.ExecutionRule == contracts.GrantExecution && c.Delivery == contracts.QueryDelivery && len(c.Credentials) == 1 && c.Credentials[0] == "JAAuthCookie"
		}
		if contracts.JCourseOperation(c.ID) != "" {
			return c.Provider == "jcourse" && c.ExecutionRule == contracts.GrantExecution && c.Delivery == contracts.QueryDelivery && len(c.Credentials) == 1 && c.Credentials[0] == "JCourseAPIKey"
		}
		if c.ID == contracts.ShuiyuanSearchCapability {
			return c.Provider == "shuiyuan" && c.ExecutionRule == contracts.GrantExecution && c.Delivery == contracts.QueryDelivery && len(c.Credentials) == 1 && c.Credentials[0] == "DiscourseUserAPIKey"
		}
		_, canvasRead := contracts.CanvasRules(c.ID)
		return (c.ID == contracts.AssignmentsCapability || canvasRead) && c.Provider == "canvas" &&
			c.ExecutionRule == contracts.GrantExecution && c.Delivery == contracts.QueryDelivery &&
			len(c.Credentials) == 1 && c.Credentials[0] == "CanvasToken"
	case contracts.PublicData:
		if c.ExecutionRule != contracts.PublicExecution || len(c.Credentials) != 0 {
			return false
		}
	default:
		return false
	}
	for _, reviewed := range contracts.PublicExpansionMetadata() {
		if c.ID == reviewed.ID {
			return c.Provider == reviewed.Provider && c.Delivery == contracts.QueryDelivery
		}
	}
	switch c.ID {
	case contracts.AIStatusCapability, contracts.AIUsageCapability:
		return c.Provider == "campusai" && c.Delivery == contracts.QueryDelivery
	case "development.career.list", "campus.news.list":
		return c.Provider == "publicindex" && c.Delivery == contracts.QueryDelivery
	case "campus.buildings.list", "campus.buildings.details", "learning.semester.current", "learning.semester.periods", "learning.classrooms.list", "learning.classrooms.types", "learning.classrooms.filters", "learning.classrooms.details", "learning.classrooms.schedule", "learning.classrooms.available", "learning.courses.search", "campus.notices.list", "campus.notices.get", "campus.contacts.list", "campus.contacts.details", "life.lostfound.list":
		return c.Provider == "ids" && c.Delivery == contracts.QueryDelivery
	case "public.notices.search", "life.dining.list", "life.dining.areas", "life.dining.series":
		return c.Provider == "campusfeed" && c.Delivery == contracts.QueryDelivery
	case "public.services.list", "public.calendars.list", "public.notices.list":
		return c.Provider == "publicinfo" && c.Delivery == contracts.QueryDelivery
	case "learning.practice.navigate", "library.loans.navigate", "library.spaces.navigate", "life.sports.navigate", "development.activities.navigate", "research.computing.navigate", "administration.payments.navigate", "digital.network.navigate", "campus.maps.navigate", "life.utilities.navigate", "digital.software.navigate", "learning.classrooms.navigate", "life.lostfound.navigate":
		return c.Provider == "servicenav" && c.Delivery == contracts.NavigationDelivery
	case "library.borrowing.list", "life.health.list", "life.health.get", "development.notices.list", "development.notices.get", "research.hardware.list", "administration.fees.list", "administration.fees.get", "digital.support.list", "campus.organizations.list", "digital.software.list":
		return c.Provider == "campuspublic" && c.Delivery == contracts.QueryDelivery
	default:
		return false
	}
}

// Allowed grants installation-default public access only.
func Allowed(profile string, c contracts.Capability, account string) bool {
	return profile == "public" && account == "" &&
		c.DataClass == contracts.PublicData && ExecutableRead(c)
}

// PersonalAllowed is an execution ceiling. The Broker must independently
// authenticate the application and check its resource/view grant and revocation.
func PersonalAllowed(c contracts.Capability) bool {
	return c.DataClass == contracts.PersonalData && ExecutableRead(c)
}

// ExecutableWrite admits reviewed private creations and mailbox maintenance.
// No confirm_each, destructive, resource-commitment or message-sending write is
// enabled by this ceiling, including when a caller holds a valid app grant.
func ExecutableWrite(c contracts.Capability) bool {
	// Draft replacement destroys the previous content without a verified
	// recovery mechanism. Metadata cannot opt it into this write ceiling.
	if c.ID == contracts.MailDraftUpdateCapability {
		return false
	}
	provider := ""
	if contracts.IsPanWrite(c.ID) {
		provider = "pan"
	}
	if contracts.IsMailWrite(c.ID) {
		provider = "sjtumail"
	}
	return provider != "" && c.ContractVersion == "1" && c.Provider == provider && c.DataClass == contracts.PersonalData && c.Operation == contracts.Write && c.ExecutionRule == contracts.GrantExecution && c.Delivery == contracts.QueryDelivery && c.Reversibility == contracts.Reversible && len(c.Effects) == 1 && c.Effects[0] == contracts.NoEffect && len(c.Credentials) == 1 && c.Credentials[0] == "JAAuthCookie"
}
func Executable(c contracts.Capability) bool { return ExecutableRead(c) || ExecutableWrite(c) }
