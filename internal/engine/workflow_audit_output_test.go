package engine

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func workflowAuditSteps(t *testing.T) map[string]string {
	t.Helper()
	steps := map[string]string{}
	for _, step := range parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["supply-chain"].Steps {
		if step.Name == "Audit generated workflows" || step.Name == "Audit all workflows (warning)" {
			steps[step.Name] = step.Run
		}
	}
	if len(steps) != 2 {
		t.Fatal("両方の監査ステップが必要")
	}
	// 全プロファイルで同じスクリプトを使うことを検査し、下の失敗・秘匿テストの範囲を固定する。
	for _, profile := range []string{"go", "node-npm", "python-uv", "mise-project"} {
		manifest := defaultManifest()
		manifest.Components[0].Profile = profile
		found := 0
		for _, step := range parseSupplyChain(t, componentWorkflow(manifest, "")).Jobs["supply-chain"].Steps {
			if script, ok := steps[step.Name]; ok {
				if script != step.Run {
					t.Fatalf("%s の監査スクリプトが異なる", profile)
				}
				found++
			}
		}
		if found != 2 {
			t.Fatalf("%s に両方の監査がない", profile)
		}
	}
	return steps
}

// 生の診断では同じ行の値が実際に漏れる対照を作り、公開する生成ステップは固定文だけにする。
func TestWorkflowAuditsNeverPrintValuesOnFindingLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成 CI は Linux で実行")
	}
	if _, err := exec.LookPath("mise"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI は実 zizmor による秘匿テストを実行する必要がある")
		}
		t.Skip("mise が必要")
	}
	for _, target := range []string{".github/workflows/ci.yml", mainWorkflowPath, versionLagWorkflowPath, dependabotWorkflowPath} {
		t.Run(filepath.Base(target), func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, mainWorkflowPath, componentWorkflow(defaultManifest(), ""))
			write(t, dir, versionLagWorkflowPath, versionLagWorkflowFor(defaultManifest()))
			write(t, dir, dependabotWorkflowPath, dependabotWorkflowFor(defaultManifest()))
			values := []string{}
			for _, seed := range []string{"A", "B"} {
				prefix, length := "ghp_", 36
				// 別の値も診断の行幅で省略されない位置に置き、対照で漏出を確認する。
				if seed == "B" {
					prefix, length = "other_", 6
				}
				values = append(values, prefix+fmt.Sprintf("%x", sha256.Sum256([]byte("INVALID ZIZMOR TEST FIXTURE "+seed)))[:length])
			}
			write(t, dir, target, "name: Unsafe\non: pull_request\npermissions:\n  contents: read\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo '"+values[0]+" "+values[1]+" ${{ github.event.pull_request.title }}'\n")
			control := "mise exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium .github/workflows"
			raw, err := runWorkflowStep(t, dir, control, nil)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 14 {
				t.Fatal("対照が high の診断行に合成値を含む経路へ到達しない")
			}
			for _, value := range values {
				if !strings.Contains(raw, value) {
					t.Fatal("対照が同じ行の合成値を再掲しない")
				}
			}
			for name, script := range workflowAuditSteps(t) {
				output, err := runWorkflowStep(t, dir, script, nil)
				want := "::warning::Workflow audit found medium or high findings; inspect locally in a private terminal.\n"
				if name == "Audit generated workflows" {
					if target != ".github/workflows/ci.yml" {
						if !errors.As(err, &exit) || exit.ExitCode() != 14 {
							t.Fatal("生成物の high を失敗にしない")
						}
						want = "Generated workflow audit found medium or high findings; inspect locally in a private terminal.\n"
					} else {
						if err != nil {
							t.Fatal("手書きだけの指摘で生成物の監査を失敗にした")
						}
						want = "Generated workflow audit passed.\n"
					}
				} else if err != nil {
					t.Fatal("全体の high を警告へ変換しない")
				}
				for _, value := range values {
					if strings.Contains(output, value) {
						t.Fatal("監査が合成値を公開ログへ再掲した")
					}
				}
				if output != want {
					t.Fatal("監査が固定文以外の診断を出した")
				}
			}
		})
	}
}

