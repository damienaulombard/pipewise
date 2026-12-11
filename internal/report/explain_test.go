package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/eval"
	"github.com/damienaulombard/pipewise/internal/rules"
)

func explained(t *testing.T, job string) eval.JobResult {
	t.Helper()
	return explainedIn(t, "explain.gitlab-ci.yml", job)
}

func explainedIn(t *testing.T, fixture, job string) eval.JobResult {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "explain", fixture))
	if err != nil {
		t.Fatal(err)
	}
	for _, jr := range rules.Analyze(data, eval.Options{DefaultBranch: "main"}).Jobs {
		if jr.Job.Name == job {
			return jr
		}
	}
	t.Fatalf("no job %q in the fixture", job)
	return eval.JobResult{}
}

func TestExplainGolden(t *testing.T) {
	for _, tt := range []struct{ fixture, job, golden string }{
		{"explain.gitlab-ci.yml", "test", "explain-test"},
		{"explain.gitlab-ci.yml", "deploy", "explain-deploy"},
		{"explain.gitlab-ci.yml", "lint", "explain-lint"},
		// workflow: rules decide on two events; no job rule matches on the third.
		{"workflow.gitlab-ci.yml", "build", "workflow-build"},
		// Rules written in a template, reached through extends and !reference.
		{"inherited.gitlab-ci.yml", "unit", "inherited-unit"},
		{"inherited.gitlab-ci.yml", "deploy", "inherited-deploy"},
		{"inherited.gitlab-ci.yml", "release", "inherited-release"},
	} {
		t.Run(tt.golden, func(t *testing.T) {
			jr := explainedIn(t, tt.fixture, tt.job)
			var text, js bytes.Buffer
			if err := ExplainText(&text, ".gitlab-ci.yml", jr); err != nil {
				t.Fatal(err)
			}
			if err := ExplainJSON(&js, ".gitlab-ci.yml", jr); err != nil {
				t.Fatal(err)
			}
			if !json.Valid(js.Bytes()) {
				t.Fatalf("invalid JSON:\n%s", js.String())
			}
			golden(t, filepath.Join("..", "explain", tt.golden+".txt"), text.Bytes())
			golden(t, filepath.Join("..", "explain", tt.golden+".json"), js.Bytes())
		})
	}
}

