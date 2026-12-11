package pipewise_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// TestExternalModule builds testdata/external/main.go as a program of its
// own module, which imports this checkout through a replace directive, and
// checks that it prints the golden reports of `pipewise lint --format json`
// (the GitLab ones with --skip-branch-pipelines-for-mrs false).
// It needs the go command and the dependencies in the module cache: it never
// reaches the network.
func TestExternalModule(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program: skipped with -short")
	}
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not installed")
	}
	checkout, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	goMod := "module example.com/external\n\ngo 1.26.0\n\n" +
		"require github.com/damienaulombard/pipewise v0.0.0\n\n" +
		"replace github.com/damienaulombard/pipewise => " + strconv.Quote(filepath.ToSlash(checkout)) + "\n"
	for name, data := range map[string][]byte{
		"go.mod":  []byte(goMod),
		"go.sum":  readFixture(t, "go.sum"),
		"main.go": readFixture(t, "testdata", "external", "main.go"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "external")
	build := exec.CommandContext(t.Context(), gocmd, "build", "-o", bin, ".")
	build.Dir = dir
	build.Env = append(os.Environ(),
		"GOFLAGS=-mod=mod", "GOPROXY=off", "GOSUMDB=off", "GOWORK=off", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build of the external program: %v\n%s", err, out)
	}

	tests := []struct {
		golden string
		args   []string
	}{
		{"all-rules.json", []string{"-skip-branch-pipelines-for-mrs=false", filepath.Join("testdata", "report", "all-rules.gitlab-ci.yml"), ".gitlab-ci.yml"}},
		{"clean.json", []string{"-skip-branch-pipelines-for-mrs=false", filepath.Join("testdata", "report", "clean.gitlab-ci.yml"), ".gitlab-ci.yml"}},
		{"workflow.json", []string{filepath.Join(actionsRepo, ".github", "workflows", "report.yml"), ".github/workflows/report.yml", actionsRepo}},
	}
	for _, tt := range tests {
		t.Run(tt.golden, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			run := exec.CommandContext(t.Context(), bin, tt.args...)
			run.Stdout, run.Stderr = &stdout, &stderr
			if err := run.Run(); err != nil {
				t.Fatalf("external program: %v\n%s", err, stderr.Bytes())
			}
			want := readFixture(t, "testdata", "report", tt.golden)
			if !bytes.Equal(stdout.Bytes(), want) {
				t.Errorf("output differs from testdata/report/%s:\n--- got\n%s\n--- want\n%s", tt.golden, stdout.Bytes(), want)
			}
		})
	}
}
