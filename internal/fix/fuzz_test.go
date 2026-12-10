package fix_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/damienaulombard/pipewise/internal/fix"
	"github.com/damienaulombard/pipewise/internal/rules"
)

// FuzzFix checks that fix.Fix returns on any input, and that each fixable
// finding is either fixed or listed in Skipped, for every top-level key of
// the document and for `default:`. `go test` runs the seeds; explore further
// with `go test -fuzz=FuzzFix ./internal/fix`.
func FuzzFix(f *testing.F) {
	err := filepath.WalkDir(filepath.Join("..", "..", "testdata"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f.Add(data)
		return nil
	})
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte("<<: &s [*s]\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		jobs := []string{"", "missing"}
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) == nil && len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
			m := doc.Content[0]
			for i := 0; i+1 < len(m.Content); i += 2 {
				jobs = append(jobs, m.Content[i].Value)
			}
		}
		findings := syntheticFindings(jobs...)
		res := fix.Fix("ci.yml", data, &rules.Outcome{Findings: findings}, fix.Options{})
		if len(res.Skipped) < len(findings) && res.Diff == "" {
			t.Fatalf("neither fixed nor skipped every finding of %d: %+v", len(findings), res.Skipped)
		}
		for _, s := range res.Skipped {
			if s.Reason == "" {
				t.Fatalf("skipped %+v without a reason", s)
			}
		}
	})
}
