package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
)

// actionsRoot is the fixture repository of GitHub Actions workflows.
var actionsRoot = filepath.Join("..", "..", "testdata", "actions")

func parseWorkflowFixture(t *testing.T, name string) *actions.Workflow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(actionsRoot, ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return actions.Parse(data, actions.DirReader(actionsRoot))
}

// verdictLine writes a job's verdicts as "name@file: mr default tag".
func verdictLine(jr ActionsJobResult) string {
	name := jr.Name
	if jr.File != "" {
		name += "@" + jr.File
	}
	return name + ": " + jr.On(MergeRequest).String() + " " + jr.On(DefaultBranch).String() + " " + jr.On(Tag).String()
}

func TestEvaluateWorkflowVerdicts(t *testing.T) {
	const reusable = ".github/workflows/reusable.yml"
	const publish = ".github/workflows/publish.yml"
	tests := []struct {
		file string
		want []string
	}{
		{"two-events.yml", []string{"test: runs runs skipped"}},
		{"single-event.yml", []string{"test: runs skipped skipped"}},
		{"maybe.yml", []string{"test: runs maybe skipped"}},
		{"e2e.yml", []string{"e2e: runs runs runs"}},
		{"simple.yml", []string{"test: runs maybe maybe", "release: skipped skipped maybe"}},
		{"needs.yml", []string{
			"release: skipped skipped runs",
			// A skipped needed job skips the job, unless a status function
			// lets it continue.
			"after: skipped skipped runs",
			"after-success: skipped skipped runs",
			"after-always: runs runs runs",
			"after-failure: maybe maybe skipped",
			"check: maybe maybe maybe",
			"after-check: maybe maybe maybe",
			"after-check-always: skipped runs runs",
			"after-cancelled: maybe maybe skipped",
			// failure() or cancelled() wins over always(): maybe.
			"after-always-failure: maybe maybe skipped",
		}},
		{"caller.yml", []string{
			"build/compile@" + reusable + ": runs runs runs",
			"deploy/compile@" + reusable + ": runs runs runs",
		}},
		{"call-if.yml", []string{
			"release/build@" + publish + ": skipped skipped runs",
			"release/upload@" + publish + ": skipped skipped runs",
			"notify: skipped skipped runs",
		}},
		{"nested.yml", []string{"outer/middle/compile@" + reusable + ": runs skipped skipped"}},
		// The jobs of a workflow pipewise did not read get no verdict.
		{"remote.yml", []string{"local: skipped runs runs"}},
		{"invalid.yml", []string{
			"no-runner: skipped runs runs",
			"bad-step: skipped runs runs",
			"good: skipped runs runs",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			res := EvaluateWorkflow(parseWorkflowFixture(t, tt.file), "main")
			var got []string
			for _, jr := range res.Jobs {
				got = append(got, verdictLine(jr))
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("verdicts:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if len(res.Problems) != 0 {
				t.Errorf("problems: %+v", res.Problems)
			}
		})
	}
}

// reasonLine writes a reason on one line.
func reasonLine(r ActionsReason) string {
	var b strings.Builder
	b.WriteString("on " + r.Event + ": " + r.Trigger.Verdict.String())
	if r.Trigger.Trigger != nil {
		b.WriteString(" @" + strconv.Itoa(r.Trigger.Trigger.Line))
	}
	if r.Trigger.Filter != "" {
		b.WriteString(" " + r.Trigger.Filter + " " + r.Trigger.Pattern)
	}
	for _, i := range r.Ifs {
		b.WriteString("; if " + i.Job + " " + i.File + ":" + strconv.Itoa(i.Line) + " " + i.Expr + " = " + i.Truth.String())
	}
	for _, n := range r.Needs {
		b.WriteString("; needs " + n.Job + " " + n.Verdict.String())
	}
	if !r.Sure {
		b.WriteString("; unsure")
	}
	if r.Unknowns != nil {
		b.WriteString("; unknowns " + strings.Join(r.Unknowns, ", "))
	}
	return b.String()
}

func TestEvaluateWorkflowReasons(t *testing.T) {
	const publish = ".github/workflows/publish.yml"
	tests := []struct {
		file, job string
		ev        Event
		want      string
	}{
		{"two-events.yml", "test", Tag, "on push: skipped @3 branches "},
		{"two-events.yml", "test", DefaultBranch, "on push: runs @3 branches main"},
		{"maybe.yml", "test", DefaultBranch, "on push: maybe @3 paths ; unsure; unknowns on.push.paths"},
		{"single-event.yml", "test", DefaultBranch, "on push: runs @1; if test :5 github.event_name == 'pull_request' = false"},
		{"needs.yml", "after", MergeRequest,
			"on pull_request: runs @1; needs release skipped"},
		{"needs.yml", "after-always", MergeRequest,
			"on pull_request: runs @1; if after-always :22 always() = true; needs release skipped"},
		{"needs.yml", "after-failure", MergeRequest,
			"on pull_request: runs @1; if after-failure :28 ${{ failure() }} = false; needs release skipped; unsure; unknowns failure()"},
		{"needs.yml", "after-failure", Tag,
			"on push: runs @1; if after-failure :28 ${{ failure() }} = false; needs release runs"},
		{"needs.yml", "after-cancelled", DefaultBranch,
			"on push: runs @1; if after-cancelled :50 cancelled() = false; needs release skipped; unsure; unknowns cancelled()"},
		{"needs.yml", "after-always-failure", MergeRequest,
			"on pull_request: runs @1; if after-always-failure :56 always() && failure() = false; needs release skipped; unsure; unknowns failure()"},
		{"needs.yml", "check", Tag,
			"on push: runs @1; if check :33 env.CHECK == 'yes' = unknown; unsure; unknowns env.check"},
		{"needs.yml", "after-check", Tag,
			"on push: runs @1; needs check maybe; unsure; unknowns needs.check"},
		{"needs.yml", "after-check-always", MergeRequest,
			"on pull_request: runs @1; if after-check-always :44 always() && github.event_name != 'pull_request' = false; needs check maybe"},
		{"call-if.yml", "release/upload", Tag,
			"on push: runs @1; if release :5 startsWith(github.ref, 'refs/tags/') = true; if release/upload " + publish +
				":10 github.event_name == 'push' = true; needs release/build runs"},
		{"call-if.yml", "release/build", MergeRequest,
			"on pull_request: runs @1; if release :5 startsWith(github.ref, 'refs/tags/') = false"},
		{"simple.yml", "release", Tag,
			"on push: maybe @5 tags ; if release :19 startsWith(github.ref, 'refs/tags/') = true; needs test maybe; unsure; unknowns on.push.tags, needs.test"},
	}
	for _, tt := range tests {
		t.Run(tt.file+" "+tt.job+" "+tt.ev.String(), func(t *testing.T) {
			res := EvaluateWorkflow(parseWorkflowFixture(t, tt.file), "main")
			for _, jr := range res.Jobs {
				if jr.Name != tt.job {
					continue
				}
				if got := reasonLine(jr.Reasons[tt.ev]); got != tt.want {
					t.Errorf("reason:\n%s\nwant\n%s", got, tt.want)
				}
				return
			}
			t.Fatalf("no job %s", tt.job)
		})
	}
}

func TestEvaluateWorkflowNoTrigger(t *testing.T) {
	w := actions.Parse([]byte("on: schedule\njobs:\n  a:\n    runs-on: x\n    steps: [{run: a}]\n"), nil)
	res := EvaluateWorkflow(w, "main")
	if got := verdictLine(res.Jobs[0]); got != "a: skipped skipped skipped" {
		t.Errorf("verdicts = %s", got)
	}
	if got := reasonLine(res.Jobs[0].Reasons[MergeRequest]); got != "on pull_request: skipped" {
		t.Errorf("reason = %s", got)
	}
}

func TestEvaluateWorkflowInvalidIf(t *testing.T) {
	src := "on: [pull_request, push]\njobs:\n" +
		"  a:\n    if: github.ref ==\n    uses: ./.github/workflows/bad-if.yml\n" +
		"  b:\n    if: github.ref ==\n    runs-on: x\n    steps: [{run: a}]\n" +
		"  d:\n    uses: ./.github/workflows/bad-if.yml\n"
	read := func(string) ([]byte, error) {
		return []byte("on: workflow_call\njobs:\n  c:\n    if: (\n    runs-on: x\n    steps: [{run: a}]\n"), nil
	}
	res := EvaluateWorkflow(actions.Parse([]byte(src), read), "main")
	var got []string
	for _, jr := range res.Jobs {
		got = append(got, verdictLine(jr)+" | "+strings.Join(jr.Reasons[Tag].Unknowns, ", "))
	}
	want := []string{
		"a/c@.github/workflows/bad-if.yml: maybe maybe maybe | an invalid if:",
		"b: maybe maybe maybe | an invalid if:",
		"d/c@.github/workflows/bad-if.yml: maybe maybe maybe | an invalid if:",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("verdicts:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Each invalid if: is reported once, however many jobs call its
	// workflow.
	wantProblems := []WorkflowProblem{
		{Problem: config.Problem{Kind: config.KindParseError, Job: "a", Line: 4,
			Message: `invalid if: of job "a": position 13: unexpected end of expression`}},
		{Problem: config.Problem{Kind: config.KindParseError, Job: "a/c", Line: 4,
			Message: `invalid if: of job "c": position 1: unexpected end of expression`}, File: ".github/workflows/bad-if.yml"},
		{Problem: config.Problem{Kind: config.KindParseError, Job: "b", Line: 7,
			Message: `invalid if: of job "b": position 13: unexpected end of expression`}},
	}
	if !reflect.DeepEqual(res.Problems, wantProblems) {
		t.Errorf("problems:\n%+v\nwant\n%+v", res.Problems, wantProblems)
	}
}

func TestEvaluateWorkflowNeedsCycle(t *testing.T) {
	src := "on: push\njobs:\n" +
		"  a:\n    needs: b\n    runs-on: x\n    steps: [{run: a}]\n" +
		"  b:\n    needs: a\n    runs-on: x\n    steps: [{run: a}]\n"
	res := EvaluateWorkflow(actions.Parse([]byte(src), nil), "main")
	var got []string
	for _, jr := range res.Jobs {
		got = append(got, verdictLine(jr))
	}
	// GitHub rejects such needs; pipewise only refuses to decide.
	want := []string{"a: skipped maybe maybe", "b: skipped maybe maybe"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("verdicts = %v, want %v", got, want)
	}
}

func TestActionsExprCalls(t *testing.T) {
	tests := []struct {
		src, name string
		want      bool
	}{
		{"always()", "always", true},
		{"!always()", "always", true},
		{"success() || always()", "always", true},
		{"github.event_name == 'push' && always()", "always", true},
		{"github[format('{0}', always())]", "always", true},
		{"fromJSON(always()).x", "always", true},
		{"contains(github.ref, failure())", "failure", true},
		{"github.ref", "always", false},
		{"github['ref']", "always", false},
		{"github.event.commits.*.message", "always", false},
		{"fromJSON('{}').x", "always", false},
		{"success()", "always", false},
		{"true", "always", false},
	}
	for _, tt := range tests {
		x, err := ParseActionsExpr(tt.src)
		if err != nil {
			t.Fatalf("%q: %v", tt.src, err)
		}
		if got := x.calls(tt.name); got != tt.want {
			t.Errorf("%q calls %s = %v, want %v", tt.src, tt.name, got, tt.want)
		}
	}
}

// callTree writes, in a temporary repository, workflows w0 to w<levels>:
// each calls the next from width jobs, the last runs width plain jobs. It
// returns the reader of the repository and w0.
func callTree(t *testing.T, levels, width int) (actions.ReadFunc, []byte) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for n := 0; n <= levels; n++ {
		var b strings.Builder
		b.WriteString("on: push\njobs:\n")
		for i := range width {
			if n < levels {
				fmt.Fprintf(&b, "  j%d:\n    uses: ./.github/workflows/w%d.yml\n", i, n+1)
			} else {
				fmt.Fprintf(&b, "  j%d:\n    runs-on: x\n    steps: [{run: a}]\n", i)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("w%d.yml", n)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := actions.DirReader(root)
	data, err := read(".github/workflows/w0.yml")
	if err != nil {
		t.Fatal(err)
	}
	return read, data
}

// plainJobs is a workflow of n jobs that call nothing.
func plainJobs(n int) *actions.Workflow {
	w := &actions.Workflow{}
	for i := range n {
		w.Jobs = append(w.Jobs, &actions.Job{Name: fmt.Sprintf("j%d", i)})
	}
	return w
}

// calling is a workflow run on push whose only job calls w.
func calling(w *actions.Workflow) *actions.Workflow {
	return &actions.Workflow{
		Triggers: []actions.Trigger{{Event: "push"}},
		Jobs:     []*actions.Job{{Name: "call", Uses: &actions.Call{Workflow: w}}},
	}
}

// TestEvaluateWorkflowJobLimit checks that calls of reusable workflows are
// expanded up to a bounded number of jobs: the calls past it are reported
// and their jobs get no verdict.
func TestEvaluateWorkflowJobLimit(t *testing.T) {
	t.Run("partly expanded", func(t *testing.T) {
		// w0 has 8 jobs, each call of w1 adds 8 + 8×8 = 72: three fit in 256.
		read, data := callTree(t, 2, 8)
		res := EvaluateWorkflow(actions.Parse(data, read), "main")
		if len(res.Jobs) != 3*8*8 {
			t.Errorf("%d jobs, want %d", len(res.Jobs), 3*8*8)
		}
		var got []string
		for _, pb := range res.Problems {
			got = append(got, pb.Kind+" "+pb.Job+" "+strconv.Itoa(pb.Line)+" "+pb.File+": "+pb.Message)
		}
		var want []string
		for i := 3; i < 8; i++ {
			want = append(want, fmt.Sprintf("%s j%d %d : uses: ./.github/workflows/w1.yml: its 72 jobs would bring the jobs "+
				"of the analysed workflow past 256, the most pipewise evaluates; its jobs are not analysed",
				actions.KindUnresolvedWorkflow, i, 4+2*i))
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("problems:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
	t.Run("exactly the most", func(t *testing.T) {
		// The call itself is one of the 256 jobs.
		res := EvaluateWorkflow(calling(plainJobs(MaxWorkflowJobs-1)), "main")
		if len(res.Jobs) != MaxWorkflowJobs-1 || len(res.Problems) != 0 {
			t.Errorf("%d jobs, problems %+v; want %d jobs and no problem", len(res.Jobs), res.Problems, MaxWorkflowJobs-1)
		}
		res = EvaluateWorkflow(calling(plainJobs(MaxWorkflowJobs)), "main")
		if len(res.Jobs) != 0 || len(res.Problems) != 1 {
			t.Errorf("one more: %d jobs, problems %+v; want no job and one problem", len(res.Jobs), res.Problems)
		}
	})
	t.Run("exactly the most counted", func(t *testing.T) {
		// 1 job, and 999 calls that each count for 1 + 1000 jobs.
		w := plainJobs(1)
		thousand := plainJobs(1000)
		for i := range 999 {
			w.Jobs = append(w.Jobs, &actions.Job{Name: fmt.Sprintf("call%d", i), Uses: &actions.Call{Workflow: thousand}})
		}
		res := EvaluateWorkflow(calling(w), "main")
		if len(res.Problems) != 1 || !strings.Contains(res.Problems[0].Message, "its 1000000 jobs would bring") {
			t.Errorf("problems = %+v, want one with 1000000 jobs", res.Problems)
		}
	})
	t.Run("ten levels", func(t *testing.T) {
		// 8^9 jobs if every call were expanded.
		read, data := callTree(t, 9, 8)
		start := time.Now()
		res := EvaluateWorkflow(actions.Parse(data, read), "main")
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("took %v", d)
		}
		if len(res.Jobs) > MaxWorkflowJobs || len(res.Problems) != 8 {
			t.Fatalf("%d jobs, %d problems; want at most %d jobs and 8 problems", len(res.Jobs), len(res.Problems), MaxWorkflowJobs)
		}
		if msg := res.Problems[0].Message; !strings.Contains(msg, "its more than 1000000 jobs would bring") {
			t.Errorf("message = %q", msg)
		}
	})
}
