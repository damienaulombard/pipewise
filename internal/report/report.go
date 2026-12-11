// Package report renders the outcome of an analysis as text for people and
// as JSON for tools.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/damienaulombard/pipewise"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// Schema is the version of the JSON reports, whose shape is published in
// schema/lint.json and schema/explain.json. Shape 1 is frozen: it changes
// only with a major version of pipewise, and Schema with it. The lint
// report, pipewise.Report, carries the same version.
const Schema = rules.ReportSchema

// textWidth is where explanations wrap.
const textWidth = 80

// Text writes r for a person: each finding with its explanation and fix,
// then a summary.
func Text(w io.Writer, r pipewise.Report) error {
	var b strings.Builder
	for _, f := range r.Findings {
		where := r.File
		if f.File != "" {
			where = f.File
		}
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", where, f.Line)
		}
		fmt.Fprintf(&b, "%s: %s %s\n", where, f.Severity, f.Rule)
		wrap(&b, "  ", f.Message)
		if f.Explanation != "" {
			wrap(&b, "  why: ", f.Explanation)
		}
		if f.Suggestion != "" {
			b.WriteString("  fix:\n")
			for _, line := range strings.Split(strings.TrimRight(f.Suggestion, "\n"), "\n") {
				fmt.Fprintf(&b, "    %s\n", line)
			}
		}
		b.WriteString("\n")
	}
	b.WriteString(summaryLine(r.File, r.Summary))
	_, err := io.WriteString(w, b.String())
	return err
}

func summaryLine(file string, s pipewise.Summary) string {
	n := s.Error + s.Warning + s.Info
	if n == 0 {
		return file + ": no findings.\n"
	}
	noun := "findings"
	if n == 1 {
		noun = "finding"
	}
	return fmt.Sprintf("%s: %d %s: %s, %s, %d info.\n", file, n, noun,
		plural(s.Error, "error"), plural(s.Warning, "warning"), s.Info)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// wrap writes text after prefix, wrapped at textWidth; continuation lines
// are indented to the width of prefix.
func wrap(b *strings.Builder, prefix, text string) {
	indent := strings.Repeat(" ", len(prefix))
	line := prefix
	for i, word := range strings.Fields(text) {
		if i > 0 && len(line)+1+len(word) > textWidth {
			b.WriteString(line + "\n")
			line = indent + word
			continue
		}
		if i > 0 {
			line += " "
		}
		line += word
	}
	b.WriteString(line + "\n")
}

// JSON writes r for a tool, as described by schema/lint.json.
func JSON(w io.Writer, r pipewise.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	// Suggestions hold placeholders such as <digest>: keep them readable.
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
