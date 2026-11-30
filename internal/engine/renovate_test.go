package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const protectedRenovate = `{
  // JSON5 のコメント・単一引用符・末尾カンマを含む。
  packageRules: [
    {matchFileNames: ['mise.toml', '.github/workflows/dev-standards.yml', '.github/workflows/dev-standards-version-lag.yml', '.github/workflows/dev-standards-dependabot-alerts.yml'], enabled: false},
    {matchFileNames: ['.standards/mise.project.toml'], automerge: false},
  ],
}`

func TestRenovateProtectionIsOfflineAndAdvisory(t *testing.T) {
	for _, tc := range []struct{ name, content, status string }{
		{"json5", protectedRenovate, "pass"},
		{"missing-rules", `{}`, "warn"},
		{"preset-only", `{extends:['github>tqer39/renovate-config']}`, "warn"},
		{"invalid", `{secret:'DO_NOT_PRINT',`, "warn"},
		{"null", `null`, "warn"},
		{"multiple-values", protectedRenovate + `{}`, "warn"},
		{"conditional", strings.Replace(protectedRenovate, "enabled: false", "matchManagers:['mise'], enabled: false", 1), "warn"},
		{"glob", strings.ReplaceAll(protectedRenovate, "mise.toml", "**/mise.toml"), "warn"},
		{"reenabled", strings.Replace(protectedRenovate, "enabled: false", "enabled: true", 1), "warn"},
		{"later-override", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['mise.toml'], enabled:true},", 1), "warn"},
		{"later-automerge", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['.standards/mise.project.toml'], automerge:true},", 1), "warn"},
		{"earlier-conditional", strings.Replace(protectedRenovate, "packageRules: [", "packageRules: [{matchManagers:['mise'], enabled:true},", 1), "pass"},
		{"later-conditional", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchManagers:['mise'], enabled:true},", 1), "warn"},
		{"regex", strings.Replace(protectedRenovate, "'mise.toml'", "'/mise[.]toml/'", 1), "warn"},
		{"negative", strings.Replace(protectedRenovate, "'mise.toml'", "'!mise.toml'", 1), "warn"},
		{"wrong-rules-type", `{packageRules:{}}`, "warn"},
		{"wrong-rule-type", `{packageRules:[1]}`, "warn"},
		{"oversized", strings.Repeat("[", 65537), "warn"},
		{"force", strings.Replace(protectedRenovate, "packageRules:", "force:{enabled:true}, packageRules:", 1), "warn"},
		{"manager-override", strings.Replace(protectedRenovate, "packageRules:", "mise:{enabled:true}, packageRules:", 1), "warn"},
		{"case-override", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['MISE.toml'], enabled:true},", 1), "warn"},
		{"later-lockfile", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['mise.lock'], enabled:true},", 1), "warn"},
		{"later-source-lockfile", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['.standards/mise.project.lock'], automerge:true},", 1), "warn"},
		{"later-workflow-double-slash", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['.github//workflows/dev-standards.yml'], enabled:true},", 1), "warn"},
		{"later-source-double-slash", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['.standards//mise.project.toml'], automerge:true},", 1), "warn"},
		{"later-unrecognized-file", strings.Replace(protectedRenovate, "automerge: false},", "automerge: false}, {matchFileNames:['package-lock.json'], enabled:true},", 1), "warn"},
		{"earlier-lockfile", strings.Replace(protectedRenovate, "packageRules: [", "packageRules: [{matchFileNames:['mise.lock'], enabled:true},", 1), "pass"},
		{"mixed-safe-lockfile", strings.Replace(protectedRenovate, "'mise.toml'", "'mise.toml','mise.lock'", 1), "warn"},
		{"uppercase-protection", strings.Replace(protectedRenovate, "'mise.toml'", "'MISE.TOML'", 1), "warn"},
		{"unicode-fold-protection", strings.Replace(protectedRenovate, "'mise.toml'", "'mi\u017fe.toml'", 1), "warn"},
		{"unicode-kelvin-protection", strings.Replace(protectedRenovate, "workflows/dev-standards.yml", "wor\u212aflows/dev-standards.yml", 1), "warn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := adoptWithAutomation(t)
			write(t, tree.Root, "renovate.json5", tc.content)
			r, err := tree.Check()
			if err != nil {
				t.Fatalf("advisory check changed exit status: %v", err)
			}
			found := false
			for _, result := range r.Results {
				if result.Check == "managed-files" {
					found = true
					if result.Status != tc.status || strings.Contains(result.Evidence, "DO_NOT_PRINT") {
						t.Fatalf("unexpected result: %+v", result)
					}
				}
			}
			if !found {
				t.Fatal("missing advisory result")
			}
			p, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(p.Changes) != 0 || p.Inputs["renovate.json5"].Exists {
				t.Fatal("Renovate configuration entered the plan or changed generation")
			}
		})
	}
}

func TestAlternativeRenovateConfigurationWarns(t *testing.T) {
	for _, name := range []string{".github/renovate.json", ".github/renovate.json5", ".renovaterc", ".renovaterc.json", ".renovaterc.json5", "package.json"} {
		t.Run(name, func(t *testing.T) {
			tree := fixture(t)
			write(t, tree.Root, name, `{"renovate":{}}`)
			if r := tree.renovateResult("main"); r.Status != "warn" {
				t.Fatal(r)
			}
		})
	}
	tree := fixture(t)
	write(t, tree.Root, "package.json", `{"name":"fixture"}`)
	if r := tree.renovateResult("main"); r.Status != "warn" {
		t.Fatal(r)
	}
}

func TestRenovateMissingAmbiguousAndUnsafeFiles(t *testing.T) {
	tree := adoptWithAutomation(t)
	if r := tree.renovateResult("main"); r.Status != "warn" {
		t.Fatal(r)
	}
	write(t, tree.Root, "renovate.json", `{"packageRules":[{"matchFileNames":["mise.toml",".github/workflows/dev-standards.yml",".github/workflows/dev-standards-version-lag.yml",".github/workflows/dev-standards-dependabot-alerts.yml"],"enabled":false},{"matchFileNames":[".standards/mise.project.toml"],"automerge":false}]}`)
	if r := tree.renovateResult("main"); r.Status != "pass" {
		t.Fatal(r)
	}
	write(t, tree.Root, "renovate.json5", protectedRenovate)
	if r := tree.renovateResult("main"); r.Status != "warn" {
		t.Fatal(r)
	}
	if err := os.Remove(filepath.Join(tree.Root, "renovate.json5")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tree.Root, "renovate.json5"), 0o700); err != nil {
		t.Fatal(err)
	}
	if r := tree.renovateResult("main"); r.Status != "warn" {
		t.Fatal(r)
	}
}
