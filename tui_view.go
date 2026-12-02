package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func (m *uiModel) render() string {
	w, h := m.screenSize()
	if h < 9 || w < 24 {
		return ansi.Truncate("Resize terminal · q quit", w, "…")
	}
	header := m.paint("1;36", "CLI DOCTOR") + m.paint("2", "  ·  "+oneLine(m.workspace))
	title := m.pageTitle()
	body := m.bodyLines(w, h-5)
	for len(body) < h-5 {
		body = append(body, "")
	}
	first, second := m.keyHints()
	lines := []string{header, m.paint("1", title)}
	lines = append(lines, body[:h-5]...)
	lines = append(lines, m.paint("2", strings.Repeat("─", w)), first, m.paint("2", second))
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, w, "…")
	}
	return strings.Join(lines, "\n")
}

func (m *uiModel) screenSize() (int, int) {
	w, h := m.width, m.height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return w, h
}

func (m *uiModel) paint(style, text string) string {
	if !m.color {
		return text
	}
	return "\x1b[" + style + "m" + text + "\x1b[0m"
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(display(text)), " ")
}

func (m *uiModel) pageTitle() string {
	switch m.page {
	case projectsPage:
		count := quantity(len(m.projects), "project")
		if m.filter != "" {
			count = fmt.Sprintf("%d of %d projects", len(m.projects), len(m.allProjects))
		}
		return "Choose a project  ·  " + count
	case checksPage:
		return oneLine(m.project.path) + "  ›  Choose checks"
	case scanningPage:
		return oneLine(m.project.path) + "  ›  Checking"
	case resultsPage:
		return oneLine(m.project.path) + "  ›  " + m.scopeLabel() + "  ›  Results"
	case findingPage:
		group := m.groups[m.groupIndex]
		label := ruleTitle(group)
		if label == group.rule {
			label = m.project.path
		}
		return fmt.Sprintf("Finding %d of %d  ·  %s", m.findingIndex+1, len(group.findings), oneLine(label))
	case notesPage:
		return "Scan details  ·  " + oneLine(m.project.path)
	case confirmPage:
		return "Send this finding to Cursor CLI?"
	default:
		return "Discovering projects"
	}
}

func (m *uiModel) keyHints() (string, string) {
	switch m.page {
	case projectsPage:
		if m.filtering {
			return "↑↓ move · Enter choose · Esc clear", "Type a project path or language"
		}
		if len(m.projects) == 0 {
			return "/ filter · Esc back · q quit", ""
		}
		return "↑↓ move · Enter choose · / filter", "q quit"
	case checksPage:
		return "↑↓ move · Enter run checks", "Esc projects · q quit"
	case scanningPage, loadingPage:
		return "Esc cancel · q quit", ""
	case resultsPage:
		more := "Esc back · q quit"
		if m.report.Error != "" || len(m.report.Notes) > 0 {
			more = "n scan details · " + more
		}
		if len(m.groups) == 0 {
			return "r rerun", more
		}
		return "↑↓ move · Enter inspect · r rerun", more
	case findingPage:
		hints := "↑↓ scroll · f Cursor"
		if len(m.groups[m.groupIndex].findings) > 1 {
			hints = "←→ location · " + hints
		}
		return hints, m.scrollPosition() + "Esc rules · q quit"
	case notesPage:
		return "↑↓ scroll · PgUp/PgDn page", "Esc results · q quit"
	case confirmPage:
		return "Enter send · Esc cancel", "↑↓ scroll · q quit"
	default:
		return "q quit", ""
	}
}

func (m *uiModel) scrollPosition() string {
	if m.maxScroll() == 0 {
		return ""
	}
	_, h := m.screenSize()
	count := len(m.evidenceLines())
	start := min(max(0, m.scroll), m.maxScroll())
	return fmt.Sprintf("%d–%d/%d · ", start+1, min(count, start+h-5), count)
}

