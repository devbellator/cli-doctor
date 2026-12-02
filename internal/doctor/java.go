package doctor

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

//go:embed junit/*.jar junit/scanner.pom
var junitAssets embed.FS

const junitJar = "junit-doctor-maven-plugin-0.3.0.jar"
const junitGoal = "dev.junitdoctor:junit-doctor-maven-plugin:0.3.0:scan"

func mavenCommand(root string) (string, error) {
	for dir := root; ; dir = filepath.Dir(dir) {
		wrapper := filepath.Join(dir, "mvnw")
		if fileExists(wrapper) {
			return wrapper, nil
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			break
		}
	}
	return exec.LookPath("mvn")
}

func runJava(ctx context.Context, root, check string) ([]Finding, []string, error) {
	maven, err := mavenCommand(root)
	if err != nil {
		return nil, nil, errors.New("install Maven 3.9.9+ or use a project with an executable mvnw")
	}
	run := func(goals ...string) ([]byte, error) {
		out, logs, err := capture(ctx, root, maven, append([]string{"-B", "-q", "-Dstyle.color=never"}, goals...)...)
		return append(append(out, '\n'), logs...), err
	}
	if check == "source" {
		log, err := run("compile")
		if err == nil {
			return nil, nil, nil
		}
		if issues := compilerFindings(root, log); len(issues) > 0 {
			return issues, nil, nil
		}
		return nil, nil, commandError("Maven compile", err, log)
	}
	scratch, err := os.MkdirTemp("", "cli-doctor-junit-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(scratch)
	for _, name := range []string{junitJar, "scanner.pom"} {
		data, err := junitAssets.ReadFile("junit/" + name)
		if err != nil {
			return nil, nil, err
		}
		if err = os.WriteFile(filepath.Join(scratch, name), data, 0600); err != nil {
			return nil, nil, err
		}
	}
	log, err := run("-N", "org.apache.maven.plugins:maven-install-plugin:3.1.4:install-file", "-Dfile="+filepath.Join(scratch, junitJar), "-DpomFile="+filepath.Join(scratch, "scanner.pom"))
	if err != nil {
		return nil, nil, commandError("prepare JUnit Doctor", err, log)
	}
	reports := filepath.Join(scratch, "reports")
	if err = os.Mkdir(reports, 0700); err != nil {
		return nil, nil, err
	}
	log, scanErr := run("test-compile", junitGoal, "-DjunitDoctor.consoleDirectory="+reports, "-DjunitDoctor.previewSource=true")
	findings, notes, reportErr := readJUnitReports(root, reports)
	if scanErr != nil {
		findings = append(findings, compilerFindings(root, log)...)
		return findings, notes, commandError("Maven did not complete the JUnit scan", scanErr, log)
	}
	return findings, notes, reportErr
}

var javacLocation = regexp.MustCompile(`(?m)^\[ERROR\]\s+(.+?\.java):\[(\d+),(\d+)\]\s*([^\r\n]+)`)
var ansiColor = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func compilerFindings(root string, log []byte) []Finding {
	seen := map[string]bool{}
	var findings []Finding
	for _, m := range javacLocation.FindAllStringSubmatch(ansiColor.ReplaceAllString(string(log), ""), -1) {
		if seen[m[0]] {
			continue
		}
		seen[m[0]] = true
		line, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		f := Finding{Check: "source", Rule: "javac", Severity: "error", File: relativeFile(root, m[1]), Line: line, Column: col, Message: strings.TrimSpace(m[4])}
		path := m[1]
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if data, err := os.ReadFile(path); err == nil {
			lines := strings.Split(string(data), "\n")
			if line > 0 && line <= len(lines) {
				f.Source = strings.TrimSuffix(lines[line-1], "\r")
			}
		}
		findings = append(findings, f)
	}
	return findings
}

type junitSite struct {
	Rule, File, Message              string
	Line, Column, EndLine, EndColumn int
}
type junitSnapshot struct {
	ReportPath string
	Result     struct {
		SchemaVersion, FilesScanned int
		Module                      string
		Findings                    []junitSite
		Junit4TestOnJupiter         struct{ Status, Reason string }
	}
	SourceLines map[string]map[int]string
}

func readJUnitReports(root, directory string) ([]Finding, []string, error) {
	files, err := os.ReadDir(directory)
	if err != nil {
		return nil, nil, err
	}
	var findings []Finding
	var notes []string
	scanned := 0
	incomplete := false
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(directory, file.Name()))
		if err != nil {
			return findings, notes, err
		}
		var snapshot junitSnapshot
		if err = json.Unmarshal(data, &snapshot); err != nil {
			return findings, notes, err
		}
		r := snapshot.Result
		if r.SchemaVersion != 1 || r.Module == "" || r.Findings == nil {
			return findings, notes, fmt.Errorf("unrecognized JUnit Doctor report in %s", file.Name())
		}
		scanned += r.FilesScanned
		if r.Junit4TestOnJupiter.Status == "skipped" && r.FilesScanned > 0 {
			notes = append(notes, r.Module+" skipped JUnit4TestOnJupiter: "+r.Junit4TestOnJupiter.Reason)
			incomplete = true
		}
		for _, s := range r.Findings {
			file := junitFile(root, snapshot.ReportPath, s.File)
			f := Finding{Check: "junit", Rule: s.Rule, Severity: "error", Module: r.Module, File: file, Line: s.Line, Column: s.Column, Source: junitExcerpt(s, snapshot.SourceLines[s.File]), Message: s.Message}
			switch s.Rule {
			case "SimplifiableTestAssertion":
				f.Severity = "warning"
				if target, ok := strings.CutPrefix(s.Message, "Assertion may be simplified using "); ok {
					f.SuggestedFix = "Use " + target + " and preserve the original operands and failure message."
				}
			case "DiscardedAssertThat":
				f.SuggestedFix = "Chain an AssertJ check for the expected behavior."
			case "MissingExceptionExpectation":
				f.SuggestedFix = "Use assertThrows for the operation and check the returned exception."
			case "JUnit4TestOnJupiter":
				f.SuggestedFix = "Migrate the test to Jupiter or enable the Vintage engine if JUnit 4 is intentional."
			case "JUnitJupiterTestNoPrivateModifier":
				f.SuggestedFix = "Remove private from the test declaration."
			}
			findings = append(findings, f)
		}
	}
	if len(files) == 0 {
		return findings, notes, errors.New("Maven produced no JUnit Doctor reports")
	}
	if scanned == 0 {
		return findings, notes, errors.New("JUnit Doctor found no Java test sources to check")
	}
	if incomplete {
		return findings, notes, errors.New("JUnit engine selection was unresolved for one or more modules")
	}
	return findings, notes, nil
}