// TestExplainPhrases covers every way a reason reads in the text output.
func TestExplainPhrases(t *testing.T) {
	tests := []struct {
		name    string
		verdict eval.Verdict
		why     eval.Reason
		want    string
	}{
		{"rule matched", eval.Runs, eval.Reason{Source: eval.SourceRule, Index: 2, Clause: "if: $X", Sure: true},
			"rule 2 matched: if: $X"},
		{"rule may match, same verdict", eval.Runs, eval.Reason{Source: eval.SourceRule, Index: 1, Clause: "if: $X", Unknowns: []string{"$X"}},
			"rule 1 may match: if: $X; runs either way (depends on $X)"},
		{"rule may match", eval.Maybe, eval.Reason{Source: eval.SourceRule, Index: 1, Clause: "changes", Unknowns: []string{"changed files"}},
			"rule 1 may match: changes (depends on changed files)"},
		{"no rule", eval.Skipped, eval.Reason{Source: eval.SourceNoRule},
			"no rule matched"},
		{"workflow entry", eval.Skipped, eval.Reason{Workflow: true, Source: eval.SourceRule, Index: 1, Clause: "if: $CI_COMMIT_TAG, when: never", Sure: true},
			"workflow: rules entry 1 matched: if: $CI_COMMIT_TAG, when: never"},
		{"no workflow entry", eval.Skipped, eval.Reason{Workflow: true, Source: eval.SourceNoRule},
			"no workflow: rules entry matched, so no pipeline"},
		{"only/except", eval.Skipped, eval.Reason{Source: eval.SourceOnlyExcept, Clause: "only: refs [tags]", Sure: true},
			"only/except: only: refs [tags]"},
		{"only/except may match", eval.Maybe, eval.Reason{Source: eval.SourceOnlyExcept, Clause: "only: refs [main]", Unknowns: []string{"the project path", "$A"}},
			"only/except may match: only: refs [main] (depends on the project path, $A)"},
		{"default", eval.Runs, eval.Reason{Source: eval.SourceDefault, Clause: "GitLab's default only: [branches, tags]", Sure: true},
			"no rules or only: GitLab's default only: [branches, tags]"},
		{"default unsure", eval.Maybe, eval.Reason{Source: eval.SourceDefault, Clause: "GitLab's default only: [branches, tags]", Unknowns: []string{"skip_branch_pipelines_for_mrs"}},
			"no rules or only: GitLab's default only: [branches, tags] may apply (depends on skip_branch_pipelines_for_mrs)"},
		{"on failure", eval.Maybe, eval.Reason{Source: eval.SourceRule, Index: 1, Clause: "when: on_failure", Sure: true, Unknowns: []string{"earlier failures"}},
			"rule 1 matched: when: on_failure (depends on earlier failures)"},
		{"rule written under the job", eval.Runs, eval.Reason{Source: eval.SourceRule, Index: 2, Line: 8, Clause: "if: $X", Sure: true},
			"rule 2 (ci.yml:8) matched: if: $X"},
		{"inherited rule", eval.Maybe, eval.Reason{Source: eval.SourceRule, Index: 2, Line: 8, From: ".tpl", Clause: "if: $X", Unknowns: []string{"$X"}},
			"rule 2 (ci.yml:8, from .tpl) may match: if: $X (depends on $X)"},
		{"workflow entry with its line", eval.Skipped, eval.Reason{Workflow: true, Source: eval.SourceRule, Index: 1, Line: 3, Clause: "when: never", Sure: true},
			"workflow: rules entry 1 (ci.yml:3) matched: when: never"},
		{"inherited only", eval.Skipped, eval.Reason{Source: eval.SourceOnlyExcept, Line: 14, From: ".base", Clause: "only: refs [tags]", Sure: true},
			"only/except (ci.yml:14, from .base): only: refs [tags]"},
		{"only next to an inherited except", eval.Skipped, eval.Reason{Source: eval.SourceOnlyExcept, Line: 27, ExceptLine: 20, ExceptFrom: ".never-main",
			Clause: "only: refs [branches]; except: refs [main]", Sure: true},
			"only/except (ci.yml:27): only: refs [branches]; except (ci.yml:20, from .never-main): refs [main]"},
		{"default only next to an except", eval.Runs, eval.Reason{Source: eval.SourceDefault, ExceptLine: 30,
			Clause: "GitLab's default only: [branches, tags]; except: refs [tags]", Sure: true},
			"no rules or only: GitLab's default only: [branches, tags]; except (ci.yml:30): refs [tags]"},
		{"only/except with its line, may match", eval.Maybe, eval.Reason{Source: eval.SourceOnlyExcept, Line: 14, Clause: "only: refs [main]", Unknowns: []string{"$A"}},
			"only/except (ci.yml:14) may match: only: refs [main] (depends on $A)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := phrase("ci.yml", tt.verdict, tt.why); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestExplainTextEscapes keeps control characters from the configuration
// out of the terminal.
func TestExplainTextEscapes(t *testing.T) {
	jr := explained(t, "test")
	jr.Reasons[eval.MergeRequest].Clause = "if: $A == \"\x1b[31mred\""
	var b bytes.Buffer
	if err := ExplainText(&b, ".gitlab-ci.yml", jr); err != nil {
		t.Fatal(err)
	}
	if bytes.ContainsRune(b.Bytes(), 0x1b) {
		t.Errorf("the output holds a raw escape character:\n%q", b.String())
	}
	if !bytes.Contains(b.Bytes(), []byte(`\x1b[31mred`)) {
		t.Errorf("the escape character is not shown as \\x1b:\n%s", b.String())
	}
}

// TestExplainJSONKeepsOperators keeps clauses readable in the JSON: no
// HTML escaping of &, < and >.
func TestExplainJSONKeepsOperators(t *testing.T) {
	jr := explained(t, "test")
	jr.Reasons[eval.MergeRequest].Clause = "if: $A && $B"
	var b bytes.Buffer
	if err := ExplainJSON(&b, "a<b>.yml", jr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"clause": "if: $A && $B"`, `"file": "a<b>.yml"`} {
		if !bytes.Contains(b.Bytes(), []byte(want)) {
			t.Errorf("the JSON does not hold %s:\n%s", want, b.String())
		}
	}
}

// TestExplainJSONContract pins the field names and shapes consumers rely on.
func TestExplainJSONContract(t *testing.T) {
	var buf bytes.Buffer
	if err := ExplainJSON(&buf, "ci.yml", explained(t, "test")); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Schema   int    `json:"schema"`
		Platform string `json:"platform"`
		File     string `json:"file"`
		Job      string `json:"job"`
		Line     int    `json:"line"`
		Events   []struct {
			Event     string `json:"event"`
			Verdict   string `json:"verdict"`
			DecidedBy struct {
				Workflow   bool     `json:"workflow"`
				Source     string   `json:"source"`
				Index      int      `json:"index"`
				Line       int      `json:"line"`
				From       string   `json:"from"`
				ExceptLine int      `json:"except_line"`
				ExceptFrom string   `json:"except_from"`
				Clause     string   `json:"clause"`
				Certain    bool     `json:"certain"`
				Unknowns   []string `json:"unknowns"`
			} `json:"decided_by"`
		} `json:"events"`
	}
	dec := json.NewDecoder(&buf)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		t.Fatal(err)
	}
	if r.Schema != 1 || r.Platform != "gitlab" || r.File != "ci.yml" || r.Job != "test" || r.Line != 9 || len(r.Events) != 3 {
		t.Fatalf("header = %+v", r)
	}
	// Rule 1 of job test is written on line 13 of the fixture.
	if by := r.Events[0].DecidedBy; by.Line != 13 || by.From != "" {
		t.Errorf("merge request decided at line %d from %q, want 13 from the job", by.Line, by.From)
	}
	var events []string
	for _, e := range r.Events {
		events = append(events, e.Event)
		if e.DecidedBy.Unknowns == nil {
			t.Errorf("%s: unknowns must be a list, even empty", e.Event)
		}
	}
	if got := events; got[0] != "merge_request" || got[1] != "default_branch" || got[2] != "tag" {
		t.Errorf("events = %v", got)
	}
}

// TestExplainJSONPlatform pins the platform of the explanation, right after
// schema: it says which shape decided_by has.
func TestExplainJSONPlatform(t *testing.T) {
	var gitlab, actions bytes.Buffer
	if err := ExplainJSON(&gitlab, "ci.yml", explained(t, "deploy")); err != nil {
		t.Fatal(err)
	}
	if err := ExplainWorkflowJSON(&actions, "ci.yml", explainedWorkflow(t, "two-events.yml", "test")); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		got  string
		want string
	}{
		{"GitLab CI job", gitlab.String(), "gitlab"},
		{"GitHub Actions job", actions.String(), "github-actions"},
	} {
		want := "{\n  \"schema\": 1,\n  \"platform\": \"" + tt.want + "\",\n"
		if !strings.HasPrefix(tt.got, want) {
			t.Errorf("%s: the explanation does not start with %q:\n%s", tt.name, want, tt.got)
		}
	}
}

// explainedWorkflow returns the verdicts of job in a workflow of the GitHub
// Actions fixture repository.
func explainedWorkflow(t *testing.T, fixture, job string) eval.ActionsJobResult {
	t.Helper()
	for _, jr := range workflowOutcome(t, fixture).ActionsJobs {
		if jr.Name == job {
			return jr
		}
	}
	t.Fatalf("no job %q in the fixture", job)
	return eval.ActionsJobResult{}
}

func TestExplainWorkflowGolden(t *testing.T) {
	for _, tt := range []struct{ fixture, job, golden string }{
		// A branch filter decides; a push of a tag does not start it.
		{"two-events.yml", "test", "actions-test"},
		// A skipped needed job, and failure().
		{"needs.yml", "after-failure", "actions-after-failure"},
		// A job of a local reusable workflow: the if: of the calling job
		// and its own, in two files.
		{"call-if.yml", "release/upload", "actions-release-upload"},
	} {
		t.Run(tt.golden, func(t *testing.T) {
			jr := explainedWorkflow(t, tt.fixture, tt.job)
			file := ".github/workflows/" + tt.fixture
			var text, js bytes.Buffer
			if err := ExplainWorkflowText(&text, file, jr); err != nil {
				t.Fatal(err)
			}
			if err := ExplainWorkflowJSON(&js, file, jr); err != nil {
				t.Fatal(err)
			}
			if !json.Valid(js.Bytes()) {
				t.Fatalf("invalid JSON:\n%s", js.String())
			}
			golden(t, filepath.Join("..", "explain", tt.golden+".txt"), text.Bytes())
			golden(t, filepath.Join("..", "explain", tt.golden+".json"), js.Bytes())
		})
	}
}

// TestExplainWorkflowPhrases covers every way a GitHub Actions reason reads
// in the text output.
func TestExplainWorkflowPhrases(t *testing.T) {
	push := &actions.Trigger{Event: "push", Line: 3}
	tests := []struct {
		name string
		why  eval.ActionsReason
		want string
	}{
		{"no such event", eval.ActionsReason{Event: "pull_request", Trigger: eval.TriggerResult{Verdict: eval.Skipped}},
			"on: has no pull_request, so the workflow does not start"},
		{"event starts it", eval.ActionsReason{Event: "push", Trigger: eval.TriggerResult{Verdict: eval.Runs, Trigger: push}},
			"on: push (ci.yml:3) starts the workflow"},
		{"filter and pattern", eval.ActionsReason{Event: "push", Trigger: eval.TriggerResult{Verdict: eval.Runs, Trigger: push, Filter: "branches", Pattern: "main"}},
			"on: push (ci.yml:3) starts the workflow (branches: main)"},
		{"filter without pattern", eval.ActionsReason{Event: "push", Trigger: eval.TriggerResult{Verdict: eval.Skipped, Trigger: push, Filter: "branches"}},
			"on: push (ci.yml:3) does not start the workflow (branches)"},
		{"maybe", eval.ActionsReason{Event: "push", Trigger: eval.TriggerResult{Verdict: eval.Maybe, Trigger: push, Filter: "paths"},
			Unknowns: []string{"on.push.paths"}},
			"on: push (ci.yml:3) may start the workflow (paths) (depends on on.push.paths)"},
		{"if in two files, needs", eval.ActionsReason{Event: "push", Trigger: eval.TriggerResult{Verdict: eval.Runs, Trigger: push},
			Ifs: []eval.IfResult{
				{Job: "a", Line: 5, Expr: "github.ref", Truth: eval.True},
				{Job: "a/b", File: "b.yml", Line: 7, Expr: "env.X", Truth: eval.Unknown},
			},
			Needs:    []eval.NeedResult{{Job: "a/c", Verdict: eval.Runs}, {Job: "a/d", Verdict: eval.Skipped}},
			Unknowns: []string{"env.x"}},
			"on: push (ci.yml:3) starts the workflow; if: github.ref (ci.yml:5) is true; if: env.X (b.yml:7) is unknown; " +
				"needs: a/c (runs), a/d (skipped) (depends on env.x)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := workflowPhrase("ci.yml", tt.why); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestExplainWorkflowTextEscapes keeps control characters of an if: out of
// the terminal.
func TestExplainWorkflowTextEscapes(t *testing.T) {
	jr := explainedWorkflow(t, "single-event.yml", "test")
	jr.Reasons[eval.MergeRequest].Ifs[0].Expr = "github.ref == '\x1b[31mred'"
	var b bytes.Buffer
	if err := ExplainWorkflowText(&b, "ci.yml", jr); err != nil {
		t.Fatal(err)
	}
	if bytes.ContainsRune(b.Bytes(), 0x1b) || !bytes.Contains(b.Bytes(), []byte(`\x1b[31mred`)) {
		t.Errorf("the escape character is not shown as \\x1b:\n%q", b.String())
	}
}

// TestExplainWorkflowJSONContract pins the field names and shapes consumers
// rely on for a GitHub Actions job.
func TestExplainWorkflowJSONContract(t *testing.T) {
	var buf bytes.Buffer
	if err := ExplainWorkflowJSON(&buf, "ci.yml", explainedWorkflow(t, "call-if.yml", "release/upload")); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Schema   int    `json:"schema"`
		Platform string `json:"platform"`
		File     string `json:"file"`
		Job      string `json:"job"`
		Line     int    `json:"line"`
		Events   []struct {
			Event     string `json:"event"`
			Verdict   string `json:"verdict"`
			DecidedBy struct {
				Trigger struct {
					File    string `json:"file"`
					Event   string `json:"event"`
					Line    int    `json:"line"`
					Filter  string `json:"filter"`
					Pattern string `json:"pattern"`
				} `json:"trigger"`
				If []struct {
					File   string `json:"file"`
					Job    string `json:"job"`
					Line   int    `json:"line"`
					Expr   string `json:"expr"`
					Result string `json:"result"`
				} `json:"if"`
				Needs []struct {
					Job     string `json:"job"`
					Verdict string `json:"verdict"`
				} `json:"needs"`
				Certain  bool     `json:"certain"`
				Unknowns []string `json:"unknowns"`
			} `json:"decided_by"`
		} `json:"events"`
	}
	dec := json.NewDecoder(&buf)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		t.Fatal(err)
	}
	// The job is written in the reusable workflow: file and line point there.
	if r.Schema != 1 || r.Platform != "github-actions" || r.File != ".github/workflows/publish.yml" || r.Job != "release/upload" || r.Line != 8 || len(r.Events) != 3 {
		t.Fatalf("header = %+v", r)
	}
	tag := r.Events[2]
	if tag.Event != "tag" || tag.Verdict != "runs" || !tag.DecidedBy.Certain || tag.DecidedBy.Trigger.Event != "push" ||
		len(tag.DecidedBy.If) != 2 || tag.DecidedBy.If[1].Result != "true" || len(tag.DecidedBy.Needs) != 1 {
		t.Errorf("tag = %+v", tag)
	}
	// The trigger and the if: of the calling job are in the analysed file:
	// they name it; the job's own if: is in the top-level file.
	if by := tag.DecidedBy; by.Trigger.File != "ci.yml" || by.If[0].File != "ci.yml" || by.If[1].File != "" {
		t.Errorf("files: trigger %q, if %q and %q; want ci.yml, ci.yml and none", by.Trigger.File, by.If[0].File, by.If[1].File)
	}
	for _, e := range r.Events {
		if e.DecidedBy.Unknowns == nil || e.DecidedBy.If == nil || e.DecidedBy.Needs == nil {
			t.Errorf("%s: unknowns, if and needs must be lists, even empty", e.Event)
		}
	}
	var empty bytes.Buffer
	if err := ExplainWorkflowJSON(&empty, "ci.yml", explainedWorkflow(t, "two-events.yml", "test")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"file": "ci.yml"`, `"if": []`, `"needs": []`, `"unknowns": []`} {
		if !bytes.Contains(empty.Bytes(), []byte(want)) {
			t.Errorf("the JSON does not hold %s:\n%s", want, empty.String())
		}
	}
	// A job of the analysed file: no file but the top-level one.
	if n := bytes.Count(empty.Bytes(), []byte(`"file"`)); n != 1 {
		t.Errorf("%d file fields, want the top-level one only:\n%s", n, empty.String())
	}
	var single bytes.Buffer
	if err := ExplainWorkflowJSON(&single, "ci.yml", explainedWorkflow(t, "single-event.yml", "test")); err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(single.Bytes(), []byte(`"file"`)); n != 1 {
		t.Errorf("%d file fields with an if:, want the top-level one only:\n%s", n, single.String())
	}
}

func TestExplainWorkflowWriteErrors(t *testing.T) {
	jr := explainedWorkflow(t, "two-events.yml", "test")
	if err := ExplainWorkflowText(failingWriter{}, "ci.yml", jr); err == nil {
		t.Error("text: want the writer's error")
	}
	if err := ExplainWorkflowJSON(failingWriter{}, "ci.yml", jr); err == nil {
		t.Error("JSON: want the writer's error")
	}
}