func (m *uiModel) bodyLines(w, height int) []string {
	switch m.page {
	case projectsPage:
		filter := "/ Filter projects"
		if m.filtering || m.filter != "" {
			filter = "/ " + oneLine(m.filter)
			if m.filtering {
				filter += "█"
			}
		}
		lines := []string{m.paint("2", filter)}
		if len(m.projects) == 0 {
			message := "No projects found. Open a project or use --dir PATH."
			if m.notice != "" {
				message = m.notice
			}
			if m.filter != "" {
				message = "No matching projects. Press Esc to clear the filter."
			}
			return append(lines, m.wrapped(message, w)...)
		}
		preview := w >= 88 && height >= 8
		colWidth := w
		if preview {
			colWidth = (w - 3) / 2
		}
		limit := max(1, height-3)
		if preview {
			limit = height - 1
		}
		start, end := visibleRange(len(m.projects), m.projectIndex, limit)
		rows := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			p := m.projects[i]
			language := languageName(p.def.ID)
			path := oneLine(p.path)
			if extra := ansi.StringWidth(path) + ansi.StringWidth(language) + 4 - colWidth; extra > 0 {
				path = ansi.TruncateLeft(path, extra+1, "…")
			}
			rows = append(rows, m.listRow(colWidth, path, language, i == m.projectIndex))
		}
		if preview {
			p := m.projects[m.projectIndex]
			info := []string{m.paint("1", languageName(p.def.ID))}
			info = append(info, m.wrapped(p.path, w-colWidth-3)...)
			info = append(info, "")
			info = append(info, m.wrapped(p.def.Description, w-colWidth-3)...)
			info = append(info, "", m.paint("2", "Available checks"))
			info = append(info, m.wrapped(strings.Join(p.def.Checks, " · "), w-colWidth-3)...)
			if len(p.project.Missing) > 0 {
				info = append(info, "", m.paint("33", "Needs"))
				info = append(info, m.wrapped(strings.Join(p.project.Missing, ", "), w-colWidth-3)...)
			}
			if m.notice != "" {
				info = append(info, "", oneLine(m.notice))
			}
			lines = append(lines, m.columns(rows, info, colWidth, height-1)...)
			return lines
		}
		lines = append(lines, rows...)
		if m.projectIndex >= 0 && m.projectIndex < len(m.projects) {
			p := m.projects[m.projectIndex]
			lines = append(lines, "", m.paint("2", oneLine(p.def.Description)))
			if len(p.project.Missing) > 0 {
				lines[len(lines)-1] = m.paint("33", "Needs "+oneLine(strings.Join(p.project.Missing, ", ")))
			}
		}
		if m.notice != "" {
			lines[len(lines)-1] = m.paint("33", oneLine(m.notice))
		}
		return lines
	case checksPage:
		description := m.paint("2", oneLine(m.project.def.Description))
		if m.notice != "" {
			description = m.paint("33", oneLine(m.notice))
		}
		lines := []string{description, ""}
		rows := []string{m.listRow(w, "All checks", strings.Join(m.project.def.Checks, " + "), m.checkIndex == 0)}
		for i, check := range m.project.def.Checks {
			rows = append(rows, m.listRow(w, checkLabel(m.project.def.ID, check), check, i+1 == m.checkIndex))
		}
		start, end := visibleRange(len(rows), m.checkIndex, max(1, height-2))
		return append(lines, rows[start:end]...)
	case resultsPage:
		return m.resultLines(w, height)
	case findingPage, notesPage, confirmPage:
		lines := m.evidenceLines()
		start := min(max(0, m.scroll), max(0, len(lines)-height))
		return lines[start:min(len(lines), start+height)]
	case scanningPage, loadingPage:
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		message := "Discovering supported projects…"
		if m.page == scanningPage {
			check := m.check
			if check == "" {
				check = strings.Join(m.project.def.Checks, " + ")
			}
			message = "Running " + m.project.def.ID + " · " + check + "…"
		}
		lines := []string{"", m.paint("36", frames[m.spin%len(frames)]+"  "+message)}
		if m.notice != "" {
			lines = append(lines, "", m.paint("33", oneLine(m.notice)))
		}
		return lines
	default:
		return nil
	}
}

