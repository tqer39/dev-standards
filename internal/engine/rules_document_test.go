package engine

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

// Projects lint the distributed rules with their own markdownlint, textlint and
// cspell settings, so the document must not depend on an exclusion on their side.
func TestDistributedRulesPassProjectLinters(t *testing.T) {
	rules := read(t, adoptWithAutomation(t).Root, ".standards/rules.md")
	headings := map[string]bool{}
	fenced := false
	for i, line := range strings.Split(rules, "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		if fenced {
			continue
		}
		if strings.HasPrefix(line, "#") {
			// markdownlint MD024 compares the heading text without its level.
			text := strings.TrimSpace(strings.TrimLeft(line, "#"))
			if headings[text] {
				t.Fatalf("line %d repeats the heading %q", i+1, text)
			}
			headings[text] = true
		}
		// textlint no-mix-dearu-desumasu rejects this ending where the project prefers the polite style.
		if strings.Contains(line, "である。") {
			t.Fatalf("line %d ends a sentence with である: %s", i+1, line)
		}
	}
	if !headings["配布と検証の範囲（PROCESS-WORKTREE）"] {
		t.Fatal("section headings lack the rule ID")
	}
	// Dictionaries lack the zizmor audit name, so the document declares it for cspell.
	if !strings.Contains(rules, "<!-- cspell:words artipacked zizmor betterleaks betterleaksignore -->") {
		t.Fatal("zizmor audit name is not declared for cspell")
	}
}

func TestDistributedRulesLinksResolveOutsideSourceRepository(t *testing.T) {
	rules := read(t, adoptWithAutomation(t).Root, ".standards/rules.md")
	anchors := map[string]bool{}
	for _, line := range strings.Split(rules, "\n") {
		if strings.HasPrefix(line, "#") {
			heading := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
			heading = regexp.MustCompile(`[^\p{L}\p{N}_ -]`).ReplaceAllString(heading, "")
			anchors[strings.ReplaceAll(heading, " ", "-")] = true
		}
	}
	for _, match := range regexp.MustCompile(`\]\(([^)]+)\)`).FindAllStringSubmatch(rules, -1) {
		u, err := url.Parse(match[1])
		if err == nil && strings.HasPrefix(match[1], "#") {
			if !anchors[u.Fragment] {
				t.Fatalf("配布文書内に参照先の見出しがない: %s", match[1])
			}
			continue
		}
		if err != nil || u.Scheme != "https" || u.Host == "" {
			t.Fatalf("配布先から参照できないリンク: %s", match[1])
		}
		prefix := "/tqer39/dev-standards/blob/main/"
		if u.Host == "github.com" && strings.HasPrefix(u.Path, prefix) {
			path := strings.TrimPrefix(u.Path, prefix)
			if _, err := bundle.Assets.ReadFile(path); err != nil {
				t.Fatalf("参照する正本がない: %s", path)
			}
			if u.Fragment != "" {
				found := false
				for _, line := range strings.Split(bundle.Read(path), "\n") {
					if !strings.HasPrefix(line, "#") {
						continue
					}
					heading := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
					heading = regexp.MustCompile(`[^\p{L}\p{N}_ -]`).ReplaceAllString(heading, "")
					found = found || strings.ReplaceAll(heading, " ", "-") == u.Fragment
				}
				if !found {
					t.Fatalf("参照する見出しがない: %s", match[1])
				}
			}
		}
	}
}

