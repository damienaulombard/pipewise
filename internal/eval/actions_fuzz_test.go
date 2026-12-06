package eval

import "testing"

// FuzzActionsExpr checks that no job-level `if:` makes ParseActionsExpr or
// Eval panic: a malformed one is an error, a well-formed one has a result on
// each event. `go test` runs the seeds; explore further with
// `go test -fuzz=FuzzActionsExpr ./internal/eval`.
func FuzzActionsExpr(f *testing.F) {
	// A sample of the expressions of actions_expr_test.go: literals,
	// operators, contexts, functions, syntax errors and the ${{ }} wrapper.
	for _, s := range []string{
		``, `true`, `null`, `-2.5`, `1e3`, `.5`, `0x10`, `'it''s' == 'IT''S'`,
		`${{ true }}`, "  ${{ false }}  ", `${{ }}`, `(((true)))`,
		`!true || false && 1 < 2`, `1 >= '1' != null`,
		`github.event_name == 'push'`, `github.ref == 'refs/heads/main'`,
		`github.head_ref`, `github['event_name']`, `github.event.pull_request.number`,
		`env.deploy == 'x'`, `startsWith(github.ref, 'refs/tags/')`,
		`contains(github.ref, 'v') && endsWith(github.ref, '1')`,
		`fromJSON('{"a":1}').a`, `always()`, `success() && !cancelled()`,
		`'abc`, `"abc"`, `a = b`, `a & b`, `$X`, `${{ a }} && ${{ b }}`,
		`github[]`, `()`, `== 1`, `(true`, `true)`, `true false`, `!`, `1 ==`,
	} {
		f.Add(s)
	}

	f.Fuzz(func(_ *testing.T, src string) {
		e, err := ParseActionsExpr(src)
		if err != nil {
			return
		}
		for _, ev := range Events {
			e.Eval(NewActionsContext(ev, "main"))
		}
	})
}
