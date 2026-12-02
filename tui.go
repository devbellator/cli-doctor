package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/devbellator/cli-doctor/internal/doctor"
)

type uiPage int

const (
	loadingPage uiPage = iota
	projectsPage
	checksPage
	scanningPage
	resultsPage
	findingPage
	notesPage
	confirmPage
)

type uiProject struct {
	def     doctor.Definition
	project doctor.Project
	path    string
}

type ruleGroup struct {
	rule, check, severity string
	findings              []doctor.Finding
}

type uiModel struct {
	ctx            context.Context
	jobs           sync.WaitGroup
	dir, workspace string
	definitions    []doctor.Definition
	direct         bool

	page                                                       uiPage
	width, height                                              int
	color                                                      bool
	allProjects, projects                                      []uiProject
	filter                                                     string
	filtering                                                  bool
	projectIndex, checkIndex, groupIndex, findingIndex, scroll int
	project                                                    uiProject
	check                                                      string
	groups                                                     []ruleGroup
	report                                                     doctor.Report
	notice                                                     string

	spin, generation int
	cancelScan       context.CancelFunc
	cancelling       bool
	exitCode         int
}

func runUI(parent context.Context, term terminal, dir string, def *doctor.Definition, check string) int {
	root, err := filepath.Abs(dir)
	if err != nil {
		return output(term, false, doctor.Incomplete("", check, dir, err))
	}
	ctx, cancel := context.WithCancel(parent)
	m := &uiModel{ctx: ctx, dir: root, workspace: filepath.Base(root), definitions: doctor.Definitions,
		width: 80, height: 24, color: os.Getenv("NO_COLOR") == "", check: check}
	if def != nil {
		m.direct = true
		m.definitions = []doctor.Definition{*def}
	}
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(term.in), tea.WithOutput(term.out))
	_, err = p.Run()
	cancel()
	m.jobs.Wait()
	if err != nil {
		if errors.Is(err, tea.ErrInterrupted) {
			return 130
		}
		fmt.Fprintln(term.out, display(err.Error()))
		return 2
	}
	if m.page == scanningPage && m.exitCode != 130 {
		fmt.Fprintln(term.out, "Scan cancelled.")
		return 2
	}
	if m.report.Status != "" && m.exitCode == m.report.ExitCode() {
		return output(term, false, m.report)
	}
	if m.exitCode == 2 && m.notice != "" {
		fmt.Fprintln(term.out, display(m.notice))
	}
	return m.exitCode
}

type projectsMsg struct {
	projects []uiProject
	err      error
}
type scanMsg struct {
	report    doctor.Report
	cancelled bool
}
type tickMsg int
type cursorMsg struct{ err error }

func (m *uiModel) startJob(work func() tea.Msg) tea.Cmd {
	// Jobs start here so shutdown can cancel and join them even if Tea drops the command.
	done := make(chan tea.Msg, 1)
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		done <- work()
	}()
	return func() tea.Msg { return <-done }
}

func tick(generation int) tea.Cmd {
	return tea.Tick(125*time.Millisecond, func(time.Time) tea.Msg { return tickMsg(generation) })
}

func (m *uiModel) Init() tea.Cmd {
	return tea.Batch(m.startJob(func() tea.Msg {
		var projects []uiProject
		for _, def := range m.definitions {
			var entry doctor.Entry
			var err error
			if m.direct {
				entry, err = doctor.DiscoverProjects(m.ctx, m.dir, def)
			} else {
				entry, err = doctor.Discover(m.ctx, m.dir, def)
			}
			if err != nil {
				return projectsMsg{err: err}
			}
			for _, project := range entry.Projects {
				path, err := filepath.Rel(m.dir, project.Root)
				if err != nil {
					path = project.Root
				}
				if path == "." {
					path = filepath.Base(project.Root)
				}
				projects = append(projects, uiProject{def, project, filepath.ToSlash(path)})
			}
		}
		sort.SliceStable(projects, func(i, j int) bool { return projects[i].path < projects[j].path })
		return projectsMsg{projects: projects}
	}), tick(m.generation))
}

