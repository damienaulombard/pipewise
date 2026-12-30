package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// globalKeywords are the top-level keys that are not jobs.
var globalKeywords = map[string]bool{
	"after_script":  true,
	"before_script": true,
	"cache":         true,
	"default":       true,
	"spec":          true,
	"image":         true,
	"include":       true,
	"services":      true,
	"stages":        true,
	"types":         true,
	"variables":     true,
	"workflow":      true,
}

// Parse reads a GitLab CI configuration. It never fails: what cannot be read
// is reported in Pipeline.Problems and the rest is still returned.
func Parse(data []byte) *Pipeline {
	p := &parser{pipeline: &Pipeline{}}
	p.parse(data)
	return p.pipeline
}

type parser struct {
	pipeline *Pipeline
	// tops are the top-level keys written in the file, in file order: the
	// key holding a line is the last one starting at or before it.
	tops []entry
}

// from returns the top-level key holding line, or "" when it is owner, the
// job or keyword the line is used by.
func (p *parser) from(line int, owner string) string {
	name := ""
	for _, e := range p.tops {
		if e.line > line {
			break
		}
		name = e.name
	}
	if name == owner {
		return ""
	}
	return name
}

func (p *parser) problem(kind, job string, line int, format string, args ...any) {
	p.pipeline.Problems = append(p.pipeline.Problems, Problem{
		Kind:    kind,
		Job:     job,
		Line:    line,
		Message: fmt.Sprintf(format, args...),
	})
}

// documents decodes every YAML document of data.
func documents(data []byte) ([]*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []*yaml.Node
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		docs = append(docs, &doc)
	}
}

// isSpecHeader tells a document holding only `spec:`, the header of a
// configuration with inputs.
func isSpecHeader(n *yaml.Node) bool {
	return n.Kind == yaml.MappingNode && len(n.Content) == 2 && n.Content[0].Value == "spec"
}

type entry struct {
	name string
	line int
}

func (p *parser) parse(data []byte) {
	docs, err := documents(data)
	if err != nil {
		p.problem(KindParseError, "", 0, "invalid YAML: %v", err)
		return
	}
	if len(docs) == 0 || len(docs[0].Content) == 0 {
		return
	}
	root := docs[0].Content[0]
	// A file with inputs starts with a spec: header, then --- and the
	// configuration itself.
	if isSpecHeader(root) && len(docs) > 1 && len(docs[1].Content) > 0 {
		root = docs[1].Content[0]
	}
	if root.Kind != yaml.MappingNode {
		p.problem(KindParseError, "", root.Line, "the configuration must be a mapping of keywords and jobs")
		return
	}
	raw, err := toMap(root)
	if err != nil {
		p.problem(KindParseError, "", 0, "%v", err)
		return
	}
	delete(raw, lineKey)
	delete(raw, keyLinesKey)

	// Written keys in file order, then the ones a top-level `<<` brought in,
	// located at that `<<` line: GitLab runs merged jobs like written ones.
	var entries []entry
	seen := map[string]bool{}
	mergeLine := 0
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i]
		if key.Tag == "!!merge" {
			mergeLine = key.Line
			continue
		}
		entries = append(entries, entry{name: key.Value, line: key.Line})
		seen[key.Value] = true
	}
	p.tops = append([]entry{}, entries...)
	var merged []string
	for name := range raw {
		if !seen[name] {
			merged = append(merged, name)
		}
	}
	sort.Strings(merged)
	for _, name := range merged {
		entries = append(entries, entry{name: name, line: mergeLine})
	}

	raw = p.resolveReferences(raw, entries)

	_, hasInclude := raw["include"]
	if hasInclude {
		p.problem(KindUnresolvedInclude, "", lineOf(entries, "include"),
			"include: is not resolved; analyse the merged configuration (pipewise fetch) to see the included jobs")
	}
	p.parseWorkflow(raw["workflow"], lineOf(entries, "workflow"))
	p.pipeline.Variables = toVariables(raw["variables"])
	p.parseStages(raw, entries)

	r := newResolver(raw)
	defaults := defaultsOf(raw)
	p.parseDefaults(raw, defaults, entries)
	for _, e := range entries {
		if globalKeywords[e.name] || strings.HasPrefix(e.name, ".") {
			continue
		}
		if _, ok := raw[e.name].(map[string]any); !ok {
			p.problem(KindParseError, e.name, e.line, "job %q must be a mapping", e.name)
			continue
		}
		resolved, err := r.resolve(e.name)
		var missing *missingParentError
		switch {
		case errors.As(err, &missing) && hasInclude:
			// GitLab finds the parent in an included file: not an error,
			// but the job cannot be analysed without it.
			p.problem(KindUnresolvedInclude, e.name, e.line,
				"extends %q: not in this file, probably in an included one; the job is not analysed", missing.name)
			continue
		case err != nil:
			p.problem(KindParseError, e.name, e.line, "%v", err)
			continue
		}
		m, inherited := applyDefaults(resolved, defaults)
		p.pipeline.Jobs = append(p.pipeline.Jobs, p.toJob(e, m, inherited))
	}
}

