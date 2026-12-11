package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func workflow(name string) string {
	return filepath.Join("..", "..", "testdata", "actions", ".github", "workflows", name)
}

func TestDetectPlatform(t *testing.T) {
	tests := []struct {
		flag, path, want string
	}{
		{"auto", ".github/workflows/ci.yml", platformGitHub},
		{"auto", "repo/.github/workflows/ci.yaml", platformGitHub},
		{"auto", ".gitlab-ci.yml", platformGitLab},
		{"auto", "-", platformGitLab},
		{"auto", "ci/workflows/ci.yml", platformGitLab},
		{"gitlab", ".github/workflows/ci.yml", platformGitLab},
		{"github", "-", platformGitHub},
		{"github", "ci.yml", platformGitHub},
	}
	for _, tt := range tests {
		got, err := detectPlatform(tt.flag, filepath.FromSlash(tt.path))
		if err != nil || got != tt.want {
			t.Errorf("detectPlatform(%q, %q) = %q, %v; want %q", tt.flag, tt.path, got, err, tt.want)
		}
	}
	if _, err := detectPlatform("circleci", "x"); err == nil ||
		err.Error() != `--platform must be auto, gitlab or github, not "circleci"` {
		t.Errorf("bad flag: %v", err)
	}
}

func TestLintWorkflow(t *testing.T) {
	remote, caller, invalid := workflow("remote.yml"), workflow("caller.yml"), workflow("invalid.yml")
	tests := []struct {
		name     string
		stdin    string
		args     []string
		code     int
		contains []string
		absent   []string
	}{
		{"no redundant job", "", []string{"lint", workflow("simple.yml")}, exitOK,
			[]string{": no findings."}, nil},
		{"redundant job", "", []string{"lint", workflow("two-events.yml")}, exitFindings,
			[]string{workflow("two-events.yml") + ":7: error redundant-job", "if: github.event_name == 'pull_request'"}, nil},
		{"--default-branch names the branch of the fix", "", []string{"lint", "--default-branch", "trunk", "--fail-on", "none", remote}, exitOK,
			[]string{"if: github.ref == 'refs/heads/trunk'"}, nil},
		{"job of a local reusable workflow", "", []string{"lint", caller}, exitFindings,
			[]string{".github/workflows/reusable.yml:4: error redundant-job", `Job "build/compile"`, `Job "deploy/compile"`},
			[]string{"unresolved-workflow"}},
		{"remote reusable workflow", "", []string{"lint", "--fail-on", "warning", remote}, exitFindings,
			[]string{remote + ":5: warning unresolved-workflow", "acme/ci/.github/workflows/build.yml@v2"}, nil},
		{"invalid workflow", "", []string{"lint", invalid}, exitFindings,
			[]string{invalid + ":4: error parse-error", "GitHub would reject"}, nil},
		{"json report", "", []string{"lint", "--format", "json", caller}, exitFindings,
			[]string{"{\n  \"schema\": 1,\n  \"platform\": \"github-actions\",\n", `"rule": "redundant-job"`,
				`"file": ".github/workflows/reusable.yml"`, `"name": "build/compile"`},
			[]string{`"platform": "gitlab"`}},
		{"json report with --platform gitlab", "", []string{"lint", "--format", "json", "--platform", "gitlab", "--fail-on", "none", caller}, exitOK,
			[]string{"{\n  \"schema\": 1,\n  \"platform\": \"gitlab\",\n"}, []string{"github-actions"}},
		{"stdin with --platform github", "on: push\njobs:\n  a:\n    uses: ./.github/workflows/reusable.yml\n",
			[]string{"lint", "--platform", "github", "-"}, exitOK,
			[]string{"<stdin>:4: warning unresolved-workflow", "the repository is unknown"}, nil},
		{"stdin is GitLab by default", "on: push\n", []string{"lint", "-"}, exitFindings,
			[]string{`job "on" must be a mapping`, "GitLab would reject"}, nil},
		{"--platform gitlab on a workflow file", "", []string{"lint", "--platform", "gitlab", "--fail-on", "none", caller}, exitOK,
			[]string{"GitLab would reject"}, []string{"build/compile"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pipewise(t, tt.stdin, tt.args...)
			if r.code != tt.code || r.stderr != "" {
				t.Errorf("exit %d, want %d; stderr %q\n%s", r.code, tt.code, r.stderr, r.stdout)
			}
			for _, s := range tt.contains {
				if !strings.Contains(r.stdout, s) {
					t.Errorf("report lacks %q:\n%s", s, r.stdout)
				}
			}
			for _, s := range tt.absent {
				if strings.Contains(r.stdout, s) {
					t.Errorf("report has %q:\n%s", s, r.stdout)
				}
			}
		})
	}
}

func TestLintWorkflowOutsideWorkflowsDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ci.yml")
	if err := os.WriteFile(path, []byte("on: push\njobs:\n  a:\n    uses: ./.github/workflows/x.yml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := pipewise(t, "", "lint", "--platform", "github", path)
	if r.code != exitOK || !strings.Contains(r.stdout, "the repository is unknown") {
		t.Errorf("exit %d\n%s", r.code, r.stdout)
	}
}

func TestPlatformErrors(t *testing.T) {
	for _, args := range [][]string{
		{"lint", "--platform", "circleci", workflow("simple.yml")},
		{"explain", "--platform", "circleci", "test", workflow("simple.yml")},
	} {
		r := pipewise(t, "", args...)
		if r.code != exitError || r.stderr != "pipewise: --platform must be auto, gitlab or github, not \"circleci\"\n" || r.stdout != "" {
			t.Errorf("%v: exit %d, stderr %q, stdout %q", args, r.code, r.stderr, r.stdout)
		}
	}
}

func TestExplainWorkflow(t *testing.T) {
	golden := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "explain", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// The goldens name the workflow from the repository root.
	t.Chdir(filepath.Join("..", "..", "testdata", "actions"))
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"text", []string{"explain", "test", ".github/workflows/two-events.yml"}, golden("actions-test.txt")},
		{"json", []string{"explain", "--format", "json", "test", ".github/workflows/two-events.yml"}, golden("actions-test.json")},
		{"job of a local reusable workflow", []string{"explain", "release/upload", ".github/workflows/call-if.yml"},
			golden("actions-release-upload.txt")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pipewise(t, "", tt.args...)
			if r.code != exitOK || r.stderr != "" || r.stdout != tt.want {
				t.Errorf("exit %d, stderr %q\n--- got\n%s\n--- want\n%s", r.code, r.stderr, r.stdout, tt.want)
			}
		})
	}
}

func TestExplainWorkflowErrors(t *testing.T) {
	simple, invalid, caller, remote := workflow("simple.yml"), workflow("invalid.yml"), workflow("caller.yml"), workflow("remote.yml")
	tests := []struct {
		name   string
		stdin  string
		args   []string
		stderr string
	}{
		{"unknown job", "", []string{"explain", "nope", simple}, `no job "nope" in ` + simple},
		{"job calling a local reusable workflow", "", []string{"explain", "build", caller},
			`job "build" calls a reusable workflow: explain its jobs, build/compile`},
		{"job calling a remote reusable workflow", "", []string{"explain", "shared", remote},
			`job "shared" is not analysed: uses: acme/ci/.github/workflows/build.yml@v2 is a workflow in another repository; ` +
				`pipewise does not fetch it, so its jobs are not analysed`},
		{"invalid workflow", "", []string{"explain", "a", "--platform", "github", "-"},
			`no job "a" in <stdin>: the workflow is empty`},
		{"job that is not a mapping", "on: push\njobs:\n  a: x\n", []string{"explain", "a", "--platform", "github", "-"},
			`job "a" is not analysed: job "a" must be a mapping`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pipewise(t, tt.stdin, tt.args...)
			if r.code != exitError || r.stderr != "pipewise: "+tt.stderr+"\n" || r.stdout != "" {
				t.Errorf("exit %d, stderr %q, want %q; stdout %q", r.code, r.stderr, tt.stderr, r.stdout)
			}
		})
	}
	// A job with a problem still gets its verdicts.
	if r := pipewise(t, "", "explain", "no-runner", invalid); r.code != exitOK || !strings.Contains(r.stdout, `Job "no-runner"`) {
		t.Errorf("job with a problem: exit %d, stderr %q", r.code, r.stderr)
	}
}
