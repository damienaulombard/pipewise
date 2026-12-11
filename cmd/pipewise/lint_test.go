package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLintGolden checks that `pipewise lint` prints the reports of
// testdata/report, which the public package gives too: the CLI and the
// library cannot drift apart.
func TestLintGolden(t *testing.T) {
	report, err := filepath.Abs(filepath.Join("..", "..", "testdata", "report"))
	if err != nil {
		t.Fatal(err)
	}
	actionsRepo, err := filepath.Abs(filepath.Join("..", "..", "testdata", "actions"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// fixture is copied to .gitlab-ci.yml in a temporary directory;
		// empty for the GitHub Actions fixture repository.
		fixture string
		file    string
		flags   []string
		golden  string
	}{
		{"all rules, json", "all-rules.gitlab-ci.yml", ".gitlab-ci.yml", []string{"--format", "json", "--skip-branch-pipelines-for-mrs", "false"}, "all-rules.json"},
		{"all rules, text", "all-rules.gitlab-ci.yml", ".gitlab-ci.yml", []string{"--skip-branch-pipelines-for-mrs", "false"}, "all-rules.txt"},
		{"clean, json", "clean.gitlab-ci.yml", ".gitlab-ci.yml", []string{"--format", "json", "--skip-branch-pipelines-for-mrs", "false"}, "clean.json"},
		{"clean, text", "clean.gitlab-ci.yml", ".gitlab-ci.yml", []string{"--skip-branch-pipelines-for-mrs", "false"}, "clean.txt"},
		{"workflow, json", "", ".github/workflows/report.yml", []string{"--format", "json"}, "workflow.json"},
		{"workflow, text", "", ".github/workflows/report.yml", nil, "workflow.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.fixture == "" {
				t.Chdir(actionsRepo)
			} else {
				data, err := os.ReadFile(filepath.Join(report, tt.fixture))
				if err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, tt.file), data, 0o644); err != nil {
					t.Fatal(err)
				}
				t.Chdir(dir)
			}
			args := append(append([]string{"lint", "--fail-on", "none"}, tt.flags...), tt.file)
			r := pipewise(t, "", args...)
			if r.code != exitOK || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
			}
			want, err := os.ReadFile(filepath.Join(report, tt.golden))
			if err != nil {
				t.Fatal(err)
			}
			if r.stdout != string(want) {
				t.Errorf("output differs from testdata/report/%s:\n--- got\n%s\n--- want\n%s", tt.golden, r.stdout, want)
			}
		})
	}
}
