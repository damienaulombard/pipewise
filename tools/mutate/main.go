// Command mutate reads the JSON report of a gremlins run and fails when the
// surviving mutants of a package do not match its baseline, for `make mutate`:
//
//	go run ./tools/mutate -report report.json ./internal/eval:20 ./internal/rules:15
//
// Each argument is a package and its number of surviving mutants. A count, not
// the percentage gremlins checks itself: a percentage loosens as the code
// grows, and one new surviving mutant must be enough to fail. Fewer fails too:
// a baseline left too high would let a later one in.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// The statuses of a mutant that has a verdict, as gremlins writes them. A run
// that times out is one: the mutant made a loop endless. TIMED OUT is not: the
// time may have gone into the build, so nothing says the tests catch it.
const (
	killed      = "KILLED"
	lived       = "LIVED"
	notCovered  = "NOT COVERED"
	runTimedOut = "RUN TIMED OUT"
	notViable   = "NOT VIABLE"
)

// mutation is one mutant of the report. Its ID starts with the path of the
// file from the root of the module, up to the first colon.
type mutation struct {
	ID      string `json:"id"`
	Package string `json:"package"`
	Type    string `json:"type"`
	Status  string `json:"status"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
}

func (m mutation) String() string {
	file, _, _ := strings.Cut(m.ID, ":")
	return fmt.Sprintf("%s:%d:%d %s", file, m.Line, m.Column, m.Type)
}

type report struct {
	Module string `json:"go_module"`
	Files  []struct {
		Mutations []mutation `json:"mutations"`
	} `json:"files"`
}

// baseline is the number of surviving mutants of a package.
type baseline struct {
	pkg   string // from the root of the module, without ./
	count int
}

// run is main without the process: it returns the exit code, 2 for a usage
// error, 1 when a package is not at its baseline or the report proves nothing.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mutate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("report", "", "path to the JSON report of gremlins")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *file == "" || fs.NArg() == 0 {
		return fail(stderr, 2, "-report and at least one <package>:<surviving mutants> are required")
	}
	var baselines []baseline
	for _, arg := range fs.Args() {
		b, err := parseBaseline(arg)
		if err != nil {
			return fail(stderr, 2, err)
		}
		baselines = append(baselines, b)
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return fail(stderr, 1, err)
	}
	var rep report
	if err := json.Unmarshal(data, &rep); err != nil {
		return fail(stderr, 1, fmt.Errorf("%s: %w", *file, err))
	}
	out, problems := check(rep, baselines)
	if _, err := stdout.Write(out); err != nil {
		return fail(stderr, 1, err)
	}
	code := 0
	for _, p := range problems {
		code = fail(stderr, 1, p)
	}
	return code
}

// fail reports msg on stderr and returns code; there is nowhere left to
// report a failed write to stderr.
func fail(stderr io.Writer, code int, msg any) int {
	_, _ = fmt.Fprintln(stderr, "mutate:", msg)
	return code
}

// parseBaseline reads <package>:<surviving mutants>.
func parseBaseline(arg string) (baseline, error) {
	pkg, count, _ := strings.Cut(arg, ":")
	n, err := strconv.Atoi(count)
	if pkg == "" || err != nil || n < 0 {
		return baseline{}, fmt.Errorf("%q is not <package>:<surviving mutants>", arg)
	}
	return baseline{pkg: path.Clean(pkg), count: n}, nil
}

// check returns the result of each package with its surviving mutants, and
// what fails the gate.
func check(rep report, baselines []baseline) (out []byte, problems []string) {
	byPkg := map[string][]mutation{}
	for _, f := range rep.Files {
		for _, m := range f.Mutations {
			pkg := "." // the root package, whose path is the module's
			if m.Package != rep.Module {
				pkg = strings.TrimPrefix(m.Package, rep.Module+"/")
			}
			byPkg[pkg] = append(byPkg[pkg], m)
		}
	}
	var buf bytes.Buffer
	for _, b := range baselines {
		mutants := byPkg[b.pkg]
		delete(byPkg, b.pkg)
		if len(mutants) == 0 {
			problems = append(problems, b.pkg+": no mutant in the report")
			continue
		}
		slices.SortFunc(mutants, func(x, y mutation) int {
			fx, _, _ := strings.Cut(x.ID, ":")
			fy, _, _ := strings.Cut(y.ID, ":")
			return cmp.Or(cmp.Compare(fx, fy), cmp.Compare(x.Line, y.Line), cmp.Compare(x.Column, y.Column), cmp.Compare(x.Type, y.Type))
		})
		counts := map[string]int{}
		var survivors []string
		for _, m := range mutants {
			counts[m.Status]++
			switch m.Status {
			case lived:
				survivors = append(survivors, m.String())
			case killed, notCovered, runTimedOut, notViable:
			default:
				problems = append(problems, fmt.Sprintf("%s: %s, no verdict", m, m.Status))
			}
		}
		fmt.Fprintf(&buf, "%s: %d killed, %d lived (baseline %d), %d timed out, %d not covered\n",
			b.pkg, counts[killed], len(survivors), b.count, counts[runTimedOut], counts[notCovered])
		for _, s := range survivors {
			fmt.Fprintf(&buf, "  LIVED %s\n", s)
		}
		switch {
		case len(survivors) > b.count:
			problems = append(problems, fmt.Sprintf("%s: %d surviving mutants, %d allowed: add a test that fails on the new one", b.pkg, len(survivors), b.count))
		case len(survivors) < b.count:
			problems = append(problems, fmt.Sprintf("%s: %d surviving mutants, %d in the baseline: lower it to %d", b.pkg, len(survivors), b.count, len(survivors)))
		}
	}
	for pkg := range byPkg {
		problems = append(problems, pkg+": in the report without a baseline")
	}
	slices.Sort(problems)
	return buf.Bytes(), problems
}
