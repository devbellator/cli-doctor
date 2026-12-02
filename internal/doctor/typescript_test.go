package doctor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func typeScriptFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	modules := os.Getenv("CLI_DOCTOR_TEST_NODE_MODULES")
	if modules == "" {
		t.Skip("set CLI_DOCTOR_TEST_NODE_MODULES to installed TypeScript and ESLint dependencies")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is unavailable")
	}
	root := t.TempDir()
	if err := os.Symlink(modules, filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestTypeScriptTypesUsesProjectConfigWithoutEmitting(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true,"incremental":true},"include":["*.ts"]}`,
		"bad.ts":        "export const value: string = 42;\n",
	})
	findings, _, err := runTypeScript(context.Background(), root, "types")
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Rule != "TS2322" || findings[0].File != "bad.ts" || findings[0].Line != 1 || !strings.Contains(findings[0].Source, "42") {
		t.Fatalf("expected the actual type error with its location and source, got %#v", findings)
	}
	for _, name := range []string{"bad.js", "bad.d.ts", "tsconfig.tsbuildinfo"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("types check emitted %s", name)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "bad.ts"), []byte("export const value: string = 'ok';\n"), 0644); err != nil {
		t.Fatal(err)
	}
	findings, _, err = runTypeScript(context.Background(), root, "types")
	if err != nil || len(findings) != 0 {
		t.Fatalf("repaired fixture should be clean, got %#v, %v", findings, err)
	}
}

func TestTypeScriptLintReturnsActualFixWithoutEditing(t *testing.T) {
	source := "export const value = 42\n"
	root := typeScriptFixture(t, map[string]string{
		"eslint.config.cjs": `module.exports = [{files:["**/*.ts"],rules:{semi:["error","always"]}}]`,
		"bad.ts":            source,
	})
	findings, _, err := runTypeScript(context.Background(), root, "lint")
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Rule != "semi" || !strings.Contains(findings[0].SuggestedFix, `";"`) {
		t.Fatalf("expected ESLint's actual semicolon fix, got %#v", findings)
	}
	data, err := os.ReadFile(filepath.Join(root, "bad.ts"))
	if err != nil || string(data) != source {
		t.Fatalf("lint check changed the fixture: %q, %v", data, err)
	}
}

func TestTypeScriptSolutionReferencesCheckStandaloneProjects(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"tsconfig.json":        `{"files":[],"references":[{"path":"app"},{"path":"server"}]}`,
		"app/tsconfig.json":    `{"compilerOptions":{"strict":true},"include":["*.ts"]}`,
		"app/main.ts":          "export const value: string = 42;\n",
		"server/tsconfig.json": `{"compilerOptions":{"strict":true},"include":["*.ts"]}`,
		"server/main.ts":       "export const value: number = 'bad';\n",
	})
	findings, _, err := runTypeScript(context.Background(), root, "types")
	if err != nil || len(findings) != 2 {
		t.Fatalf("expected diagnostics in both referenced projects, got %#v, %v", findings, err)
	}
	if findings[0].File != "app/main.ts" || findings[1].File != "server/main.ts" {
		t.Fatalf("unexpected solution file paths: %#v", findings)
	}
}

func TestTypeScriptDefaultNotesMissingLintAndExplicitLintFails(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"tsconfig.json": `{"include":["*.ts"]}`,
		"good.ts":       "export const value = 42;\n",
	})
	findings, notes, err := runTypeScript(context.Background(), root, "default")
	if err != nil || len(findings) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "Lint check skipped") {
		t.Fatalf("unexpected default result: %#v, %#v, %v", findings, notes, err)
	}
	if _, _, err = runTypeScript(context.Background(), root, "lint"); err == nil {
		t.Fatal("explicit lint must fail when configuration is absent")
	}
}

func TestTypeScriptMissingDependencyCannotReportClean(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "tsconfig.json"), []byte(`{"include":["*.ts"]}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runTypeScript(context.Background(), root, "types"); err == nil {
		t.Fatal("missing TypeScript dependency must fail")
	}
}

func TestTypeScriptLintWithNoTypeScriptFilesCannotReportClean(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"eslint.config.cjs": `module.exports = [{files:["**/*.js"]}]`,
		"good.js":           "const value = 42;\n",
		"good.ts":           "export const value: string = 42;\n",
	})
	if _, _, err := runTypeScript(context.Background(), root, "lint"); err == nil || !strings.Contains(err.Error(), "zero TypeScript files") {
		t.Fatalf("expected an explicit incomplete lint error, got %v", err)
	}
}

func TestTypeScriptDefaultPreservesFindingsWhenLintCannotRun(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"tsconfig.json":     `{"include":["*.ts"]}`,
		"bad.ts":            "export const value: string = 42;\n",
		"eslint.config.cjs": `throw new Error("fixture configuration failed")`,
	})
	findings, _, err := runTypeScript(context.Background(), root, "default")
	if err == nil || !strings.Contains(err.Error(), "fixture configuration failed") || len(findings) != 1 || findings[0].Rule != "TS2322" {
		t.Fatalf("expected the type finding and lint failure together, got %#v, %v", findings, err)
	}
}

