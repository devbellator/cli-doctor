package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTypeScriptDiscoveryPreservesWorkspaceAndLintOnlyProjects(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".git/HEAD", "eslint.config.cjs", "app/tsconfig.json", "app/src/typed.ts", "standalone/.eslintrc.json", "standalone/index.tsx", "js/eslint.config.js", "js/index.js", "node_modules/ignored/tsconfig.json"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	def := Definitions[1]
	e, err := DiscoverProjects(context.Background(), root, def)
	if err != nil || len(e.Projects) != 2 || e.Projects[0].Root != filepath.Join(root, "app") || e.Projects[1].Root != filepath.Join(root, "standalone") {
		t.Fatalf("projects %+v, error %v", e, err)
	}
}

func TestRustBuildEventsUseProjectRelativePrimarySpans(t *testing.T) {
	const diag = `{"reason":"compiler-message","message":{"level":"warning","message":"redundant comparison","code":{"code":"clippy::bool_comparison"},"spans":[{"is_primary":true,"file_name":"crates/example/src/lib.rs","line_start":2,"column_start":3,"text":[{"text":"  flag == true"}]}],"children":[{"level":"help","message":"simplify","spans":[{"suggested_replacement":"flag"}]}]}}`
	events := diag + "\n" + diag + "\n" + `{"reason":"build-finished","success":true}`
	root := t.TempDir()
	issues, finished, success, err := cargoFindings(filepath.Join(root, "crates", "example"), root, []byte(events))
	if err != nil || !finished || !success || len(issues) != 1 {
		t.Fatalf("%v %v %v %v", issues, finished, success, err)
	}
	f := issues[0]
	if f.File != "src/lib.rs" || f.Line != 2 || f.Column != 3 || f.Source != "  flag == true" || !strings.Contains(f.SuggestedFix, "flag") {
		t.Fatalf("unexpected finding %+v", f)
	}
	if _, _, _, err = cargoFindings(root, root, []byte("{broken")); err == nil {
		t.Fatal("accepted malformed Cargo JSON")
	}
}

func TestJUnitEngineSkipPreservesOtherFindings(t *testing.T) {
	root := t.TempDir()
	snapshot := `{"result":{"schemaVersion":1,"module":"sample:core","filesScanned":2,"junit4TestOnJupiter":{"status":"skipped","reason":"unknown engine"},"findings":[{"rule":"DiscardedAssertThat","file":"Test.java","message":"discarded","line":2,"column":3,"endLine":2,"endColumn":16}]},"sourceLines":{"Test.java":{"2":"  assertThat(2);"}}}`
	if err := os.WriteFile(filepath.Join(root, "core.json"), []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}
	issues, notes, err := readJUnitReports(root, root)
	if err == nil || len(notes) != 1 || len(issues) != 1 || issues[0].Source != "assertThat(2);" || issues[0].SuggestedFix == "" {
		t.Fatalf("findings %+v notes %v error %v", issues, notes, err)
	}
}

func TestJavacDiagnosticsRetainSourceAndDeduplicateMavenSummary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Main.java")
	if err := os.WriteFile(path, []byte("class Main {\n  int x = bad;\n}"), 0644); err != nil {
		t.Fatal(err)
	}
	msg := "[ERROR] " + path + ":[2,11] cannot find symbol\n"
	issues := compilerFindings(root, []byte(msg+msg))
	if len(issues) != 1 || issues[0].File != "Main.java" || issues[0].Line != 2 || issues[0].Source != "  int x = bad;" {
		t.Fatalf("unexpected diagnostics %+v", issues)
	}
}
