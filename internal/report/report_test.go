package report

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise"
	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/eval"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// Regenerate the golden files with: go test ./internal/report -update
var update = flag.Bool("update", false, "rewrite the golden files")

// analyze analyses a GitLab CI configuration of testdata/report, reported
// as file, with the project setting false, as the golden files are.
func analyze(t *testing.T, name, file string) pipewise.Report {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "report", name))
	if err != nil {
		t.Fatal(err)
	}
	return mustAnalyze(t, data, pipewise.Options{File: file, SkipBranchPipelinesForMRs: pipewise.SettingFalse})
}

func mustAnalyze(t *testing.T, data []byte, opts pipewise.Options) pipewise.Report {
	t.Helper()
	r, err := pipewise.Analyze(data, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "report", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func TestGolden(t *testing.T) {
	for _, name := range []string{"all-rules", "clean", "needed"} {
		t.Run(name, func(t *testing.T) {
			r := analyze(t, name+".gitlab-ci.yml", ".gitlab-ci.yml")
			var text, js bytes.Buffer
			if err := Text(&text, r); err != nil {
				t.Fatal(err)
			}
			if err := JSON(&js, r); err != nil {
				t.Fatal(err)
			}
			if !json.Valid(js.Bytes()) {
				t.Fatalf("invalid JSON:\n%s", js.String())
			}
			golden(t, name+".txt", text.Bytes())
			golden(t, name+".json", js.Bytes())
		})
	}
}

// TestAllRulesFixtureCoversEveryRule keeps all-rules.gitlab-ci.yml, and so
// its golden files, in step with rules.All(): a new rule must add a case to
// the fixture.
func TestAllRulesFixtureCoversEveryRule(t *testing.T) {
	found := map[string]bool{}
	for _, f := range analyze(t, "all-rules.gitlab-ci.yml", ".gitlab-ci.yml").Findings {
		found[f.Rule] = true
	}
	for _, r := range rules.All() {
		if !found[r.ID()] {
			t.Errorf("rule %s has no finding in testdata/report/all-rules.gitlab-ci.yml: add a job that triggers it", r.ID())
		}
	}
}

// TestJSONContract pins the field names and shapes consumers rely on.
func TestJSONContract(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, analyze(t, "all-rules.gitlab-ci.yml", "ci.yml")); err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r["schema"] != float64(1) || r["platform"] != "gitlab" || r["file"] != "ci.yml" {
		t.Errorf("schema/platform/file = %v / %v / %v", r["schema"], r["platform"], r["file"])
	}
	keys := func(m any) string {
		var ks []string
		for k := range m.(map[string]any) {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		return strings.Join(ks, ",")
	}
	if got := keys(r); got != "file,findings,jobs,platform,schema,summary" {
		t.Errorf("top-level keys = %s", got)
	}
	f := r["findings"].([]any)[0]
	if got := keys(f); got != "explanation,line,message,rule,severity,suggestion" {
		t.Errorf("keys of a finding without a job = %s", got)
	}
	j := r["jobs"].([]any)[0]
	if got := keys(j); got != "line,name,verdicts" {
		t.Errorf("job keys = %s", got)
	}
	if got := keys(j.(map[string]any)["verdicts"]); got != "default_branch,merge_request,tag" {
		t.Errorf("verdict keys = %s", got)
	}
	if got := keys(r["summary"]); got != "error,info,warning" {
		t.Errorf("summary keys = %s", got)
	}
	if strings.Contains(buf.String(), "\\u003c") || !strings.Contains(buf.String(), "<digest>") {
		t.Error("placeholders such as <digest> are escaped")
	}
}

// TestOneSchemaVersion: the lint report of the public package and the
// explanations carry the same schema version.
func TestOneSchemaVersion(t *testing.T) {
	if got := analyze(t, "clean.gitlab-ci.yml", "ci.yml").Schema; got != Schema {
		t.Errorf("pipewise.Report.Schema = %d, explanations use %d", got, Schema)
	}
}

// TestJSONPlatform pins the platform of the report, always present, right
// after schema: a consumer reads it before the rest.
func TestJSONPlatform(t *testing.T) {
	tests := []struct {
		name string
		r    pipewise.Report
		want string
	}{
		{"GitLab CI configuration", analyze(t, "clean.gitlab-ci.yml", "ci.yml"), "gitlab"},
		{"GitHub Actions workflow", workflowReport(t, "report.yml"), "github-actions"},
		{"GitHub Actions workflow without jobs", mustAnalyze(t, []byte("on: push\n"), pipewise.Options{Platform: pipewise.PlatformGitHubActions}), "github-actions"},
		{"empty file", mustAnalyze(t, nil, pipewise.Options{}), "gitlab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := JSON(&buf, tt.r); err != nil {
				t.Fatal(err)
			}
			want := "{\n  \"schema\": 1,\n  \"platform\": \"" + tt.want + "\",\n"
			if !strings.HasPrefix(buf.String(), want) {
				t.Errorf("the report does not start with %q:\n%s", want, buf.String())
			}
		})
	}
}

