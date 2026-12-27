package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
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
		{"alerts-no-automerge", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{automerge:false}, packageRules:", 1), "pass"},
		{"alerts-disabled", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{enabled:false}, packageRules:", 1), "pass"},
		{"alerts-schedule", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{automerge:false, platformAutomerge:false, minimumReleaseAge:null, schedule:['at any time'], prCreation:'immediate'}, packageRules:", 1), "pass"},
		{"alerts-automerge", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{automerge:true}, packageRules:", 1), "warn"},
		{"alerts-reenabled", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{enabled:true, automerge:false}, packageRules:", 1), "warn"},
		{"alerts-unknown-key", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{automerge:false, packageRules:[{enabled:true}]}, packageRules:", 1), "warn"},
		{"alerts-without-rules", `{vulnerabilityAlerts:{automerge:false}}`, "warn"},
		{"alerts-beside-force", strings.Replace(protectedRenovate, "packageRules:", "vulnerabilityAlerts:{automerge:false}, force:{enabled:true}, packageRules:", 1), "warn"},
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

func TestRenovateProtectionExamplePassesWithoutChangingGroups(t *testing.T) {
	doc := bundle.Read("guidance/core/renovate-grouping.md")
	blocks := strings.Split(doc, "```json\n")
	if len(blocks) != 3 {
		t.Fatal("グループと保護ルールの例が必要")
	}
	example, _, ok := strings.Cut(blocks[2], "\n```")
	if !ok {
		t.Fatal("保護ルールの例が閉じていない")
	}
	tree := fixture(t)
	write(t, tree.Root, "renovate.json", example)
	if result := tree.renovateResult("main"); result.Status != "pass" {
		t.Fatalf("文書の保護ルールが pass にならない: %+v", result)
	}
	// 既存グループを先に残し、更新の種類を限定しない保護ルールを末尾に置く。
	group := `{"matchFileNames":[".standards/mise.project.toml"],"matchUpdateTypes":["minor","patch"],"groupName":"mise","automerge":false},`
	withGroup := strings.Replace(example, `"packageRules": [`, `"packageRules": [`+group, 1)
	write(t, tree.Root, "renovate.json", withGroup)
	if result := tree.renovateResult("main"); result.Status != "pass" {
		t.Fatalf("先行グループを保持した保護ルールが pass にならない: %+v", result)
	}
	for _, option := range []string{`"groupName":"mise",`, `"matchUpdateTypes":["minor","patch"],`} {
		conditional := strings.Replace(example, `"automerge": false`, option+`"automerge": false`, 1)
		write(t, tree.Root, "renovate.json", conditional)
		if result := tree.renovateResult("main"); result.Status != "warn" {
			t.Fatalf("条件付き保護を無条件の保護として通した: %+v", result)
		}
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