func checkLabel(id, check string) string {
	switch id + "/" + check {
	case "java/source":
		return "Java compilation"
	case "java/junit":
		return "JUnit test checks"
	case "java/bugs":
		return "Common Java bugs"
	case "java/smells":
		return "Production code smells"
	case "java/architecture":
		return "Package cycles and boundaries"
	case "typescript/types":
		return "TypeScript type checks"
	case "typescript/lint":
		return "Configured ESLint rules"
	case "rust/clippy":
		return "Clippy across targets"
	default:
		return check
	}
}

func (m *uiModel) listRow(w int, label, detail string, selected bool) string {
	label, detail = oneLine(label), oneLine(detail)
	prefix := "  "
	if selected {
		prefix = "› "
	}
	detail = ansi.Truncate(detail, max(0, w/3), "…")
	space := max(1, w-ansi.StringWidth(prefix)-ansi.StringWidth(detail)-2)
	left := ansi.Truncate(label, space, "…")
	row := prefix + left + strings.Repeat(" ", max(2, w-ansi.StringWidth(prefix+left+detail))) + detail
	if selected {
		return m.paint("1;7;36", row)
	}
	return row
}

func visibleRange(count, selected, height int) (int, int) {
	size := min(count, height)
	start := min(max(0, selected-size/2), count-size)
	return start, start + size
}

func (m *uiModel) resultLines(w, height int) []string {
	errors, warnings := 0, 0
	files := map[string]bool{}
	for _, f := range m.report.Findings {
		if f.Severity == "error" {
			errors++
		} else if f.Severity == "warning" {
			warnings++
		}
		if f.File != "" {
			files[f.File] = true
		}
	}
	status := fmt.Sprintf("%s · %s · %s", quantity(len(m.report.Findings), "finding"), quantity(len(m.groups), "rule"), quantity(len(files), "file"))
	if m.report.Status == "clean" {
		status = m.paint("32", "✓ Clean · applicable checks completed")
	} else if m.report.Status == "incomplete" {
		if len(m.groups) == 0 {
			status = "open scan details with n"
		}
		status = m.paint("33", "! Incomplete · "+status)
	}
	lines := []string{status}
	if len(m.groups) > 0 {
		lines = append(lines, m.paint("2", quantity(errors, "error")+" · "+quantity(warnings, "warning")))
	}
	if len(m.groups) > 0 {
		preview := w >= 88 && height >= 8
		colWidth := w
		if preview {
			colWidth = (w - 3) / 2
		}
		start, end := visibleRange(len(m.groups), m.groupIndex, max(1, height-3))
		rows := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			g := m.groups[i]
			rows = append(rows, m.listRow(colWidth, ruleTitle(g), fmt.Sprintf("%s · %d", g.severity, len(g.findings)), i == m.groupIndex))
		}
		if preview {
			f := m.groups[m.groupIndex].findings[0]
			info := []string{m.paint("1", "First location")}
			info = append(info, m.wrapped(location(f), w-colWidth-3)...)
			if f.Source != "" {
				info = append(info, "")
				code := m.wrapped(f.Source, w-colWidth-3)
				info = append(info, code[:min(2, len(code))]...)
				if len(code) > 2 {
					info = append(info, m.paint("2", "…"))
				}
			}
			info = append(info, "")
			info = append(info, m.wrapped(f.Message, w-colWidth-3)...)
			rows = m.columns(rows, info, colWidth, height-3)
		}
		lines = append(lines, rows...)
	} else {
		lines = append(lines, "", "Press r to check again or Esc to go back.")
	}
	if m.notice != "" {
		lines = append(lines, m.paint("33", oneLine(m.notice)))
	} else if len(m.report.Notes) > 0 {
		lines = append(lines, m.paint("2", quantity(len(m.report.Notes), "scan note")+" · press n to read"))
	}
	return lines
}

