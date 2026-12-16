package fix

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/damienaulombard/pipewise/internal/config"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// notJobs are the top-level keys that are never a job, whatever their value:
// probing them tells nothing about inheritance.
var notJobs = []string{"default", "workflow", "variables", "spec", "include", "stages", "types"}

// TestDifferentialConfig compares what fix reads in the YAML of a fixture
// with what config.Parse resolves from it. Fix is meant to be conservative:
// whatever config resolves, fix has to see it or to give a reason for not
// looking. The reverse is not required.
func TestDifferentialConfig(t *testing.T) {
	var files []string
	for _, dir := range []string{"inherited", "include", "differential"} {
		found, err := filepath.Glob(filepath.Join("..", "..", "testdata", "fix", dir, "*.gitlab-ci.yml"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		t.Fatal("no fixture found")
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".gitlab-ci.yml")
		t.Run(filepath.Base(filepath.Dir(file))+"/"+name, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			f := newFixer(configRoot(data), splitLines(data))
			if f.root == nil {
				t.Fatalf("fixture %s: configRoot found no mapping", name)
			}
			checkInheritance(t, name, data, f)
			checkArtifacts(t, name, data, f)
			checkDependencies(t, name, data, f)
			checkInclude(t, name, data)
		})
	}
}

// probeDocs decodes the documents of data, the way config.Parse does.
func probeDocs(t *testing.T, data []byte) []*yaml.Node {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []*yaml.Node
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if err != nil {
			break
		}
		docs = append(docs, &doc)
	}
	if len(docs) == 0 {
		t.Fatal("no YAML document")
	}
	return docs
}

// probe returns the configuration data with rules: and only: of the
// top-level key x replaced by values config reports on every job that
// inherits them. It changes the node of x itself, so aliases and merge keys
// of its anchor see the change.
func probe(t *testing.T, data []byte, x string) ([]byte, bool) {
	t.Helper()
	docs := probeDocs(t, data)
	root := docs[0].Content[0]
	if isSpec := root.Kind == yaml.MappingNode && len(root.Content) == 2 && root.Content[0].Value == "spec"; isSpec && len(docs) > 1 {
		root = docs[1].Content[0]
	}
	var target *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == x && root.Content[i+1].Kind == yaml.MappingNode {
			target = root.Content[i+1]
		}
	}
	if target == nil {
		return nil, false
	}
	var kept []*yaml.Node
	for i := 0; i+1 < len(target.Content); i += 2 {
		if k := target.Content[i].Value; k != "rules" && k != "only" {
			kept = append(kept, target.Content[i], target.Content[i+1])
		}
	}
	var add yaml.Node
	err := yaml.Unmarshal([]byte("rules: [{if: '$PIPEWISE_PROBE == \""+x+"\"'}]\nonly: [pipewise-probe-"+x+"]\n"), &add)
	if err != nil {
		t.Fatal(err)
	}
	target.Content = slices.Concat(kept, add.Content[0].Content)

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	for _, doc := range docs {
		if err := enc.Encode(doc); err != nil {
			t.Fatalf("probe %s: %v", x, err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), true
}

// configHeirs returns the visible jobs, other than x, that took the probe of
// x.
func configHeirs(p *config.Pipeline, x string) []string {
	ifExpr := `$PIPEWISE_PROBE == "` + x + `"`
	tag := "pipewise-probe-" + x
	var heirs []string
	for _, j := range p.Jobs {
		if j.Name == x {
			continue
		}
		found := false
		for _, r := range j.Rules {
			found = found || r.If == ifExpr
		}
		for _, filter := range []*config.Filter{j.Only, j.Except} {
			found = found || filter != nil && slices.Contains(filter.Refs, tag)
		}
		if found {
			heirs = append(heirs, j.Name)
		}
	}
	return heirs
}

func checkInheritance(t *testing.T, fixture string, data []byte, f *fixer) {
	t.Helper()
	for i := 0; i+1 < len(f.root.Content); i += 2 {
		x := f.root.Content[i].Value
		if slices.Contains(notJobs, x) || f.root.Content[i+1].Kind != yaml.MappingNode {
			continue
		}
		probed, ok := probe(t, data, x)
		if !ok {
			continue
		}
		p := config.Parse(probed)
		heirs := configHeirs(p, x)
		if len(heirs) == 0 {
			continue
		}
		_, v, err := f.job(x)
		if err != nil {
			continue // a named reason: fix does not rewrite x.
		}
		if got := f.inheritedBy(x, v); got == "" {
			t.Errorf("fixture %s, job %s: config says %v inherit it, inheritedBy returned nothing", fixture, x, heirs)
		}
	}
}

func checkArtifacts(t *testing.T, fixture string, data []byte, f *fixer) {
	t.Helper()
	for _, j := range config.Parse(data).Jobs {
		has := j.Artifacts != nil && !j.Artifacts.Inherited
		_, v, err := f.artifacts(j.Name, 0)
		switch {
		case has && v == nil && errors.Is(err, errMissing):
			t.Errorf("fixture %s, job %s: config gives it artifacts, fix found none (%v)", fixture, j.Name, err)
		case !has && v != nil:
			t.Errorf("fixture %s, job %s: config gives it no artifacts, fix found some (line %d)", fixture, j.Name, v.Line)
		}
	}
}

func checkDependencies(t *testing.T, fixture string, data []byte, f *fixer) {
	t.Helper()
	tops := map[string]bool{}
	for i := 0; i+1 < len(f.root.Content); i += 2 {
		tops[f.root.Content[i].Value] = true
	}
	for _, j := range config.Parse(data).Jobs {
		for _, d := range j.Dependencies {
			if tops[d] && f.neededBy(d) == "" {
				t.Errorf("fixture %s, job %s: config says it depends on %s, neededBy(%s) returned nothing", fixture, j.Name, d, d)
			}
		}
	}
}

// checkInclude checks that a file with an unresolved include: gets no
// redundant-job fix.
func checkInclude(t *testing.T, fixture string, data []byte) {
	t.Helper()
	included := false
	for _, pr := range config.Parse(data).Problems {
		included = included || pr.Kind == config.KindUnresolvedInclude
	}
	if !included {
		return
	}
	outcome := rules.Analyze(data, opts)
	res := Fix("ci.yml", data, outcome, met)
	for _, finding := range outcome.Findings {
		if finding.Rule != "redundant-job" {
			continue
		}
		skipped := false
		for _, s := range res.Skipped {
			skipped = skipped || s.Rule == finding.Rule && s.Job == finding.Job && strings.Contains(s.Reason, "include:")
		}
		if !skipped {
			t.Errorf("fixture %s, job %s: redundant-job on a file with include: is not skipped for include: (skipped %+v)", fixture, finding.Job, res.Skipped)
		}
	}
}
