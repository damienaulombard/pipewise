package fix_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/eval"
	"github.com/damienaulombard/pipewise/internal/fix"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// bound is how long an entry point may take on a hostile input. A healthy
// run takes milliseconds; the margin is for -race on a slow machine.
const bound = 10 * time.Second

// within runs f in a goroutine and fails the test, naming the case and the
// entry point, when f does not return within bound. A stack overflow kills
// the test binary instead, which is red too.
func within(t *testing.T, name, entry string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(bound):
		t.Fatalf("%s: %s did not return within %v", name, entry, bound)
	}
}

// listBomb is a 10-line configuration whose lists of aliases of aliases
// expand into 10^9 values; top is the anchor of the biggest list. It follows
// aliasBomb of internal/config/parse_test.go.
func listBomb() (src, top string) {
	var b strings.Builder
	b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 10), ", "))
	}
	return b.String(), "a8"
}

// mergeBomb is the same explosion built with merge keys: each mapping merges
// the previous one ten times. It follows mergeBomb of
// internal/config/parse_test.go.
func mergeBomb() (src, top string) {
	var b strings.Builder
	b.WriteString("m0: &m0 {a: x, b: x, c: x, d: x, e: x, f: x, g: x, h: x, i: x, j: x}\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, "m%d: &m%d {<<: [%s]}\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*m%d, ", i-1), 10), ", "))
	}
	return b.String(), "m8"
}

const job = "build:\n  script: [x]\n"

// yamlCase is a hostile YAML document.
type yamlCase struct {
	name string
	src  string
	// viaMerge is set when the job fix looks for is not written at the root:
	// the lookup goes through `<<:`, and every fix must be skipped.
	viaMerge bool
	// valid is set when yaml.v3 accepts the document: only the time bound
	// applies, since no problem is to be reported.
	valid bool
}

func yamlCases() []yamlCase {
	const depth = 20_000
	lists, listTop := listBomb()
	merges, mergeTop := mergeBomb()
	return []yamlCase{
		{name: "deep flow sequences", src: "a: " + strings.Repeat("[", depth) + strings.Repeat("]", depth) + "\n" + job},
		{name: "deep flow mappings", src: "a: " + strings.Repeat("{a: ", depth) + "x" + strings.Repeat("}", depth) + "\n" + job},
		{name: "deep block sequences", src: "a: " + strings.Repeat("- ", depth) + "x\n" + job},
		{name: "deep block mappings", src: deepBlockMapping(2_000) + job, valid: true},
		{name: "list bomb", src: lists + job},
		{name: "merge bomb", src: merges + job},
		{name: "list bomb under root merge", src: lists + "<<: *" + listTop + "\n", viaMerge: true},
		{name: "merge bomb under root merge", src: merges + "<<: *" + mergeTop + "\n", viaMerge: true},
		{name: "self-referencing sequence at the root", src: "<<: &s [*s]\n", viaMerge: true},
		{name: "self-referencing sequence in a job", src: "build:\n  <<: &s [*s]\n  script: [x]\n"},
		{name: "self-referencing mapping", src: ".m: &m {<<: *m}\n" + job},
		{name: "self-referencing mapping under root merge", src: ".m: &m {<<: *m}\n<<: *m\n", viaMerge: true},
		{name: "self-referencing mapping in a job", src: ".m: &m {<<: *m}\nbuild:\n  <<: *m\n  script: [x]\n"},
		{name: "mutual merge under root merge", src: ".a: &a {<<: *b}\n.b: &b {<<: *a}\n<<: *a\n", viaMerge: true},
	}
}

// deepBlockMapping nests block mappings n levels, one space per level: the
// size grows with n squared, which keeps n below the 10 000 levels yaml.v3
// accepts.
func deepBlockMapping(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(strings.Repeat(" ", i))
		b.WriteString("k:\n")
	}
	b.WriteString(strings.Repeat(" ", n) + "k: x\n")
	return b.String()
}

// syntheticFindings returns one fixable finding of each rule for each job
// name.
func syntheticFindings(jobs ...string) []rules.Finding {
	var out []rules.Finding
	for _, j := range jobs {
		for _, rule := range []string{"missing-interruptible", "artifacts-no-expiry", "redundant-job"} {
			out = append(out, rules.Finding{Rule: rule, Job: j, Line: 1})
		}
	}
	return out
}

// metOptions state both preconditions of the redundant-job fix, so that it
// goes on to read the YAML.
var metOptions = fix.Options{MergedResultsPipelines: eval.True, ProtectedDefaultBranch: eval.True}

// syntheticOutcome returns the findings of syntheticFindings and, for each
// non-empty job name, a job that surely runs on the merge request and the
// default branch, so that rules.RedundantCondition succeeds and the
// redundant-job fix reads the YAML.
func syntheticOutcome(jobs ...string) *rules.Outcome {
	o := &rules.Outcome{Findings: syntheticFindings(jobs...)}
	for _, j := range jobs {
		if j == "" {
			continue
		}
		jr := eval.JobResult{Job: &config.Job{Name: j}}
		jr.Verdicts[eval.MergeRequest] = eval.Runs
		jr.Verdicts[eval.DefaultBranch] = eval.Runs
		o.Jobs = append(o.Jobs, jr)
	}
	return o
}

// onlyRule returns the findings of outcome for rule.
func onlyRule(o *rules.Outcome, rule string) *rules.Outcome {
	r := &rules.Outcome{Jobs: o.Jobs}
	for _, f := range o.Findings {
		if f.Rule == rule {
			r.Findings = append(r.Findings, f)
		}
	}
	return r
}

