package rules

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/eval"
)

// indexOf evaluates a configuration and returns its needed-jobs index as
// job name → names of the jobs listed under it, in order.
func indexOf(t *testing.T, yaml string) map[string][]string {
	t.Helper()
	p := config.Parse([]byte(yaml))
	res := eval.Evaluate(p, eval.Options{DefaultBranch: "main"})
	got := map[string][]string{}
	for name, dependents := range NewNeededIndex(res.Jobs) {
		for _, d := range dependents {
			got[name] = append(got[name], d.Job.Name)
		}
	}
	return got
}

func TestNeededIndex(t *testing.T) {
	tests := map[string]struct {
		yaml string
		want map[string][]string
	}{
		"needs": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  needs: [build]\n",
			map[string][]string{"build": {"test"}},
		},
		"dependencies": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  dependencies: [build]\n",
			map[string][]string{"build": {"test"}},
		},
		"rules needs": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  rules:\n    - if: $X\n      needs: [build]\n",
			map[string][]string{"build": {"test"}},
		},
		"optional is not required": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  needs:\n    - job: build\n      optional: true\n" +
				"deploy:\n  script: [a]\n  rules:\n    - if: $X\n      needs:\n        - job: build\n          optional: true\n",
			map[string][]string{},
		},
		"optional false is required": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  needs:\n    - job: build\n      optional: false\n",
			map[string][]string{"build": {"test"}},
		},
		"one job in several lists is listed once": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  needs: [build]\n  dependencies: [build]\n" +
				"  rules:\n    - if: $X\n      needs: [build]\n    - if: $Y\n      needs: [build]\n",
			map[string][]string{"build": {"test"}},
		},
		"file order": {
			"build:\n  script: [a]\nz:\n  script: [a]\n  needs: [build]\na:\n  script: [a]\n  dependencies: [build]\n",
			map[string][]string{"build": {"z", "a"}},
		},
		"a job nobody needs has no entry": {
			"build:\n  script: [a]\nlint:\n  script: [a]\ntest:\n  script: [a]\n  needs: [build]\n",
			map[string][]string{"build": {"test"}},
		},
		"a key written twice is listed for each result": {
			"build:\n  script: [a]\ntest:\n  script: [a]\n  needs: [build]\ntest:\n  script: [b]\n  needs: [build]\n",
			map[string][]string{"build": {"test", "test"}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := indexOf(t, tt.yaml); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("index = %v, want %v", got, tt.want)
			}
		})
	}
}

// Many jobs inheriting the same needs: each needed job has exactly its
// dependents, once each, in file order.
func TestNeededIndexInherited(t *testing.T) {
	const needs, jobs = 20, 30
	var b strings.Builder
	var needed []string
	b.WriteString(".tpl:\n  needs:\n")
	for i := 0; i < needs; i++ {
		fmt.Fprintf(&b, "    - n%d\n", i)
		needed = append(needed, fmt.Sprintf("n%d", i))
	}
	for i := 0; i < needs; i++ {
		fmt.Fprintf(&b, "n%d:\n  script: [a]\n", i)
	}
	var users []string
	for i := 0; i < jobs; i++ {
		fmt.Fprintf(&b, "j%d:\n  extends: .tpl\n  script: [a]\n", i)
		users = append(users, fmt.Sprintf("j%d", i))
	}
	got := indexOf(t, b.String())
	if len(got) != needs {
		t.Errorf("%d entries, want %d: %v", len(got), needs, got)
	}
	for _, n := range needed {
		// n0..n19 extend nothing: they are not dependents of each other.
		if !reflect.DeepEqual(got[n], users) {
			t.Errorf("entry %s = %v, want %v", n, got[n], users)
		}
	}
	for _, u := range users {
		if _, ok := got[u]; ok {
			t.Errorf("job %s nobody needs has an entry", u)
		}
	}
}

// A key written twice is named once, but only when that result is kept: the
// first deploy shares no event with test beyond the kept one, the second and
// the third do. The parser keeps one job per written key; the results are
// built by hand because the evaluator gives them all the same verdicts.
func TestNeededByKeyWrittenTwice(t *testing.T) {
	const yaml = `test:
  script: [a]
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
deploy:
  script: [a]
  needs: [test]
`
	res := eval.Evaluate(config.Parse([]byte(yaml)), eval.Options{DefaultBranch: "main"})
	test, deploy := res.Jobs[0], res.Jobs[1]
	first, second := deploy, deploy
	first.Verdicts = [3]eval.Verdict{eval.Runs, eval.Skipped, eval.Skipped}
	second.Verdicts = [3]eval.Verdict{eval.Skipped, eval.Runs, eval.Skipped}
	third := deploy
	third.Verdicts = [3]eval.Verdict{eval.Skipped, eval.Runs, eval.Skipped}
	jobs := []eval.JobResult{test, first, second, third}
	got := RedundantNeededBy(NewNeededIndex(jobs), test)
	if want := []string{"deploy"}; !reflect.DeepEqual(got, want) {
		t.Errorf("needed by %v, want %v", got, want)
	}
}

// The index is built on first read only, and once: an analysis that reports
// no job never pays for it. The e2e job runs on one event only, so e2e-everywhere
// must not read the index before it knows it has something to report.
func TestAnalysisNeededIndexLazy(t *testing.T) {
	const quiet = "build:\n  script: [a]\n  rules:\n    - if: $CI_PIPELINE_SOURCE == \"merge_request_event\"\n" +
		"e2e:\n  script: [a]\n  rules:\n    - if: $CI_PIPELINE_SOURCE == \"merge_request_event\"\n"
	out, a := analyzeWith([]byte(quiet), eval.Options{DefaultBranch: "main"})
	for _, f := range out.Findings {
		if f.Rule == "redundant-job" || f.Rule == "no-rules" || f.Rule == "e2e-everywhere" {
			t.Fatalf("%s reports %q, the fixture must report none of them", f.Rule, f.Message)
		}
	}
	if a.builds != 0 {
		t.Errorf("index built %d times with no job reported, want 0", a.builds)
	}
	first, second := a.neededIndex(), a.neededIndex()
	if a.builds != 1 {
		t.Errorf("index built %d times after two reads, want 1", a.builds)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("reads differ: %v, %v", first, second)
	}
}