func lineOf(entries []entry, name string) int {
	for _, e := range entries {
		if e.name == name {
			return e.line
		}
	}
	return 0
}

func (p *parser) parseWorkflow(v any, line int) {
	if v == nil {
		return
	}
	m, ok := v.(map[string]any)
	if !ok {
		p.problem(KindParseError, "", line, "workflow: must be a mapping")
		return
	}
	w := &Workflow{}
	if rules, ok := m["rules"]; ok {
		w.Rules = p.toRules(rules, "", "workflow", line)
	}
	p.pipeline.Workflow = w
}

// defaultStages are the stages GitLab uses when `stages:` is not written.
var defaultStages = []string{"build", "test", "deploy"}

// parseStages records the stage order: `stages:`, or the legacy `types:`,
// else GitLab's default, always between `.pre` and `.post`.
func (p *parser) parseStages(raw map[string]any, entries []entry) {
	key := "stages"
	if _, ok := raw[key]; !ok {
		key = "types"
	}
	declared := defaultStages
	if v, ok := raw[key]; ok {
		p.pipeline.StagesLine = lineOf(entries, key)
		list, isList := v.([]any)
		names := make([]string, 0, len(list))
		for _, item := range list {
			if name, isString := item.(string); isString {
				names = append(names, name)
			} else {
				isList = false
			}
		}
		if isList {
			declared = names
		} else {
			p.problem(KindParseError, "", p.pipeline.StagesLine, "%s: must be a list of stage names", key)
		}
	}
	stages := []string{".pre"}
	for _, s := range declared {
		if s != ".pre" && s != ".post" {
			stages = append(stages, s)
		}
	}
	stages = append(stages, ".post")
	p.pipeline.Stages = stages
}

// parseDefaults records the default image and artifacts and where they are
// written: on `default:`, or for the image on the legacy top-level `image:`.
func (p *parser) parseDefaults(raw, defaults map[string]any, entries []entry) {
	d := &p.pipeline.Defaults
	defaultLine := lineOf(entries, "default")
	if v, ok := defaults["image"]; ok {
		d.ImageLine = defaultLine
		if dm, isMap := raw["default"].(map[string]any); !isMap || dm["image"] == nil {
			d.ImageLine = lineOf(entries, "image")
		}
		d.Image = p.toImage(v, entry{name: "default", line: d.ImageLine})
	}
	if a, ok := defaults["artifacts"].(map[string]any); ok {
		d.Artifacts = toArtifacts(a)
		d.ArtifactsLine = defaultLine
	}
}

func toArtifacts(a map[string]any) *Artifacts {
	out := &Artifacts{}
	if s, ok := a["expire_in"].(string); ok {
		out.ExpireIn = s
	}
	return out
}

func (p *parser) toJob(e entry, m map[string]any, inherited map[string]bool) *Job {
	j := &Job{Name: e.name, Line: e.line, Stage: "test"}
	if s, ok := m["stage"].(string); ok {
		j.Stage = s
	}
	if s, ok := m["when"].(string); ok {
		j.When = s
	}
	if v, ok := m["rules"]; ok {
		j.HasRules = true
		j.Rules = p.toRules(v, e.name, e.name, e.line)
	}
	j.Only = p.toFilter(m, "only", e)
	j.Except = p.toFilter(m, "except", e)
	j.Image = p.toImage(m["image"], e)
	if j.Image != nil {
		j.Image.Inherited = inherited["image"]
	}
	if a, ok := m["artifacts"].(map[string]any); ok {
		j.Artifacts = toArtifacts(a)
		j.Artifacts.Inherited = inherited["artifacts"]
	}
	j.Script = append(commands(m["before_script"]), commands(m["script"])...)
	_, j.Cache = m["cache"]
	if b, ok := m["interruptible"].(bool); ok {
		j.Interruptible = &b
	}
	_, j.Trigger = m["trigger"]
	j.Variables = toVariables(m["variables"])
	_, j.Needs = m["needs"]
	j.NeededJobs = neededJobs(m["needs"], map[*any]bool{})
	if deps, ok := m["dependencies"].([]any); ok {
		j.Dependencies = make([]string, 0, len(deps))
		for _, d := range deps {
			if name, isString := d.(string); isString {
				j.Dependencies = append(j.Dependencies, name)
			}
		}
	}
	j.Extends = stringList(m["extends"])
	return j
}

