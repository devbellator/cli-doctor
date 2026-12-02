package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/devbellator/cli-doctor/internal/doctor"
)

func TestDirectCommandRejectsAmbiguousProjectsAsJSON(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"client", "server"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	tty := terminal{unreadInput{}, &out, true}
	status := execute(context.Background(), "rust-doctor", []string{"clippy", "--dir", root, "--json"}, tty)
	var r doctor.Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if status != 2 || r.Status != "incomplete" || r.Doctor != "rust" || r.Check != "clippy" || r.Findings == nil || !strings.Contains(r.Error, "server") {
		t.Fatalf("exit %d: %+v", status, r)
	}
}

type unreadInput struct{}

func (unreadInput) Read([]byte) (int, error) { panic("a non-interactive command read stdin") }

func TestCatalogDoesNotPromptOrRunChecks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pom.xml"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tty := terminal{unreadInput{}, &out, true}
	if status := execute(context.Background(), "cli-doctor", []string{"--dir", root, "--no-interactive"}, tty); status != 0 || !strings.Contains(out.String(), "java —") || strings.Contains(out.String(), "\x1b") {
		t.Fatalf("plain catalog exit %d: %s", status, &out)
	}
	out.Reset()
	if status := execute(context.Background(), "cli-doctor", []string{"list", "--dir", root, "--json"}, tty); status != 0 {
		t.Fatalf("catalog exit %d: %s", status, &out)
	}
	var catalog struct {
		SchemaVersion int
		Doctors       []doctor.Entry
	}
	if err := json.Unmarshal(out.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.SchemaVersion != 1 || len(catalog.Doctors) != 3 || len(catalog.Doctors[0].Projects) != 1 {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}
	java := catalog.Doctors[0]
	if java.ID != "java" || !slices.Equal(java.Checks, []string{"source", "junit", "bugs", "smells", "architecture"}) {
		t.Fatalf("unexpected Java checks: %+v", java)
	}
}
