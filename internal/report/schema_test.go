package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// The published JSON Schemas of the reports, one per command.
var schemaFiles = map[string]string{
	"lint":    filepath.Join("..", "..", "schema", "lint.json"),
	"explain": filepath.Join("..", "..", "schema", "explain.json"),
}

// goldenReports are the reference reports of each command under testdata/,
// GitLab CI and GitHub Actions alike.
var goldenReports = map[string]string{
	"lint":    filepath.Join("..", "..", "testdata", "report", "*.json"),
	"explain": filepath.Join("..", "..", "testdata", "explain", "*.json"),
}

// compileSchema compiles the published schema of a command, as draft
// 2020-12 whatever its $schema says.
func compileSchema(t *testing.T, command string) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	s, err := c.Compile(schemaFiles[command])
	if err != nil {
		t.Fatalf("schema of %s: %v", command, err)
	}
	return s
}

// decode reads a JSON document as the validator expects it.
func decode(t *testing.T, data []byte) any {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestGoldenReportsMatchSchema validates every reference report under
// testdata/ against the published schema of its command: a change to the
// output that the schema does not describe fails here, once the golden file
// is regenerated.
func TestGoldenReportsMatchSchema(t *testing.T) {
	for command, pattern := range goldenReports {
		s := compileSchema(t, command)
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		platforms := map[any]bool{}
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			doc := decode(t, data)
			platforms[doc.(map[string]any)["platform"]] = true
			if err := s.Validate(doc); err != nil {
				t.Errorf("%s does not match schema/%s.json:\n%v", file, command, err)
			}
		}
		// Both platforms are checked, so both shapes of the schema are.
		for _, p := range []string{"gitlab", "github-actions"} {
			if !platforms[p] {
				t.Errorf("no %s report of %s with platform %q under testdata/", command, pattern, p)
			}
		}
	}
}

