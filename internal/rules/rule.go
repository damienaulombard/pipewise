// Package rules turns what internal/config read and internal/eval decided
// into findings a developer can act on, one file per rule.
package rules

import (
	"sort"
	"strings"

	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/eval"
)

// Severity of a finding, ordered: Error is the most severe.
type Severity int

// Severities.
const (
	Info Severity = iota
	Warning
	Error
)

func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	default:
		return "info"
	}
}

// Finding is one thing to fix. Rule ids are part of pipewise's public
// interface: they stay stable.
type Finding struct {
	Rule     string
	Severity Severity
	// Job is empty for a finding that is not about one job.
	Job string
	// File is the file the finding is in, from the repository root, when
	// it is not the analysed file: a reusable workflow it calls. Line is a
	// line of that file.
	File string
	Line int
	// Message states the fact, in one sentence.
	Message string
	// Explanation says why it matters, for someone who has not read the
	// doctrine behind the rule.
	Explanation string
	// Suggestion is a YAML snippet that fixes it; empty when there is none.
	Suggestion string
}

// Analysis is what rules look at.
type Analysis struct {
	Pipeline *config.Pipeline
	Result   *eval.Result
	// needed is the index of the jobs that need each job, built on first use.
	needed NeededIndex
	// builds counts how many times neededIndex built it. Only the tests
	// read it, to check the index is lazy and built once.
	builds int
}

func newAnalysis(p *config.Pipeline, res *eval.Result) *Analysis {
	return &Analysis{Pipeline: p, Result: res}
}

// neededIndex returns the index of the jobs that need each job, built on the
// first call: an analysis that reports no job never builds it.
func (a *Analysis) neededIndex() NeededIndex {
	if a.needed == nil {
		a.builds++
		a.needed = NewNeededIndex(a.Result.Jobs)
	}
	return a.needed
}

// Rule checks an analysis.
type Rule interface {
	ID() string
	Check(a *Analysis) []Finding
}

// All returns every rule, in a stable order.
func All() []Rule {
	return []Rule{redundantJob{}, noRules{}, missingInterruptible{}, floatingImage{}, artifactsNoExpiry{}, noCache{}, e2eEverywhere{}, versionBakedAtBuild{}, stagesWithoutNeeds{}, duplicatePipeline{}}
}

// ReportSchema is the version of the shape of the JSON reports (lint and
// explain), published in schema/lint.json and schema/explain.json. Shape 1
// is frozen: it changes only with a major version of pipewise. The public
// package and internal/report both take it from here.
const ReportSchema = 1

// Platform is what the analysed file was read as.
type Platform int

// Platforms. The zero value is GitLab.
const (
	GitLab Platform = iota
	GitHubActions
)

// String returns the platform as the JSON reports name it: part of
// pipewise's public interface.
func (p Platform) String() string {
	if p == GitHubActions {
		return "github-actions"
	}
	return "gitlab"
}

// Outcome is what Analyze or AnalyzeWorkflow found: the findings, and every
// job's verdicts.
type Outcome struct {
	// Platform is GitLab for Analyze, GitHubActions for AnalyzeWorkflow.
	Platform Platform
	Findings []Finding
	// Jobs are the jobs of a GitLab CI configuration, ActionsJobs those of
	// a GitHub Actions workflow.
	Jobs        []eval.JobResult
	ActionsJobs []eval.ActionsJobResult
}

// Analyze parses a configuration, evaluates it and runs every rule. Problems
// met while reading or evaluating it come back as findings too, under their
// own ids. Findings are sorted by file (the analysed file first), then line,
// rule id and job.
func Analyze(data []byte, opts eval.Options) *Outcome {
	out, _ := analyzeWith(data, opts)
	return out
}

// analyzeWith is Analyze, which also returns the Analysis the rules ran on, for
// the tests to look at.
func analyzeWith(data []byte, opts eval.Options) (*Outcome, *Analysis) {
	p := config.Parse(data)
	res := eval.Evaluate(p, opts)
	a := newAnalysis(p, res)

	var out []Finding
	for _, pb := range append(append([]config.Problem{}, p.Problems...), res.Problems...) {
		out = append(out, problemFinding(pb))
	}
	for _, r := range All() {
		out = append(out, r.Check(a)...)
	}
	sortFindings(out)
	return &Outcome{Platform: GitLab, Findings: out, Jobs: res.Jobs}, a
}

// sortFindings sorts findings by file, the analysed file first, then line,
// rule id and job.
func sortFindings(out []Finding) {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		if out[i].Rule != out[j].Rule {
			return out[i].Rule < out[j].Rule
		}
		return out[i].Job < out[j].Job
	})
}

func problemFinding(pb config.Problem) Finding {
	msg := pb.Message
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	f := Finding{Rule: pb.Kind, Severity: Warning, Job: pb.Job, Line: pb.Line, Message: msg}
	switch pb.Kind {
	case config.KindParseError:
		f.Severity = Error
		f.Explanation = "GitLab would reject this configuration. pipewise keeps reading what it can, " +
			"but verdicts that depend on this part are unreliable."
	case actions.KindUnresolvedWorkflow:
		f.Explanation = "The jobs of that workflow are not analysed. pipewise reads reusable workflows " +
			"of the same repository from the files next to this one, and never fetches other repositories."
	case config.KindUnresolvedInclude:
		f.Explanation = "Jobs from included files are not analysed. " +
			"Analyse the merged configuration instead: pipewise fetch --project <group/project> | pipewise lint -"
	default:
		f.Explanation = "pipewise cannot tell what this part stands for, " +
			"so the jobs that depend on it are reported as \"maybe\"."
	}
	return f
}
