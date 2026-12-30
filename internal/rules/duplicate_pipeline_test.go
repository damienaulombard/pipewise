package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise/internal/eval"
)

const duplicateBlock = `workflow:
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
    - if: $CI_COMMIT_TAG
`

func TestDuplicatePipeline(t *testing.T) {
	one := func(job string) string {
		return `Job "` + job + `" runs twice for the same push to a branch with an open merge request: ` +
			"in the branch pipeline and in the merge request pipeline."
	}
	tests := []struct {
		fixture string
		setting eval.Truth
		// message is empty when nothing is reported.
		message string
		line    int
		suggest string
	}{
		{fixture: "both", setting: eval.Unknown, message: one("test"), line: 2, suggest: duplicateBlock},
		{fixture: "both", setting: eval.False, message: one("test"), line: 2, suggest: duplicateBlock},
		{fixture: "only", setting: eval.Unknown, message: one("lint"), line: 1, suggest: duplicateBlock},
		{
			fixture: "several",
			setting: eval.Unknown,
			message: "3 jobs run twice for the same push to a branch with an open merge request, " +
				`in the branch pipeline and in the merge request pipeline: "unit", "lint" and "docs".`,
			line:    7,
			suggest: duplicateBlock,
		},
		{
			fixture: "workflow",
			setting: eval.Unknown,
			message: one("test"),
			line:    8,
			suggest: "# replaces the current workflow: rules:; carry over their other conditions\n" + duplicateBlock,
		},
		{fixture: "workflow-name", setting: eval.Unknown, message: one("test"), line: 4, suggest: duplicateBlock},

		{fixture: "suggested-block", setting: eval.Unknown},
		{fixture: "open-merge-requests", setting: eval.Unknown},
		{fixture: "both", setting: eval.True},
		{fixture: "workflow", setting: eval.True},
		{fixture: "merge-request-only", setting: eval.Unknown},
		{fixture: "default-branch", setting: eval.Unknown},
		{fixture: "branches-only", setting: eval.Unknown},
		{fixture: "branches-only", setting: eval.False},
		{fixture: "manual", setting: eval.Unknown},
		{fixture: "changes", setting: eval.Unknown},
		{fixture: "trigger", setting: eval.Unknown},
	}
	for _, tt := range tests {
		t.Run(tt.fixture+", setting "+tt.setting.String(), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "rules", "duplicate-pipeline", tt.fixture+".gitlab-ci.yml"))
			if err != nil {
				t.Fatal(err)
			}
			o := Analyze(data, eval.Options{DefaultBranch: "main", SkipBranchPipelinesForMRs: tt.setting})
			if len(o.Jobs) == 0 || len(only(o.Findings, "parse-error")) != 0 {
				t.Fatalf("the fixture is not read: jobs %+v, findings %+v", o.Jobs, o.Findings)
			}
			got := only(o.Findings, "duplicate-pipeline")
			if tt.message == "" {
				if len(got) != 0 {
					t.Fatalf("got %+v, want nothing", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d findings %+v, want 1", len(got), got)
			}
			f := got[0]
			if f.Severity != Warning || f.Job != "" || f.Line != tt.line || f.Message != tt.message || f.Suggestion != tt.suggest {
				t.Errorf("got %+v\nwant line %d message %q\nsuggestion %q", f, tt.line, tt.message, tt.suggest)
			}
			for _, want := range []string{
				"--skip-branch-pipelines-for-mrs true",
				"$CI_COMMIT_BRANCH && $CI_OPEN_MERGE_REQUESTS",
				"when: never",
				"a branch without a merge request",
				"only: [branches, tags]",
			} {
				if !strings.Contains(f.Explanation, want) {
					t.Errorf("explanation does not name %q:\n%s", want, f.Explanation)
				}
			}
			if strings.Contains(f.Message+f.Explanation, "same commit") {
				t.Errorf("a merged results pipeline does not test the same commit:\n%s\n%s", f.Message, f.Explanation)
			}
		})
	}
}
