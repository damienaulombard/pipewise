package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise/internal/eval"
)

func analyze(yaml string) []Finding {
	return Analyze([]byte(yaml), eval.Options{DefaultBranch: "main"}).Findings
}

func only(findings []Finding, rule string) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

func TestRedundantJob(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		message string // empty when no finding is expected
		suggest string
	}{
		{
			name: "merge request and default branch",
			yaml: `unit:
  script: [go test ./...]
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
`,
			message: `Job "unit" runs on 2 events: on the merge request and on the default branch.`,
			suggest: "unit:\n  rules:\n    - if: $CI_PIPELINE_SOURCE == \"merge_request_event\"\n",
		},
		{
			name: "all three events",
			yaml: `unit:
  script: [go test ./...]
  rules:
    - when: on_success
`,
			message: `Job "unit" runs on 3 events: on the merge request, on the default branch and on the tag.`,
			suggest: "unit:\n  rules:\n    - if: $CI_PIPELINE_SOURCE == \"merge_request_event\"\n",
		},
		{
			// A default branch pipeline can test another commit than the merge
			// request did: the message states the events only.
			name: "one rule per event",
			yaml: `unit:
  script: [go test ./...]
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH
    - if: $CI_COMMIT_TAG
`,
			message: `Job "unit" runs on 3 events: on the merge request, on the default branch and on the tag.`,
			suggest: "unit:\n  rules:\n    - if: $CI_PIPELINE_SOURCE == \"merge_request_event\"\n",
		},
		{
			// GitLab's default only: [branches, tags]: the job is kept on the
			// first event it runs on, the default branch.
			name:    "default branch and tag, through only",
			yaml:    "build:\n  script: [make]\n  only: [branches, tags]\n",
			message: `Job "build" runs on 2 events: on the default branch and on the tag.`,
			suggest: "build:\n  # replaces only: and except:, which cannot be used with rules:\n" +
				"  rules:\n    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH\n",
		},
		{
			name: "once, on merge requests",
			yaml: `unit:
  script: [go test ./...]
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
`,
		},
		{
			name: "manual on the tag does not count",
			yaml: `deploy:
  script: [make deploy]
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
    - if: $CI_COMMIT_TAG
      when: manual
`,
		},
		{
			// changes is unknown on merge requests and the default branch:
			// those verdicts are "maybe", and only the tag is sure.
			name: "maybe does not count",
			yaml: `unit:
  script: [go test ./...]
  rules:
    - changes: [go.mod]
`,
		},
		{
			name: "trigger jobs are skipped",
			yaml: `downstream:
  trigger:
    project: group/other
  rules:
    - when: on_success
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := only(analyze(tt.yaml), "redundant-job")
			if tt.message == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected findings: %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d findings %+v, want 1", len(got), got)
			}
			f := got[0]
			if f.Message != tt.message {
				t.Errorf("message:\n got  %s\n want %s", f.Message, tt.message)
			}
			if f.Suggestion != tt.suggest {
				t.Errorf("suggestion:\n got  %q\n want %q", f.Suggestion, tt.suggest)
			}
			if f.Severity != Error || f.Line != 1 || f.Job == "" || f.Explanation == "" {
				t.Errorf("finding = %+v", f)
			}
		})
	}
}

// noFix is the end of the explanation of a finding on job whose fix is
// withheld for one other job.
func noFix(job, other string) string {
	return fmt.Sprintf(" No fix is printed: it would remove %[1]q from a pipeline where %[2]q lists it in "+
		"needs: or dependencies:, and GitLab rejects a pipeline where a job needs one that is not in it. "+
		"Change %[2]q first (if it can run without %[1]q, use needs: with optional: true), "+
		"then keep %[1]q on one event.", job, other)
}

// assertFix checks the fix of finding f: suggest and an explanation that
// says nothing of it, or with no suggest, an explanation ending with note.
func assertFix(t *testing.T, f Finding, suggest, note string) {
	t.Helper()
	if f.Suggestion != suggest {
		t.Errorf("%s: suggestion:\n got  %q\n want %q", f.Rule, f.Suggestion, suggest)
	}
	why, found := strings.CutSuffix(f.Explanation, note)
	if !found || why == "" || strings.Contains(why, "No fix is printed") {
		t.Errorf("%s: explanation:\n got  %s\n want it to end with %q", f.Rule, f.Explanation, note)
	}
}

// The fix of redundant-job is printed only when no job needs the reported
// one on an event the fix drops.
func TestRedundantJobNeeded(t *testing.T) {
	const onMergeRequest = "test:\n  rules:\n    - if: $CI_PIPELINE_SOURCE == \"merge_request_event\"\n"
	const onDefaultBranch = "test:\n  rules:\n    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH\n"
	type want struct{ job, suggest, note string }
	safe := []want{{"test", onMergeRequest, ""}}
	unsafe := []want{{"test", "", noFix("test", "deploy")}}
	tests := map[string][]want{
		"needs-name":               unsafe,
		"needs-job":                unsafe,
		"needs-optional-false":     unsafe,
		"needs-optional":           safe,
		"needs-extends":            unsafe,
		"needs-reference":          unsafe,
		"needs-reference-list":     unsafe,
		"needs-reference-item":     unsafe,
		"needs-reference-optional": safe,
		"needs-pipeline":           safe,
		"needs-project":            safe,
		"needs-both":               unsafe,
		"needs-both-reversed":      unsafe,
		"rules-needs-name":         unsafe,
		"rules-needs-job":          unsafe,
		"rules-needs-optional":     safe,
		"rules-needs-other-rule":   unsafe,
		"dependencies":             unsafe,
		"dependencies-optional":    unsafe,
		"dependencies-skipped":     safe,
		"skipped":                  safe,
		"reported-skipped":         safe,
		"reported-manual":          unsafe,
		"reported-maybe":           unsafe,
		"manual":                   unsafe,
		"maybe":                    unsafe,
		"trigger":                  unsafe,
		"self":                     safe,
		"duplicate":                unsafe,
		"two-jobs": {{"test", "", " No fix is printed: it would remove \"test\" from a pipeline where " +
			"\"publish\" and \"deploy\" list it in needs: or dependencies:, and GitLab rejects a pipeline " +
			"where a job needs one that is not in it. Change \"publish\" and \"deploy\" first " +
			"(if they can run without \"test\", use needs: with optional: true), then keep \"test\" on one event."}},
		"chain":                     {{"build", "", noFix("build", "test")}, {"test", onMergeRequest, ""}},
		"chain-fixed":               {{"build", strings.Replace(onMergeRequest, "test", "build", 1), ""}},
		"keeps-default-branch":      unsafe,
		"keeps-default-branch-safe": {{"test", onDefaultBranch, ""}},
		"drops-merge-request":       {{"test", "", noFix("test", "review")}},
	}
	dir := filepath.Join("..", "..", "testdata", "rules", "redundant-job")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(tests) {
		t.Errorf("%d fixtures in %s, %d tested", len(files), dir, len(tests))
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, name+".gitlab-ci.yml"))
			if err != nil {
				t.Fatal(err)
			}
			got := only(analyze(string(data)), "redundant-job")
			if len(got) != len(want) {
				t.Fatalf("got %d findings %+v, want %d", len(got), got, len(want))
			}
			for i, w := range want {
				if got[i].Job != w.job || got[i].Severity != Error || got[i].Message == "" {
					t.Errorf("finding %d = %+v, want an error on %q", i, got[i], w.job)
				}
				assertFix(t, got[i], w.suggest, w.note)
			}
		})
	}
}

func TestProblemsBecomeFindings(t *testing.T) {
	findings := analyze(`include:
  - local: ci/build.yml
lint:
  script: [x]
  rules:
    - !reference [.missing]
    - if: $A ==
`)
	type want struct {
		rule     string
		severity Severity
		line     int
		job      string
	}
	var got []want
	for _, f := range findings {
		got = append(got, want{f.Rule, f.Severity, f.Line, f.Job})
		if f.Explanation == "" || f.Message == "" {
			t.Errorf("finding without message or explanation: %+v", f)
		}
	}
	// Sorted by line: the include, then the job's rules.
	expected := []want{
		{"unresolved-include", Warning, 1, ""},
		{"parse-error", Error, 3, "lint"},
		{"unresolved-reference", Warning, 6, "lint"},
	}
	if len(got) != len(expected) {
		t.Fatalf("findings = %+v, want %+v", got, expected)
	}
	for i := range expected {
		if got[i] != expected[i] {
			t.Errorf("finding %d = %+v, want %+v", i, got[i], expected[i])
		}
	}
}

func TestFindingsAreSorted(t *testing.T) {
	findings := analyze(`b:
  script: [x]
  rules: [{when: on_success}]
a:
  script: [x]
  rules: [{when: on_success}]
`)
	var jobs []string
	for _, f := range only(findings, "redundant-job") {
		jobs = append(jobs, f.Job)
	}
	if strings.Join(jobs, ",") != "b,a" {
		t.Errorf("order = %v, want b (line 1) before a (line 4)", jobs)
	}
}

// On one line, the rule id comes before the job, and findings equal on both
// keep the order they were found in.
func TestSortFindingsTies(t *testing.T) {
	findings := []Finding{
		{Line: 1, Rule: "b", Job: "x"},
		{Line: 1, Rule: "a", Job: "z", Message: "first"},
		{Line: 1, Rule: "a", Job: "z", Message: "second"},
		{Line: 1, Rule: "a", Job: "y"},
	}
	sortFindings(findings)
	var got []string
	for _, f := range findings {
		got = append(got, f.Rule+"/"+f.Job+"/"+f.Message)
	}
	if want := "a/y/,a/z/first,a/z/second,b/x/"; strings.Join(got, ",") != want {
		t.Errorf("order = %v, want %s", got, want)
	}
}

func TestSeverityString(t *testing.T) {
	for s, want := range map[Severity]string{Info: "info", Warning: "warning", Error: "error"} {
		if got := s.String(); got != want {
			t.Errorf("Severity(%d).String() = %q, want %q", s, got, want)
		}
	}
	if Error <= Warning || Warning <= Info {
		t.Error("severities are not ordered")
	}
}

func TestRuleIDsAreStable(t *testing.T) {
	var ids []string
	for _, r := range All() {
		ids = append(ids, r.ID())
	}
	if got := strings.Join(ids, ","); got != "redundant-job,no-rules,missing-interruptible,floating-image,artifacts-no-expiry,no-cache,e2e-everywhere,version-baked-at-build,stages-without-needs,duplicate-pipeline" {
		t.Errorf("rule ids = %s", got)
	}
}

func TestFindingsOnTheSameLine(t *testing.T) {
	// Jobs merged in at the top level share the line of the `<<`; a broken
	// expression and a redundancy can land on the same job line.
	findings := analyze(`.shared: &shared
  zeta:
    script: [x]
    rules: [{when: on_success}]
  alpha:
    script: [x]
    rules:
      - if: $A ==
      - when: on_success
<<: *shared
`)
	var got []string
	for _, f := range findings {
		if f.Rule == "parse-error" || f.Rule == "redundant-job" {
			got = append(got, f.Rule+"/"+f.Job)
		}
	}
	want := "parse-error/alpha,redundant-job/alpha,redundant-job/zeta"
	if strings.Join(got, ",") != want {
		t.Errorf("order = %v, want %s", got, want)
	}
	for _, f := range findings {
		if f.Line != 10 {
			t.Errorf("%s on line %d, want 10", f.Rule, f.Line)
		}
	}
}

func TestAnalyzeReturnsVerdicts(t *testing.T) {
	o := Analyze([]byte("lint:\n  script: [x]\n"), eval.Options{DefaultBranch: "main"})
	if len(o.Jobs) != 1 || o.Jobs[0].Job.Name != "lint" || o.Jobs[0].On(eval.DefaultBranch) != eval.Runs {
		t.Errorf("jobs = %+v", o.Jobs)
	}
}

func TestRedundantCondition(t *testing.T) {
	tests := []struct {
		verdicts [3]eval.Verdict
		want     string
		ok       bool
	}{
		{[3]eval.Verdict{eval.Runs, eval.Runs, eval.Skipped}, `$CI_PIPELINE_SOURCE == "merge_request_event"`, true},
		{[3]eval.Verdict{eval.Skipped, eval.Runs, eval.Runs}, `$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH`, true},
		{[3]eval.Verdict{eval.Manual, eval.Maybe, eval.Runs}, `$CI_COMMIT_TAG`, true},
		{[3]eval.Verdict{eval.Skipped, eval.Maybe, eval.Manual}, "", false},
	}
	for _, tt := range tests {
		got, ok := RedundantCondition(eval.JobResult{Verdicts: tt.verdicts})
		if got != tt.want || ok != tt.ok {
			t.Errorf("RedundantCondition(%v) = %q, %v; want %q, %v", tt.verdicts, got, ok, tt.want, tt.ok)
		}
	}
}

// TestOutcomePlatform pins the platform each analysis reports, and its name
// in the JSON reports.
func TestOutcomePlatform(t *testing.T) {
	opts := eval.Options{DefaultBranch: "main"}
	tests := []struct {
		name string
		o    *Outcome
		want Platform
		id   string
	}{
		{"GitLab CI configuration", Analyze([]byte("test:\n  script: [make]\n"), opts), GitLab, "gitlab"},
		{"invalid GitLab CI configuration", Analyze([]byte("[\n"), opts), GitLab, "gitlab"},
		{"GitHub Actions workflow", AnalyzeWorkflow([]byte("on: push\njobs:\n  a:\n    runs-on: x\n"), nil, opts), GitHubActions, "github-actions"},
		{"GitHub Actions workflow without jobs", AnalyzeWorkflow([]byte("on: push\n"), nil, opts), GitHubActions, "github-actions"},
		{"zero outcome", &Outcome{}, GitLab, "gitlab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.o.Platform != tt.want || tt.o.Platform.String() != tt.id {
				t.Errorf("platform = %v (%s), want %v (%s)", int(tt.o.Platform), tt.o.Platform, int(tt.want), tt.id)
			}
		})
	}
}
