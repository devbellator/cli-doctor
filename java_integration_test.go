package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/devbellator/cli-doctor/internal/doctor"
)

func TestJavaProductionCommands(t *testing.T) {
	if os.Getenv("CLI_DOCTOR_TEST_MAVEN") != "1" {
		t.Skip("set CLI_DOCTOR_TEST_MAVEN=1 to run the Maven integration")
	}
	root := t.TempDir()
	write := func(name, contents string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(exe, check string, exit int) doctor.Report {
		t.Helper()
		args := []string{"--json", "--dir", root}
		if exe == "cli-doctor" {
			args = append(args, "java")
		}
		if check != "" {
			args = append(args, check)
		}
		var out bytes.Buffer
		code := execute(t.Context(), exe, args, terminal{unreadInput{}, &out, true})
		var report doctor.Report
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatalf("%s %s: %v\n%s", exe, check, err, &out)
		}
		if code != exit || report.ExitCode() != exit || report.Check != check || report.SchemaVersion != 1 || report.Findings == nil {
			t.Fatalf("%s %s exit %d: %+v", exe, check, code, report)
		}
		return report
	}
	hasRules := func(report doctor.Report, expected ...string) {
		t.Helper()
		var actual []string
		for _, f := range report.Findings {
			actual = append(actual, f.Rule)
			if f.Rule != "javac" && (f.Module == "" || f.File == "" || f.Message == "" || f.SuggestedFix == "" || (f.Line > 0 && f.Source == "")) {
				t.Fatalf("missing evidence: %+v", f)
			}
			if filepath.IsAbs(f.File) || strings.HasPrefix(f.File, "../") || strings.Contains(f.File, "TestOnly") || strings.Contains(f.File, "Generated") || strings.Contains(f.File, "Excluded") {
				t.Fatalf("unexpected path: %s", f.File)
			}
			if report.Check != "" && f.Check != report.Check {
				t.Fatalf("unexpected check: %+v", f)
			}
		}
		slices.Sort(actual)
		slices.Sort(expected)
		if !slices.Equal(slices.Compact(actual), expected) {
			t.Fatalf("rules %v, want %v; %+v", actual, expected, report)
		}
	}

	const project = `<project xmlns="http://maven.apache.org/POM/4.0.0"><modelVersion>4.0.0</modelVersion>`
	const parent = `<parent><groupId>example</groupId><artifactId>parent</artifactId><version>1</version></parent>`
	write("pom.xml", project+`<groupId>example</groupId><artifactId>parent</artifactId><version>1</version>
<packaging>pom</packaging><modules><module>core</module><module>app</module><module>other-version</module></modules>
<properties><maven.compiler.release>17</maven.compiler.release><project.build.sourceEncoding>UTF-8</project.build.sourceEncoding></properties>
<build><plugins><plugin><artifactId>maven-compiler-plugin</artifactId><version>3.15.0</version></plugin></plugins></build></project>`)
	write("core/pom.xml", project+parent+`<artifactId>core</artifactId><dependencies>
<dependency><groupId>org.apache.commons</groupId><artifactId>commons-lang3</artifactId><version>3.20.0</version></dependency>
</dependencies><build><sourceDirectory>code</sourceDirectory>
<plugins><plugin><artifactId>maven-compiler-plugin</artifactId><configuration><excludes><exclude>**/Excluded.java</exclude></excludes></configuration></plugin></plugins></build></project>`)
	write("app/pom.xml", project+parent+`<artifactId>app</artifactId><dependencies>
<dependency><groupId>example</groupId><artifactId>core</artifactId><version>1</version></dependency></dependencies></project>`)
	write("other-version/pom.xml", project+parent+`<artifactId>core</artifactId><version>2</version></project>`)
	write("core/code/domain/AccountFailure.java", "package domain; public class AccountFailure extends RuntimeException {}")
	write("app/src/main/java/app/Application.java", `package app;
import org.apache.commons.lang3.exception.CloneFailedException;
public class Application {
    domain.Account account;
    void external() throws Throwable {
        try { throw new CloneFailedException("copy"); } catch (CloneFailedException ex) { throw ex.fillInStackTrace(); }
    }
    void sibling() throws Throwable {
        try { throw new domain.AccountFailure(); } catch (domain.AccountFailure ex) { throw ex.fillInStackTrace(); }
    }
}`)
	const accountFile = "core/code/domain/Account.java"
	const account = `package domain;
import static java.lang.Float.NaN;
public class Account {
    static final class Sentinel { static final double NaN = -1; }
    public void show() { web.View.draw(); }
    boolean active(String s) { return s != null || s.isEmpty(); }
    boolean missing(double n) { return n == Double.NaN; }
    boolean imported(float n) { return n != NaN; }
    boolean finite(double n) { return n == Sentinel.NaN; }
    int read() {
        try { return 1; } finally { return 2; }
    }
    void ignore() { try { read(); } catch (RuntimeException ex) {} }
    int wrap() {
        try { return read(); } catch (RuntimeException ex) { throw new IllegalStateException(); }
    }
    int complex(int n) {
        if (n > 1) { if (n > 2) { if (n > 3) { if (n > 4) { if (n > 5) { if (n > 6) { return 1; } } } } } }
        return 0;
    }
}`
	write(accountFile, account)
	write("core/code/domain/Excluded.java", "package domain; class Excluded { boolean check(double n) { return n == Double.NaN; } }")
	write("core/code/web/View.java", "package web; public class View { public static void draw() { new domain.Account(); } }")
	write("core/src/test/java/TestOnly.java", "class TestOnly { boolean check(double n) { return n == Double.NaN; } }")
	write("core/target/generated-sources/annotations/Generated.java", "class Generated { boolean check(double n) { return n == Double.NaN; } }")

	bugs := []string{"BrokenNullCheck", "ComparisonWithNaN", "ReturnFromFinallyBlock"}
	smells := []string{"EmptyCatchBlock", "PreserveStackTrace", "CognitiveComplexity"}
	bugReport := run("java-doctor", "bugs", 1)
	hasRules(bugReport, bugs...)
	var nanSources []string
	for _, f := range bugReport.Findings {
		if f.Rule == "ComparisonWithNaN" {
			nanSources = append(nanSources, f.Source)
		}
	}
	if len(nanSources) != 2 || !slices.ContainsFunc(nanSources, func(s string) bool { return strings.Contains(s, "n == Double.NaN") }) ||
		!slices.ContainsFunc(nanSources, func(s string) bool { return strings.Contains(s, "n != NaN") }) {
		t.Fatalf("unexpected NaN comparisons: %v", nanSources)
	}
	smellReport := run("cli-doctor", "smells", 1)
	hasRules(smellReport, smells...)
	for _, f := range smellReport.Findings {
		if f.File != accountFile {
			t.Fatalf("false positive in classpath control: %+v", f)
		}
		if f.Rule == "CognitiveComplexity" && (!strings.Contains(f.Message, "21") || !strings.Contains(f.Message, "15")) {
			t.Fatalf("missing complexity measurement or threshold: %+v", f)
		}
	}
	arch := run("java-doctor", "architecture", 1)
	hasRules(arch, "PackageCycle")
	if !strings.Contains(arch.Findings[0].Message, "domain.Account") || !strings.Contains(arch.Findings[0].Message, "web.View") {
		t.Fatalf("missing class edges: %+v", arch.Findings)
	}
	write(".cli-doctor.json", `{"java":{"architecture":{"forbiddenDependencies":[{"from":"..domain..","to":"..web.."}]}}}`)
	allRules := append(slices.Concat(bugs, smells), "PackageCycle", "ForbiddenDependency")
	hasRules(run("java-doctor", "", 1), allRules...)
	write(".cli-doctor.json", `{"java":{"architecture":{"forbiddenDependencies":true}}}`)
	partial := run("cli-doctor", "architecture", 2)
	hasRules(partial, "PackageCycle")
	if !strings.Contains(partial.Error, ".cli-doctor.json") {
		t.Fatalf("missing configuration error: %+v", partial)
	}
	write(".cli-doctor.json", "{}")
	write(accountFile, strings.Replace(account, "try { return 1; }", "try { return unknown; }", 1))
	partial = run("cli-doctor", "", 2)
	hasRules(partial, append(slices.Concat(bugs, smells), "javac")...)
	if !strings.Contains(partial.Error, "architecture") {
		t.Fatalf("missing reason for skipped architecture check: %+v", partial)
	}
	write(accountFile, "package domain; public class Account { boolean ok(double n) { return Double.isNaN(n); } }")
	hasRules(run("java-doctor", "", 0))
	if err := os.Remove(filepath.Join(root, "core/src/test/java/TestOnly.java")); err != nil {
		t.Fatal(err)
	}
	withoutTests := run("java-doctor", "", 0)
	hasRules(withoutTests)
	if !strings.Contains(strings.Join(withoutTests.Notes, " "), "no Java test sources") {
		t.Fatalf("missing note for production-only project: %+v", withoutTests)
	}
}