// Projects add no words for the distributed rules, so every word outside the
// dictionaries bundled with cspell must be declared in the guidance itself.
func TestDistributedFilesPassCspellWithoutProjectWords(t *testing.T) {
	cspell, err := exec.LookPath("cspell")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("cspell is not installed")
		}
		t.Skip("cspell is not installed; mise installs it")
	}
	dir := t.TempDir()
	tree := adoptWithAutomation(t)
	paths := []string{".standards/rules.md", ".standards/tasks.standards.toml", mainWorkflowPath, versionLagWorkflowPath, dependabotWorkflowPath}
	for _, path := range paths {
		write(t, dir, path, read(t, tree.Root, path))
	}
	write(t, dir, "cspell.json", `{"version": "0.2", "language": "en"}`+"\n")
	args := []string{"--no-progress", "--config", "cspell.json"}
	for _, path := range paths {
		args = append(args, "--file", path)
	}
	cmd := exec.Command(cspell, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("declare the words with cspell:words in the guidance: %v\n%s", err, out)
	}
	m := defaultManifest()
	m.Components[0].Profile = "node-npm"
	m.CI.NodePreflight = "scripts/check-ci-security.mjs"
	write(t, dir, mainWorkflowPath, componentWorkflow(m, ""))
	write(t, dir, dependabotWorkflowPath, dependabotWorkflowFor(m))
	cmd = exec.Command(cspell, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("事前検査ありの生成物が cspell に不適合: %v\n%s", err, out)
	}
}

// tts-partner の 53ebce48 の設定と辞書を固定し、利用先の除外に頼らず配布文書を検査する。
func TestDistributedRulesPassTextlint(t *testing.T) {
	base, err := filepath.Abs("testdata/consumer-lint")
	if err != nil {
		t.Fatal(err)
	}
	// 子プロセスが読む入力も Go 側で開き、設定・辞書・固定依存の変更でキャッシュを無効にする。
	for _, path := range []string{".textlintrc.json", "dict/prh-tts-partner.yml", "package.json", "package-lock.json"} {
		if _, err := os.ReadFile(filepath.Join(base, path)); err != nil {
			t.Fatal(err)
		}
	}
	cli := filepath.Join(base, "node_modules/textlint/bin/textlint.js")
	if _, err := os.Stat(cli); err != nil {
		t.Fatal("mise run bootstrap で textlint の検証依存を導入してください")
	}
	dir := t.TempDir()
	write(t, dir, "rules.md", read(t, adoptWithAutomation(t).Root, ".standards/rules.md"))
	cmd := exec.Command("node", cli, "--config", filepath.Join(base, ".textlintrc.json"), filepath.Join(dir, "rules.md"))
	cmd.Dir = base
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成した rules.md が利用先の textlint に不適合: %v\n%s", err, out)
	}
}

// A betterleaks configuration without extend.useDefault replaces the default
// rules, so an example that only lists exclusions would disable the scan.
func TestSecretExclusionExampleKeepsDefaultRules(t *testing.T) {
	rules := read(t, adoptWithAutomation(t).Root, ".standards/rules.md")
	_, rest, found := strings.Cut(rules, "```toml\n")
	example, _, closed := strings.Cut(rest, "```\n")
	if !found || !closed || !strings.Contains(example, "[[allowlists]]") {
		t.Fatal("exclusion example is missing")
	}
	var config struct {
		Extend struct {
			UseDefault bool `toml:"useDefault"`
		} `toml:"extend"`
		Allowlists []struct {
			Paths []string `toml:"paths"`
		} `toml:"allowlists"`
	}
	if _, err := toml.Decode(example, &config); err != nil {
		t.Fatal(err)
	}
	if !config.Extend.UseDefault || len(config.Allowlists) != 1 || len(config.Allowlists[0].Paths) != 1 {
		t.Fatalf("exclusion example disables the default rules: %+v", config)
	}
}

// 優先名と互換名のどちらも、レビュー対象の説明と所有者の例に配布する。
func TestSecretIgnoreFilesAreCoveredByReviewGuidance(t *testing.T) {
	rules := read(t, adoptWithAutomation(t).Root, ".standards/rules.md")
	for _, name := range []string{".betterleaksignore", ".gitleaksignore"} {
		if !strings.Contains(rules, "`"+name+"`") || !strings.Contains(rules, "/"+name+" @security-team") {
			t.Fatalf("ignore file lacks review guidance or ownership example: %s", name)
		}
	}
}
