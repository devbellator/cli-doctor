package doctor

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type Definition struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Manifest    string   `json:"manifest"`
	Checks      []string `json:"checks"`
	Requires    string   `json:"requires"`
}

var Definitions = []Definition{
	{"java", "Check Java compilation, JUnit tests, bugs, code smells, and package architecture", "pom.xml", []string{"source", "junit", "bugs", "smells", "architecture"}, "Project-compatible JDK 17+ and Maven 3.9.9+ or a Maven wrapper"},
	{"typescript", "Check types and configured ESLint rules", "tsconfig.json", []string{"types", "lint"}, "Node.js and the project's installed TypeScript and applicable ESLint packages"},
	{"rust", "Check Rust targets with Clippy", "Cargo.toml", []string{"clippy"}, "Cargo with the Clippy component"},
}

type Project struct {
	Root    string   `json:"root"`
	Missing []string `json:"missing"`
}

func (d Definition) ProjectMarker() string {
	if d.ID == "typescript" {
		return "tsconfig.json or ESLint configuration with TypeScript sources"
	}
	return d.Manifest
}

type Entry struct {
	Definition
	Projects []Project `json:"projects"`
}

type Finding struct {
	Check        string `json:"check"`
	Rule         string `json:"rule"`
	Severity     string `json:"severity"`
	Module       string `json:"module,omitempty"`
	File         string `json:"file,omitempty"`
	Line         int    `json:"line,omitempty"`
	Column       int    `json:"column,omitempty"`
	Source       string `json:"source,omitempty"`
	Message      string `json:"message"`
	SuggestedFix string `json:"suggestedFix,omitempty"`
}

type Report struct {
	SchemaVersion int       `json:"schemaVersion"`
	Doctor        string    `json:"doctor,omitempty"`
	Check         string    `json:"check,omitempty"`
	Root          string    `json:"root,omitempty"`
	Status        string    `json:"status"`
	Findings      []Finding `json:"findings"`
	Notes         []string  `json:"notes,omitempty"`
	Error         string    `json:"error,omitempty"`
}

func Incomplete(id, check, root string, err error) Report {
	return Report{SchemaVersion: 1, Doctor: id, Check: check, Root: root, Status: "incomplete", Findings: []Finding{}, Error: err.Error()}
}

func Run(ctx context.Context, id, check, root string) Report {
	var findings []Finding
	var notes []string
	var err error
	switch id {
	case "java":
		findings, notes, err = runJava(ctx, root, check)
	case "typescript":
		findings, notes, err = runTypeScript(ctx, root, check)
	case "rust":
		findings, notes, err = runRust(ctx, root)
	default:
		err = fmt.Errorf("unknown doctor %q", id)
	}
	if findings == nil {
		findings = []Finding{}
	}
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Message < b.Message
	})
	sort.Strings(notes)
	r := Report{SchemaVersion: 1, Doctor: id, Check: check, Root: root, Status: "clean", Findings: findings, Notes: notes}
	if len(findings) > 0 {
		r.Status = "findings"
	}
	if err != nil {
		r.Status = "incomplete"
		r.Error = err.Error()
	}
	return r
}

func (r Report) ExitCode() int {
	switch r.Status {
	case "clean":
		return 0
	case "findings":
		return 1
	default:
		return 2
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func capture(ctx context.Context, dir, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	setScanProcessGroup(cmd)
	cmd.Dir = dir
	var out, diagnostics bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &diagnostics
	err := cmd.Run()
	return out.Bytes(), diagnostics.Bytes(), err
}

func commandError(name string, err error, log []byte) error {
	s := strings.TrimSpace(string(log))
	if len(s) > 4000 {
		s = "…" + s[len(s)-4000:]
	}
	if s == "" {
		return fmt.Errorf("%s: %w", name, err)
	}
	return fmt.Errorf("%s: %w\n%s", name, err, s)
}

func relativeFile(root, path string) string {
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		return filepath.ToSlash(filepath.Clean(path))
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
