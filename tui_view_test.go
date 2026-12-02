package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/devbellator/cli-doctor/internal/doctor"
)

func viewFixture() *uiModel {
	f := doctor.Finding{
		Rule: "AssertJAssertionWithoutCheck", Check: "junit", Severity: "warning",
		File: "src/test/java/example/ProductLocaleTests.java", Line: 41, Column: 13,
		Source:       "assertThat(product.getLocale());",
		Message:      "This assertion creates an AssertJ assertion object without checking a condition.",
		SuggestedFix: "Add the expected condition, such as .isEqualTo(expectedLocale).",
	}
	p := uiProject{def: doctor.Definitions[0], project: doctor.Project{Root: "/workspace/apps/api"}, path: "apps/api"}
	return &uiModel{
		workspace: "full-auth-spring", project: p,
		projects: []uiProject{p, {def: doctor.Definitions[1], path: "apps/image-api"}, {def: doctor.Definitions[1], path: "apps/web"}},
		report:   doctor.Report{Status: "findings", Findings: []doctor.Finding{f}},
		groups:   []ruleGroup{{rule: f.Rule, check: f.Check, severity: f.Severity, findings: []doctor.Finding{f}}},
	}
}

func TestTerminalScreensFitSmallAndWideWindows(t *testing.T) {
	pages := []uiPage{loadingPage, projectsPage, checksPage, scanningPage, resultsPage, findingPage, notesPage, confirmPage}
	for _, size := range [][2]int{{40, 10}, {64, 13}, {100, 30}} {
		for _, page := range pages {
			for _, color := range []bool{false, true} {
				t.Run(fmt.Sprintf("%dx%d/page%d/color%t", size[0], size[1], page, color), func(t *testing.T) {
					m := viewFixture()
					m.width, m.height, m.page, m.color = size[0], size[1], page, color
					m.workspace = "项目 ◇ workspace\x1b[31m"
					m.report.Notes = []string{strings.Repeat("long note 项目 ", 40)}
					view := m.render()
					lines := strings.Split(view, "\n")
					if len(lines) > m.height {
						t.Fatalf("screen has %d lines for height %d", len(lines), m.height)
					}
					for _, line := range lines {
						if ansi.StringWidth(line) > m.width {
							t.Fatalf("line exceeds width %d: %q", m.width, line)
						}
					}
					if !color && strings.Contains(view, "\x1b") {
						t.Fatalf("plain screen contains an escape: %q", view)
					}
				})
			}
		}
	}
}

func TestProjectListKeepsSelectionVisibleAndUsesShortPaths(t *testing.T) {
	m := viewFixture()
	m.width, m.height, m.page = 40, 10, projectsPage
	for i := 0; i < 80; i++ {
		m.projects = append(m.projects, uiProject{def: doctor.Definitions[1], path: fmt.Sprintf("apps/package-%02d", i)})
	}
	m.projectIndex = len(m.projects) - 1
	view := m.render()
	if !strings.Contains(view, "› apps/package-79") || strings.Contains(view, "/workspace") {
		t.Fatalf("selection or relative paths lost: %s", view)
	}
	if !strings.Contains(view, "q quit") || !strings.Contains(view, "Enter choose") {
		t.Fatalf("required controls lost: %s", view)
	}
}

func TestFindingEvidenceCanScrollToSuggestedFix(t *testing.T) {
	m := viewFixture()
	m.width, m.height, m.page = 40, 10, findingPage
	m.groups[0].findings[0].Message = strings.Repeat("A detailed explanation. ", 100)
	if !strings.Contains(m.render(), "src/test/java") {
		t.Fatalf("location absent from initial view: %s", m.render())
	}
	m.scroll = m.maxScroll()
	last := m.render()
	if !strings.Contains(last, "Suggested fix") || !strings.Contains(last, "expectedLocale") {
		t.Fatalf("final suggestion inaccessible: %s", last)
	}
	if !strings.Contains(last, "Esc rules") {
		t.Fatalf("navigation disappears during scroll: %s", last)
	}
}

func TestDiscoveryFailureAndIncompleteStatusAreVisible(t *testing.T) {
	m := viewFixture()
	m.width, m.height, m.page = 64, 13, projectsPage
	m.projects = nil
	m.notice = "Cannot read selected directory."
	if !strings.Contains(m.render(), m.notice) {
		t.Fatal("discovery error hidden")
	}
	m.page, m.report.Status = resultsPage, "incomplete"
	if !strings.Contains(m.render(), "Incomplete") || strings.Contains(m.render(), "✓ Clean") {
		t.Fatal("partial scan shown as completed")
	}
}
