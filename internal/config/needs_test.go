package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseStages(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want []string
		line int
	}{
		{"default", "a:\n  script: [x]\n", []string{".pre", "build", "test", "deploy", ".post"}, 0},
		{"declared", "x: 1\nstages: [lint, test]\na:\n  script: [x]\n", []string{".pre", "lint", "test", ".post"}, 2},
		{"legacy types", "types: [build, ship]\n", []string{".pre", "build", "ship", ".post"}, 1},
		{"stages wins over types", "types: [a]\nstages: [b]\n", []string{".pre", "b", ".post"}, 2},
		{".pre and .post written", "stages: [.pre, build, .post]\n", []string{".pre", "build", ".post"}, 1},
		{"not a list of strings", "stages: {a: 1}\n", []string{".pre", "build", "test", "deploy", ".post"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Parse([]byte(tt.yaml))
			if !reflect.DeepEqual(p.Stages, tt.want) || p.StagesLine != tt.line {
				t.Errorf("stages = %q line %d, want %q line %d", p.Stages, p.StagesLine, tt.want, tt.line)
			}
		})
	}
	if p := Parse([]byte("stages: {a: 1}\n")); len(p.Problems) != 1 || p.Problems[0].Kind != KindParseError {
		t.Errorf("problems = %+v, want one parse error", p.Problems)
	}
}

func TestParseNeedsAndDependencies(t *testing.T) {
	p := Parse([]byte(`.base:
  needs: [build]
none:
  script: [x]
own:
  needs:
    - build
    - job: lint
      artifacts: false
empty:
  needs: []
inherited:
  extends: .base
deps:
  dependencies: [build, lint]
no-deps:
  dependencies: []
`))
	type got struct {
		Needs        bool
		Dependencies []string
	}
	want := map[string]got{
		"none":      {},
		"own":       {Needs: true},
		"empty":     {Needs: true},
		"inherited": {Needs: true},
		"deps":      {Dependencies: []string{"build", "lint"}},
		"no-deps":   {Dependencies: []string{}},
	}
	if len(p.Jobs) != len(want) {
		t.Fatalf("jobs = %d, want %d", len(p.Jobs), len(want))
	}
	for _, j := range p.Jobs {
		if g := (got{j.Needs, j.Dependencies}); !reflect.DeepEqual(g, want[j.Name]) {
			t.Errorf("%s: got %+v, want %+v", j.Name, g, want[j.Name])
		}
	}
}

// needs: and rules:needs are read the same way: each form is checked in both.
func TestParseNeededJobs(t *testing.T) {
	const shared = `.lists:
  tested: [test, {job: lint, optional: true}]
  one: test
`
	tests := []struct {
		name  string
		needs string
		want  []Need
	}{
		{"string", "[test]", []Need{{Job: "test"}}},
		{"job", "[{job: test, artifacts: false}]", []Need{{Job: "test"}}},
		{"optional", "[{job: test, optional: true}]", []Need{{Job: "test", Optional: true}}},
		{"not optional", "[{job: test, optional: false}]", []Need{{Job: "test"}}},
		{"both", "[{job: test, optional: true}, test]", []Need{{Job: "test", Optional: true}, {Job: "test"}}},
		{"one mapping, not in a list", "{job: test}", []Need{{Job: "test"}}},
		{"other pipeline", "[{pipeline: $UPSTREAM, job: test}, build]", []Need{{Job: "build"}}},
		{"other project", "[{project: group/app, job: test, ref: main}, build]", []Need{{Job: "build"}}},
		{"reference as the list", "!reference [.lists, tested]", []Need{{Job: "test"}, {Job: "lint", Optional: true}}},
		{"reference in the list", "[build, !reference [.lists, tested]]", []Need{{Job: "build"}, {Job: "test"}, {Job: "lint", Optional: true}}},
		{"reference to a name", "[!reference [.lists, one]]", []Need{{Job: "test"}}},
		{"unresolved reference", "[!reference [.missing], build]", []Need{{Job: "build"}}},
		{"malformed items", "[3, null, true, {}, {job: 3}, {job: [test]}, {optional: true}, build]", []Need{{Job: "build"}}},
		{"malformed optional", `[{job: test, optional: "true"}]`, []Need{{Job: "test"}}},
		{"empty", "[]", nil},
		{"null", "", nil},
		{"number", "3", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Parse([]byte(shared +
				".parent:\n  needs: " + tt.needs + "\n" +
				".rules:\n  rules:\n    - when: always\n      needs: " + tt.needs + "\n" +
				"own:\n  needs: " + tt.needs + "\n" +
				"inherited:\n  extends: .parent\n" +
				"rule:\n  rules:\n    - if: $A\n    - if: $B\n      needs: " + tt.needs + "\n" +
				"inherited-rule:\n  extends: .rules\n" +
				"referenced-rule:\n  rules:\n    - !reference [.rules, rules]\n"))
			if len(p.Jobs) != 5 {
				t.Fatalf("got %d jobs, problems %+v", len(p.Jobs), p.Problems)
			}
			for _, j := range p.Jobs {
				job, rule := j.NeededJobs, []Need(nil)
				for _, r := range j.Rules {
					rule = append(rule, r.NeededJobs...)
				}
				if j.HasRules {
					job, rule = rule, job
				}
				if !reflect.DeepEqual(job, tt.want) || rule != nil {
					t.Errorf("%s: got %+v, want %+v; the other keyword got %+v, want none", j.Name, job, tt.want, rule)
				}
			}
		})
	}
}

func TestParseNoNeededJobs(t *testing.T) {
	j := Parse([]byte("a:\n  script: [x]\n  rules: [{when: always}]\n")).Jobs[0]
	if j.NeededJobs != nil || j.Rules[0].NeededJobs != nil {
		t.Errorf("job needs %+v, rule needs %+v, want none", j.NeededJobs, j.Rules[0].NeededJobs)
	}
}

// Lists of references to lists double at each level: the value of each
// reference is read once, so that a small file cannot expand into millions of
// needs. Only the two references to .l0 name a job.
func TestParseNeededJobsOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString(".l0:\n  l: [test]\n")
	for i := 1; i <= 16; i++ {
		fmt.Fprintf(&b, ".l%d:\n  l: [!reference [.l%d, l], !reference [.l%[2]d, l]]\n", i, i-1)
	}
	b.WriteString("a:\n  needs: !reference [.l16, l]\n")
	got := Parse([]byte(b.String())).Jobs[0].NeededJobs
	if len(got) != 2 || got[0] != (Need{Job: "test"}) {
		t.Errorf("got %d needs, want test twice", len(got))
	}
}
