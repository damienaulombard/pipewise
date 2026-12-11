package pipewise_test

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/damienaulombard/pipewise"
)

// Analyse a GitLab CI configuration and print each finding and the verdicts
// of each job.
func ExampleAnalyze() {
	src := []byte(`test:
  script: go test ./...
  interruptible: true
`)
	report, err := pipewise.Analyze(src, pipewise.Options{File: ".gitlab-ci.yml"})
	if err != nil {
		panic(err) // only invalid options are an error
	}
	for _, f := range report.Findings {
		fmt.Printf("%s:%d: %s %s (job %s)\n", report.File, f.Line, f.Severity, f.Rule, f.Job)
	}
	for _, j := range report.Jobs {
		fmt.Printf("%s: merge request %s, default branch %s, tag %s\n",
			j.Name, j.Verdicts.MergeRequest, j.Verdicts.DefaultBranch, j.Verdicts.Tag)
	}
	// Output:
	// .gitlab-ci.yml:1: warning no-rules (job test)
	// .gitlab-ci.yml:1: error redundant-job (job test)
	// test: merge request maybe, default branch runs, tag runs
}

// Analyse a GitHub Actions workflow. The file name says it is one, as
// --platform auto does; ReadFile reads the local reusable workflows it calls.
func ExampleAnalyze_gitHubActions() {
	src := []byte(`on: [pull_request, push]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: go test ./...
  build:
    uses: ./.github/workflows/build.yml
`)
	report, err := pipewise.Analyze(src, pipewise.Options{
		File: ".github/workflows/ci.yml",
		ReadFile: func(name string) ([]byte, error) {
			if name != ".github/workflows/build.yml" {
				return nil, os.ErrNotExist
			}
			return []byte(`on: workflow_call
jobs:
  compile:
    if: github.event_name == 'pull_request'
    runs-on: ubuntu-latest
    steps:
      - run: go build ./...
`), nil
		},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(report.Platform, report.Summary)
	for _, j := range report.Jobs {
		fmt.Println(j.Name, j.File, j.Verdicts)
	}
	// Output:
	// github-actions {1 0 0}
	// test  {runs runs runs}
	// build/compile .github/workflows/build.yml {runs skipped skipped}
}

// The report encodes as `pipewise lint --format json` prints it, once HTML
// escaping is off: suggestions hold placeholders such as <digest>.
func ExampleReport_json() {
	report, err := pipewise.Analyze([]byte("{}\n"), pipewise.Options{File: "ci.yml"})
	if err != nil {
		panic(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(report); err != nil {
		panic(err)
	}
	// Output:
	// {
	//   "schema": 1,
	//   "platform": "gitlab",
	//   "file": "ci.yml",
	//   "findings": [],
	//   "jobs": [],
	//   "summary": {
	//     "error": 0,
	//     "warning": 0,
	//     "info": 0
	//   }
	// }
}