func junitFile(root, report, file string) string {
	for dir := filepath.Dir(report); ; dir = filepath.Dir(dir) {
		if fileExists(filepath.Join(dir, "pom.xml")) && fileExists(filepath.Join(dir, file)) {
			return relativeFile(root, filepath.Join(dir, file))
		}
		if dir == root || dir == filepath.Dir(dir) {
			break
		}
	}
	return filepath.ToSlash(file)
}

func junitExcerpt(site junitSite, lines map[int]string) string {
	if site.Line < 1 || site.EndLine < site.Line || len(lines) == 0 {
		return ""
	}
	start := site.Line
	if site.Rule == "JUnitJupiterTestNoPrivateModifier" {
		for n := site.Line - 1; n >= site.Line-2; n-- {
			if strings.Contains(lines[n], "private") {
				start = n
				break
			}
		}
	}
	var excerpt []string
	for n := start; n <= site.EndLine; n++ {
		line, ok := lines[n]
		if !ok {
			return ""
		}
		if site.Rule != "JUnitJupiterTestNoPrivateModifier" {
			u := utf16.Encode([]rune(line))
			lo, hi := 0, len(u)
			if n == site.Line {
				lo = site.Column - 1
			}
			if n == site.EndLine {
				hi = site.EndColumn - 1
				if hi >= 0 && hi < len(u) && u[hi] == ';' {
					hi++
				}
			}
			if lo < 0 || hi < lo || hi > len(u) {
				return strings.TrimSpace(lines[site.Line])
			}
			line = string(utf16.Decode(u[lo:hi]))
		}
		excerpt = append(excerpt, line)
	}
	return strings.Join(excerpt, "\n")
}
