package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLintDuplicatePipeline runs lint as a user does on a job that both the
// branch and the merge request pipeline run, and on the ways to fix it.
func TestLintDuplicatePipeline(t *testing.T) {
	fixture := func(name string) string {
		return filepath.Join("..", "..", "testdata", "rules", "duplicate-pipeline", name+".gitlab-ci.yml")
	}
	tests := []struct {
		name     string
		args     []string
		code     int
		findings int
	}{
		{"no flag", []string{fixture("both")}, exitOK, 1},
		{"fails on warnings when asked", []string{"--fail-on", "warning", fixture("both")}, exitFindings, 1},
		{"setting off", []string{"--skip-branch-pipelines-for-mrs", "false", fixture("both")}, exitOK, 1},
		{"setting on", []string{"--skip-branch-pipelines-for-mrs", "true", fixture("both")}, exitOK, 0},
		{"suggested block", []string{fixture("suggested-block")}, exitOK, 0},
		{"open merge requests variant", []string{fixture("open-merge-requests")}, exitOK, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pipewise(t, "", append([]string{"lint"}, tt.args...)...)
			if r.code != tt.code {
				t.Errorf("exit %d, want %d; stderr %q", r.code, tt.code, r.stderr)
			}
			if got := strings.Count(r.stdout, "duplicate-pipeline\n"); got != tt.findings {
				t.Errorf("%d duplicate-pipeline findings, want %d:\n%s", got, tt.findings, r.stdout)
			}
			if tt.findings > 0 && !strings.Contains(r.stdout, "both.gitlab-ci.yml:2: warning duplicate-pipeline\n") {
				t.Errorf("no warning at line 2:\n%s", r.stdout)
			}
		})
	}
}

// TestExplainKeepsThreeEvents: the push to a branch with an open merge
// request that duplicate-pipeline looks at is not shown.
func TestExplainKeepsThreeEvents(t *testing.T) {
	file := filepath.Join("..", "..", "testdata", "rules", "duplicate-pipeline", "both.gitlab-ci.yml")
	r := pipewise(t, "", "explain", "test", file)
	if r.code != exitOK {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	var got []string
	for line := range strings.SplitSeq(r.stdout, "\n") {
		// "event  verdict  reason"; the lines of a wrapped reason are indented.
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "Job ") {
			continue
		}
		f := strings.Fields(line)
		for i, w := range f {
			if w == "runs" || w == "skipped" || w == "manual" || w == "maybe" {
				got = append(got, strings.Join(f[:i+1], " "))
				break
			}
		}
	}
	if want := "merge request runs, default branch skipped, tag skipped"; strings.Join(got, ", ") != want {
		t.Errorf("events = %q, want %s\n%s", got, want, r.stdout)
	}
}
