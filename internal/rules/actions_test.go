package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/eval"
)

// analyzeWorkflowFixture analyses a workflow of the fixture repository.
func analyzeWorkflowFixture(t *testing.T, name, defaultBranch string) *Outcome {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", "actions")
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return AnalyzeWorkflow(data, actions.DirReader(root), eval.Options{DefaultBranch: defaultBranch})
}

func TestAnalyzeWorkflow(t *testing.T) {
	const redundant = "redundant-job"
	const reusable = ".github/workflows/reusable.yml"
	tests := []struct {
		name string
		file string
		// want lists the findings as rule, severity, job, file and line.
		want []Finding
		// jobs is the number of jobs with verdicts.
		jobs int
	}{
		{"runs on two events", "two-events.yml", []Finding{
			{Rule: redundant, Severity: Error, Job: "test", Line: 7},
		}, 1},
		{"runs on a single event", "single-event.yml", nil, 1},
		{"maybe on an event", "maybe.yml", nil, 1},
		{"maybe through filters and needs", "simple.yml", nil, 2},
		{"needs", "needs.yml", []Finding{
			{Rule: redundant, Severity: Error, Job: "after-always", Line: 20},
			{Rule: redundant, Severity: Error, Job: "after-check-always", Line: 42},
		}, 10},
		{"local reusable workflow", "caller.yml", []Finding{
			{Rule: redundant, Severity: Error, Job: "build/compile", File: reusable, Line: 4},
			{Rule: redundant, Severity: Error, Job: "deploy/compile", File: reusable, Line: 4},
		}, 2},
		{"remote reusable workflow", "remote.yml", []Finding{
			{Rule: actions.KindUnresolvedWorkflow, Severity: Warning, Job: "shared", Line: 5},
			{Rule: redundant, Severity: Error, Job: "local", Line: 6},
		}, 1},
		{"invalid workflow", "invalid.yml", []Finding{
			{Rule: config.KindParseError, Severity: Error, Job: "no-runner", Line: 4},
			{Rule: redundant, Severity: Error, Job: "no-runner", Line: 4},
			{Rule: redundant, Severity: Error, Job: "bad-step", Line: 7},
			{Rule: config.KindParseError, Severity: Error, Job: "bad-step", Line: 10},
			{Rule: redundant, Severity: Error, Job: "good", Line: 11},
			{Rule: config.KindParseError, Severity: Error, Job: "good", Line: 12},
		}, 3},
		// Findings in the analysed workflow come first, then those in the
		// workflows it calls.
		{"invalid if", "invalid-if.yml", []Finding{
			{Rule: config.KindParseError, Severity: Error, Job: "broken", Line: 7},
			{Rule: config.KindParseError, Severity: Error, Job: "call/called", File: ".github/workflows/invalid-if-called.yml", Line: 5},
		}, 2},
		// GitLab's rules give GitLab advice: only redundant-job runs on
		// GitHub Actions jobs.
		{"end-to-end job on every event", "e2e.yml", []Finding{
			{Rule: redundant, Severity: Error, Job: "e2e", Line: 4},
		}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := analyzeWorkflowFixture(t, tt.file, "main")
			var got []Finding
			for _, f := range o.Findings {
				if f.Message == "" || f.Explanation == "" {
					t.Errorf("%s: message or explanation missing: %+v", f.Rule, f)
				}
				if f.Rule == config.KindParseError && !strings.HasPrefix(f.Explanation, "GitHub would reject") {
					t.Errorf("parse error explained for GitLab: %q", f.Explanation)
				}
				got = append(got, Finding{Rule: f.Rule, Severity: f.Severity, Job: f.Job, File: f.File, Line: f.Line})
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("findings:\n%+v\nwant\n%+v", got, tt.want)
			}
			if len(o.ActionsJobs) != tt.jobs || len(o.Jobs) != 0 {
				t.Errorf("jobs = %d GitHub Actions, %d GitLab; want %d and 0", len(o.ActionsJobs), len(o.Jobs), tt.jobs)
			}
		})
	}
}