func ruleTitle(g ruleGroup) string {
	switch g.check + "/" + g.rule {
	case "bugs/BrokenNullCheck":
		return "Null guard can dereference null"
	case "bugs/ReturnFromFinallyBlock":
		return "Return from finally hides the outcome"
	case "bugs/ComparisonWithNaN":
		return "Comparison with NaN"
	case "smells/EmptyCatchBlock":
		return "Empty exception handler"
	case "smells/PreserveStackTrace":
		return "Exception loses its cause"
	case "smells/CognitiveComplexity":
		return "Complex control flow"
	case "architecture/PackageCycle":
		return "Circular package dependency"
	case "architecture/ForbiddenDependency":
		return "Forbidden package dependency"
	}
	if g.check == "junit" {
		switch g.rule {
		case "DiscardedAssertThat":
			return "AssertJ checks nothing"
		case "MissingExceptionExpectation":
			return "Test can pass without throwing"
		case "JUnit4TestOnJupiter":
			return "JUnit 4 test missed by Jupiter"
		case "JUnitJupiterTestNoPrivateModifier":
			return "Private Jupiter test"
		case "SimplifiableTestAssertion":
			return "Use a more specific assertion"
		}
	}
	return g.rule
}

func (m *uiModel) evidenceLines() []string {
	w, _ := m.screenSize()
	var lines []string
	appendText := func(text string) {
		lines = append(lines, m.wrapped(text, w)...)
	}
	section := func(title, text string) {
		lines = append(lines, "", m.paint("1", title))
		appendText(text)
	}
	if m.page == notesPage {
		appendText("Status · " + m.report.Status)
		if m.report.Error != "" {
			section("Check could not complete", m.report.Error)
		}
		for i, note := range m.report.Notes {
			section(fmt.Sprintf("Note %d", i+1), note)
		}
		if m.report.Error == "" && len(m.report.Notes) == 0 {
			section("Scan details", "All applicable checks completed. No additional notes.")
		}
		return lines
	}
	f := m.currentFinding()
	if m.notice != "" {
		lines = append(lines, m.paint("33", "Cursor CLI"))
		appendText(m.notice)
		lines = append(lines, "")
	}
	if m.page == confirmPage {
		appendText("Cursor CLI will receive this finding in " + m.project.path + ". Review its changes with git diff, then rerun the doctor.")
		lines = append(lines, "")
	}
	severityColor := "36"
	switch f.Severity {
	case "error":
		severityColor = "31"
	case "warning":
		severityColor = "33"
	}
	for _, line := range m.wrapped(oneLine(f.Severity)+" · "+oneLine(f.Rule), w) {
		lines = append(lines, m.paint(severityColor, line))
	}
	appendText(location(f))
	if f.Source != "" {
		lines = append(lines, "", m.paint("1", "Flagged code"))
		lines = append(lines, strings.Split(ansi.Hardwrap(strings.ReplaceAll(display(f.Source), "\t", "    "), w, true), "\n")...)
	}
	section("Why it was flagged", f.Message)
	if f.SuggestedFix != "" {
		section("Suggested fix", f.SuggestedFix)
	}
	return lines
}

func (m *uiModel) wrapped(text string, width int) []string {
	text = strings.ReplaceAll(display(text), "\t", "    ")
	return strings.Split(ansi.Wrap(text, max(1, width), ""), "\n")
}

func (m *uiModel) maxScroll() int {
	if m.page != findingPage && m.page != notesPage && m.page != confirmPage {
		return 0
	}
	_, h := m.screenSize()
	return max(0, len(m.evidenceLines())-max(1, h-5))
}

func quantity(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func languageName(id string) string {
	switch id {
	case "java":
		return "Java"
	case "typescript":
		return "TypeScript"
	case "rust":
		return "Rust"
	}
	return id
}

func (m *uiModel) scopeLabel() string {
	if m.check != "" {
		return m.check
	}
	return languageName(m.project.def.ID)
}

func (m *uiModel) columns(left, right []string, leftWidth, height int) []string {
	var rows []string
	for i := 0; i < height && (i < len(left) || i < len(right)); i++ {
		a, b := "", ""
		if i < len(left) {
			a = left[i]
		}
		if i < len(right) {
			b = right[i]
		}
		rows = append(rows, a+strings.Repeat(" ", max(0, leftWidth-ansi.StringWidth(a)))+m.paint("2", " │ ")+b)
	}
	return rows
}
