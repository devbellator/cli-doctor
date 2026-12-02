package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/devbellator/cli-doctor/internal/doctor"
)

var version = "dev"

const usage = `cli-doctor                     Choose a doctor in a terminal
cli-doctor list --json         Discover doctors and projects
java-doctor [source|junit]     Compile Java or inspect JUnit tests
typescript-doctor [types|lint] Check TypeScript and configured ESLint rules
rust-doctor [clippy]           Check Rust targets with Clippy

Append --json for machine-readable output. Use --dir PATH to select a project.
The same checks are available as cli-doctor <java|typescript|rust> [check].
Exit codes: 0 clean, 1 findings, 2 incomplete scan or invalid request.`

type terminal struct {
	in          *bufio.Reader
	out         io.Writer
	interactive bool
}

func main() {
	t := terminal{bufio.NewReader(os.Stdin), os.Stdout, terminalFile(os.Stdin) && terminalFile(os.Stdout)}
	os.Exit(execute(context.Background(), filepath.Base(os.Args[0]), os.Args[1:], t))
}

func terminalFile(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}

func execute(ctx context.Context, name string, args []string, t terminal) int {
	machine := slices.Contains(args, "--json")
	dir := "."
	var words []string
	for _, def := range doctor.Definitions {
		if name == def.ID+"-doctor" {
			words = append(words, def.ID)
			break
		}
	}
	fail := func(err error) int { return output(t, machine, doctor.Incomplete("", "", dir, err)) }
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; arg {
		case "--json":
		case "--dir":
			i++
			if i == len(args) || strings.HasPrefix(args[i], "-") {
				return fail(errors.New("--dir needs a directory"))
			}
			dir = args[i]
		case "--version":
			if machine {
				return writeJSON(t.out, map[string]string{"version": version})
			}
			fmt.Fprintln(t.out, version)
			return 0
		case "--help", "-h":
			if machine {
				return writeJSON(t.out, map[string]string{"usage": usage})
			}
			fmt.Fprintln(t.out, usage)
			return 0
		default:
			if strings.HasPrefix(arg, "-") {
				return fail(fmt.Errorf("unknown option %q", arg))
			}
			words = append(words, arg)
		}
	}
	if len(words) == 0 || words[0] == "list" {
		if len(words) > 1 {
			return fail(errors.New("list accepts --json and --dir PATH"))
		}
		entries := []doctor.Entry{}
		for _, def := range doctor.Definitions {
			e, err := doctor.Discover(dir, def)
			if err != nil {
				return fail(err)
			}
			entries = append(entries, e)
		}
		if machine {
			return writeJSON(t.out, struct {
				SchemaVersion int            `json:"schemaVersion"`
				Doctors       []doctor.Entry `json:"doctors"`
			}{1, entries})
		}
		if len(words) == 0 && t.interactive {
			return pick(ctx, t, entries)
		}
		renderCatalog(t.out, entries)
		return 0
	}
	var def doctor.Definition
	for _, d := range doctor.Definitions {
		if words[0] == d.ID {
			def = d
			break
		}
	}
	if def.ID == "" {
		return fail(fmt.Errorf("unknown doctor %q; run cli-doctor list", words[0]))
	}
	check := ""
	if len(words) > 1 {
		check = words[1]
	}
	if len(words) > 2 || (check != "" && !slices.Contains(def.Checks, check)) {
		return fail(fmt.Errorf("%s checks: %s", def.ID, strings.Join(def.Checks, ", ")))
	}
	entry, err := doctor.DiscoverProjects(dir, def)
	if err != nil {
		return output(t, machine, doctor.Incomplete(def.ID, check, dir, err))
	}
	if len(entry.Projects) == 0 {
		return output(t, machine, doctor.Incomplete(def.ID, check, dir, fmt.Errorf("no %s found; use --dir PATH to select a %s project", def.ProjectMarker(), def.ID)))
	}
	if len(entry.Projects) > 1 {
		var paths []string
		for _, p := range entry.Projects {
			paths = append(paths, p.Root)
		}
		return output(t, machine, doctor.Incomplete(def.ID, check, dir, fmt.Errorf("multiple %s projects; select one with --dir: %s", def.ID, strings.Join(paths, ", "))))
	}
	return runProject(ctx, t, machine, def.ID, check, entry.Projects[0].Root)
}

func writeJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 2
	}
	return 0
}

func display(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return -1
		}
		return r
	}, s)
}

func output(t terminal, machine bool, r doctor.Report) int {
	if machine {
		if writeJSON(t.out, r) != 0 {
			return 2
		}
		return r.ExitCode()
	}
	label := "CLI Doctor"
	if r.Doctor != "" {
		label = r.Doctor + " doctor"
	}
	unit := "findings"
	if len(r.Findings) == 1 {
		unit = "finding"
	}
	fmt.Fprintf(t.out, "%s · %s · %d %s\n", display(label), r.Status, len(r.Findings), unit)
	for _, n := range r.Notes {
		fmt.Fprintln(t.out, display(n))
	}
	if r.Error != "" {
		fmt.Fprintln(t.out, display(r.Error))
	}
	return r.ExitCode()
}

