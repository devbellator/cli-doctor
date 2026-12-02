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

//go:embed junit/*.jar junit/scanner.pom javachecks/*.jar javachecks/pom.xml
var javaAssets embed.FS

const junitJar = "junit-doctor-maven-plugin-0.3.0.jar"
const junitGoal = "dev.junitdoctor:junit-doctor-maven-plugin:0.3.0:scan"

var errNoJUnitSources = errors.New("JUnit Doctor found no Java test sources to check")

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

type mavenRun func(...string) ([]byte, error)

func runJava(ctx context.Context, root, check string) ([]Finding, []string, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, nil, err
	}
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
	scratch, err := os.MkdirTemp("", "cli-doctor-java-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(scratch)
	if check == "junit" {
		return scanJUnit(run, root, scratch)
	}

	var findings []Finding
	var notes []string
	var problems []error
	productionFiles := 0
	if err := preparePlugin(run, scratch, "javachecks", productionJar, "pom.xml"); err != nil {
		problems = append(problems, err)
	} else {
		var scanErr error
		findings, productionFiles, scanErr = scanProduction(ctx, run, root, scratch, check)
		if scanErr != nil {
			problems = append(problems, scanErr)
			var buildErr *architectureBuildError
			if check == "" && errors.As(scanErr, &buildErr) {
				return findings, []string{"JUnit scan skipped because the production build did not complete."}, scanErr
			}
		} else if productionFiles == 0 && check != "" {
			problems = append(problems, errNoProduction)
		}
	}
	if check == "" && ctx.Err() == nil {
		issues, info, err := scanJUnit(run, root, scratch)
		findings = append(findings, issues...)
		notes = append(notes, info...)
		if errors.Is(err, errNoJUnitSources) && productionFiles > 0 {
			notes = append(notes, "JUnit scan found no Java test sources.")
		} else if err != nil {
			problems = append(problems, err)
		}
	}
	return findings, notes, errors.Join(append(problems, ctx.Err())...)
}

func preparePlugin(run mavenRun, scratch, pluginDir, jar, pom string) error {
	dir := filepath.Join(scratch, pluginDir)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for _, name := range []string{jar, pom} {
		data, err := javaAssets.ReadFile(pluginDir + "/" + name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	log, err := run("-N", "org.apache.maven.plugins:maven-install-plugin:3.1.4:install-file",
		"-Dfile="+filepath.Join(dir, jar), "-DpomFile="+filepath.Join(dir, pom))
	if err != nil {
		return commandError("prepare "+jar, err, log)
	}
	return nil
}

func scanJUnit(run mavenRun, root, scratch string) ([]Finding, []string, error) {
	if err := preparePlugin(run, scratch, "junit", junitJar, "scanner.pom"); err != nil {
		return nil, nil, err
	}
	reports := filepath.Join(scratch, "junit-reports")
	if err := os.Mkdir(reports, 0700); err != nil {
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
		return findings, notes, errNoJUnitSources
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