func (m *uiModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m *uiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 && msg.Height > 0 {
			m.width, m.height = msg.Width, msg.Height
			m.scroll = min(m.scroll, m.maxScroll())
		}
	case tickMsg:
		if int(msg) == m.generation && (m.page == loadingPage || m.page == scanningPage) {
			m.spin++
			return m, tick(m.generation)
		}
	case projectsMsg:
		m.page, m.allProjects, m.projects = projectsPage, msg.projects, msg.projects
		if msg.err != nil {
			m.notice, m.exitCode = msg.err.Error(), 2
		} else if len(m.projects) == 0 {
			m.exitCode = 2
			m.notice = "No supported projects found. Open a project directory or use --dir PATH."
			if m.direct {
				m.notice = "No " + m.definitions[0].ProjectMarker() + " found. Use --dir PATH to select a project."
			}
		} else if m.direct && len(m.projects) == 1 {
			m.project = m.projects[0]
			return m, m.startScan()
		}
	case scanMsg:
		m.cancelScan()
		m.cancelScan = nil
		if m.cancelling || msg.cancelled {
			m.cancelling = false
			m.page = m.scanParent()
			m.notice, m.exitCode = "Scan cancelled.", 2
			m.report = doctor.Report{}
			break
		}
		m.report = msg.report
		m.exitCode = m.report.ExitCode()
		m.groups = groupFindings(m.report.Findings)
		m.groupIndex, m.findingIndex, m.scroll = 0, 0, 0
		m.page, m.notice = resultsPage, ""
	case cursorMsg:
		m.page, m.scroll, m.notice = findingPage, 0, "Returned from Cursor. Press Esc, then r to recheck."
		if msg.err != nil {
			m.notice = msg.err.Error()
		}
	case tea.PasteMsg:
		if m.page == projectsPage && m.filtering {
			m.addFilter(msg.Content)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *uiModel) startScan() tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelScan = cancel
	m.page, m.notice, m.cancelling = scanningPage, "", false
	m.spin = 0
	m.generation++
	id, check, root := m.project.def.ID, m.check, m.project.project.Root
	return tea.Batch(m.startJob(func() tea.Msg {
		r := doctor.Run(ctx, id, check, root)
		return scanMsg{r, ctx.Err() != nil}
	}), tick(m.generation))
}

func groupFindings(findings []doctor.Finding) []ruleGroup {
	type key struct{ check, rule string }
	var groups []ruleGroup
	index := make(map[key]int)
	rank := func(severity string) int {
		switch strings.ToLower(severity) {
		case "error":
			return 0
		case "warning", "warn":
			return 1
		default:
			return 2
		}
	}
	for _, f := range findings {
		k := key{f.Check, f.Rule}
		i, exists := index[k]
		if !exists {
			i = len(groups)
			index[k] = i
			groups = append(groups, ruleGroup{check: f.Check, rule: f.Rule, severity: f.Severity})
		}
		g := &groups[i]
		if rank(f.Severity) < rank(g.severity) {
			g.severity = f.Severity
		}
		g.findings = append(g.findings, f)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if ra, rb := rank(a.severity), rank(b.severity); ra != rb {
			return ra < rb
		}
		if len(a.findings) != len(b.findings) {
			return len(a.findings) > len(b.findings)
		}
		if a.rule != b.rule {
			return a.rule < b.rule
		}
		return a.check < b.check
	})
	return groups
}

func (m *uiModel) currentFinding() doctor.Finding {
	return m.groups[m.groupIndex].findings[m.findingIndex]
}

func (m *uiModel) applyFilter() {
	terms := strings.Fields(strings.ToLower(m.filter))
	m.projects = nil
	for _, p := range m.allProjects {
		match := strings.ToLower(p.path + " " + p.def.ID)
		found := true
		for _, term := range terms {
			if !strings.Contains(match, term) {
				found = false
				break
			}
		}
		if found {
			m.projects = append(m.projects, p)
		}
	}
	m.projectIndex = 0
}

func (m *uiModel) addFilter(s string) {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || unicode.In(r, unicode.Bidi_Control) {
			return -1
		}
		return r
	}, s)
	query := []rune(m.filter + s)
	m.filter = string(query[:min(128, len(query))])
	m.applyFilter()
}

