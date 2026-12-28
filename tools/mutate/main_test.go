package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mutant is one entry of a report, for the module example.com/m.
func mutant(pkg, status, line string) string {
	return mutantAt(pkg, status, line, "7", "INVERT_LOGICAL")
}

func mutantAt(pkg, status, line, column, kind string) string {
	return `{"id":"` + pkg + `/f.go:F:` + kind + `#1","package":"example.com/m/` + pkg +
		`","type":"` + kind + `","status":"` + status + `","line":` + line + `,"column":` + column + `}`
}

func reportOf(mutants ...string) string {
	return `{"go_module":"example.com/m","files":[{"file_name":"f.go","mutations":[` +
		strings.Join(mutants, ",") + `]},{"file_name":"empty.go"}]}`
}

func TestRun(t *testing.T) {
	// a: one killed, two lived; b: one killed, one not covered.
	report := reportOf(
		mutant("a", "KILLED", "1"), mutant("a", "LIVED", "12"), mutant("a", "LIVED", "3"),
		mutant("b", "KILLED", "1"), mutant("b", "NOT COVERED", "2"), mutant("b", "RUN TIMED OUT", "3"))
	tests := []struct {
		name   string
		report string
		args   []string
		code   int
		stdout []string
		stderr []string
	}{
		{
			name: "at the baseline", report: report, args: []string{"./a:2", "./b:0"}, code: 0,
			stdout: []string{
				"a: 1 killed, 2 lived (baseline 2), 0 timed out, 0 not covered\n" +
					"  LIVED a/f.go:3:7 INVERT_LOGICAL\n" +
					"  LIVED a/f.go:12:7 INVERT_LOGICAL\n",
				"b: 1 killed, 0 lived (baseline 0), 1 timed out, 1 not covered\n",
			},
		},
		{
			name: "one more than the baseline", report: report, args: []string{"./a:1", "./b:0"}, code: 1,
			stdout: []string{"LIVED a/f.go:3:7"},
			stderr: []string{"a: 2 surviving mutants, 1 allowed: add a test that fails on the new one"},
		},
		{
			name: "one package too many does not hide in another", report: report, args: []string{"./a:1", "./b:5"}, code: 1,
			stderr: []string{"a: 2 surviving mutants, 1 allowed"},
		},
		{
			name: "below the baseline", report: report, args: []string{"./a:3", "./b:0"}, code: 1,
			stderr: []string{"a: 2 surviving mutants, 3 in the baseline: lower it to 2"},
		},
		{
			name: "package with a trailing slash", report: report, args: []string{"./a/:2", "./b/:0"}, code: 0,
			stdout: []string{"a: 1 killed, 2 lived (baseline 2)"},
		},
		{
			name: "package without a mutant", report: report, args: []string{"./a:2", "./b:0", "./c:0"}, code: 1,
			stderr: []string{"c: no mutant in the report"},
		},
		{
			name: "package without a baseline", report: report, args: []string{"./a:2"}, code: 1,
			stderr: []string{"b: in the report without a baseline"},
		},
		{
			name: "mutant without a verdict", report: reportOf(mutant("a", "KILLED", "1"), mutant("a", "ERRORED", "2")),
			args: []string{"./a:0"}, code: 1,
			stderr: []string{"a/f.go:2:7 INVERT_LOGICAL: ERRORED, no verdict"},
		},
		{name: "invalid report", report: `{`, args: []string{"./a:0"}, code: 1, stderr: []string{"report.json"}},
		{name: "no baseline", report: report, code: 2, stderr: []string{"-report and at least one"}},
		{name: "baseline without a count", report: report, args: []string{"./a"}, code: 2, stderr: []string{`"./a"`}},
		{name: "baseline without a package", report: report, args: []string{":1"}, code: 2, stderr: []string{`":1"`}},
		{name: "negative count", report: report, args: []string{"./a:-1"}, code: 2, stderr: []string{`"./a:-1"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runReport(t, tt.report, tt.args...)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			for _, w := range tt.stdout {
				if !strings.Contains(stdout, w) {
					t.Errorf("stdout = %q, want it to contain %q", stdout, w)
				}
			}
			for _, w := range tt.stderr {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr = %q, want it to contain %q", stderr, w)
				}
			}
			if len(tt.stderr) == 0 && stderr != "" {
				t.Errorf("unexpected stderr: %q", stderr)
			}
		})
	}
}

// TestRunOutput pins the whole output, the order of the mutants included: by
// file, line, column, then kind.
func TestRunOutput(t *testing.T) {
	report := reportOf(
		mutantAt("a", "LIVED", "3", "9", "INVERT_LOGICAL"),
		mutantAt("a", "LIVED", "3", "7", "INVERT_LOGICAL"),
		mutantAt("a", "LIVED", "3", "7", "CONDITIONALS_BOUNDARY"),
		mutantAt("a", "LIVED", "12", "1", "INVERT_LOGICAL"),
		strings.ReplaceAll(mutantAt("a", "LIVED", "20", "1", "INVERT_LOGICAL"), "a/f.go", "a/b.go"))
	want := "a: 0 killed, 5 lived (baseline 5), 0 timed out, 0 not covered\n" +
		"  LIVED a/b.go:20:1 INVERT_LOGICAL\n" +
		"  LIVED a/f.go:3:7 CONDITIONALS_BOUNDARY\n" +
		"  LIVED a/f.go:3:7 INVERT_LOGICAL\n" +
		"  LIVED a/f.go:3:9 INVERT_LOGICAL\n" +
		"  LIVED a/f.go:12:1 INVERT_LOGICAL\n"
	code, stdout, stderr := runReport(t, report, "./a:5")
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit code %d, stdout:\n%s\nstderr: %q\nwant 0 and:\n%s", code, stdout, stderr, want)
	}
}

// TestRunProblemsSorted checks that the problems do not depend on the order
// of the arguments.
func TestRunProblemsSorted(t *testing.T) {
	_, _, stderr := runReport(t, reportOf(mutant("b", "LIVED", "1"), mutant("a", "LIVED", "1")), "./b:0", "./a:0")
	if a, b := strings.Index(stderr, "mutate: a:"), strings.Index(stderr, "mutate: b:"); a < 0 || b < a {
		t.Errorf("stderr = %q, want a before b", stderr)
	}
}

func TestRunStatuses(t *testing.T) {
	tests := []struct {
		status  string
		verdict bool
	}{
		{"KILLED", true},
		{"NOT COVERED", true},
		{"RUN TIMED OUT", true},
		{"NOT VIABLE", true},
		{"TIMED OUT", false},
		{"ERRORED", false},
		{"FLAKY", false},
		{"SKIPPED", false},
		{"RUNNABLE", false},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			code, _, stderr := runReport(t, reportOf(mutant("a", tt.status, "2")), "./a:0")
			if tt.verdict && (code != 0 || stderr != "") {
				t.Errorf("exit code %d, stderr %q, want 0 and nothing", code, stderr)
			}
			if want := "a/f.go:2:7 INVERT_LOGICAL: " + tt.status + ", no verdict"; !tt.verdict && (code != 1 || !strings.Contains(stderr, want)) {
				t.Errorf("exit code %d, stderr %q, want 1 and %q", code, stderr, want)
			}
		})
	}
}

func TestRunRootPackage(t *testing.T) {
	report := `{"go_module":"example.com/m","files":[{"mutations":[{"id":"f.go:F:INVERT_LOGICAL#1",` +
		`"package":"example.com/m","type":"INVERT_LOGICAL","status":"LIVED","line":3,"column":7}]}]}`
	code, stdout, stderr := runReport(t, report, ".:1")
	want := ".: 0 killed, 1 lived (baseline 1), 0 timed out, 0 not covered\n  LIVED f.go:3:7 INVERT_LOGICAL\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit code %d, stdout %q, stderr %q, want 0 and %q", code, stdout, stderr, want)
	}
}

// runReport runs the command on a report with this content.
func runReport(t *testing.T, content string, baselines ...string) (code int, stdout, stderr string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code = run(append([]string{"-report", path}, baselines...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunUsage(t *testing.T) {
	tests := []struct {
		name string
		args []string
		code int
	}{
		{"unknown flag", []string{"-nope"}, 2},
		{"no report", []string{"./a:0"}, 2},
		{"missing report", []string{"-report", filepath.Join(t.TempDir(), "none.json"), "./a:0"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			if stderr.Len() == 0 {
				t.Error("nothing on stderr")
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken") }

func TestRunBrokenOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte(reportOf(mutant("a", "KILLED", "1"))), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run([]string{"-report", path, "./a:0"}, brokenWriter{}, &stderr); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}
