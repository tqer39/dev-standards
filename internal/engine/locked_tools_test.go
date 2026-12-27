package engine

import (
	"strings"
	"testing"
)

// docs/fleet-rollout.md の「ツールだけの更新」の表を、実際の計画で確かめる。
func TestToolUpdateNeedsUpgradeOnlyWhenLocked(t *testing.T) {
	doc := read(t, "../..", "docs/fleet-rollout.md")
	for profile, tc := range map[string]struct {
		fixture        func(*testing.T) (*Tree, Request)
		row            string
		locked, others []string
	}{
		"go": {func(t *testing.T) (*Tree, Request) {
			tree := fixture(t)
			write(t, tree.Root, "mise.toml", "[tools]\ngo = \"1.27.5\"\n")
			return tree, Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md"}
		}, "| `go` | go |", []string{"go"}, []string{"node", "lefthook"}},
		"python-uv":    {pythonFixture, "| `python-uv` | python、uv、go |", []string{"python", "uv", "go"}, []string{"node", "lefthook"}},
		"node-npm":     {nodeFixture, "| `node-npm` | node、go |", []string{"node", "go"}, []string{"python", "lefthook"}},
		"mise-project": {projectFixture, "| `mise-project` | `[tools]` のすべて |", []string{"go", "node", "shellcheck"}, nil},
	} {
		t.Run(profile, func(t *testing.T) {
			if !strings.Contains(doc, tc.row) {
				t.Fatalf("表の行がない: %s", tc.row)
			}
			tree, req := tc.fixture(t)
			// 検証する全ツールを、導入前に決まった版で固定しておく。
			config := read(t, tree.Root, "mise.toml")
			for _, tool := range append(append([]string{}, tc.locked...), tc.others...) {
				if !strings.Contains(config, "\n"+tool+" = ") {
					config = strings.Replace(config, "[tools]\n", "[tools]\n"+tool+" = \"1.0.0\"\n", 1)
				}
			}
			write(t, tree.Root, "mise.toml", config)
			plan, err := tree.Plan(req)
			if err != nil {
				t.Fatal(err)
			}
			if err := tree.Apply(plan); err != nil {
				t.Fatal(err)
			}
			const source = ".standards/mise.project.toml"
			original := read(t, tree.Root, source)
			update := func(tool string) {
				var lines []string
				for _, line := range strings.Split(original, "\n") {
					if strings.HasPrefix(line, tool+" = ") {
						line = tool + " = \"99.0.0\""
					}
					lines = append(lines, line)
				}
				write(t, tree.Root, source, strings.Join(lines, "\n"))
			}
			lockChanged := func(p *Plan) bool {
				for _, c := range p.Changes {
					if c.Path == ".standards/lock.json" {
						return true
					}
				}
				return false
			}
			for _, tool := range tc.locked {
				update(tool)
				if _, err := tree.Plan(Request{Mode: "reapply"}); err == nil || !strings.Contains(err.Error(), "lock does not match this CLI bundle") {
					t.Fatalf("%s: 通常の plan が止まらない: %v", tool, err)
				}
				if p, err := tree.Plan(Request{Mode: "upgrade"}); err != nil || !lockChanged(p) {
					t.Fatalf("%s: plan --upgrade がロックを更新しない: %v", tool, err)
				}
			}
			for _, tool := range tc.others {
				update(tool)
				if p, err := tree.Plan(Request{Mode: "reapply"}); err != nil || len(p.Changes) == 0 || lockChanged(p) {
					t.Fatalf("%s: 通常の plan で反映できない: %v", tool, err)
				}
			}
		})
	}
}