func TestTypeScriptDependentReferencesReturnIncomplete(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"tsconfig.json":            `{"include":["*.ts"],"references":[{"path":"dependency"}]}`,
		"good.ts":                  "export const value = 42;\n",
		"dependency/tsconfig.json": `{"compilerOptions":{"composite":true},"include":["*.ts"]}`,
		"dependency/main.ts":       "export const value = 42;\n",
	})
	if _, _, err := runTypeScript(context.Background(), root, "types"); err == nil || !strings.Contains(err.Error(), "referenced project outputs") {
		t.Fatalf("dependent projects must report the unsupported check explicitly, got %v", err)
	}
}

func TestTypeScriptLintOnlyProjectDoesNotRequireCompiler(t *testing.T) {
	modules := os.Getenv("CLI_DOCTOR_TEST_NODE_MODULES")
	if modules == "" {
		t.Skip("set CLI_DOCTOR_TEST_NODE_MODULES to installed ESLint dependencies")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(modules, "eslint"), filepath.Join(root, "node_modules", "eslint")); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"eslint.config.cjs": `module.exports = [{files:["**/*.ts"],rules:{semi:["error","always"]}}]`,
		"bad.ts":            "export const value = 42\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if missing := typeScriptRequirements(context.Background(), root); len(missing) != 0 {
		t.Fatalf("lint-only project should have all prerequisites: %#v", missing)
	}
	findings, notes, err := runTypeScript(context.Background(), root, "default")
	if err != nil || len(findings) != 1 || findings[0].Rule != "semi" || len(notes) != 1 || !strings.Contains(notes[0], "Types check skipped") {
		t.Fatalf("expected the configured lint check without a compiler dependency, got %#v, %#v, %v", findings, notes, err)
	}
}

func TestTypeScriptNestedProjectUsesWorkspaceLintConfig(t *testing.T) {
	for _, solution := range []bool{false, true} {
		t.Run(map[bool]string{false: "workspace", true: "solution"}[solution], func(t *testing.T) {
			files := map[string]string{
				".git/HEAD":                  "ref: refs/heads/main\n",
				"eslint.config.cjs":          `module.exports = [{files:["packages/**/*.ts"],rules:{semi:["error","always"]}}]`,
				"packages/app/tsconfig.json": `{"include":["*.ts"]}`,
				"packages/app/bad.ts":        "export const value = 42\n",
			}
			if solution {
				files["tsconfig.json"] = `{"files":[],"references":[{"path":"packages/app"}]}`
			}
			workspace := typeScriptFixture(t, files)
			root := filepath.Join(workspace, "packages", "app")
			if missing := typeScriptRequirements(context.Background(), root); len(missing) != 0 {
				t.Fatalf("nested project should inherit workspace prerequisites: %#v", missing)
			}
			findings, notes, err := runTypeScript(context.Background(), root, "default")
			if err != nil || len(notes) != 0 || len(findings) != 1 || findings[0].Rule != "semi" || findings[0].File != "bad.ts" {
				t.Fatalf("expected the inherited ESLint finding, got %#v, %#v, %v", findings, notes, err)
			}
		})
	}
}

func TestTypeScriptLintConfigDoesNotEscapeGitRoot(t *testing.T) {
	workspace := typeScriptFixture(t, map[string]string{
		"eslint.config.cjs": `module.exports = [{files:["**/*.ts"],rules:{semi:["error","always"]}}]`,
		"nested/.git/HEAD":  "ref: refs/heads/main\n",
		"nested/bad.ts":     "export const value = 42\n",
	})
	_, _, err := runTypeScript(context.Background(), filepath.Join(workspace, "nested"), "lint")
	if err == nil || !strings.Contains(err.Error(), "No ESLint configuration") {
		t.Fatalf("must not load configuration outside enclosing Git root: %v", err)
	}
}

func TestTypeScriptEmptySolutionCannotReportClean(t *testing.T) {
	for _, config := range []string{`{"files":[]}`, `{"files":[],"references":[{"path":"empty"}]}`} {
		root := typeScriptFixture(t, map[string]string{
			"tsconfig.json":       config,
			"empty/tsconfig.json": `{"files":[]}`,
		})
		if _, _, err := runTypeScript(context.Background(), root, "types"); err == nil || !strings.Contains(err.Error(), "zero source files") {
			t.Fatalf("empty project must return an incomplete scan: %v", err)
		}
	}
}

func TestTypeScriptLoggingConfigDoesNotCorruptDiagnostics(t *testing.T) {
	root := typeScriptFixture(t, map[string]string{
		"eslint.config.cjs": `console.log("configuration log"); process.stdout.write("raw configuration output\n"); module.exports = [{files:["**/*.ts"],rules:{semi:["error","always"]}}]`,
		"bad.ts":            "export const value = 42\n",
	})
	findings, _, err := runTypeScript(context.Background(), root, "lint")
	if err != nil || len(findings) != 1 || findings[0].Rule != "semi" {
		t.Fatalf("configuration logging must preserve diagnostics JSON: %#v, %v", findings, err)
	}
}