// TestSchemaRejectsShapeChanges checks that the schemas describe the
// output exactly: each change below to a reference report must fail.
func TestSchemaRejectsShapeChanges(t *testing.T) {
	type edit func(r map[string]any)
	at := func(r map[string]any, keys ...any) map[string]any {
		var v any = r
		for _, k := range keys {
			switch k := k.(type) {
			case string:
				v = v.(map[string]any)[k]
			case int:
				v = v.([]any)[k]
			}
		}
		return v.(map[string]any)
	}
	tests := []struct {
		name    string
		command string
		golden  string
		edit    edit
		valid   bool
	}{
		{"GitLab lint report as written", "lint", "report/all-rules.json", func(map[string]any) {}, true},
		{"Actions lint report as written", "lint", "report/workflow.json", func(map[string]any) {}, true},
		{"GitLab explanation as written", "explain", "explain/explain-test.json", func(map[string]any) {}, true},
		{"Actions explanation as written", "explain", "explain/actions-release-upload.json", func(map[string]any) {}, true},

		{"new top-level field", "lint", "report/all-rules.json", func(r map[string]any) { r["version"] = "1.0.0" }, false},
		{"no platform", "lint", "report/all-rules.json", func(r map[string]any) { delete(r, "platform") }, false},
		{"unknown platform", "lint", "report/all-rules.json", func(r map[string]any) { r["platform"] = "github" }, false},
		{"schema 2", "lint", "report/all-rules.json", func(r map[string]any) { r["schema"] = 2 }, false},
		{"new field in a finding", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "findings", 0)["column"] = 1 }, false},
		{"finding without explanation", "lint", "report/all-rules.json", func(r map[string]any) { delete(at(r, "findings", 0), "explanation") }, false},
		{"unknown severity", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "findings", 0)["severity"] = "fatal" }, false},
		{"unknown rule id", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "findings", 0)["rule"] = "slow-job" }, false},
		{"negative line", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "findings", 0)["line"] = -1 }, false},
		{"empty job name in a finding", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "findings", 0)["job"] = "" }, false},
		{"file in a GitLab finding", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "findings", 0)["file"] = "a.yml" }, false},
		{"file in a GitLab job", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "jobs", 0)["file"] = "a.yml" }, false},
		{"unknown verdict", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "jobs", 0, "verdicts")["tag"] = "never" }, false},
		{"fourth event", "lint", "report/all-rules.json", func(r map[string]any) { at(r, "jobs", 0, "verdicts")["schedule"] = "runs" }, false},
		{"summary without info", "lint", "report/all-rules.json", func(r map[string]any) { delete(at(r, "summary"), "info") }, false},
		{"file in an Actions finding", "lint", "report/workflow.json", func(r map[string]any) { at(r, "findings", 0)["file"] = ".github/workflows/x.yml" }, true},
		{"empty file in an Actions job", "lint", "report/workflow.json", func(r map[string]any) { at(r, "jobs", 0)["file"] = "" }, false},

		{"filter branches-ignore", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 1, "decided_by", "trigger")["filter"] = "branches-ignore" }, true},
		{"filter tags", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 1, "decided_by", "trigger")["filter"] = "tags" }, true},
		{"filter tags-ignore", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 1, "decided_by", "trigger")["filter"] = "tags-ignore" }, true},
		{"filter paths", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 1, "decided_by", "trigger")["filter"] = "paths" }, true},
		{"filter types", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 1, "decided_by", "trigger")["filter"] = "types" }, true},
		{"new field in an explanation", "explain", "explain/explain-test.json", func(r map[string]any) { r["stage"] = "test" }, false},
		{"no platform in an explanation", "explain", "explain/explain-test.json", func(r map[string]any) { delete(r, "platform") }, false},
		{"events out of order", "explain", "explain/explain-test.json", func(r map[string]any) {
			e := r["events"].([]any)
			e[0], e[2] = e[2], e[0]
		}, false},
		{"two events", "explain", "explain/explain-test.json", func(r map[string]any) { r["events"] = r["events"].([]any)[:2] }, false},
		{"unknown event", "explain", "explain/explain-test.json", func(r map[string]any) { at(r, "events", 0)["event"] = "schedule" }, false},
		{"new field in a GitLab decided_by", "explain", "explain/explain-test.json", func(r map[string]any) { at(r, "events", 0, "decided_by")["rule"] = 1 }, false},
		{"unknown source", "explain", "explain/explain-test.json", func(r map[string]any) { at(r, "events", 0, "decided_by")["source"] = "needs" }, false},
		{"GitLab decided_by without unknowns", "explain", "explain/explain-test.json", func(r map[string]any) { delete(at(r, "events", 0, "decided_by"), "unknowns") }, false},
		{"GitLab explanation named Actions", "explain", "explain/explain-test.json", func(r map[string]any) { r["platform"] = "github-actions" }, false},
		{"Actions explanation named GitLab", "explain", "explain/actions-test.json", func(r map[string]any) { r["platform"] = "gitlab" }, false},
		{"new field in a trigger", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 0, "decided_by", "trigger")["types"] = []any{} }, false},
		{"unknown trigger event", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 0, "decided_by", "trigger")["event"] = "schedule" }, false},
		{"unknown filter", "explain", "explain/actions-test.json", func(r map[string]any) { at(r, "events", 1, "decided_by", "trigger")["filter"] = "branch" }, false},
		{"unknown if result", "explain", "explain/actions-release-upload.json", func(r map[string]any) { at(r, "events", 2, "decided_by", "if", 0)["result"] = "maybe" }, false},
		{"if without expr", "explain", "explain/actions-release-upload.json", func(r map[string]any) { delete(at(r, "events", 2, "decided_by", "if", 0), "expr") }, false},
		{"unknown needed verdict", "explain", "explain/actions-release-upload.json", func(r map[string]any) { at(r, "events", 2, "decided_by", "needs", 0)["verdict"] = "failed" }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", filepath.FromSlash(tt.golden)))
			if err != nil {
				t.Fatal(err)
			}
			var r map[string]any
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			tt.edit(r)
			edited, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			err = compileSchema(t, tt.command).Validate(decode(t, edited))
			if tt.valid && err != nil {
				t.Errorf("rejected:\n%v", err)
			}
			if !tt.valid && err == nil {
				t.Error("accepted: the schema does not pin this part of the report")
			}
		})
	}
}

// TestSchemaRuleIDs keeps the rule enum of schema/lint.json equal to the ids
// pipewise emits: every rule of rules.All() and every kind of problem met
// while reading a configuration.
func TestSchemaRuleIDs(t *testing.T) {
	data, err := os.ReadFile(schemaFiles["lint"])
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Defs struct {
			Finding struct {
				Properties struct {
					Rule struct {
						Enum []string `json:"enum"`
					} `json:"rule"`
				} `json:"properties"`
			} `json:"finding"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	want := []string{config.KindParseError, config.KindUnresolvedInclude, config.KindUnresolvedReference, actions.KindUnresolvedWorkflow}
	for _, r := range rules.All() {
		want = append(want, r.ID())
	}
	got := slices.Clone(s.Defs.Finding.Properties.Rule.Enum)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("rule enum of schema/lint.json ($defs.finding.properties.rule.enum)\n got  %v\n want %v", got, want)
	}
}
