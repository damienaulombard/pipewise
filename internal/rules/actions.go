package rules

import (
	"github.com/damienaulombard/pipewise/internal/actions"
	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/eval"
)

// AnalyzeWorkflow parses a GitHub Actions workflow, evaluates its jobs and
// runs redundant-job on them; the other rules give GitLab advice. Problems
// met while reading or evaluating it come back as findings too. read finds
// the local reusable workflows jobs call; nil when the repository is
// unknown. Findings of the analysed workflow come first, then those of the
// workflows it calls, each sorted as Analyze sorts them.
func AnalyzeWorkflow(data []byte, read actions.ReadFunc, opts eval.Options) *Outcome {
	w := actions.Parse(data, read)
	res := eval.EvaluateWorkflow(w, opts.DefaultBranch)
	var out []Finding
	for _, pb := range w.Problems {
		out = append(out, workflowProblem(pb, ""))
	}
	for _, pb := range res.Problems {
		out = append(out, workflowProblem(pb.Problem, pb.File))
	}
	out = append(out, redundantJob{}.checkWorkflow(res.Jobs, opts.DefaultBranch)...)
	sortFindings(out)
	return &Outcome{Platform: GitHubActions, Findings: out, ActionsJobs: res.Jobs}
}

func workflowProblem(pb config.Problem, file string) Finding {
	f := problemFinding(pb)
	f.File = file
	if pb.Kind == config.KindParseError {
		f.Explanation = "GitHub would reject this workflow. pipewise keeps reading what it can, " +
			"but anything built on this part is unreliable."
	}
	return f
}
