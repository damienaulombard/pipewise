package pipewise_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// gateTarget is the single Makefile target that runs the 100 % coverage gate,
// mutateTarget the one that runs mutation testing.
const (
	gateTarget   = "cover-gate"
	mutateTarget = "mutate"
)

var (
	// coverPkgsLine matches the declaration of COVER_PKGS in the Makefile.
	coverPkgsLine = regexp.MustCompile(`(?m)^COVER_PKGS\s*:?=(.*)$`)
	// ruleLine matches a Makefile rule: a target, a colon, its prerequisites.
	// A variable assignment (`:=`) is not a rule.
	ruleLine = regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*:([^=].*|)$`)
)

// joinContinued joins the lines of a Makefile that end in a backslash.
func joinContinued(makefile string) string {
	return strings.ReplaceAll(makefile, "\\\n", " ")
}

// coverPkgs returns the packages listed in COVER_PKGS.
func coverPkgs(makefile string) []string {
	m := coverPkgsLine.FindStringSubmatch(joinContinued(makefile))
	if m == nil {
		return nil
	}
	return strings.Fields(m[1])
}

// rule is a Makefile rule: its prerequisites and its recipe, one string per
// recipe line (a recipe after `;` on the rule line included).
type rule struct {
	prereqs []string
	recipe  []string
}

// makeRules reads the rules of a Makefile, by target.
func makeRules(makefile string) map[string]*rule {
	rules := map[string]*rule{}
	var cur *rule
	for line := range strings.SplitSeq(joinContinued(makefile), "\n") {
		if strings.TrimSpace(line) == "" {
			continue // a blank line does not end a recipe
		}
		if strings.HasPrefix(line, "\t") {
			if cur != nil {
				cur.recipe = append(cur.recipe, strings.TrimSpace(line))
			}
			continue
		}
		m := ruleLine.FindStringSubmatch(line)
		if m == nil {
			cur = nil
			continue
		}
		body, _, _ := strings.Cut(m[2], "#") // a trailing comment is not a prerequisite
		deps, inline, hasInline := strings.Cut(body, ";")
		cur = &rule{prereqs: strings.Fields(deps)}
		if hasInline {
			cur.recipe = append(cur.recipe, strings.TrimSpace(inline))
		}
		rules[m[1]] = cur
	}
	return rules
}

// ciRuns reports whether a step of a job of the workflow runs `make` with the
// target or with `check`. The workflow is read as YAML: a commented
// step does not count.
func ciRuns(ci, target string) bool {
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if yaml.Unmarshal([]byte(ci), &wf) != nil {
		return false
	}
	for _, job := range wf.Jobs {
		for _, step := range job.Steps {
			for line := range strings.SplitSeq(step.Run, "\n") {
				fields := strings.Fields(line)
				if len(fields) == 0 || fields[0] != "make" {
					continue
				}
				if slices.Contains(fields[1:], target) || slices.Contains(fields[1:], "check") {
					return true
				}
			}
		}
	}
	return false
}

// hasGoSource reports whether dir holds at least one non-test .go file.
func hasGoSource(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			return true
		}
	}
	return false
}

// gateProblems returns what is wrong with the coverage gate, and whether
// `make check` or the CI no longer runs mutation testing, each problem
// naming the file to fix. root is the repository root.
func gateProblems(root, makefile, ci string) []string {
	var problems []string
	pkgs := coverPkgs(makefile)
	if len(pkgs) == 0 {
		problems = append(problems, "Makefile: COVER_PKGS is missing or empty")
	}
	for _, p := range pkgs {
		if !hasGoSource(filepath.Join(root, filepath.FromSlash(p))) {
			problems = append(problems, "Makefile: COVER_PKGS lists "+p+", which is not a directory of the repository holding a non-test .go file")
		}
	}

	rules := makeRules(makefile)
	for _, target := range []string{gateTarget, mutateTarget} {
		if check, ok := rules["check"]; !ok || !slices.Contains(check.prereqs, target) {
			problems = append(problems, "Makefile: the prerequisites of check do not include "+target)
		}
		if !ciRuns(ci, target) {
			problems = append(problems, ".github/workflows/ci.yml: no step runs make "+target+" (or make check)")
		}
	}
	for name, r := range rules {
		if name == gateTarget || !strings.HasPrefix(name, "cover-") {
			continue
		}
		for _, line := range r.recipe {
			if strings.Contains(line, "go test") && strings.Contains(line, "-coverprofile") {
				problems = append(problems, "Makefile: "+name+" runs go test -coverprofile itself: list the package in COVER_PKGS instead")
			}
		}
	}
	slices.Sort(problems)
	return problems
}

func TestCoverPkgs(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"several packages", "A := x\nCOVER_PKGS := ./a/ ./b/ .\nB := y\n", []string{"./a/", "./b/", "."}},
		{"recursive assignment", "COVER_PKGS = ./a/\n", []string{"./a/"}},
		{"missing", "A := x\n", nil},
		{"empty", "COVER_PKGS :=\n", nil},
		{"continued line", "COVER_PKGS := ./a/ \\\n  ./b/\n", []string{"./a/", "./b/"}},
		{"not at the start of the line", "# COVER_PKGS := ./a/\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coverPkgs(tt.in); !slices.Equal(got, tt.want) {
				t.Fatalf("coverPkgs = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMakeRules(t *testing.T) {
	mk := "V := 1\n.PHONY: a\ncheck: lint test cover-gate\n\techo one\n\techo two\n\ncover-eval: ; $(MAKE) cover-gate\nbare:\n"
	rules := makeRules(mk)
	if got := rules["check"].prereqs; !slices.Equal(got, []string{"lint", "test", "cover-gate"}) {
		t.Fatalf("check prereqs = %q", got)
	}
	if got := rules["check"].recipe; !slices.Equal(got, []string{"echo one", "echo two"}) {
		t.Fatalf("check recipe = %q", got)
	}
	if got := rules["cover-eval"].recipe; !slices.Equal(got, []string{"$(MAKE) cover-gate"}) {
		t.Fatalf("cover-eval recipe = %q", got)
	}
	if r, ok := rules["bare"]; !ok || len(r.prereqs) != 0 || len(r.recipe) != 0 {
		t.Fatalf("bare = %+v, %v", r, ok)
	}
	if _, ok := rules["V"]; ok {
		t.Fatal("a variable assignment was read as a rule")
	}
}

func TestCIRuns(t *testing.T) {
	wrap := func(steps string) string { return "jobs:\n  t:\n    steps:\n" + steps }
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"gate step", wrap("      - name: gate\n        run: make cover-gate\n"), true},
		{"check step", wrap("      - run: make check\n"), true},
		{"gate among targets", wrap("      - run: make test cover-gate\n"), true},
		{"block scalar", wrap("      - run: |\n          make cover-gate\n"), true},
		{"no gate", wrap("      - run: make test\n      - run: make tidy-check\n"), false},
		{"commented step", wrap("      # - run: make cover-gate\n      - run: make test\n"), false},
		{"not make", wrap("      - run: echo cover-gate\n"), false},
		{"no run", wrap("      - uses: actions/checkout@v7\n"), false},
		{"invalid yaml", "jobs: [", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ciRuns(tt.in, gateTarget); got != tt.want {
				t.Fatalf("ciRuns = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGateProblems(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"pkg/a/a.go", "pkg/tests_only/a_test.go", "root.go"} {
		path := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const (
		okMake = "COVER_PKGS := ./pkg/a/ .\ncheck: lint cover-gate mutate\ncover-gate:\n\tgo test -coverprofile=c.out $(COVER_PKGS)\ncover-eval: ; $(MAKE) cover-gate COVER_PKGS=./pkg/a/\n"
		okCI   = "jobs:\n  t:\n    steps:\n      - run: make cover-gate\n      - run: make mutate\n"
	)
	tests := []struct {
		name     string
		makefile string
		ci       string
		want     []string // substrings, one per expected problem
	}{
		{"all good", okMake, okCI, nil},
		{"no COVER_PKGS", strings.Replace(okMake, "COVER_PKGS := ./pkg/a/ .\n", "", 1), okCI, []string{"COVER_PKGS is missing"}},
		{"nonexistent package", strings.Replace(okMake, "./pkg/a/", "./internal/nope/", 1), okCI, []string{"./internal/nope/"}},
		{"package with tests only", strings.Replace(okMake, "./pkg/a/", "./pkg/tests_only/", 1), okCI, []string{"./pkg/tests_only/"}},
		{"check without the gate", strings.Replace(okMake, "check: lint cover-gate", "check: lint", 1), okCI, []string{"prerequisites of check"}},
		{"gate in a trailing comment", strings.Replace(okMake, "check: lint cover-gate", "check: lint # cover-gate", 1), okCI, []string{"include cover-gate", "include mutate"}},
		{"gate after a blank line", okMake + "cover-other:\n\techo x\n\n\tgo test -race -coverprofile=o.out ./x/\n", okCI, []string{"cover-other runs go test"}},
		{"no check target", strings.Replace(okMake, "check: lint cover-gate mutate\n", "", 1), okCI, []string{"include cover-gate", "include mutate"}},
		{"CI without the gate", okMake, "jobs:\n  t:\n    steps:\n      - run: make test\n      - run: make mutate\n", []string{"make cover-gate"}},
		{"check without mutation testing", strings.Replace(okMake, "cover-gate mutate", "cover-gate", 1), okCI, []string{"check do not include mutate"}},
		{"CI without mutation testing", okMake, strings.Replace(okCI, "      - run: make mutate\n", "", 1), []string{"runs make mutate"}},
		{"gate outside the variable", okMake + "cover-other:\n\tgo test -coverprofile=o.out ./x/\n", okCI, []string{"cover-other runs go test -coverprofile"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gateProblems(root, tt.makefile, tt.ci)
			if len(got) != len(tt.want) {
				t.Fatalf("problems = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
			for i, w := range tt.want {
				if !strings.Contains(got[i], w) {
					t.Fatalf("problem %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}

// TestCoverageGate fails when the list of packages held at 100 % coverage, or
// mutation testing, is no longer enforced by `make check` and by the CI.
func TestCoverageGate(t *testing.T) {
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	ci, err := os.ReadFile(filepath.Join(".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range gateProblems(".", string(makefile), string(ci)) {
		t.Error(p)
	}
}
