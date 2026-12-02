package main

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/devbellator/cli-doctor/internal/doctor"
)

func TestFilteredProjectOpensOnEnterAndBackKeepsSelection(t *testing.T) {
	m := viewFixture()
	m.page, m.allProjects = projectsPage, m.projects
	m.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.Update(tea.PasteMsg{Content: "typescript WEB"})
	if len(m.projects) != 1 || m.projects[0].path != "apps/web" {
		t.Fatalf("unexpected matches: %v", m.projects)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.page != checksPage || m.project.path != "apps/web" || m.filtering {
		t.Fatalf("expected the checks for apps/web")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.page != projectsPage || len(m.projects) != 1 {
		t.Fatalf("back lost the filtered project list")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(m.projects) != 3 || m.filter != "" {
		t.Fatal("Esc did not clear the filter")
	}
}

func TestGroupsUseCheckAndRuleAndKeepDiagnosticOrder(t *testing.T) {
	groups := groupFindings([]doctor.Finding{
		{Check: "lint", Rule: "same", Severity: "warning", Line: 4},
		{Check: "types", Rule: "same", Severity: "warning", Line: 6},
		{Check: "lint", Rule: "same", Severity: "error", Line: 9},
		{Check: "types", Rule: "other", Severity: "error", Line: 10},
	})
	if len(groups) != 3 || groups[0].check != "lint" || groups[0].severity != "error" ||
		len(groups[0].findings) != 2 || groups[0].findings[0].Line != 4 || groups[0].findings[1].Line != 9 ||
		groups[1].rule != "other" || groups[2].severity != "warning" {
		t.Fatalf("unexpected rule groups: %+v", groups)
	}
}

func TestIncompleteScanCanInspectPartialFindingsAndNotes(t *testing.T) {
	m := viewFixture()
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	_, m.cancelScan = context.WithCancel(context.Background())
	report := m.report
	report.Status, report.Error = "incomplete", "One check could not run."
	report.Notes = []string{"Install the missing dependency."}
	m.Update(scanMsg{report: report})
	if m.exitCode != 2 || !strings.Contains(m.render(), "1 finding") {
		t.Fatal(m.render())
	}
	m.key(tea.KeyPressMsg{Code: 'n', Text: "n"})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnd})
	if m.page != notesPage || !strings.Contains(m.render(), report.Notes[0]) {
		t.Fatal(m.render())
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.key(tea.KeyPressMsg{Code: 'f', Text: "f"})
	if m.page != confirmPage {
		t.Fatal("expected a confirmation before dispatch")
	}
	if cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEscape}); cmd != nil || m.page != findingPage {
		t.Fatal("cancelling the request must return to the finding")
	}
}
