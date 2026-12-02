package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

var eslintConfigs = []string{
	"eslint.config.js", "eslint.config.cjs", "eslint.config.mjs", "eslint.config.ts", "eslint.config.cts", "eslint.config.mts",
	".eslintrc", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.json", ".eslintrc.yaml", ".eslintrc.yml",
}

func isLintConfig(path string) bool {
	name := filepath.Base(path)
	if name == "package.json" {
		var pkg struct{ ESLintConfig map[string]any }
		b, err := os.ReadFile(path)
		return err == nil && json.Unmarshal(b, &pkg) == nil && pkg.ESLintConfig != nil
	}
	for _, config := range eslintConfigs {
		if name == config {
			return true
		}
	}
	return false
}

func hasLintConfig(dir string) bool {
	for _, config := range eslintConfigs {
		if fileExists(filepath.Join(dir, config)) {
			return true
		}
	}
	return isLintConfig(filepath.Join(dir, "package.json"))
}

func Discover(ctx context.Context, start string, def Definition) (Entry, error) {
	entry, err := DiscoverProjects(ctx, start, def)
	if err != nil {
		return entry, err
	}
	for i, project := range entry.Projects {
		if err := ctx.Err(); err != nil {
			return entry, err
		}
		entry.Projects[i].Missing = prerequisites(ctx, def.ID, project.Root)
	}
	return entry, ctx.Err()
}

func prerequisites(ctx context.Context, id, root string) []string {
	missing := []string{}
	switch id {
	case "java":
		if _, err := mavenCommand(root); err != nil {
			missing = append(missing, "Maven or a Maven wrapper")
		}
		if _, err := exec.LookPath("java"); err != nil && !fileExists(filepath.Join(os.Getenv("JAVA_HOME"), "bin", "java")) {
			missing = append(missing, "JDK 17+")
		}
	case "rust":
		if _, err := exec.LookPath("cargo"); err != nil {
			missing = append(missing, "Cargo")
		}
		if _, err := exec.LookPath("cargo-clippy"); err != nil {
			missing = append(missing, "Clippy (rustup component add clippy)")
		}
	case "typescript":
		missing = append(missing, typeScriptRequirements(ctx, root)...)
	}
	return missing
}

func DiscoverProjects(ctx context.Context, start string, def Definition) (Entry, error) {
	entry := Entry{Definition: def, Projects: []Project{}}
	root, err := filepath.Abs(start)
	if err != nil {
		return entry, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return entry, err
	}
	if !info.IsDir() {
		return entry, fmt.Errorf("%s is not a directory", root)
	}
	add := func(path string) {
		entry.Projects = append(entry.Projects, Project{Root: path, Missing: []string{}})
	}
	typescript := def.ID == "typescript"
	ancestorConfig := ""
	for dir := root; ; dir = filepath.Dir(dir) {
		if fileExists(filepath.Join(dir, def.Manifest)) {
			add(dir)
			return entry, nil
		}
		if typescript && ancestorConfig == "" && hasLintConfig(dir) {
			ancestorConfig = dir
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			break
		}
	}
	home, _ := os.UserHomeDir()
	if root == filepath.Dir(root) || root == home {
		return entry, nil
	}
	var lintRoots []string
	sources, projects := map[string]bool{}, map[string]bool{}
	markAncestors := func(marked map[string]bool, dir string) {
		for ; !marked[dir]; dir = filepath.Dir(dir) {
			marked[dir] = true
			if dir == root || filepath.Dir(dir) == dir {
				break
			}
		}
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if !d.IsDir() {
			if typescript {
				dir := filepath.Dir(path)
				if isLintConfig(path) {
					lintRoots = append(lintRoots, dir)
				} else {
					switch filepath.Ext(path) {
					case ".ts", ".tsx", ".mts", ".cts":
						markAncestors(sources, dir)
					}
				}
			}
			return nil
		}
		if path == root {
			return nil
		}
		name := d.Name()
		switch name {
		case "node_modules", "target", "dist", "build", "vendor", "coverage", "out", "venv":
			return filepath.SkipDir
		}
		if strings.HasPrefix(name, ".") {
			return filepath.SkipDir
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return filepath.SkipDir
		}
		if fileExists(filepath.Join(path, def.Manifest)) {
			add(path)
			if typescript {
				markAncestors(projects, path)
			}
			return filepath.SkipDir
		}
		return nil
	})
	for _, dir := range lintRoots {
		if sources[dir] && !projects[dir] {
			add(dir)
			projects[dir] = true
		}
	}
	if len(entry.Projects) == 0 && ancestorConfig != "" && sources[root] {
		add(ancestorConfig)
	}
	sort.Slice(entry.Projects, func(i, j int) bool { return entry.Projects[i].Root < entry.Projects[j].Root })
	return entry, err
}
