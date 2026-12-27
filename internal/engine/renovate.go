package engine

import (
	"encoding/json"

	"github.com/titanous/json5"
)

// Renovate 設定は認証情報を含みうるので、計画の入力に追加せず、診断にも内容を載せない。
func (t *Tree) renovateResult(component string) Result {
	r := Result{"CORE-RENOVATE-GROUPING", "managed-files", component, "warn", "no local Renovate configuration; confirm generated-file protection manually"}
	var contents []string
	for _, name := range []string{"renovate.json", "renovate.json5"} {
		s, err := t.Read(name)
		if err != nil {
			r.Status, r.Evidence = "warn", "Renovate configuration cannot be read safely"
			return r
		}
		if s.Exists {
			contents = append(contents, s.Content)
		}
	}
	if len(contents) == 0 {
		for _, name := range []string{".github/renovate.json", ".github/renovate.json5", ".renovaterc", ".renovaterc.json", ".renovaterc.json5"} {
			s, err := t.Read(name)
			if err != nil || s.Exists {
				r.Status, r.Evidence = "warn", "alternative Renovate configuration needs manual review"
				return r
			}
		}
		s, err := t.Read("package.json")
		if err != nil {
			r.Status, r.Evidence = "warn", "package.json cannot be read safely for Renovate review"
		} else if s.Exists {
			var pkg map[string]json.RawMessage
			if json.Unmarshal([]byte(s.Content), &pkg) != nil || pkg["renovate"] != nil {
				r.Status, r.Evidence = "warn", "package.json Renovate configuration needs manual review"
			}
		}
		return r
	}
	r.Status, r.Evidence = "warn", "cannot confirm managed-file exclusions and canonical-source manual merge; see Renovate guidance"
	if len(contents) != 1 {
		return r
	}
	// 助言のための解析で過大な構造を展開しない。大きい設定は手動レビューへ回す。
	if len(contents[0]) > 64<<10 {
		return r
	}
	var cfg map[string]any
	if json5.Unmarshal([]byte(contents[0]), &cfg) != nil || cfg == nil {
		return r
	}
	// manager 固有設定や force などの合成順序は、ローカルのルール一覧だけでは証明できない。
	for name, value := range cfg {
		if name == "vulnerabilityAlerts" && keepsManagedFilesProtected(value) {
			continue
		}
		if _, nested := value.(map[string]any); nested {
			return r
		}
	}
	rules, ok := cfg["packageRules"].([]any)
	if !ok {
		return r
	}
	// glob、正規表現、プリセット、条件付きルールを Renovate と別実装で推測しない。
	// 末尾の無条件・完全一致ルールだけを証拠とする。判定不能でも必須 CI は止めない。
	targets := []string{"mise.toml", mainGeneratedWorkflow, versionLagWorkflowPath, dependabotWorkflowPath, ".standards/mise.project.toml"}
	protected := make([]bool, len(targets))
	for _, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			return r
		}
		simple := true
		for key := range rule {
			if key != "description" && key != "matchFileNames" && key != "enabled" && key != "automerge" {
				simple = false
			}
		}
		files, exact := rule["matchFileNames"].([]any)
		for _, file := range files {
			name, ok := file.(string)
			// 別名・別ファイルも lockFiles や matcher の正規化を経て保護対象に一致しうる。
			// 対応するパス以外を非干渉と推測せず、後続の保護ルールでのみ確認し直す。
			supported := false
			for _, target := range targets {
				supported = supported || name == target
			}
			if !ok || !supported {
				exact = false
			}
		}
		for i, target := range targets {
			if !simple || !exact {
				protected[i] = false
				continue
			}
			for _, file := range files {
				name, _ := file.(string)
				if name != target {
					continue
				}
				key := "enabled"
				if target == ".standards/mise.project.toml" {
					key = "automerge"
				}
				if value, exists := rule[key]; exists {
					protected[i] = value == false
				}
			}
		}
	}
	for _, safe := range protected {
		if !safe {
			return r
		}
	}
	r.Status, r.Evidence = "pass", "local trailing exact-path protection rules present; effective Renovate configuration still requires review"
	return r
}

// Renovate は脆弱性の更新で vulnerabilityAlerts の値を packageRules より優先する。
// 更新の有効化と自動マージを変えないと分かるキーだけなら、末尾の保護ルールの判定に進める。
func keepsManagedFilesProtected(value any) bool {
	alerts, ok := value.(map[string]any)
	if !ok {
		return false
	}
	for key, v := range alerts {
		switch key {
		case "enabled", "automerge":
			if v != false {
				return false
			}
		case "description", "platformAutomerge", "minimumReleaseAge", "schedule", "prCreation":
		default:
			return false
		}
	}
	return true
}

const mainGeneratedWorkflow = ".github/workflows/dev-standards.yml"