// neededJobs reads the jobs of this pipeline a `needs:` names, a job's or a
// rule's: a list of names and of mappings with `job:`, or one of them alone.
// Nested lists, which !reference produces, are flattened. A mapping with
// `pipeline:` or `project:` is about another pipeline and is left out, as is
// anything that names no job. read holds the lists already read, by their
// first item: a reference resolves to one list wherever it is used, and
// reading it again adds nothing.
func neededJobs(v any, read map[*any]bool) []Need {
	switch n := v.(type) {
	case string:
		return []Need{{Job: n}}
	case map[string]any:
		_, pipeline := n["pipeline"]
		_, project := n["project"]
		job, ok := n["job"].(string)
		if pipeline || project || !ok {
			return nil
		}
		optional, _ := n["optional"].(bool)
		return []Need{{Job: job, Optional: optional}}
	case []any:
		if len(n) == 0 || read[&n[0]] {
			return nil
		}
		read[&n[0]] = true
		var out []Need
		for _, item := range n {
			out = append(out, neededJobs(item, read)...)
		}
		return out
	}
	return nil
}

// toVariables reads a `variables:` mapping by name. A variable written as a
// mapping is read as its `value:`; one with no readable value is left out.
func toVariables(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var out map[string]string
	for name, val := range m {
		if isHidden(name) {
			continue
		}
		if vm, isMap := val.(map[string]any); isMap {
			val = vm["value"]
		}
		switch val.(type) {
		case string, int, float64, bool:
		default:
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = fmt.Sprint(val)
	}
	return out
}

// commands reads a script: a string, or a list of strings that can nest,
// as anchors and !reference produce. Anything else holds no command.
func commands(v any) []string {
	switch c := v.(type) {
	case string:
		return []string{c}
	case []any:
		var out []string
		for _, item := range c {
			out = append(out, commands(item)...)
		}
		return out
	}
	return nil
}

// toRules reads a rules: list. job names the job in problems, empty for
// workflow; owner is the top-level key using the rules, for their Pos.
func (p *parser) toRules(v any, job, owner string, line int) []Rule {
	list, ok := v.([]any)
	if !ok {
		// A reference still here could not be resolved, and was reported.
		if ref, isRef := v.(*reference); isRef {
			return []Rule{{Reference: ref.String(), Pos: p.pos(ref.line, owner)}}
		}
		p.problem(KindParseError, job, line, "rules: must be a list")
		return nil
	}
	var out []Rule
	for _, item := range list {
		switch it := item.(type) {
		case map[string]any:
			r := toRule(it)
			r.Pos = p.pos(mapLine(it), owner)
			out = append(out, r)
		case *reference:
			out = append(out, Rule{Reference: it.String(), Pos: p.pos(it.line, owner)})
		case []any:
			// GitLab flattens nested lists in rules; they come from references.
			out = append(out, p.toRules(it, job, owner, line)...)
		default:
			p.problem(KindParseError, job, line, "each rule must be a mapping")
		}
	}
	return out
}

func toRule(m map[string]any) Rule {
	r := Rule{}
	if s, ok := m["if"].(string); ok {
		r.If = s
	}
	if s, ok := m["when"].(string); ok {
		r.When = s
	}
	_, r.Changes = m["changes"]
	if c, ok := m["changes"].(map[string]any); ok {
		_, r.ChangesCompareTo = c["compare_to"]
	}
	_, r.Exists = m["exists"]
	if b, ok := m["allow_failure"].(bool); ok {
		r.AllowFailure = &b
	}
	r.NeededJobs = neededJobs(m["needs"], map[*any]bool{})
	return r
}

// pos is the Position of line for owner.
func (p *parser) pos(line int, owner string) Position {
	return Position{Line: line, From: p.from(line, owner)}
}

// toFilter reads the only or except keyword of job mapping m.
func (p *parser) toFilter(m map[string]any, keyword string, e entry) *Filter {
	pos := p.pos(keyLine(m, keyword), e.name)
	switch f := m[keyword].(type) {
	case nil:
		return nil
	case string:
		return &Filter{Pos: pos, Refs: []string{f}}
	case []any:
		return &Filter{Pos: pos, Refs: stringList(f)}
	case map[string]any:
		_, changes := f["changes"]
		return &Filter{Pos: pos, Refs: stringList(f["refs"]), Variables: stringList(f["variables"]), Changes: changes}
	default:
		p.problem(KindParseError, e.name, e.line, "%s: must be a list or a mapping", keyword)
		return nil
	}
}

func (p *parser) toImage(v any, e entry) *Image {
	switch img := v.(type) {
	case nil:
		return nil
	case string:
		return &Image{Name: img}
	case map[string]any:
		name, _ := img["name"].(string)
		return &Image{Name: name}
	case *reference:
		// Unresolved and already reported: the image is unknown.
		return nil
	default:
		p.problem(KindParseError, e.name, e.line, "image: must be a string or a mapping")
		return nil
	}
}

func stringList(v any) []string {
	switch l := v.(type) {
	case string:
		return []string{l}
	case []any:
		var out []string
		for _, item := range l {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}
