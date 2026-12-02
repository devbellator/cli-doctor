package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const productionJar = "java-checks-maven-plugin-0.1.0.jar"
const productionPlugin = "dev.clidoctor:java-checks-maven-plugin:0.1.0"

var errNoProduction = errors.New("no production Java sources found in the selected Maven project")

type architectureBuildError struct{ error }

var compilerGoalFailure = regexp.MustCompile(`(?m)^\[ERROR\] Failed to execute goal (?:\S+:)?(?:maven-compiler-plugin|compiler):[^:\s]+:compile\b`)

func scanProduction(ctx context.Context, run mavenRun, root, scratch, check string) ([]Finding, int, error) {
	reports := filepath.Join(scratch, "production")
	if err := os.Mkdir(reports, 0700); err != nil {
		return nil, 0, err
	}
	var stages []string
	if check != "architecture" {
		stages = append(stages, "analyze")
	}
	withArchitecture := check == "" || check == "architecture"
	if withArchitecture {
		stages = append(stages, "architecture")
	}
	selected := check
	if selected == "" {
		selected = "all"
	}
	scan := func(phase string, stages ...string) ([]byte, error) {
		goals := []string{"-fae", "-DcliDoctor.root=" + root, "-DcliDoctor.reports=" + reports, "-DcliDoctor.check=" + selected, phase}
		for _, stage := range stages {
			goals = append(goals, productionPlugin+":"+stage)
		}
		return run(goals...)
	}
	log, runErr := scan("compile", stages...)
	var compilerIssues []Finding
	var problems []error
	if runErr != nil && ctx.Err() == nil {
		compilerIssues = compilerFindings(root, log)
		compileFailed := len(compilerIssues) > 0 || compilerGoalFailure.Match(ansiColor.ReplaceAll(log, nil))
		if compileFailed && check != "architecture" {
			// A broken module can still provide source findings. Rescanned modules replace their own reports.
			recoveryLog, recoveryErr := scan("generate-sources", "analyze")
			if recoveryErr != nil {
				problems = append(problems, commandError("recover Java source analysis", recoveryErr, recoveryLog))
			} else if !withArchitecture {
				runErr = nil
			}
		}
		if runErr != nil {
			err := commandError("Maven did not complete Java "+strings.Join(stages, " and "), runErr, log)
			if compileFailed && withArchitecture {
				err = &architectureBuildError{err}
			}
			problems = append(problems, err)
		}
	}
	findings, count, reportErr := readProductionReports(root, reports, stages, runErr == nil)
	if withArchitecture {
		findings = append(findings, compilerIssues...)
	}
	return findings, count, errors.Join(append(problems, reportErr, ctx.Err())...)
}

func readProductionReports(root, directory string, stages []string, requireReports bool) ([]Finding, int, error) {
	files, err := os.ReadDir(directory)
	if err != nil {
		return nil, 0, err
	}
	var findings []Finding
	var problems []string
	counts := map[string]int{}
	for _, file := range files {
		var report struct {
			SchemaVersion int
			Stage, Module string
			FilesScanned  int
			Findings      []Finding
			Error         string
		}
		data, err := os.ReadFile(filepath.Join(directory, file.Name()))
		if err == nil {
			err = json.Unmarshal(data, &report)
		}
		if err != nil || report.SchemaVersion != 1 || !slices.Contains(stages, report.Stage) || report.Module == "" || report.Findings == nil {
			problems = append(problems, "invalid Java production report "+file.Name())
			continue
		}
		counts[report.Stage] += report.FilesScanned
		for _, finding := range report.Findings {
			finding.File = relativeFile(root, finding.File)
			findings = append(findings, finding)
		}
		if report.Error != "" {
			problems = append(problems, fmt.Sprintf("%s (%s): %s", report.Stage, report.Module, report.Error))
		}
	}
	count := max(counts["analyze"], counts["architecture"])
	if requireReports {
		for _, stage := range stages {
			if _, ok := counts[stage]; !ok {
				problems = append(problems, "Maven produced no Java "+stage+" reports")
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return findings, count, errors.New(strings.Join(problems, "\n"))
	}
	return findings, count, nil
}