// 解析不能の入力をスキップして成功とせず、生の値も公開ログへ載せない。
func TestWorkflowAuditsRejectMalformedInputsWithoutPrintingValues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成 CI は Linux で実行")
	}
	for _, target := range []string{mainWorkflowPath, versionLagWorkflowPath, dependabotWorkflowPath, ".github/workflows/consumer.yml"} {
		t.Run(filepath.Base(target), func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, mainWorkflowPath, componentWorkflow(defaultManifest(), ""))
			write(t, dir, versionLagWorkflowPath, versionLagWorkflow)
			write(t, dir, dependabotWorkflowPath, dependabotWorkflowFor(defaultManifest()))
			write(t, dir, target, "name: private-marker\non: [\n")
			for name, script := range workflowAuditSteps(t) {
				out, err := runWorkflowStep(t, dir, script, nil)
				if name == "Audit generated workflows" && target == ".github/workflows/consumer.yml" {
					if err != nil || out != "Generated workflow audit passed.\n" {
						t.Fatalf("利用先の構文不正が生成物の監査へ混入: %v %s", err, out)
					}
					continue
				}
				label := "Workflow audit"
				if name == "Audit generated workflows" {
					label = "Generated workflow audit"
				}
				if err == nil || out != label+" failed (scanner error); inspect locally in a private terminal.\n" {
					t.Fatalf("解析失敗とログ秘匿を維持しない: %v %s", err, out)
				}
			}
		})
	}
}

// mise の取得・起動エラーと zizmor の診断の両方を覆い、値を捨てても終了コードは保持する。
func TestWorkflowAuditsSuppressStartupDiagnosticsAndPreserveStatuses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成 CI は Linux で実行")
	}
	dir := t.TempDir()
	for _, binary := range []string{"mise", "zizmor"} {
		write(t, dir, binary, `#!/bin/sh
case "$*" in
  'exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium .github/workflows'|'exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium .github/workflows/dev-standards.yml .github/workflows/dev-standards-version-lag.yml .github/workflows/dev-standards-dependabot-alerts.yml'|'--offline --strict-collection --min-severity medium .github') ;;
  *) exit 99 ;;
esac
echo "$PRIVATE_DIAGNOSTIC"
echo "$PRIVATE_DIAGNOSTIC" >&2
exit "$AUDIT_STATUS"
`)
		if err := os.Chmod(filepath.Join(dir, binary), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// 自リポジトリの CI も同じ出力保護を適用する。
	config, err := os.ReadFile("../../mise.toml")
	if err != nil {
		t.Fatal(err)
	}
	var tasks struct {
		Tasks map[string]struct {
			Run   any
			Shell string
		}
	}
	if _, err := toml.Decode(string(config), &tasks); err != nil {
		t.Fatal(err)
	}
	scripts := workflowAuditSteps(t)
	rootScript, ok := tasks.Tasks["security:actions"].Run.(string)
	if !ok || rootScript == "" || tasks.Tasks["security:actions"].Shell != "bash -c" {
		t.Fatal("自リポジトリの監査タスクがない")
	}
	scripts["Repository workflow audit"] = rootScript
	for name, script := range scripts {
		for _, status := range []int{0, 13, 14, 1, 2, 3, 127} {
			t.Run(name+"/"+strconv.Itoa(status), func(t *testing.T) {
				output, err := runWorkflowStep(t, dir, `PATH="`+dir+`:$PATH"`+"\n"+script, []string{"AUDIT_STATUS=" + strconv.Itoa(status), "PRIVATE_DIAGNOSTIC=private startup or scanner diagnostic"})
				whole := name == "Audit all workflows (warning)"
				finding := status == 13 || status == 14
				wantStatus := status
				if whole && finding {
					wantStatus = 0
				}
				if wantStatus == 0 {
					if err != nil {
						t.Fatal("成功または警告を失敗にした")
					}
				} else {
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != wantStatus {
						t.Fatal("監査の失敗コードを変更した")
					}
				}
				label := "Workflow audit"
				if name == "Audit generated workflows" {
					label = "Generated workflow audit"
				}
				want := label + " passed.\n"
				if finding {
					want = label + " found medium or high findings; inspect locally in a private terminal.\n"
				} else if status != 0 {
					want = label + " failed (scanner error); inspect locally in a private terminal.\n"
				}
				if whole && finding {
					want = "::warning::" + want
				}
				if output != want {
					t.Fatal("起動・監査の診断が公開ログに混ざった")
				}
			})
		}
	}
}
