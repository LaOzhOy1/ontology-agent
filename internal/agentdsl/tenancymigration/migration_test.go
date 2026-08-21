package tenancymigration

import (
	"strings"
	"testing"
)

func TestBuildReportRequiresExplicitOwnerForNonSystemAgents(t *testing.T) {
	report := buildReport(
		[]definitionGroup{
			{AgentKey: "agent-builder", Drafts: 1, Published: 1, UIDCount: 1},
			{AgentKey: "customer-agent", Drafts: 1},
		},
		[]resource{{
			UID: "system-uid", AgentKey: "agent-builder", ScopeKey: "system",
			OwnerType: "system",
		}},
		[]string{"agent-builder"},
		nil,
	)
	if report.Ready() {
		t.Fatal("report should not be ready with an unresolved Agent")
	}
	if len(report.Unresolved) != 1 || report.Unresolved[0] != "customer-agent" {
		t.Fatalf("unresolved = %#v", report.Unresolved)
	}
}

func TestBuildReportAcceptsMappedUserAgent(t *testing.T) {
	report := buildReport(
		[]definitionGroup{{AgentKey: "customer-agent", Drafts: 1, Published: 1}},
		nil,
		nil,
		[]OwnerMapping{{
			AgentKey: "customer-agent", OrganizationID: "org-a", OwnerID: "user-a",
		}},
	)
	if !report.Ready() {
		t.Fatalf("report conflicts=%v unresolved=%v", report.Conflicts, report.Unresolved)
	}
	got := report.Agents[0]
	if got.Disposition != "user" || got.OrganizationID != "org-a" || got.OwnerID != "user-a" {
		t.Fatalf("agent report = %+v", got)
	}
}

func TestBuildReportRejectsDuplicateCurrentDefinitions(t *testing.T) {
	report := buildReport(
		[]definitionGroup{{AgentKey: "broken", Drafts: 2, Published: 2}},
		nil,
		nil,
		[]OwnerMapping{{AgentKey: "broken", OrganizationID: "org-a", OwnerID: "user-a"}},
	)
	if report.Ready() || len(report.Conflicts) != 2 {
		t.Fatalf("conflicts = %#v", report.Conflicts)
	}
	if !strings.Contains(strings.Join(report.Conflicts, " "), "drafts") {
		t.Fatalf("conflicts = %#v", report.Conflicts)
	}
}

func TestNewUUID(t *testing.T) {
	first, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 36 || first == second || first[14] != '4' {
		t.Fatalf("UUIDs = %q %q", first, second)
	}
}