func TestEmptyListsAreArrays(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, mustAnalyze(t, nil, pipewise.Options{File: "ci.yml"})); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"findings": []`) || !strings.Contains(buf.String(), `"jobs": []`) {
		t.Errorf("empty lists are not []:\n%s", buf.String())
	}
}

func TestSummaryLine(t *testing.T) {
	tests := []struct {
		summary pipewise.Summary
		want    string
	}{
		{pipewise.Summary{}, "ci.yml: no findings.\n"},
		{pipewise.Summary{Error: 1}, "ci.yml: 1 finding: 1 error, 0 warnings, 0 info.\n"},
		{pipewise.Summary{Info: 1}, "ci.yml: 1 finding: 0 errors, 0 warnings, 1 info.\n"},
		{pipewise.Summary{Warning: 2, Info: 1}, "ci.yml: 3 findings: 0 errors, 2 warnings, 1 info.\n"},
	}
	for _, tt := range tests {
		if got := summaryLine("ci.yml", tt.summary); got != tt.want {
			t.Errorf("summaryLine = %q, want %q", got, tt.want)
		}
	}
}

func TestWrap(t *testing.T) {
	var b strings.Builder
	wrap(&b, "  why: ", strings.Repeat("word ", 30))
	for _, line := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
		if len(line) > textWidth {
			t.Errorf("line longer than %d: %q", textWidth, line)
		}
		if !strings.HasPrefix(line, "  why: ") && !strings.HasPrefix(line, "       ") {
			t.Errorf("continuation not indented: %q", line)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestWriteErrors(t *testing.T) {
	r := mustAnalyze(t, nil, pipewise.Options{File: "ci.yml"})
	if err := Text(failingWriter{}, r); err == nil {
		t.Error("Text: want the writer's error")
	}
	if err := JSON(failingWriter{}, r); err == nil {
		t.Error("JSON: want the writer's error")
	}
}

// workflowOutcome analyses a workflow of the GitHub Actions fixture
// repository, for the explanations of its jobs.
func workflowOutcome(t *testing.T, name string) *rules.Outcome {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", "actions")
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return rules.AnalyzeWorkflow(data, actions.DirReader(root), eval.Options{DefaultBranch: "main"})
}

// workflowReport analyses a workflow of the GitHub Actions fixture
// repository, reported as its path from the repository root.
func workflowReport(t *testing.T, name string) pipewise.Report {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", "actions")
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return mustAnalyze(t, data, pipewise.Options{File: ".github/workflows/" + name, ReadFile: actions.DirReader(root)})
}

// TestWorkflowGolden pins the report of a GitHub Actions workflow whose
// findings are in the analysed file and in a reusable workflow it calls.
func TestWorkflowGolden(t *testing.T) {
	r := workflowReport(t, "report.yml")
	var text, js bytes.Buffer
	if err := Text(&text, r); err != nil {
		t.Fatal(err)
	}
	if err := JSON(&js, r); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(js.Bytes()) {
		t.Fatalf("invalid JSON:\n%s", js.String())
	}
	golden(t, "workflow.txt", text.Bytes())
	golden(t, "workflow.json", js.Bytes())
}

// TestJSONFileContract pins the optional file of findings and jobs: set to
// the workflow they are in when it is not the analysed file, absent
// otherwise.
func TestJSONFileContract(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, workflowReport(t, "report.yml")); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Findings []map[string]any `json:"findings"`
		Jobs     []map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	files := func(items []map[string]any, key string) map[string]any {
		out := map[string]any{}
		for _, it := range items {
			out[it[key].(string)] = it["file"]
		}
		return out
	}
	const reusable = ".github/workflows/reusable.yml"
	want := map[string]any{"test": nil, "build/compile": reusable}
	if got := files(r.Findings, "job"); !reflect.DeepEqual(got, want) {
		t.Errorf("files of the findings = %v, want %v", got, want)
	}
	want["lint"] = nil
	if got := files(r.Jobs, "name"); !reflect.DeepEqual(got, want) {
		t.Errorf("files of the jobs = %v, want %v", got, want)
	}
}
