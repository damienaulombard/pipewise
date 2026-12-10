package rules

import (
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
// AnalyzeWorkflow panic: an invalid one becomes a finding, and every outcome
// carries the not-evaluated finding. `go test` runs the seeds; explore
// further with `go test -fuzz=FuzzAnalyzeWorkflow ./internal/rules`.
func FuzzAnalyzeWorkflow(f *testing.F) {
	addSeeds(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		o := AnalyzeWorkflow(data, nil)
		if o == nil {
			t.Fatal("AnalyzeWorkflow returned nil")
		}
		for _, fd := range o.Findings {
			if fd.Rule == KindNotEvaluated {
				return
			}
		}
		t.Fatalf("no %s finding in %+v", KindNotEvaluated, o.Findings)
	})
}