// checkFix reports, on t, a fix.Fix result that leaves a finding neither
// fixed nor skipped, or skipped without a reason. With viaMerge every finding
// must be skipped and the diff empty. Only the findings of rule are counted
// when rule is not empty.
func checkFix(t *testing.T, name, entry string, res fix.Result, findings []rules.Finding, rule string, viaMerge bool) {
	t.Helper()
	want, skipped := 0, 0
	for _, f := range findings {
		if rule == "" || f.Rule == rule {
			want++
		}
	}
	for _, s := range res.Skipped {
		if s.Reason == "" {
			t.Errorf("%s: %s skipped %+v without a reason", name, entry, s)
		}
		if rule == "" || s.Rule == rule {
			skipped++
		}
	}
	if viaMerge {
		if skipped != want || res.Diff != "" {
			t.Errorf("%s: %s skipped %d of %d findings, diff %q; want every one skipped and no diff", name, entry, skipped, want, res.Diff)
		}
	} else if skipped < want && res.Diff == "" {
		t.Errorf("%s: %s neither fixed nor skipped every finding: %+v", name, entry, res.Skipped)
	}
}

func TestHostileYAML(t *testing.T) {
	opts := eval.Options{DefaultBranch: "main", SkipBranchPipelinesForMRs: eval.Unknown}
	for _, tt := range yamlCases() {
		t.Run(tt.name, func(t *testing.T) {
			testHostileYAML(t, tt, opts)
		})
	}
}

func testHostileYAML(t *testing.T, tt yamlCase, opts eval.Options) {
	data := []byte(tt.src)

	within(t, tt.name, "config.Parse", func() {
		if p := config.Parse(data); !tt.valid && len(p.Problems) == 0 {
			t.Errorf("%s: config.Parse reported no problem", tt.name)
		}
	})
	within(t, tt.name, "actions.Parse", func() {
		if w := actions.Parse(data, nil); !tt.valid && len(w.Problems) == 0 {
			t.Errorf("%s: actions.Parse reported no problem", tt.name)
		}
	})
	within(t, tt.name, "rules.Analyze", func() {
		if o := rules.Analyze(data, opts); !tt.valid && len(o.Findings) == 0 {
			t.Errorf("%s: rules.Analyze reported no finding", tt.name)
		}
	})
	within(t, tt.name, "rules.AnalyzeWorkflow", func() {
		if o := rules.AnalyzeWorkflow(data, nil, opts); !tt.valid && len(o.Findings) == 0 {
			t.Errorf("%s: rules.AnalyzeWorkflow reported no problem: %+v", tt.name, o.Findings)
		}
	})

	// The redundant-job fix comes first, so that a hang or a stack overflow
	// in it is attributed to it.
	synthetic := syntheticOutcome("build", "missing", "")
	redundant := onlyRule(synthetic, "redundant-job")
	within(t, tt.name, "fix.Fix redundant-job", func() {
		res := fix.Fix("ci.yml", data, redundant, metOptions)
		checkFix(t, tt.name, "fix.Fix redundant-job", res, redundant.Findings, "", tt.viaMerge)
	})

	within(t, tt.name, "fix.Fix analyzed", func() {
		o := rules.Analyze(data, opts)
		res := fix.Fix("ci.yml", data, o, metOptions)
		checkFix(t, tt.name, "fix.Fix analyzed", res, o.Findings, "redundant-job", false)
	})

	findings := syntheticFindings("build", "missing", "")
	within(t, tt.name, "fix.Fix", func() {
		res := fix.Fix("ci.yml", data, &rules.Outcome{Findings: findings}, fix.Options{})
		checkFix(t, tt.name, "fix.Fix", res, findings, "", tt.viaMerge)
	})
}

// TestHostileDefaultArtifacts checks the reason given when default: or its
// artifacts lead back to themselves through a merge key.
func TestHostileDefaultArtifacts(t *testing.T) {
	const cycle = "a merge key (<<:) refers to the mapping or list it is written in"
	tests := []struct {
		name, src, want string
	}{
		{"default found through a merge key", "<<: &s [*s]\n", "default: cannot be found: " + cycle},
		{"artifacts of default", "default:\n  <<: &s [*s]\n  image: x\n", "the default artifacts cannot be found: " + cycle},
	}
	findings := []rules.Finding{{Rule: "artifacts-no-expiry", Job: "", Line: 1}}
	for _, o := range []struct {
		name string
		opts fix.Options
	}{{"default options", fix.Options{}}, {"met options", metOptions}} {
		for _, tt := range tests {
			t.Run(tt.name+"/"+o.name, func(t *testing.T) {
				within(t, tt.name, "fix.Fix", func() {
					res := fix.Fix("ci.yml", []byte(tt.src), &rules.Outcome{Findings: findings}, o.opts)
					if res.Diff != "" || len(res.Skipped) != 1 || res.Skipped[0].Reason != tt.want {
						t.Errorf("fix.Fix = diff %q, skipped %+v; want no diff and one skip with reason %q", res.Diff, res.Skipped, tt.want)
					}
				})
			})
		}
	}
}

func TestHostileExpressions(t *testing.T) {
	const depth = 20_000
	tests := []struct{ name, src string }{
		{"nested parentheses", strings.Repeat("(", depth) + "true" + strings.Repeat(")", depth)},
		{"repeated negations", strings.Repeat("!", depth) + "true"},
		{"nested calls", strings.Repeat("f(", depth) + "1" + strings.Repeat(")", depth)},
		{"nested indexes", "a" + strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			within(t, tt.name, "eval.ParseActionsExpr", func() {
				if _, err := eval.ParseActionsExpr(tt.src); err == nil {
					t.Errorf("%s: eval.ParseActionsExpr returned no error", tt.name)
				}
			})
		})
	}
}