// TestRedundantActionsJob checks that a GitHub Actions job gets a message
// and a fix written for GitHub Actions.
func TestRedundantActionsJob(t *testing.T) {
	tests := []struct {
		file, job, defaultBranch string
		message, fix             string
	}{
		{"e2e.yml", "e2e", "main",
			`Job "e2e" runs 3 times for the same commit: on the pull request, on the push to the default branch and on the tag.`,
			"e2e:\n  if: github.event_name == 'pull_request'\n"},
		{"remote.yml", "local", "trunk",
			`Job "local" runs 2 times for the same commit: on the push to the default branch and on the tag.`,
			"local:\n  if: github.ref == 'refs/heads/trunk'\n"},
		// The fix names the job by its id in the file it is written in, and
		// says how to keep an if: it already has.
		{"needs.yml", "after-always", "main",
			`Job "after-always" runs 3 times for the same commit: on the pull request, on the push to the default branch and on the tag.`,
			"after-always:\n  # replaces the current if:; keep its condition with &&\n  if: github.event_name == 'pull_request'\n"},
		{"caller.yml", "build/compile", "main",
			`Job "build/compile" runs 3 times for the same commit: on the pull request, on the push to the default branch and on the tag.`,
			"compile:\n  if: github.event_name == 'pull_request'\n"},
	}
	for _, tt := range tests {
		t.Run(tt.job, func(t *testing.T) {
			o := analyzeWorkflowFixture(t, tt.file, tt.defaultBranch)
			for _, f := range o.Findings {
				if f.Job != tt.job || f.Rule != "redundant-job" {
					continue
				}
				if f.Message != tt.message || f.Suggestion != tt.fix {
					t.Errorf("message %q\nfix %q\nwant %q\nand %q", f.Message, f.Suggestion, tt.message, tt.fix)
				}
				for _, gitlab := range []string{"merge request", "GitLab", "pipeline", "rules:", "$CI_"} {
					if strings.Contains(f.Explanation, gitlab) {
						t.Errorf("explanation uses %q: %s", gitlab, f.Explanation)
					}
				}
				return
			}
			t.Fatalf("no redundant-job finding for %s: %+v", tt.job, o.Findings)
		})
	}
}

func TestAnalyzeWorkflowNeverPanics(t *testing.T) {
	for _, data := range workflowSeeds {
		o := AnalyzeWorkflow([]byte(data), nil, eval.Options{DefaultBranch: "main"})
		if len(o.Findings) == 0 {
			t.Errorf("%q: no finding, want a parse error", data)
		}
	}
}

// TestAnalyzeWorkflowJobLimit checks that the calls past the limit of jobs
// evaluated are reported as unresolved-workflow, and the rest analysed.
func TestAnalyzeWorkflowJobLimit(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// w0 calls w1 from 8 jobs, w1 calls w2 from 8 jobs, w2 runs 8 jobs.
	for n := 0; n <= 2; n++ {
		var b strings.Builder
		b.WriteString("on: push\njobs:\n")
		for i := range 8 {
			if n < 2 {
				fmt.Fprintf(&b, "  j%d:\n    uses: ./.github/workflows/w%d.yml\n", i, n+1)
			} else {
				fmt.Fprintf(&b, "  j%d:\n    runs-on: x\n    steps: [{run: a}]\n", i)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("w%d.yml", n)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "w0.yml"))
	if err != nil {
		t.Fatal(err)
	}
	o := AnalyzeWorkflow(data, actions.DirReader(root), eval.Options{DefaultBranch: "main"})
	count := map[string]int{}
	for _, f := range o.Findings {
		count[f.Rule]++
		if f.Rule == actions.KindUnresolvedWorkflow && (f.Severity != Warning || !strings.Contains(f.Message, "past 256")) {
			t.Errorf("finding %+v", f)
		}
	}
	// Three calls of w1 fit, 64 jobs each; the other five are reported.
	want := map[string]int{actions.KindUnresolvedWorkflow: 5, "redundant-job": 192}
	if !reflect.DeepEqual(count, want) || len(o.ActionsJobs) != 192 {
		t.Errorf("findings by rule %v, %d jobs; want %v and 192", count, len(o.ActionsJobs), want)
	}
}
