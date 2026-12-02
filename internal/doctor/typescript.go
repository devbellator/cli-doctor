package doctor

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

//go:embed typescript.cjs
var typeScriptScript string

func runTypeScript(ctx context.Context, root, check string) ([]Finding, []string, error) {
	if check == "" || check == "all" {
		check = "default"
	}
	if check != "default" && check != "types" && check != "lint" {
		return nil, nil, fmt.Errorf("unknown TypeScript check %q", check)
	}
	stdout, stderr, err := capture(ctx, root, "node", "-e", typeScriptScript, root, check)
	var result struct {
		Findings []Finding `json:"findings"`
		Notes    []string  `json:"notes"`
		Error    string    `json:"error"`
	}
	if decodeErr := json.Unmarshal(stdout, &result); decodeErr != nil {
		return nil, nil, fmt.Errorf("TypeScript doctor could not read diagnostics: %v %s %s", err, strings.TrimSpace(string(stderr)), decodeErr)
	}
	if result.Error != "" {
		return result.Findings, result.Notes, fmt.Errorf("%s", result.Error)
	}
	if err != nil {
		return result.Findings, result.Notes, fmt.Errorf("TypeScript doctor: %w %s", err, strings.TrimSpace(string(stderr)))
	}
	return result.Findings, result.Notes, nil
}

func typeScriptRequirements(parent context.Context, root string) []string {
	if _, err := exec.LookPath("node"); err != nil {
		return []string{"Install Node.js and the project's dependencies"}
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	stdout, stderr, err := capture(ctx, root, "node", "-e", typeScriptScript, root, "requirements")
	var result struct {
		Requirements []string `json:"requirements"`
	}
	if err != nil || json.Unmarshal(stdout, &result) != nil {
		return []string{"Could not inspect TypeScript prerequisites: " + strings.TrimSpace(string(stderr))}
	}
	return result.Requirements
}