func (m *uiModel) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		m.exitCode = 130
		return tea.Quit
	}
	if m.filtering {
		switch key {
		case "esc":
			m.filtering, m.filter = false, ""
			m.applyFilter()
		case "enter":
			if len(m.projects) > 0 {
				m.filtering = false
				return m.open()
			}
		case "backspace", "ctrl+h":
			text := []rune(m.filter)
			if len(text) > 0 {
				m.filter = string(text[:len(text)-1])
				m.applyFilter()
			}
		case "up":
			m.move(-1)
		case "down":
			m.move(1)
		default:
			if k.Text != "" {
				m.addFilter(k.Text)
			}
		}
		return nil
	}
	switch key {
	case "q":
		return tea.Quit
	case "esc", "backspace":
		return m.back()
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-max(1, m.height-6))
	case "pgdown":
		m.move(max(1, m.height-6))
	case "home":
		m.move(-math.MaxInt / 2)
	case "end":
		m.move(math.MaxInt / 2)
	case "/":
		if m.page == projectsPage {
			m.filtering = true
		}
	case "enter":
		return m.open()
	case "n":
		if m.page == resultsPage && (len(m.report.Notes) > 0 || m.report.Error != "") {
			m.page, m.scroll = notesPage, 0
		}
	case "r":
		if m.page == resultsPage {
			return m.startScan()
		}
	case "left", "h", "right", "l":
		if m.page == findingPage {
			delta := 1
			if key == "left" || key == "h" {
				delta = -1
			}
			m.findingIndex = bounded(m.findingIndex+delta, len(m.groups[m.groupIndex].findings)-1)
			m.scroll, m.notice = 0, ""
		}
	case "f":
		if m.page == findingPage {
			m.page, m.scroll, m.notice = confirmPage, 0, ""
		}
	}
	return nil
}

func bounded(n, last int) int { return max(0, min(last, n)) }

func (m *uiModel) move(delta int) {
	switch m.page {
	case projectsPage:
		m.projectIndex = bounded(m.projectIndex+delta, len(m.projects)-1)
	case checksPage:
		m.checkIndex = bounded(m.checkIndex+delta, len(m.project.def.Checks))
	case resultsPage:
		m.groupIndex = bounded(m.groupIndex+delta, len(m.groups)-1)
	case findingPage, notesPage, confirmPage:
		m.scroll = bounded(m.scroll+delta, m.maxScroll())
	}
}

func (m *uiModel) open() tea.Cmd {
	switch m.page {
	case projectsPage:
		if len(m.projects) == 0 {
			return nil
		}
		m.project = m.projects[m.projectIndex]
		m.checkIndex, m.notice = 0, ""
		if m.direct {
			return m.startScan()
		}
		if len(m.project.def.Checks) == 1 {
			m.check = m.project.def.Checks[0]
			return m.startScan()
		}
		m.page = checksPage
	case checksPage:
		m.check = ""
		if m.checkIndex > 0 {
			m.check = m.project.def.Checks[m.checkIndex-1]
		}
		return m.startScan()
	case resultsPage:
		if len(m.groups) > 0 {
			m.page, m.findingIndex, m.scroll = findingPage, 0, 0
		} else if len(m.report.Notes) > 0 || m.report.Error != "" {
			m.page, m.scroll = notesPage, 0
		}
	case confirmPage:
		cmd, err := cursorCommand(m.ctx, m.project.project.Root, m.currentFinding())
		if err != nil {
			m.page, m.scroll, m.notice = findingPage, 0, err.Error()
			return nil
		}
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return cursorMsg{err} })
	}
	return nil
}

func (m *uiModel) scanParent() uiPage {
	if m.direct || len(m.project.def.Checks) == 1 {
		return projectsPage
	}
	return checksPage
}

func (m *uiModel) back() tea.Cmd {
	switch m.page {
	case loadingPage:
		return tea.Quit
	case projectsPage:
		if m.filter == "" {
			return tea.Quit
		}
		m.filter = ""
		m.applyFilter()
	case checksPage:
		m.page = projectsPage
	case scanningPage:
		m.cancelling, m.notice = true, "Cancelling scan…"
		m.cancelScan()
	case resultsPage:
		m.page = m.scanParent()
	case findingPage, notesPage:
		m.page, m.notice, m.scroll = resultsPage, "", 0
	case confirmPage:
		m.page, m.scroll = findingPage, 0
	}
	return nil
}
