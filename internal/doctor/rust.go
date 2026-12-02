package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type rustSpan struct {
	FileName    string                  `json:"file_name"`
	LineStart   int                     `json:"line_start"`
	ColumnStart int                     `json:"column_start"`
	IsPrimary   bool                    `json:"is_primary"`
	Text        []struct{ Text string } `json:"text"`
	Replacement *string                 `json:"suggested_replacement"`
}

type rustDiagnostic struct {
	Message, Level string
	Code           *struct{ Code string }
	Spans          []rustSpan
	Children       []rustDiagnostic
}

func runRust(ctx context.Context, root string) ([]Finding, []string, error) {
	if _, err := exec.LookPath("cargo"); err != nil {
		return nil, nil, errors.New("install Cargo and the Clippy component")
	}
	out, logs, err := capture(ctx, root, "cargo", "metadata", "--no-deps", "--format-version=1")
	if err != nil {
		return nil, nil, commandError("cargo metadata", err, logs)
	}
	var meta struct {
		WorkspaceRoot string `json:"workspace_root"`
	}
	if err = json.Unmarshal(out, &meta); err != nil || meta.WorkspaceRoot == "" {
		return nil, nil, errors.New("cargo metadata did not return a workspace root")
	}
	args := []string{"clippy", "--all-targets", "--message-format=json"}
	project, projectErr := os.Stat(root)
	workspace, workspaceErr := os.Stat(meta.WorkspaceRoot)
	if projectErr == nil && workspaceErr == nil && os.SameFile(project, workspace) {
		args = append(args, "--workspace")
	}
	args = append(args, "--", "--no-deps")
	out, logs, runErr := capture(ctx, root, "cargo", args...)
	findings, finished, success, err := cargoFindings(root, meta.WorkspaceRoot, out)
	if err != nil {
		return findings, nil, err
	}
	if runErr == nil && finished && success {
		return findings, nil, nil
	}
	if finished && !success && runErr != nil {
		for _, f := range findings {
			if f.Severity == "error" {
				return findings, []string{"Compilation stopped at a reported error. Rerun after correcting it to check the remaining targets."}, nil
			}
		}
	}
	if runErr != nil {
		return findings, nil, commandError("cargo clippy", runErr, logs)
	}
	return findings, nil, errors.New("cargo clippy did not report a successful build")
}

func cargoFindings(root, workspace string, out []byte) ([]Finding, bool, bool, error) {
	var findings []Finding
	finished, success := false, false
	seen := map[Finding]bool{}
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var event struct {
			Reason  string
			Success bool
			Message rustDiagnostic
		}
		if err := json.Unmarshal(line, &event); err != nil {
			return findings, false, false, fmt.Errorf("read Cargo diagnostic: %w", err)
		}
		if event.Reason == "build-finished" {
			finished, success = true, event.Success
		}
		d := event.Message
		if event.Reason != "compiler-message" || (d.Level != "warning" && d.Level != "error") {
			continue
		}
		// rustc also emits location-free totals such as "1 warning emitted".
		if d.Code == nil && len(d.Spans) == 0 && (strings.HasSuffix(d.Message, " emitted") || strings.HasPrefix(d.Message, "aborting due to ")) {
			continue
		}
		f := Finding{Check: "clippy", Rule: "rustc", Severity: d.Level, Message: d.Message}
		if d.Code != nil && d.Code.Code != "" {
			f.Rule = d.Code.Code
		}
		for _, s := range d.Spans {
			if !s.IsPrimary {
				continue
			}
			name := s.FileName
			if !filepath.IsAbs(name) {
				name = filepath.Join(workspace, name)
			}
			f.File = relativeFile(root, name)
			f.Line, f.Column = s.LineStart, s.ColumnStart
			var source []string
			for _, l := range s.Text {
				source = append(source, l.Text)
			}
			f.Source = strings.Join(source, "\n")
			break
		}
		var tips []string
		for _, child := range d.Children {
			if child.Level != "help" {
				continue
			}
			help := child.Message
			for _, span := range child.Spans {
				if span.Replacement == nil {
					continue
				}
				if *span.Replacement != "" {
					help += ": " + *span.Replacement
				}
			}
			tips = append(tips, help)
		}
		f.SuggestedFix = strings.Join(tips, "\n")
		if !seen[f] {
			findings = append(findings, f)
			seen[f] = true
		}
	}
	return findings, finished, success, nil
}