func renderCatalog(w io.Writer, entries []doctor.Entry) {
	for _, e := range entries {
		fmt.Fprintf(w, "%s — %s\n", e.ID, e.Description)
		if len(e.Projects) == 0 {
			fmt.Fprintf(w, "  No %s found here\n", e.ProjectMarker())
		}
		for _, p := range e.Projects {
			fmt.Fprint(w, "  ", display(p.Root))
			if len(p.Missing) > 0 {
				fmt.Fprint(w, " (needs ", display(strings.Join(p.Missing, ", ")), ")")
			}
			fmt.Fprintln(w)
		}
	}
}

func (t terminal) answer(prompt string) (string, bool) {
	fmt.Fprint(t.out, prompt)
	line, err := t.in.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", false
	}
	return strings.TrimSpace(line), true
}

func pick(ctx context.Context, t terminal, entries []doctor.Entry) int {
	type choice struct{ id, root string }
	var choices []choice
	fmt.Fprintln(t.out, "CLI Doctor · Choose a project to check")
	for _, e := range entries {
		if len(e.Projects) == 0 {
			fmt.Fprintf(t.out, "  %s — no %s found\n", e.ID, e.ProjectMarker())
		}
		for _, p := range e.Projects {
			choices = append(choices, choice{e.ID, p.Root})
			fmt.Fprintf(t.out, "  %d. %s — %s\n     %s\n", len(choices), e.ID, e.Description, display(p.Root))
			if len(p.Missing) > 0 {
				fmt.Fprintln(t.out, "     Needs "+display(strings.Join(p.Missing, ", ")))
			}
		}
	}
	if len(choices) == 0 {
		fmt.Fprintln(t.out, "Open a project directory or pass --dir PATH.")
		return 2
	}
	for {
		value, ok := t.answer("Choose [1], or q to quit > ")
		if !ok || value == "q" {
			return 0
		}
		if value == "" {
			value = "1"
		}
		n, err := strconv.Atoi(value)
		if err == nil && n >= 1 && n <= len(choices) {
			c := choices[n-1]
			return runProject(ctx, t, false, c.id, "", c.root)
		}
		fmt.Fprintf(t.out, "Choose a number from 1 to %d.\n", len(choices))
	}
}

func location(f doctor.Finding) string {
	s := f.File
	if f.Line > 0 {
		s += fmt.Sprintf(":%d", f.Line)
		if f.Column > 0 {
			s += fmt.Sprintf(":%d", f.Column)
		}
	}
	if s == "" {
		s = f.Module
	}
	return s
}

func preview(w io.Writer, f doctor.Finding) {
	fmt.Fprintf(w, "%s  [%s] %s\n", display(location(f)), display(f.Rule), display(f.Severity))
	if f.Source != "" {
		fmt.Fprintln(w, display(f.Source))
	}
	fmt.Fprintln(w, "Why: "+display(f.Message))
	if f.SuggestedFix != "" {
		fmt.Fprintln(w, "Suggested fix: "+display(f.SuggestedFix))
	}
}

func runProject(ctx context.Context, t terminal, machine bool, id, check, root string) int {
	if !machine {
		fmt.Fprintf(t.out, "Checking %s in %s…\n", id, display(root))
	}
	scanContext, stop := signal.NotifyContext(ctx, os.Interrupt)
	r := doctor.Run(scanContext, id, check, root)
	interrupted := scanContext.Err() != nil
	stop()
	status := output(t, machine, r)
	if machine || interrupted || len(r.Findings) == 0 {
		return status
	}
	if !t.interactive {
		for _, f := range r.Findings {
			fmt.Fprintln(t.out)
			preview(t.out, f)
		}
		return status
	}
	i := 0
	for {
		fmt.Fprintf(t.out, "\nFinding %d of %d\n", i+1, len(r.Findings))
		preview(t.out, r.Findings[i])
		cmd, ok := t.answer("Enter next · p previous · f send to Cursor CLI · q quit > ")
		if !ok || cmd == "q" {
			return status
		}
		switch cmd {
		case "", "n":
			if i+1 == len(r.Findings) {
				return status
			}
			i++
		case "p":
			if i > 0 {
				i--
			}
		case "f":
			if err := sendToCursor(ctx, root, r.Findings[i]); err != nil {
				fmt.Fprintln(t.out, display(err.Error()))
			}
		}
	}
}

func sendToCursor(ctx context.Context, root string, f doctor.Finding) error {
	name, err := exec.LookPath("cursor-agent")
	if err != nil {
		link, lookup := exec.LookPath("agent")
		actual, resolve := filepath.EvalSymlinks(link)
		if lookup != nil || resolve != nil || filepath.Base(actual) != "cursor-agent" {
			return errors.New("Cursor CLI was not found on PATH. Install Cursor CLI to send this finding.")
		}
		name = link
	}
	var request strings.Builder
	request.WriteString("Review this CLI Doctor finding in the current project. Check the source, make the smallest correct fix, and verify it.\n\n")
	preview(&request, f)
	cmd := exec.CommandContext(ctx, name, request.String())
	cmd.Dir = root
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
