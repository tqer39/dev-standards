package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSupplyChainToolCacheIsIsolatedAndReadOnlyForPRs(t *testing.T) {
	for _, profile := range []string{"go", "node-npm", "python-uv", "mise-project"} {
		m := defaultManifest()
		m.Components[0].Profile = profile
		var restore, save, mise, discard supplyChainStep
		for _, step := range parseSupplyChain(t, componentWorkflow(m, "")).Jobs["supply-chain"].Steps {
			switch step.Name {
			case "Restore audit tools":
				restore = step
			case "Save audit tools":
				save = step
			case "Discard partial audit tool cache":
				discard = step
			}
			if strings.HasPrefix(step.Uses, "jdx/mise-action@") {
				mise = step
			}
		}
		if restore.With["key"] == "" || restore.With["key"] != save.With["key"] || restore.With["restore-keys"] != "" {
			t.Fatal("復元・保存のキーが違うか、前方一致を使っている")
		}
		if restore.ID != "audit-tools" || discard.If != "${{ steps.audit-tools.outputs.cache-hit != 'true' }}" || discard.Env["AUDIT_TOOL_INSTALLS"] != restore.With["path"] || discard.Run != `rm -rf -- "$AUDIT_TOOL_INSTALLS"` {
			t.Fatal("部分一致のキャッシュを使用前に破棄しない")
		}
		for _, value := range []string{"runner.os", "runner.arch", "mise-2026.10.24", "zizmor-1.32.0", "betterleaks-1.10.1"} {
			if !strings.Contains(restore.With["key"], value) {
				t.Fatalf("キーに %s がない", value)
			}
		}
		if restore.If != "${{ !startsWith(github.ref, 'refs/tags/') }}" || save.If != "${{ success() && steps.audit-tools.outputs.cache-hit != 'true' && github.event_name == 'push' && github.ref == format('refs/heads/{0}', github.event.repository.default_branch) }}" {
			t.Fatal("PR・タグ・失敗時に保存または復元できる")
		}
		if restore.With["path"] != mise.With["mise_dir"]+"/installs" || save.With["path"] != restore.With["path"] || mise.With["mise_dir"] != "${{ runner.temp }}/dev-standards-supply-chain" {
			t.Fatal("プロジェクトのキャッシュと分離していない")
		}
		if !strings.Contains(restore.With["key"], "mise-"+mise.With["version"]) {
			t.Fatal("mise の版とキーが不一致")
		}
		for _, step := range parseSupplyChain(t, componentWorkflow(m, "")).Jobs["supply-chain"].Steps {
			for _, tool := range []string{"aqua:zizmorcore/zizmor", "aqua:betterleaks/betterleaks"} {
				if _, tail, ok := strings.Cut(step.Run, tool+"@"); ok {
					name := tool[strings.LastIndex(tool, "/")+1:]
					if !strings.Contains(restore.With["key"], name+"-"+strings.Fields(tail)[0]) {
						t.Fatal("監査ツールの版とキーが不一致")
					}
				}
			}
		}
	}
}

func TestSupplyChainPreservesProjectPreflightCacheRestrictions(t *testing.T) {
	m := defaultManifest()
	m.Components[0].Profile = "node-npm"
	m.CI.NodePreflight = "scripts/check-ci-security.mjs"
	workflow := componentWorkflow(m, "")
	if strings.Contains(workflow, "actions/cache") || !strings.Contains(workflow, "Audit all workflows (warning)") || !strings.Contains(workflow, "Audit generated workflows") {
		t.Fatal("事前検査の制限を緩和したか、監査を省略した")
	}
}

// 指摘だけを警告にし、検査エラーは必須チェックへ伝える。
func TestWholeWorkflowAuditWarnsOnFindingsButFailsOnErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成 CI は Linux で実行")
	}
	var script string
	for _, step := range parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["supply-chain"].Steps {
		if step.Name == "Audit all workflows (warning)" {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("全体検査がない")
	}
	dir := t.TempDir()
	write(t, dir, "mise", "#!/bin/sh\ncase \"$*\" in *'zizmor --offline --strict-collection --min-severity medium .github/workflows') exit \"$AUDIT_STATUS\";; *) exit 99;; esac\n")
	if err := os.Chmod(filepath.Join(dir, "mise"), 0700); err != nil {
		t.Fatal(err)
	}
	script = `PATH="` + dir + `:$PATH"` + "\n" + script
	for _, code := range []string{"0", "13", "14", "1", "2", "3", "127"} {
		out, err := runWorkflowStep(t, dir, script, []string{"AUDIT_STATUS=" + code})
		finding := code == "13" || code == "14"
		if (err == nil) != (code == "0" || finding) || strings.Contains(out, "::warning::") != finding {
			t.Fatalf("終了コード %s: %v %s", code, err, out)
		}
	}
}

func TestGeneratedWorkflowsPassRealZizmorAndWarnOnUnsafeProjectWorkflow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成 CI は Linux で実行")
	}
	if _, err := exec.LookPath("mise"); err != nil {
		t.Skip("mise が必要")
	}
	for _, profile := range []string{"go", "node-npm", "python-uv", "mise-project"} {
		m := defaultManifest()
		m.Components[0].Profile = profile
		dir := t.TempDir()
		write(t, dir, mainWorkflowPath, componentWorkflow(m, ""))
		write(t, dir, versionLagWorkflowPath, versionLagWorkflowFor(m))
		write(t, dir, dependabotWorkflowPath, dependabotWorkflowFor(m))
		var generated, all string
		for _, step := range parseSupplyChain(t, componentWorkflow(m, "")).Jobs["supply-chain"].Steps {
			if step.Name == "Audit generated workflows" {
				generated = step.Run
			}
			if step.Name == "Audit all workflows (warning)" {
				all = step.Run
			}
		}
		if out, err := runWorkflowStep(t, dir, generated, nil); err != nil {
			t.Fatalf("%s 生成物の監査: %v %s", profile, err, out)
		}
		write(t, dir, ".github/workflows/ci.yml", "name: Unsafe\non: pull_request\npermissions:\n  contents: read\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo '${{ github.event.pull_request.title }}'\n")
		if out, err := runWorkflowStep(t, dir, all, nil); err != nil || out != "::warning::Workflow audit found medium or high findings; inspect locally in a private terminal.\n" {
			t.Fatalf("%s 手書きの危険なワークフローを警告しない: %v %s", profile, err, out)
		}
	}
}
