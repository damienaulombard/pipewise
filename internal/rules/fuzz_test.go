package rules

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/damienaulombard/pipewise/internal/eval"
)

// workflowSeeds are the inputs of TestAnalyzeWorkflowNeverPanics.
var workflowSeeds = []string{"", ":", "on: [", "- a\n", "on: push\njobs: 3\n", "jobs:\n  a: *x\n"}

// addSeeds gives f every YAML file of the test data, GitHub Actions
// workflows included (for Analyze they are just more YAML), and the inputs
// of TestAnalyzeWorkflowNeverPanics.
func addSeeds(f *testing.F) {
	f.Helper()
	err := filepath.WalkDir(filepath.Join("..", "..", "testdata"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f.Add(data)
		return nil
	})
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range workflowSeeds {
		f.Add([]byte(s))
	}
}

// FuzzAnalyze checks that no GitLab configuration makes Analyze panic: an
// invalid one becomes a finding. `go test` runs the seeds; explore further
// with `go test -fuzz=FuzzAnalyze ./internal/rules`.
func FuzzAnalyze(f *testing.F) {
	addSeeds(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		for _, skip := range []eval.Truth{eval.True, eval.False, eval.Unknown} {
			if o := Analyze(data, eval.Options{DefaultBranch: "main", SkipBranchPipelinesForMRs: skip}); o == nil {
				t.Fatalf("SkipBranchPipelinesForMRs %v: Analyze returned nil", skip)
			}
		}
	})
}

// FuzzAnalyzeWorkflow checks that no GitHub Actions workflow makes
// AnalyzeWorkflow panic: an invalid one becomes a finding. `go test` runs
// the seeds; explore further with
// `go test -fuzz=FuzzAnalyzeWorkflow ./internal/rules`.
func FuzzAnalyzeWorkflow(f *testing.F) {
	addSeeds(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		if o := AnalyzeWorkflow(data, nil, eval.Options{DefaultBranch: "main"}); o == nil {
			t.Fatal("AnalyzeWorkflow returned nil")
		}
	})
}

// maxWorkflowJobs is the bound on the jobs evaluated for one workflow:
// maxWorkflowJobs of internal/eval/actions_jobs.go, unexported there.
const maxWorkflowJobs = 256

// callTreeInput writes a call tree as one input of FuzzAnalyzeWorkflowCalls:
// documents w0 to w<levels>, each calling the next from width jobs, the last
// running width plain jobs. It follows callTree of
// internal/eval/actions_jobs_test.go.
func callTreeInput(levels, width int) []byte {
	var docs []string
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
		docs = append(docs, b.String())
	}
	return []byte(strings.Join(docs, "---\n"))
}

// callInput is an input of FuzzAnalyzeWorkflowCalls: the analysed workflow
// calls ref, and w1 is served as a workflow that calls itself when ref says so.
func callInput(ref string) []byte {
	return []byte("on: push\njobs:\n  c:\n    uses: " + ref + "\n")
}

// FuzzAnalyzeWorkflowCalls checks AnalyzeWorkflow on a workflow that calls
// reusable workflows of its repository. The input is split on the lines that
// are exactly `---`: document 0 is the analysed workflow, document i is the
// file .github/workflows/w<i>.yml, any other name does not exist. It checks
// that the jobs evaluated stay within the bound, and that every name given
// to the read function is a valid io/fs path with no backslash or colon.
// `go test` runs the seeds; explore further with
// `go test -fuzz=FuzzAnalyzeWorkflowCalls ./internal/rules`.
func FuzzAnalyzeWorkflowCalls(f *testing.F) {
	addSeeds(f)
	f.Add(callTreeInput(3, 8))
	f.Add(callTreeInput(10, 8))
	for _, ref := range []string{"./../etc/passwd.yml", ".//etc/passwd", `./a\b.yml`, "./C:/w1.yml"} {
		f.Add(callInput(ref))
	}
	f.Add([]byte(string(callInput("./.github/workflows/w1.yml")) + "---\n" + string(callInput("./.github/workflows/w1.yml"))))

	f.Fuzz(func(t *testing.T, data []byte) {
		var docs []string
		var cur []string
		for _, line := range strings.SplitAfter(string(data), "\n") {
			if strings.TrimSuffix(line, "\n") == "---" {
				docs = append(docs, strings.Join(cur, ""))
				cur = nil
				continue
			}
			cur = append(cur, line)
		}
		docs = append(docs, strings.Join(cur, ""))

		var names []string
		read := func(name string) ([]byte, error) {
			names = append(names, name)
			for i := 1; i < len(docs); i++ {
				if name == fmt.Sprintf(".github/workflows/w%d.yml", i) {
					return []byte(docs[i]), nil
				}
			}
			return nil, fs.ErrNotExist
		}
		o := AnalyzeWorkflow([]byte(docs[0]), read, eval.Options{DefaultBranch: "main"})
		if o == nil {
			t.Fatal("AnalyzeWorkflow returned nil")
		}
		if len(o.ActionsJobs) > maxWorkflowJobs {
			t.Fatalf("%d jobs evaluated, more than %d", len(o.ActionsJobs), maxWorkflowJobs)
		}
		for _, name := range names {
			if !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) {
				t.Fatalf("read function called with %q", name)
			}
		}
	})
}
