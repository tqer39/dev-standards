package engine

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const mainWorkflowPath = ".github/workflows/dev-standards.yml"

type supplyChainStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	If   string            `yaml:"if"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

type supplyChainDocument struct {
	Jobs map[string]struct {
		Needs  []string          `yaml:"needs"`
		If     string            `yaml:"if"`
		RunsOn string            `yaml:"runs-on"`
		Steps  []supplyChainStep `yaml:"steps"`
	} `yaml:"jobs"`
}

func parseSupplyChain(t *testing.T, content string) supplyChainDocument {
	t.Helper()
	var document supplyChainDocument
	if err := yaml.Unmarshal([]byte(content), &document); err != nil {
		t.Fatal(err)
	}
	return document
}

func supplyChainGate(t *testing.T, steps []supplyChainStep) (int, supplyChainStep) {
	t.Helper()
	for i, step := range steps {
		if step.Name == "Require the supply-chain job" {
			return i, step
		}
	}
	t.Fatal("required job lacks the supply-chain gate")
	return 0, supplyChainStep{}
}

func requiredJobName(profile string) string {
	if profile == "go" {
		return "workflow-result"
	}
	return "standards-check"
}

// The required check of each project is the existing job, so the new job only
// protects a project when that job waits for it and fails with it.
func TestSupplyChainJobGatesRequiredJobInEveryProfile(t *testing.T) {
	for _, profile := range []string{"go", "node-npm", "python-uv", "mise-project"} {
		t.Run(profile, func(t *testing.T) {
			m := defaultManifest()
			m.Components[0].Profile = profile
			document := parseSupplyChain(t, componentWorkflow(m, ""))
			if len(document.Jobs) != 2 {
				t.Fatalf("unexpected jobs: %v", document.Jobs)
			}
			required, ok := document.Jobs[requiredJobName(profile)]
			if !ok {
				t.Fatal("required job name changed")
			}
			if len(required.Needs) != 1 || required.Needs[0] != "supply-chain" || required.If != "always()" {
				t.Fatalf("required job can be skipped or does not wait: needs=%v if=%q", required.Needs, required.If)
			}
			at, gate := supplyChainGate(t, required.Steps)
			if gate.Env["SUPPLY_CHAIN"] != "${{ needs.supply-chain.result }}" || gate.Run != `test "$SUPPLY_CHAIN" = success` || gate.If != "" {
				t.Fatalf("required job does not fail with the supply-chain job: %+v", gate)
			}
			// Only checkout may precede the gate: the job must fail before it installs tools or runs project code.
			if at != 1 || !strings.HasPrefix(required.Steps[0].Uses, "actions/checkout@") {
				t.Fatalf("gate must directly follow checkout: %+v", required.Steps[:at+1])
			}
			job := document.Jobs["supply-chain"]
			if job.RunsOn != "ubuntu-24.04" || len(job.Needs) != 0 {
				t.Fatalf("supply-chain job must start first on Linux: %+v", job)
			}
			var audit, secrets string
			for _, step := range job.Steps {
				switch {
				case strings.HasPrefix(step.Uses, "actions/checkout@"):
					if step.With["persist-credentials"] != "false" {
						t.Fatal("checkout keeps credentials")
					}
				case strings.HasPrefix(step.Uses, "jdx/mise-action@"):
					if step.With["install"] != "false" || step.With["cache"] != "false" {
						t.Fatalf("job installs project tools or shares the tool cache: %v", step.With)
					}
				case step.Name == "Audit generated workflows":
					audit = step.Run
				case step.Name == "Scan the working tree for secrets":
					secrets = step.Run
					if step.If != "${{ !cancelled() }}" {
						t.Fatal("secret scan is skipped when the workflow audit fails")
					}
				}
			}
			if !strings.Contains(audit, "mise exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium "+mainWorkflowPath+" "+versionLagWorkflowPath+" "+dependabotWorkflowPath+" >/dev/null 2>&1") {
				t.Fatalf("audit must be pinned and limited to generated workflows: %s", audit)
			}
			if !strings.Contains(secrets, "mise exec aqua:betterleaks/betterleaks@1.10.1 -- betterleaks dir --no-banner --redact --unsafe-auto-load-config . >/dev/null 2>&1") {
				t.Fatalf("secret scan must suppress all scanner output: %s", secrets)
			}
			if strings.Contains(secrets, "--verbose") {
				t.Fatalf("verbose output prints the other secrets on a reported line: %s", secrets)
			}
		})
	}
}

// betterleaks 1.10.1 の verbose は同じ行の別の値を公開ログに残してしまう。
// 値・ファイル名・ルール ID・診断を出力せず、検出時の失敗は維持する。
func TestSecretScanStepNeverPrintsSecretValues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("generated steps run on GitHub-hosted Linux")
	}
	if _, err := exec.LookPath("mise"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must run the secret scan step")
		}
		t.Skip("mise is not installed")
	}
	var scan string
	for _, step := range parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["supply-chain"].Steps {
		if step.Name == "Scan the working tree for secrets" {
			scan = step.Run
		}
	}
	// Built at run time so that this file holds no value a scanner reports.
	var values []string
	for _, seed := range []string{"A", "B"} {
		values = append(values, "ghp_"+fmt.Sprintf("%x", sha256.Sum256([]byte("THIS IS AN INVALID TEST FIXTURE "+seed)))[:36])
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fixture.txt"), []byte("token0="+values[0]+" token1="+values[1]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := runWorkflowStep(t, dir, scan, nil)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("scan must fail on a finding: %v", err)
	}
	if output != "Secret scan failed (finding or scanner error); inspect locally in a private terminal.\n" {
		t.Fatal("scan must emit only the fixed failure message")
	}
	for _, value := range values {
		if strings.Contains(output, value) {
			t.Fatal("scan printed a secret value")
		}
	}
}

// 入力値がメタデータや診断に回る経路も、同じ生成ステップで遮断する。
func TestSecretScanSuppressesMetadataAndDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("generated steps run on GitHub-hosted Linux")
	}
	if _, err := exec.LookPath("mise"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must run the secret scan step")
		}
		t.Skip("mise is not installed")
	}
	var scan string
	for _, step := range parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["supply-chain"].Steps {
		if step.Name == "Scan the working tree for secrets" {
			scan = step.Run
		}
	}
	value := "ghp_" + fmt.Sprintf("%x", sha256.Sum256([]byte("INVALID METADATA FIXTURE")))[:36]
	for _, tc := range []struct {
		name, filename, config string
		clean                  bool
	}{
		{"filename", value + ".txt", "", false},
		{"rule-id", "fixture.txt", "[extend]\nuseDefault = true\n[[rules]]\nid = '" + value + "'\nregex = 'ghp_[a-f0-9]{36}'\n", false},
		{"regex-error", "fixture.txt", "[[rules]]\nid = 'invalid'\nregex = '(" + value + "'\n", false},
		{"config-error", "fixture.txt", "invalid = [ '" + value + "'\n", false},
		{"clean", "clean.txt", "", true},
		{"existing-exclusion", "fixture.txt", "[extend]\nuseDefault = true\n[[allowlists]]\npaths = ['fixture[.]txt']\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			content := "token=" + value + "\n"
			if tc.name == "clean" {
				content = "clean\n"
			}
			write(t, dir, tc.filename, content)
			if tc.config != "" {
				write(t, dir, ".betterleaks.toml", tc.config)
			}
			// 対照では実際に値がメタデータ・診断へ到達したことだけを確認し、出力は表示しない。
			control := `mise exec aqua:betterleaks/betterleaks@1.10.1 -- betterleaks dir --no-banner --redact --unsafe-auto-load-config --report-format template --report-template <(printf '%s' '{{range .}}{{.File}} {{.RuleID}}{{end}}') --report-path - .`
			raw, controlErr := runWorkflowStep(t, dir, control, nil)
			if (controlErr == nil) != tc.clean {
				t.Fatal("control scanner did not reach the expected outcome")
			}
			if (tc.name == "filename" || tc.name == "rule-id" || tc.name == "regex-error") && !strings.Contains(raw, value) {
				t.Fatal("control did not exercise the leaking metadata or diagnostic path")
			}
			output, err := runWorkflowStep(t, dir, scan, nil)
			want := "Secret scan failed (finding or scanner error); inspect locally in a private terminal.\n"
			if tc.clean {
				want = "Secret scan passed.\n"
			}
			if (err == nil) != tc.clean || output != want || strings.Contains(output, value) {
				t.Fatalf("unexpected scan status or non-fixed output: success=%v", err == nil)
			}
		})
	}
}

func TestSecretScanPreservesToolStartupFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("generated steps run on GitHub-hosted Linux")
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "failing-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nprintf 'PRIVATE_STARTUP_DETAIL'\nprintf 'PRIVATE_STARTUP_DETAIL' >&2\nexit 23\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var scan string
	for _, step := range parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["supply-chain"].Steps {
		if step.Name == "Scan the working tree for secrets" {
			scan = strings.Replace(step.Run, "mise exec", fmt.Sprintf("%q exec", tool), 1)
		}
	}
	output, err := runWorkflowStep(t, dir, scan, nil)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 || output != "Secret scan failed (finding or scanner error); inspect locally in a private terminal.\n" {
		t.Fatal("startup failure changed exit status or leaked output")
	}
}

// 優先される ignore ファイルだけの変更で検出が消える経路を、実バイナリで固定する。
func TestSecretIgnoreFilePriorityAndFingerprintSuppression(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("generated steps run on GitHub-hosted Linux")
	}
	if _, err := exec.LookPath("mise"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must run the secret scan step")
		}
		t.Skip("mise is not installed")
	}
	var scan string
	for _, step := range parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["supply-chain"].Steps {
		if step.Name == "Scan the working tree for secrets" {
			scan = step.Run
		}
	}
	dir := t.TempDir()
	var fixture strings.Builder
	for _, seed := range []string{"A", "B"} {
		value := "ghp_" + fmt.Sprintf("%x", sha256.Sum256([]byte("INVALID IGNORE FIXTURE "+seed)))[:36]
		fmt.Fprintf(&fixture, "token=%s\n", value)
	}
	write(t, dir, "fixture.txt", fixture.String())
	// 場所の確認は非公開の JSON に限定し、fingerprint 取得後すぐに削除する。
	report := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(report, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, scanErr := runWorkflowStep(t, dir, "umask 077\nmise exec aqua:betterleaks/betterleaks@1.10.1 -- betterleaks dir --no-banner --redact --unsafe-auto-load-config --report-format json --report-path \"$PRIVATE_REPORT\" .", []string{"PRIVATE_REPORT=" + report})
	var exit *exec.ExitError
	if !errors.As(scanErr, &exit) || exit.ExitCode() != 1 {
		t.Fatal("control scanner did not detect the fixture")
	}
	info, err := os.Stat(report)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("private report permissions changed")
	}
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatal("private report could not be read")
	}
	if err := os.Remove(report); err != nil {
		t.Fatal("private report could not be removed")
	}
	var findings []struct{ Fingerprint string }
	if json.Unmarshal(data, &findings) != nil || len(findings) != 2 {
		t.Fatal("control report lacks the expected findings")
	}
	var fingerprints []string
	for _, finding := range findings {
		if finding.Fingerprint == "" {
			t.Fatal("control report lacks a fingerprint")
		}
		fingerprints = append(fingerprints, finding.Fingerprint)
	}
	ignored := strings.Join(fingerprints, "\n") + "\n"
	for _, tc := range []struct {
		name   string
		files  map[string]string
		ignore bool
	}{
		{"none", nil, false},
		{"legacy", map[string]string{".gitleaksignore": ignored}, true},
		{"modern", map[string]string{".betterleaksignore": ignored}, true},
		{"legacy-partial", map[string]string{".gitleaksignore": fingerprints[0] + "\n"}, false},
		{"modern-partial", map[string]string{".betterleaksignore": fingerprints[0] + "\n"}, false},
		{"modern-empty-wins", map[string]string{".betterleaksignore": "\n", ".gitleaksignore": ignored}, false},
		{"modern-fingerprints-win", map[string]string{".betterleaksignore": ignored, ".gitleaksignore": "\n"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{".betterleaksignore", ".gitleaksignore"} {
				if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
					t.Fatal("ignore fixture could not be reset")
				}
			}
			for name, content := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal("ignore fixture could not be written")
				}
			}
			output, err := runWorkflowStep(t, dir, scan, nil)
			if tc.ignore {
				if err != nil || output != "Secret scan passed.\n" {
					t.Fatal("fingerprints did not suppress the findings")
				}
			} else if !errors.As(err, &exit) || exit.ExitCode() != 1 || output != "Secret scan failed (finding or scanner error); inspect locally in a private terminal.\n" {
				t.Fatal("scan did not retain the findings or fixed output")
			}
		})
	}
}

func TestRequiredJobFailsUnlessSupplyChainSucceeded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("generated steps run on GitHub-hosted Linux")
	}
	_, gate := supplyChainGate(t, parseSupplyChain(t, componentWorkflow(defaultManifest(), "")).Jobs["workflow-result"].Steps)
	for result, pass := range map[string]bool{"success": true, "failure": false, "cancelled": false, "skipped": false, "": false} {
		_, err := runWorkflowStep(t, t.TempDir(), gate.Run, []string{"SUPPLY_CHAIN=" + result})
		if (err == nil) != pass {
			t.Fatalf("supply-chain result %q: %v", result, err)
		}
	}
}

// Profile-specific rewrites replace the first match, so they must keep targeting
// the project job and leave the supply-chain job on Linux without project steps.
func TestSupplyChainJobIsUnaffectedByProjectSettings(t *testing.T) {
	m := defaultManifest()
	m.Components[0].Profile = "node-npm"
	m.CI.NodePreflight = "scripts/check.mjs"
	m.Companions = []Companion{{Profile: "swift", Path: "app"}}
	document := parseSupplyChain(t, componentWorkflow(m, "[\"project:bootstrap\"]\nrun = \"true\"\n"))
	if document.Jobs["standards-check"].RunsOn != "macos-26" || document.Jobs["supply-chain"].RunsOn != "ubuntu-24.04" {
		t.Fatal("companion runner moved to the wrong job")
	}
	for name, job := range document.Jobs {
		preflight, mise := -1, -1
		for i, step := range job.Steps {
			if step.Run == "node scripts/check.mjs" {
				preflight = i
			}
			if strings.HasPrefix(step.Uses, "jdx/mise-action@") {
				mise = i
			}
			if name == "supply-chain" && (strings.Contains(step.Run, "npm ci") || strings.Contains(step.Run, "mise run")) {
				t.Fatalf("supply-chain job runs project code: %s", step.Run)
			}
		}
		if preflight < 0 || preflight > mise {
			t.Fatalf("%s installs mise before the existing preflight", name)
		}
	}
}

// A project's preflight may reject a job that has a run step, or any action
// other than checkout, before it (kazokubi's scripts/check-ci-security.mjs).
// The generated jobs must pass such a check without an exception on the project side.
func TestNodePreflightDirectlyFollowsCheckoutInEveryJob(t *testing.T) {
	for _, profile := range []string{"go", "node-npm", "python-uv", "mise-project"} {
		t.Run(profile, func(t *testing.T) {
			m := defaultManifest()
			m.Components[0].Profile = profile
			m.CI.NodePreflight = "scripts/check.mjs"
			workflows := map[string]string{
				mainWorkflowPath:       componentWorkflow(m, ""),
				versionLagWorkflowPath: versionLagWorkflowFor(m),
				dependabotWorkflowPath: dependabotWorkflowFor(m),
			}
			for path, content := range workflows {
				for name, job := range parseSupplyChain(t, content).Jobs {
					if len(job.Steps) < 2 || !strings.HasPrefix(job.Steps[0].Uses, "actions/checkout@") || job.Steps[1].Run != "node scripts/check.mjs" {
						t.Fatalf("%s %s: preflight must directly follow checkout: %+v", path, name, job.Steps)
					}
				}
			}
			required := parseSupplyChain(t, workflows[mainWorkflowPath]).Jobs[requiredJobName(profile)]
			if at, _ := supplyChainGate(t, required.Steps); at != 2 {
				t.Fatalf("gate must follow the preflight: %+v", required.Steps[:at+1])
			}
		})
	}
}

// An adopted project receives the job through an upgrade plan: the previous
// workflow is replaced atomically, and a human edit still blocks the update.
func TestSupplyChainJobReachesAdoptedProjectByUpgrade(t *testing.T) {
	tree := adoptWithAutomation(t)
	current := read(t, tree.Root, mainWorkflowPath)
	if !strings.Contains(current, "\n  supply-chain:\n") {
		t.Fatal("first adoption lacks the supply-chain job")
	}
	previous := strings.Replace(current, supplyChainJob, "", 1)
	previous = strings.Replace(previous, "    needs: [supply-chain]\n    if: always()\n", "", 1)
	if previous == current || strings.Contains(previous, "needs:") {
		t.Fatal("fixture does not reproduce the previous workflow")
	}
	var state State
	if err := json.Unmarshal([]byte(read(t, tree.Root, ".standards/state.json")), &state); err != nil {
		t.Fatal(err)
	}
	state.Files[mainWorkflowPath] = file(previous)
	write(t, tree.Root, ".standards/state.json", string(JSON(state)))
	write(t, tree.Root, mainWorkflowPath, previous)
	commit(t, tree.Root)
	plan, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(plan.Conflicts) != 0 {
		t.Fatalf("upgrade plan: %+v %v", plan, err)
	}
	injected := errors.New("write failure")
	if err := tree.apply(plan, func(i int) error {
		if i == 1 {
			return injected
		}
		return nil
	}); !errors.Is(err, injected) {
		t.Fatalf("rollback: %v", err)
	}
	if read(t, tree.Root, mainWorkflowPath) != previous {
		t.Fatal("failed upgrade changed the workflow")
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	if read(t, tree.Root, mainWorkflowPath) != current {
		t.Fatal("upgrade did not deliver the supply-chain job")
	}
	commit(t, tree.Root)
	again, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(again.Changes) != 0 || len(again.Conflicts) != 0 {
		t.Fatalf("not idempotent: %+v %v", again, err)
	}
	write(t, tree.Root, mainWorkflowPath, strings.Replace(current, supplyChainJob, "", 1))
	conflict, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(conflict.Conflicts) != 1 {
		t.Fatalf("removed job is not protected: %+v %v", conflict, err)
	}
	if err := tree.Apply(conflict); err == nil {
		t.Fatal("overwrote a human edit")
	}
}
