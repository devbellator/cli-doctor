package main

import (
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
	"strings"
	"syscall"
	"unicode"

	"github.com/charmbracelet/x/term"
	"github.com/devbellator/cli-doctor/internal/doctor"
)

var version = "dev"

const usage = `cli-doctor                     Choose a doctor in a terminal
cli-doctor list --json         Discover doctors and projects
java-doctor [check]            Run Java checks: source, junit, bugs, smells, architecture
typescript-doctor [types|lint] Check TypeScript and configured ESLint rules
rust-doctor [clippy]           Check Rust targets with Clippy

Append --json for machine-readable output. Use --dir PATH to select a project.
Use --no-interactive for plain text in a terminal.
The same checks are available as cli-doctor <java|typescript|rust> [check].
Exit codes: 0 clean, 1 findings, 2 incomplete scan or invalid request.`

type terminal struct {
	in          io.Reader
	out         io.Writer
	interactive bool
}

func main() {
	ci := strings.ToLower(os.Getenv("CI"))
	t := terminal{os.Stdin, os.Stdout, term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) &&
		os.Getenv("TERM") != "dumb" && (ci == "" || ci == "false" || ci == "0")}
	os.Exit(execute(context.Background(), filepath.Base(os.Args[0]), os.Args[1:], t))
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
		case "--no-interactive":
			t.interactive = false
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
	catalog := len(words) == 0 || words[0] == "list"
	if !machine && t.interactive && len(words) == 0 {
		return runUI(ctx, t, dir, nil, "")
	}
	if machine || !t.interactive || catalog {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	if catalog {
		if len(words) > 1 {
			return fail(errors.New("list accepts --json and --dir PATH"))
		}
		entries := []doctor.Entry{}
		for _, def := range doctor.Definitions {
			e, err := doctor.Discover(ctx, dir, def)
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
	if !machine && t.interactive {
		return runUI(ctx, t, dir, &def, check)
	}
	entry, err := doctor.DiscoverProjects(ctx, dir, def)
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
	r := doctor.Run(ctx, id, check, root)
	status := output(t, machine, r)
	if !machine && ctx.Err() == nil {
		for _, f := range r.Findings {
			fmt.Fprintln(t.out)
			preview(t.out, f)
		}
	}
	return status
}

func cursorCommand(ctx context.Context, root string, f doctor.Finding) (*exec.Cmd, error) {
	name, err := exec.LookPath("cursor-agent")
	if err != nil {
		link, lookup := exec.LookPath("agent")
		actual, resolve := filepath.EvalSymlinks(link)
		if lookup != nil || resolve != nil || filepath.Base(actual) != "cursor-agent" {
			return nil, errors.New("Cursor CLI was not found on PATH. Install Cursor CLI to send this finding.")
		}
		name = link
	}
	var request strings.Builder
	request.WriteString("Review this CLI Doctor finding in the current project. Check the source, make the smallest correct fix, and verify it.\n\n")
	preview(&request, f)
	cmd := exec.CommandContext(ctx, name, request.String())
	cmd.Dir = root
	return cmd, nil
}
