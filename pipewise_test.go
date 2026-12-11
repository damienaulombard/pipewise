package pipewise_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/damienaulombard/pipewise"
)

// actionsRepo is the GitHub Actions fixture repository.
var actionsRepo = filepath.Join("testdata", "actions")

// readFrom reads the files of the repository at root, as Options.ReadFile
// expects.
func readFrom(root string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) { return fs.ReadFile(os.DirFS(root), name) }
}

func readFixture(t *testing.T, path ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// encode writes r as `pipewise lint --format json` does.
func encode(t *testing.T, r pipewise.Report) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func analyze(t *testing.T, src []byte, opts pipewise.Options) pipewise.Report {
	t.Helper()
	r, err := pipewise.Analyze(src, opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	return r
}

// goldenCases are the reports of `pipewise lint --format json` under
// testdata/report, with the file and options they were made from: the GitLab
// ones with --skip-branch-pipelines-for-mrs false.
var goldenCases = []struct {
	golden string
	src    []string
	opts   pipewise.Options
}{
	{"all-rules.json", []string{"testdata", "report", "all-rules.gitlab-ci.yml"}, pipewise.Options{File: ".gitlab-ci.yml", SkipBranchPipelinesForMRs: pipewise.SettingFalse}},
	{"clean.json", []string{"testdata", "report", "clean.gitlab-ci.yml"}, pipewise.Options{File: ".gitlab-ci.yml", SkipBranchPipelinesForMRs: pipewise.SettingFalse}},
	{"workflow.json", []string{"testdata", "actions", ".github", "workflows", "report.yml"},
		pipewise.Options{File: ".github/workflows/report.yml", ReadFile: readFrom(actionsRepo)}},
}

// TestAnalyzeMatchesLintJSON checks that the report of Analyze, encoded as
// the CLI encodes it, is byte for byte the golden output of
// `pipewise lint --format json`, and that json.Marshal gives the same
// document.
func TestAnalyzeMatchesLintJSON(t *testing.T) {
	for _, tt := range goldenCases {
		t.Run(tt.golden, func(t *testing.T) {
			r := analyze(t, readFixture(t, tt.src...), tt.opts)
			want := readFixture(t, "testdata", "report", tt.golden)
			if got := encode(t, r); !bytes.Equal(got, want) {
				t.Errorf("report differs from testdata/report/%s:\n--- got\n%s\n--- want\n%s", tt.golden, got, want)
			}
			marshalled, err := json.MarshalIndent(r, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			var got, wantDoc any
			if err := json.Unmarshal(marshalled, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(want, &wantDoc); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, wantDoc) {
				t.Errorf("json.MarshalIndent gives another document:\n%s", marshalled)
			}
		})
	}
}

// TestReportMatchesSchema validates reports of Analyze against
// schema/lint.json, and decodes them back into a Report unchanged.
func TestReportMatchesSchema(t *testing.T) {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	s, err := c.Compile(filepath.Join("schema", "lint.json"))
	if err != nil {
		t.Fatal(err)
	}
	reports := map[string]pipewise.Report{
		"empty file":     analyze(t, nil, pipewise.Options{File: "ci.yml"}),
		"invalid YAML":   analyze(t, []byte("a: [\n"), pipewise.Options{File: "ci.yml"}),
		"empty workflow": analyze(t, []byte("on: push\n"), pipewise.Options{Platform: pipewise.PlatformGitHubActions}),
	}
	for _, tt := range goldenCases {
		reports[tt.golden] = analyze(t, readFixture(t, tt.src...), tt.opts)
	}
	for name, r := range reports {
		t.Run(name, func(t *testing.T) {
			data := encode(t, r)
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Validate(doc); err != nil {
				t.Errorf("does not match schema/lint.json:\n%v\n%s", err, data)
			}
			var back pipewise.Report
			if err := json.Unmarshal(data, &back); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back, r) {
				t.Errorf("decoded report differs:\n got  %+v\n want %+v", back, r)
			}
		})
	}
}

// TestEmptyListsAreArrays: a report without findings or jobs has [] for
// them, as the schema requires, never null.
func TestEmptyListsAreArrays(t *testing.T) {
	tests := []struct {
		src   string
		opts  pipewise.Options
		empty []string
	}{
		{"", pipewise.Options{}, []string{"findings", "jobs"}},
		{"{}\n", pipewise.Options{}, []string{"findings", "jobs"}},
		// A workflow without jobs is a parse error.
		{"on: push\n", pipewise.Options{Platform: pipewise.PlatformGitHubActions}, []string{"jobs"}},
	}
	for _, tt := range tests {
		data := encode(t, analyze(t, []byte(tt.src), tt.opts))
		for _, list := range tt.empty {
			if !bytes.Contains(data, []byte(`"`+list+`": []`)) {
				t.Errorf("%q: %s is not []:\n%s", tt.src, list, data)
			}
		}
	}
}

const gitlabJob = `test:
  script: go test ./...
`

const workflowCaller = `on: [pull_request, push]
jobs:
  build:
    uses: ./.github/workflows/reusable.yml
`

// rulesOf returns the rule id of each finding.
func rulesOf(r pipewise.Report) []string {
	var ids []string
	for _, f := range r.Findings {
		ids = append(ids, f.Rule)
	}
	return ids
}

func TestAnalyzeOptions(t *testing.T) {
	notFound := func(string) ([]byte, error) { return nil, fs.ErrNotExist }
	reads := 0
	countReads := func(string) ([]byte, error) {
		reads++
		return nil, fs.ErrNotExist
	}
	tests := []struct {
		name  string
		src   string
		opts  pipewise.Options
		check func(t *testing.T, r pipewise.Report)
	}{
		{"file is the reported name", gitlabJob, pipewise.Options{File: "ci/main.yml"}, func(t *testing.T, r pipewise.Report) {
			if r.File != "ci/main.yml" || r.Schema != 1 {
				t.Errorf("file, schema = %q, %d", r.File, r.Schema)
			}
		}},
		{"auto: a file anywhere else is GitLab CI", workflowCaller, pipewise.Options{File: "workflows/ci.yml"}, func(t *testing.T, r pipewise.Report) {
			if r.Platform != pipewise.PlatformGitLab {
				t.Errorf("platform = %q", r.Platform)
			}
		}},
		{"auto: no file is GitLab CI", gitlabJob, pipewise.Options{}, func(t *testing.T, r pipewise.Report) {
			if r.Platform != pipewise.PlatformGitLab {
				t.Errorf("platform = %q", r.Platform)
			}
		}},
		{"auto: a file under .github/workflows is GitHub Actions", workflowCaller, pipewise.Options{File: ".github/workflows/ci.yml"}, func(t *testing.T, r pipewise.Report) {
			if r.Platform != pipewise.PlatformGitHubActions {
				t.Errorf("platform = %q", r.Platform)
			}
		}},
		{"GitHub Actions whatever the file", workflowCaller, pipewise.Options{File: "ci.yml", Platform: pipewise.PlatformGitHubActions}, func(t *testing.T, r pipewise.Report) {
			if r.Platform != pipewise.PlatformGitHubActions {
				t.Errorf("platform = %q", r.Platform)
			}
		}},
		{"GitLab CI whatever the file", gitlabJob, pipewise.Options{File: ".github/workflows/ci.yml", Platform: pipewise.PlatformGitLab}, func(t *testing.T, r pipewise.Report) {
			if r.Platform != pipewise.PlatformGitLab || len(r.Jobs) != 1 || r.Jobs[0].Name != "test" {
				t.Errorf("platform = %q, jobs = %+v", r.Platform, r.Jobs)
			}
		}},
		{"no ReadFile: local reusable workflows are unresolved", workflowCaller, pipewise.Options{Platform: pipewise.PlatformGitHubActions}, func(t *testing.T, r pipewise.Report) {
			if !slices.Equal(rulesOf(r), []string{"unresolved-workflow"}) || len(r.Jobs) != 0 {
				t.Errorf("findings = %v, jobs = %+v", rulesOf(r), r.Jobs)
			}
			if !strings.Contains(r.Findings[0].Message, "the repository is unknown") {
				t.Errorf("message = %q", r.Findings[0].Message)
			}
		}},
		{"ReadFile that does not find it", workflowCaller, pipewise.Options{Platform: pipewise.PlatformGitHubActions, ReadFile: notFound}, func(t *testing.T, r pipewise.Report) {
			if !slices.Equal(rulesOf(r), []string{"unresolved-workflow"}) || !strings.Contains(r.Findings[0].Message, "no such file") {
				t.Errorf("findings = %+v", r.Findings)
			}
		}},
		{"ReadFile reads local reusable workflows", workflowCaller, pipewise.Options{Platform: pipewise.PlatformGitHubActions, ReadFile: readFrom(actionsRepo)}, func(t *testing.T, r pipewise.Report) {
			if len(r.Jobs) != 1 || r.Jobs[0].Name != "build/compile" || r.Jobs[0].File != ".github/workflows/reusable.yml" {
				t.Errorf("jobs = %+v", r.Jobs)
			}
		}},
		{"ReadFile is not used for GitLab CI", gitlabJob, pipewise.Options{ReadFile: countReads}, func(t *testing.T, r pipewise.Report) {
			if reads != 0 || len(r.Jobs) != 1 {
				t.Errorf("ReadFile called %d times for a GitLab CI configuration; jobs = %+v", reads, r.Jobs)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, analyze(t, []byte(tt.src), tt.opts))
		})
	}
}

// TestReadFileNamesStayInTheRepository: ReadFile is only ever called with
// a slash-separated path relative to the repository root, whatever the
// analysed workflow writes in uses:.
func TestReadFileNamesStayInTheRepository(t *testing.T) {
	src := `on: push
jobs:
  absolute:
    uses: .//etc/passwd
  parent:
    uses: ./../other/.github/workflows/b.yml
  drive:
    uses: ./C:/Windows/x.yml
  backslash:
    uses: './..\..\x.yml'
  local:
    uses: ./.github/workflows/reusable.yml
`
	var names []string
	read := func(name string) ([]byte, error) {
		names = append(names, name)
		return readFrom(actionsRepo)(name)
	}
	r := analyze(t, []byte(src), pipewise.Options{Platform: pipewise.PlatformGitHubActions, ReadFile: read})
	if !slices.Equal(names, []string{".github/workflows/reusable.yml"}) {
		t.Errorf("ReadFile called with %q, want only the local workflow", names)
	}
	outside := map[string]bool{}
	for _, f := range r.Findings {
		if f.Rule == "unresolved-workflow" && strings.Contains(f.Message, "points outside the repository") {
			outside[f.Job] = true
		}
	}
	for _, job := range []string{"absolute", "parent", "drive", "backslash"} {
		if !outside[job] {
			t.Errorf("job %s: findings = %+v, want it outside the repository", job, r.Findings)
		}
	}
}

// verdictsOf returns the verdicts of the job named name.
func verdictsOf(t *testing.T, r pipewise.Report, name string) pipewise.Verdicts {
	t.Helper()
	for _, j := range r.Jobs {
		if j.Name == name {
			return j.Verdicts
		}
	}
	t.Fatalf("no job %q in %+v", name, r.Jobs)
	return pipewise.Verdicts{}
}

// TestAnalyzeProjectOptions checks that the default branch and the
// project setting reach the evaluator.
func TestAnalyzeProjectOptions(t *testing.T) {
	const onBranch = `test:
  script: go test ./...
  rules:
    - if: $CI_COMMIT_BRANCH == "main"
`
	// Without rules, whether a job runs on merge requests depends on the
	// project setting.
	const noRules = gitlabJob
	runs, skipped, maybe := pipewise.VerdictRuns, pipewise.VerdictSkipped, pipewise.VerdictMaybe
	tests := []struct {
		name string
		src  string
		opts pipewise.Options
		want pipewise.Verdicts
	}{
		{"default branch main when empty", onBranch, pipewise.Options{}, pipewise.Verdicts{MergeRequest: skipped, DefaultBranch: runs, Tag: skipped}},
		{"default branch main", onBranch, pipewise.Options{DefaultBranch: "main"}, pipewise.Verdicts{MergeRequest: skipped, DefaultBranch: runs, Tag: skipped}},
		{"default branch develop", onBranch, pipewise.Options{DefaultBranch: "develop"}, pipewise.Verdicts{MergeRequest: skipped, DefaultBranch: skipped, Tag: skipped}},
		{"setting unknown", noRules, pipewise.Options{}, pipewise.Verdicts{MergeRequest: maybe, DefaultBranch: runs, Tag: runs}},
		{"setting true", noRules, pipewise.Options{SkipBranchPipelinesForMRs: pipewise.SettingTrue}, pipewise.Verdicts{MergeRequest: runs, DefaultBranch: runs, Tag: runs}},
		{"setting false", noRules, pipewise.Options{SkipBranchPipelinesForMRs: pipewise.SettingFalse}, pipewise.Verdicts{MergeRequest: skipped, DefaultBranch: runs, Tag: runs}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verdictsOf(t, analyze(t, []byte(tt.src), tt.opts), "test"); got != tt.want {
				t.Errorf("verdicts = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestAnalyzeInvalidOptions: options Analyze cannot honour are an error,
// with an empty report.
func TestAnalyzeInvalidOptions(t *testing.T) {
	tests := []struct {
		name string
		opts pipewise.Options
		want string
	}{
		{"platform as the CLI flag names it", pipewise.Options{Platform: "github"}, `unknown platform "github"`},
		{"platform auto spelled out", pipewise.Options{Platform: "auto"}, `unknown platform "auto"`},
		{"setting out of range", pipewise.Options{SkipBranchPipelinesForMRs: pipewise.Setting(7)}, "unknown SkipBranchPipelinesForMRs setting 7"},
		{"negative setting", pipewise.Options{SkipBranchPipelinesForMRs: pipewise.Setting(-1)}, "unknown SkipBranchPipelinesForMRs setting -1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := pipewise.Analyze([]byte(gitlabJob), tt.opts)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one containing %q", err, tt.want)
			}
			if !reflect.DeepEqual(r, pipewise.Report{}) {
				t.Errorf("report = %+v, want the zero Report", r)
			}
		})
	}
}

// TestAnalyzeInvalidConfiguration: what pipewise cannot read is a finding,
// never an error nor a panic.
func TestAnalyzeInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name string
		src  string
		opts pipewise.Options
		want []string
	}{
		{"YAML syntax error", "a: [\n", pipewise.Options{}, []string{"parse-error"}},
		{"not a mapping", "- a\n", pipewise.Options{}, []string{"parse-error"}},
		{"unresolved include", "include: other.yml\n" + gitlabJob, pipewise.Options{}, []string{"unresolved-include", "no-rules", "redundant-job"}},
		{"workflow YAML syntax error", "on: [\n", pipewise.Options{Platform: pipewise.PlatformGitHubActions}, []string{"parse-error"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := analyze(t, []byte(tt.src), tt.opts)
			got := rulesOf(r)
			slices.Sort(got)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("rules = %v, want %v", got, want)
			}
			if r.Findings == nil || r.Jobs == nil {
				t.Error("findings or jobs is nil")
			}
		})
	}
}

// TestSeverityAndSummary checks the severities and their count.
func TestSeverityAndSummary(t *testing.T) {
	r := analyze(t, readFixture(t, "testdata", "report", "all-rules.gitlab-ci.yml"), pipewise.Options{})
	var s pipewise.Summary
	for _, f := range r.Findings {
		switch f.Severity {
		case pipewise.SeverityError:
			s.Error++
		case pipewise.SeverityWarning:
			s.Warning++
		case pipewise.SeverityInfo:
			s.Info++
		default:
			t.Errorf("finding %s has severity %q", f.Rule, f.Severity)
		}
	}
	if s != r.Summary || s.Error == 0 || s.Warning == 0 || s.Info == 0 {
		t.Errorf("summary = %+v, counted %+v", r.Summary, s)
	}
}

// TestConstantsMatchSchema keeps the values of Severity, Verdict and the
// platforms of a Report equal to the enums of schema/lint.json.
func TestConstantsMatchSchema(t *testing.T) {
	var s struct {
		Properties struct {
			Platform struct {
				Enum []string `json:"enum"`
			} `json:"platform"`
		} `json:"properties"`
		Defs struct {
			Finding struct {
				Properties struct {
					Severity struct {
						Enum []string `json:"enum"`
					} `json:"severity"`
				} `json:"properties"`
			} `json:"finding"`
			Verdict struct {
				Enum []string `json:"enum"`
			} `json:"verdict"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(readFixture(t, "schema", "lint.json"), &s); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		got  []string
		want []string
	}{
		{"platform", []string{string(pipewise.PlatformGitLab), string(pipewise.PlatformGitHubActions)}, s.Properties.Platform.Enum},
		{"severity", []string{string(pipewise.SeverityError), string(pipewise.SeverityWarning), string(pipewise.SeverityInfo)}, s.Defs.Finding.Properties.Severity.Enum},
		{"verdict", []string{string(pipewise.VerdictRuns), string(pipewise.VerdictSkipped), string(pipewise.VerdictManual), string(pipewise.VerdictMaybe)}, s.Defs.Verdict.Enum},
	}
	for _, tt := range tests {
		got, want := slices.Sorted(slices.Values(tt.got)), slices.Sorted(slices.Values(tt.want))
		if len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("%s: constants %v, schema/lint.json %v", tt.name, got, want)
		}
	}
}

// TestNoInternalTypes: the public API names no type of internal/, which a
// program outside the module could not use.
func TestNoInternalTypes(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(path string, ty reflect.Type)
	walk = func(path string, ty reflect.Type) {
		if seen[ty] {
			return
		}
		seen[ty] = true
		if strings.Contains(ty.PkgPath(), "/internal/") {
			t.Errorf("%s has type %s of %s", path, ty, ty.PkgPath())
		}
		switch ty.Kind() {
		case reflect.Struct:
			for i := range ty.NumField() {
				f := ty.Field(i)
				if !f.IsExported() {
					t.Errorf("%s.%s is unexported: every field of the public types is part of the API", path, f.Name)
					continue
				}
				walk(path+"."+f.Name, f.Type)
			}
		case reflect.Slice, reflect.Pointer, reflect.Array:
			walk(path+"[]", ty.Elem())
		case reflect.Func:
			for i := range ty.NumIn() {
				walk(path+"(in)", ty.In(i))
			}
			for i := range ty.NumOut() {
				walk(path+"(out)", ty.Out(i))
			}
		}
	}
	walk("Analyze", reflect.TypeOf(pipewise.Analyze))
	for _, ty := range []reflect.Type{reflect.TypeFor[pipewise.Finding](), reflect.TypeFor[pipewise.Job]()} {
		if !seen[ty] {
			t.Errorf("%s is not reached from Analyze", ty)
		}
	}
}

// TestErrorIsNotWrapped: the error of invalid options names the field, and
// wraps nothing a caller could mistake for an I/O error.
func TestErrorIsNotWrapped(t *testing.T) {
	_, err := pipewise.Analyze(nil, pipewise.Options{Platform: "x"})
	if err == nil || errors.Unwrap(err) != nil || !strings.HasPrefix(err.Error(), "pipewise: ") {
		t.Errorf("error = %v", err)
	}
}
