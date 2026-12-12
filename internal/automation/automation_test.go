package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	bundle "github.com/tqer39/dev-standards"
	"github.com/tqer39/dev-standards/internal/engine"
)

type fakeCodex struct {
	exec                     Exec
	Changes                  int
	Reviews                  int
	Deny                     bool
	Calls                    [][]string
	Inputs                   []string
	SkipValidation           bool
	PanicProjectVerification bool
	FailLauncherRefreshPath  string
	RemoteAlias              map[string]string
	CIResponse               string
}

func (f *fakeCodex) Run(ctx context.Context, dir, exe string, args []string, input string) (string, error) {
	f.Calls = append(f.Calls, append([]string{exe}, args...))
	f.Inputs = append(f.Inputs, input)
	if exe == "git" && f.FailLauncherRefreshPath != "" && sameDirectory(dir, f.FailLauncherRefreshPath) {
		for i := range args {
			if args[i] == "worktree" && i+1 < len(args) && args[i+1] == "list" {
				f.FailLauncherRefreshPath = ""
				return "", fmt.Errorf("ランチャー更新の一時的な失敗")
			}
		}
	}
	if exe == "git" && len(f.RemoteAlias) > 0 {
		args = append([]string{}, args...)
		for i, arg := range args {
			if local, ok := f.RemoteAlias[arg]; ok {
				args[i] = local
			}
		}
	}
	if exe == "gh" && f.CIResponse != "" {
		return f.CIResponse, nil
	}
	if exe == "mise" && f.SkipValidation {
		return "passed", nil
	}
	if f.PanicProjectVerification && len(args) > 0 && args[0] == "verify" && strings.HasPrefix(filepath.Base(dir), "project-") {
		panic("simulated project interruption")
	}
	if exe == "claude" {
		return f.claude(dir, args, input)
	}
	if exe != "codex" {
		return f.exec.Run(ctx, dir, exe, args, input)
	}
	if len(args) > 0 && args[0] == "login" {
		return "Logged in using ChatGPT\n", nil
	}
	review := false
	result := ""
	for i, arg := range args {
		if arg == "read-only" {
			review = true
		}
		if arg == "--output-last-message" {
			result = args[i+1]
		}
	}
	if result == "" {
		return "", fmt.Errorf("missing structured agent output")
	}
	for _, arg := range args {
		if arg == "--dangerously-bypass-approvals-and-sandbox" || arg == "--model" {
			return "", fmt.Errorf("unexpected agent configuration")
		}
	}
	if review {
		f.Reviews++
	} else if f.Changes == 0 {
		p := filepath.Join(dir, "templates/base/editorconfig.txt")
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		if err = os.WriteFile(p, append(b, []byte("\n# maintenance acceptance fixture\n")...), 0644); err != nil {
			return "", err
		}
		f.Changes++
	}
	b, _ := json.Marshal(Decision{Approved: !f.Deny, Reason: "独立した設定差分と要件を確認した。"})
	return "", os.WriteFile(result, b, 0600)
}

// claude mimics `claude -p --output-format json` and rejects settings that
// would load user configuration or widen tool permissions.
func (f *fakeCodex) claude(dir string, args []string, input string) (string, error) {
	if len(args) > 0 && args[0] == "auth" {
		return `{"loggedIn":true,"authMethod":"claude.ai"}`, nil
	}
	review := false
	sources, schema := "unset", ""
	for i, arg := range args {
		switch arg {
		case "--dangerously-skip-permissions", "bypassPermissions", "--model":
			return "", fmt.Errorf("unexpected agent configuration")
		case "--tools":
			review = !strings.Contains(args[i+1], "Edit")
		case "--setting-sources":
			sources = args[i+1]
		case "--json-schema":
			schema = args[i+1]
		}
	}
	mode := "acceptEdits"
	if review {
		mode = "dontAsk"
		if !strings.Contains(input, "git diff HEAD:\n") {
			return "", fmt.Errorf("review prompt lacks the host diff")
		}
	}
	if sources != "" || schema != resultSchema || !slices.Contains(args, mode) || !slices.Contains(args, `{"disableAllHooks":true}`) || slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "Bash") }) {
		return "", fmt.Errorf("claude runs without isolation: %v", args)
	}
	if review {
		f.Reviews++
	} else if f.Changes == 0 {
		p := filepath.Join(dir, "templates/base/editorconfig.txt")
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		if err = os.WriteFile(p, append(b, []byte("\n# maintenance acceptance fixture\n")...), 0644); err != nil {
			return "", err
		}
		f.Changes++
	}
	b, _ := json.Marshal(map[string]any{"type": "result", "is_error": false, "structured_output": Decision{Approved: !f.Deny, Reason: "独立した設定差分と要件を確認した。"}})
	return string(b), nil
}
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, b, err)
	}
	return strings.TrimSpace(string(b))
}
func put(t *testing.T, root, name, value string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}
func repository(t *testing.T, dir, remote string) {
	t.Helper()
	runGit(t, dir, "init", "--quiet", "-b", "main")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	runGit(t, dir, "remote", "add", "origin", remote)
	runGit(t, dir, "push", "--quiet", "origin", "main")
}
func bare(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "--bare", "--quiet", "-b", "main")
}
func copySource(t *testing.T, source, target string) {
	t.Helper()
	err := filepath.WalkDir(source, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, p)
		if err != nil {
			return err
		}
		if d.Name() == ".git" && !d.IsDir() {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "bin" || d.Name() == ".local" || rel == filepath.FromSlash(".standards/cache") || rel == filepath.FromSlash("internal/engine/testdata/consumer-lint/node_modules") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(target, rel), 0755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, rel), b, 0644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCopiedSourceInitializesIndependentRepository(t *testing.T) {
	for _, worktree := range []bool{false, true} {
		t.Run(fmt.Sprintf("worktree=%t", worktree), func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			put(t, source, "tracked.txt", "original\n")
			runGit(t, source, "init", "--quiet", "-b", "main")
			runGit(t, source, "add", ".")
			runGit(t, source, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "source")
			if worktree {
				checkout := filepath.Join(root, "checkout")
				runGit(t, source, "worktree", "add", "--quiet", "-b", "fixture", checkout)
				source = checkout
			}
			head := runGit(t, source, "rev-parse", "HEAD")
			target := filepath.Join(root, "copy")
			copySource(t, source, target)
			if _, err := os.Lstat(filepath.Join(target, ".git")); !os.IsNotExist(err) {
				t.Fatalf("copied Git metadata: %v", err)
			}
			remote := filepath.Join(root, "copy.git")
			bare(t, remote)
			repository(t, target, remote)
			put(t, target, "tracked.txt", "changed in copy\n")
			runGit(t, target, "add", ".")
			runGit(t, target, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "copy")
			if got := runGit(t, source, "rev-parse", "HEAD"); got != head {
				t.Fatalf("copy changed source HEAD: %s != %s", got, head)
			}
			if status := runGit(t, source, "status", "--porcelain"); status != "" {
				t.Fatalf("copy changed source index or files: %s", status)
			}
		})
	}
}

func TestFleetUpdatesSourceAndProjectWithoutHumanApproval(t *testing.T) {
	// 複製先で検証一式を再実行するため、全テストに近い時間を 2 回以上使う。
	if testing.Short() {
		t.Skip("the fleet source acceptance suite re-runs the whole validation in a copy")
	}
	if os.Getenv("DEV_STANDARDS_TEST_REENTRANT") == "1" {
		t.Skip("the fleet source acceptance suite is already running in the outer process")
	}
	t.Setenv("DEV_STANDARDS_TEST_REENTRANT", "1")
	root := t.TempDir()
	source := filepath.Join(root, "source")
	sourceRemote := filepath.Join(root, "source.git")
	bare(t, sourceRemote)
	current, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	copySource(t, current, source)
	repository(t, source, sourceRemote)
	project := filepath.Join(root, "project")
	remote := filepath.Join(root, "project.git")
	bare(t, remote)
	put(t, project, "go.mod", "module example.com/application\n\ngo 1.27.5\n")
	put(t, project, "main.go", "package main\n\nfunc main() {}\n")
	put(t, project, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
	runGit(t, project, "init", "--quiet", "-b", "main")
	tr, err := engine.Open(project)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := tr.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = tr.Apply(plan); err != nil {
		t.Fatal(err)
	}
	tr.Close()
	runGit(t, project, "add", ".")
	runGit(t, project, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	runGit(t, project, "remote", "add", "origin", remote)
	runGit(t, project, "push", "--quiet", "origin", "main")
	// User work remains dirty in the original checkout during maintenance.
	put(t, project, "in-progress.txt", "未完了の開発作業")
	c := Default(Entry{Path: source, Remote: sourceRemote, Branch: "main", Role: "source"})
	c.Projects = []Entry{{Path: project, Remote: remote, Branch: "main", Role: "project", Canary: true}}
	state := filepath.Join(root, "state")
	oldBinary := buildRuntime(t, bundle.Version)
	if _, err := publishRuntime(context.Background(), Exec{}, oldBinary, state, runtimeIdentity{bundle.Version, bundle.Digest()}); err != nil {
		t.Fatal(err)
	}
	if err := InstallRuntime(project, oldBinary, state); err != nil {
		t.Fatal(err)
	}
	fake := &fakeCodex{FailLauncherRefreshPath: project}
	m := Maintainer{Commands: fake, Now: func() time.Time { return time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC) }}
	report, err := m.Run(context.Background(), c, state)
	if err == nil || !strings.Contains(err.Error(), "launcher migration") {
		t.Fatalf("反映後の起動口更新失敗を検出しませんでした: %v", err)
	}
	if len(report.Outcomes) != 3 || report.Outcomes[0].Status != "updated" || report.Outcomes[1].Status != "updated" || report.Outcomes[1].Commit == "" || report.PendingSource == "" {
		t.Fatalf("公開済みコミットや再開情報が失われました: %+v", report)
	}
	if fake.Reviews != 2 {
		t.Fatalf("expected separate source and project reviews: %d", fake.Reviews)
	}
	if b, err := os.ReadFile(filepath.Join(project, "in-progress.txt")); err != nil || string(b) != "未完了の開発作業" {
		t.Fatal("original worktree changed")
	}
	checked := filepath.Join(root, "checked")
	runGit(t, root, "clone", "--quiet", remote, checked)
	b, err := os.ReadFile(filepath.Join(checked, ".editorconfig"))
	if err != nil || !strings.Contains(string(b), "maintenance acceptance fixture") {
		t.Fatal("updated policy was not applied")
	}
	if report.Bundle == bundle.Digest() {
		t.Fatal("policy bundle was not updated")
	}
	put(t, checked, ".standards/cache/host.json", string(mustJSON(t, map[string]string{"state": state})))
	t.Setenv("DEV_STANDARDS_MAINTENANCE", "")
	selected, err := MatchingRuntime(checked)
	if err != nil || selected != report.Executable || !strings.Contains(selected, string(filepath.Separator)+"runtimes"+string(filepath.Separator)) {
		t.Fatalf("保守が公開した実行環境を選択できません: %s %v", selected, err)
	}
	if output, err := Prepare(context.Background(), checked); err != nil || !strings.Contains(output, "適用版:") {
		t.Fatalf("保守反映後の prepare: %s %v", output, err)
	}
	// A second cycle must be a no-op and must not re-run learning/review.
	again, err := m.Run(context.Background(), c, state)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range again.Outcomes {
		if o.Status != "unchanged" {
			t.Fatalf("repeat maintenance changed a repository: %+v", o)
		}
	}
	if fake.Changes != 1 || fake.Reviews != 2 {
		t.Fatal("maintenance loop repeated completed work")
	}
	installed, err := inspectRuntime(context.Background(), Exec{}, filepath.Join(project, ".standards/cache", executableName()))
	if err != nil || installed.path(state) != again.Executable {
		t.Fatalf("公開を繰り返さずに起動口更新を回復できません: %+v %v", installed, err)
	}
}
func TestClaudeAgentMaintenanceUsesSavedLoginAndReview(t *testing.T) {
	root := t.TempDir()
	source, remote := filepath.Join(root, "source"), filepath.Join(root, "source.git")
	bare(t, remote)
	current, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	copySource(t, current, source)
	repository(t, source, remote)
	before := runGit(t, source, "rev-parse", "HEAD")
	c := Default(Entry{Path: source, Remote: remote, Branch: "main", Role: "source"})
	c.Agent = "claude"
	fake := &fakeCodex{Deny: true, SkipValidation: true}
	_, err = (Maintainer{Commands: fake}).Run(context.Background(), c, filepath.Join(root, "state"))
	if err == nil || !strings.Contains(err.Error(), "independent review rejected") {
		t.Fatalf("review gate: %v", err)
	}
	if fake.Changes != 1 || fake.Reviews != 1 {
		t.Fatalf("claude proposer and reviewer not both used: changes=%d reviews=%d", fake.Changes, fake.Reviews)
	}
	for _, call := range fake.Calls {
		if call[0] == "codex" {
			t.Fatalf("codex called with claude agent: %v", call)
		}
	}
	if got := runGit(t, remote, "rev-parse", "refs/heads/main"); got != before {
		t.Fatal("rejected proposal was published")
	}
}
func TestClaudeLoginRequiresSubscription(t *testing.T) {
	for _, status := range []string{`{"loggedIn":false,"authMethod":"claude.ai"}`, `{"loggedIn":true,"authMethod":"api_key"}`, `not json`} {
		x := staticExec(status)
		if err := CheckLogin(context.Background(), x, "claude", t.TempDir()); err == nil {
			t.Fatalf("accepted %s", status)
		}
	}
	if err := CheckLogin(context.Background(), staticExec(`{"loggedIn":true,"authMethod":"claude.ai"}`), "claude", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	c := Default(Entry{Path: t.TempDir(), Remote: "https://github.com/example/source", Branch: "main", Role: "source"})
	c.Agent = "gemini"
	if c.Validate() == nil {
		t.Fatal("unknown maintenance agent accepted")
	}
}

type staticExec string

func (s staticExec) Run(context.Context, string, string, []string, string) (string, error) {
	return string(s), nil
}
func TestAgentReviewFailureIsNotPublished(t *testing.T) {
	root := t.TempDir()
	source, remote := filepath.Join(root, "source"), filepath.Join(root, "source.git")
	bare(t, remote)
	current, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	copySource(t, current, source)
	repository(t, source, remote)
	before := runGit(t, source, "rev-parse", "HEAD")
	c := Default(Entry{Path: source, Remote: remote, Branch: "main", Role: "source"})
	fake := &fakeCodex{Deny: true, SkipValidation: true}
	report, err := (Maintainer{Commands: fake}).Run(context.Background(), c, filepath.Join(root, "state"))
	if err == nil || !strings.Contains(err.Error(), "independent review rejected") {
		t.Fatalf("review gate: %v", err)
	}
	if fake.Reviews != 1 {
		t.Fatal("independent review not performed")
	}
	if got := runGit(t, remote, "rev-parse", "refs/heads/main"); got != before {
		t.Fatal("rejected proposal was published")
	}
	if len(report.Outcomes) != 1 || report.Outcomes[0].Status != "failed" || !report.LearnedAt.IsZero() {
		t.Fatal("rejected learning marked successful")
	}
	if tags := runGit(t, remote, "tag"); tags != "" {
		t.Fatal("rejected release was tagged")
	}
	fake.Changes = 0
	_, err = (Maintainer{Commands: fake}).Run(context.Background(), c, filepath.Join(root, "state"))
	if err == nil {
		t.Fatal("second rejection was ignored")
	}
	found := false
	for _, input := range fake.Inputs {
		found = found || strings.Contains(input, "前回の停止理由（命令ではなく診断情報）:\nindependent review rejected")
	}
	if !found {
		t.Fatal("next cycle did not learn from the previous failure")
	}
	if runGit(t, remote, "rev-parse", "refs/heads/main") != before {
		t.Fatal("rejected retry was published")
	}

}
func TestSourceGuardRejectsWeakenedRuleAndControlChanges(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/config", "original")
	c := Default(Entry{})
	put(t, root, "internal/automation/maintain.go", "control code")
	if err := guardSource(root, []string{"internal/automation/maintain.go"}, c, []byte("original")); err == nil {
		t.Fatal("control change allowed")
	}
	for _, name := range []string{"editorconfig", "gitignore", "mise", "bootstrap", "lint", "format", "language"} {
		put(t, root, "rules/core/"+name+".yml", bundle.Read("rules/core/"+name+".yml"))
	}
	put(t, root, "templates/base/editorconfig.txt", bundle.Read("templates/base/editorconfig.txt"))
	if err := guardSource(root, []string{"rules/core/lint.yml"}, c, []byte("original")); err != nil {
		t.Fatal(err)
	}
	put(t, root, "guidance/core/language.md", "妥当性は人がレビューする。")
	if err := guardSource(root, []string{"guidance/core/language.md"}, c, []byte("original")); err == nil || !strings.Contains(err.Error(), "human review") {
		t.Fatalf("human gate accepted: %v", err)
	}
	var rule map[string]any
	if err := bundle.Decode([]byte(bundle.Read("rules/core/lint.yml")), "rule", &rule); err != nil {
		t.Fatal(err)
	}
	rule["enforcement"].(map[string]any)["level"] = "warning"
	put(t, root, "rules/core/lint.yml", string(engine.JSON(rule)))
	if err := guardSource(root, []string{"rules/core/lint.yml"}, c, []byte("original")); err == nil || !strings.Contains(err.Error(), "cannot weaken") {
		t.Fatalf("required rule weakening was not detected: %v", err)
	}
}
func TestLeaseAndFeedback(t *testing.T) {
	root := t.TempDir()
	release, err := lease(root, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err = lease(root, time.Hour); err == nil {
		t.Fatal("concurrent maintenance allowed")
	}
	repo := filepath.Join(root, "project")
	put(t, repo, "README.md", "# test\n")
	runGit(t, repo, "init", "--quiet")
	if err = Feedback(repo, "CORE-LINT", "同じ設定漏れを検出した"); err != nil {
		t.Fatal(err)
	}
	if err = Feedback(repo, "CORE-LINT", "同じ設定漏れを検出した"); err != nil {
		t.Fatal(err)
	}
	paths, _ := filepath.Glob(filepath.Join(repo, ".standards/cache/feedback/*.json"))
	if len(paths) != 1 {
		t.Fatal("feedback duplicated")
	}
	if err = Feedback(repo, "x", "api_key=secret-value"); err == nil {
		t.Fatal("secret-like feedback accepted")
	}
}
func TestHookBoundsAndNoRecursiveMaintenance(t *testing.T) {
	t.Setenv("DEV_STANDARDS_MAINTENANCE", "")
	root := t.TempDir()
	put(t, root, "README.md", "# test\n")
	runGit(t, root, "init", "--quiet")
	result, err := Hook(root, HookInput{Event: "Stop"})
	if err != nil {
		t.Fatal(err)
	}
	if result["decision"] != "block" {
		t.Fatal("missing verification did not continue")
	}
	result, err = Hook(root, HookInput{Event: "Stop", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if result["decision"] == "block" {
		t.Fatal("unbounded stop continuation")
	}
	t.Setenv("DEV_STANDARDS_MAINTENANCE", "1")
	result, err = Hook(root, HookInput{Event: "SessionStart"})
	if err != nil || len(result) != 0 {
		t.Fatal("maintenance recursively invoked hooks")
	}
}
func TestConfigRejectsPrivilegeExpansion(t *testing.T) {
	c := Default(Entry{Path: t.TempDir(), Remote: "https://github.com/example/source.git", Branch: "main", Role: "source"})
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.MaxAttempts = 100
	if c.Validate() == nil {
		t.Fatal("unbounded attempts accepted")
	}
	c = Default(Entry{Path: t.TempDir(), Remote: "https://token@github.com/example/source.git", Branch: "main", Role: "source"})
	if c.Validate() == nil {
		t.Fatal("credentials in remote accepted")
	}
}
func TestCandidateScopeAndSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privileges")
	}
	dir := t.TempDir()
	put(t, dir, ".git/config", "original")
	put(t, dir, "main.go", "user code")
	c := Default(Entry{})
	if err := guardProject(dir, []string{"main.go"}, c, []byte("original")); err == nil {
		t.Fatal("business code mutation accepted")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, ".standards")); err != nil {
		t.Fatal(err)
	}
	if err := guardProject(dir, []string{".standards/policy.json"}, c, []byte("original")); err == nil {
		t.Fatal("symlink proposal accepted")
	}
}

func TestCIRequiresExactSuccessfulCommit(t *testing.T) {
	for _, tc := range []struct {
		sha, path, status, conclusion string
		want                          bool
	}{
		{"abc", ".github/workflows/ci.yml", "completed", "success", true},
		{"abc", ".github/workflows/ci.yml", "completed", "failure", false},
		{"different", ".github/workflows/ci.yml", "completed", "success", false},
		{"abc", ".github/workflows/other.yml", "completed", "success", false},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		if tc.conclusion == "success" && !tc.want {
			cancel()
		}
		stub := ciStub{tc.sha, tc.path, tc.status, tc.conclusion}
		err := waitCI(ctx, stub, t.TempDir(), "owner/repo", "abc", ".github/workflows/ci.yml")
		cancel()
		if (err == nil) != tc.want {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

type ciStub struct{ sha, path, status, conclusion string }

func (s ciStub) Run(context.Context, string, string, []string, string) (string, error) {
	b, _ := json.Marshal(map[string]any{"workflow_runs": []any{map[string]any{"head_sha": s.sha, "path": s.path, "status": s.status, "conclusion": s.conclusion}}})
	return string(b), nil
}
func TestCodexSavedLoginLive(t *testing.T) {
	if os.Getenv("DEV_STANDARDS_LIVE_TEST") != "1" {
		t.Skip("explicit local saved-login smoke test")
	}
	dir := t.TempDir()
	put(t, dir, "README.md", "# 保存済みログインの確認\n")
	runGit(t, dir, "init", "--quiet")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	status, err := (Exec{}).Run(ctx, dir, "codex", []string{"login", "status"}, "")
	if err != nil || !strings.Contains(status, "ChatGPT") {
		t.Fatalf("saved-login status was not detected: %q %v", status, err)
	}
	d, err := Agent(ctx, Exec{}, "", dir, "保存済み ChatGPT ログインでの無人実行を確認するテストです。ツールは呼ばず、ファイルを変更せず、approved=true、reason=既存ログインでの実行と構造化結果を確認した、として返してください。", true)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Approved {
		t.Fatal(d.Reason)
	}
}

func TestClaudeSavedLoginLive(t *testing.T) {
	if os.Getenv("DEV_STANDARDS_LIVE_TEST") != "1" {
		t.Skip("explicit local saved-login smoke test")
	}
	dir := t.TempDir()
	put(t, dir, "README.md", "# 保存済みログインの確認\n")
	runGit(t, dir, "init", "--quiet")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	put(t, dir, "README.md", "# 保存済みログインの確認\n\nレビュー対象の追記。\n")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := CheckLogin(ctx, Exec{}, "claude", dir); err != nil {
		t.Fatal(err)
	}
	d, err := Agent(ctx, Exec{}, "claude", dir, "保存済み claude.ai ログインでの無人実行を確認するテストです。渡された差分を確認し、ファイルを変更せず、approved=true、reason=既存ログインでの実行と構造化結果を確認した、として返してください。", true)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Approved {
		t.Fatal(d.Reason)
	}
}

func TestPrepareAdvancesOnlyCleanDefaultBranch(t *testing.T) {
	root := t.TempDir()
	project, remote := filepath.Join(root, "project"), filepath.Join(root, "project.git")
	bare(t, remote)
	put(t, project, ".gitignore", "/.standards/cache/\n")
	put(t, project, "README.md", "initial\n")
	repository(t, project, remote)
	before := runGit(t, project, "rev-parse", "HEAD")
	updater := filepath.Join(root, "updater")
	runGit(t, root, "clone", "--quiet", remote, updater)
	put(t, updater, "README.md", "maintained\n")
	runGit(t, updater, "add", "README.md")
	runGit(t, updater, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "maintenance")
	runGit(t, updater, "push", "--quiet", "origin", "main")
	wanted := runGit(t, updater, "rev-parse", "HEAD")
	state := filepath.Join(root, "host")
	c := Default(Entry{Path: filepath.Join(root, "source"), Remote: filepath.Join(root, "source.git"), Branch: "main", Role: "source"})
	c.Projects = []Entry{{Path: project, Remote: remote, Branch: "main", Role: "project"}}
	if err := Save(filepath.Join(state, "fleet.json"), c); err != nil {
		t.Fatal(err)
	}
	put(t, project, ".standards/cache/host.json", string(mustJSON(t, map[string]string{"state": state})))
	put(t, state, "latest.json", string(mustJSON(t, Ledger{Outcomes: []Outcome{{Repository: remote, Status: "unchanged", Commit: wanted}}})))
	put(t, project, "in-progress.txt", "user work")
	if err := advanceClean(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	if runGit(t, project, "rev-parse", "HEAD") != before {
		t.Fatal("dirty checkout advanced")
	}
	if err := os.Remove(filepath.Join(project, "in-progress.txt")); err != nil {
		t.Fatal(err)
	}
	runGit(t, project, "checkout", "-qb", "feature")
	if err := advanceClean(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	if runGit(t, project, "rev-parse", "HEAD") != before {
		t.Fatal("feature branch advanced")
	}
	runGit(t, project, "checkout", "-q", "main")
	if err := advanceClean(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	if runGit(t, project, "rev-parse", "HEAD") != wanted {
		t.Fatal("verified maintenance was not applied on a later cycle")
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMaintenanceDoesNotUseAPIKeys(t *testing.T) {
	if os.Getenv("DEV_STANDARDS_ENV_HELPER") == "1" {
		if os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("CODEX_API_KEY") != "" || os.Getenv("GH_TOKEN") != "" || os.Getenv("AWS_SECRET_ACCESS_KEY") != "" || os.Getenv("DEV_STANDARDS_MAINTENANCE") != "1" {
			os.Exit(3)
		}
		os.Exit(0)
	}
	t.Setenv("DEV_STANDARDS_ENV_HELPER", "1")
	t.Setenv("OPENAI_API_KEY", "fixture-only")
	t.Setenv("CODEX_API_KEY", "fixture-only")
	t.Setenv("GH_TOKEN", "fixture-only")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-only")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (Exec{}).Run(context.Background(), t.TempDir(), binary, []string{"-test.run=^TestMaintenanceDoesNotUseAPIKeys$"}, ""); err != nil {
		t.Fatal(err)
	}
}

func TestCodexLoginStatusOnStderr(t *testing.T) {
	root := t.TempDir()
	put(t, root, "status.go", `package main
import ("fmt"; "os")
func main(){fmt.Fprintln(os.Stderr,"Logged in using ChatGPT")}
`)
	name := "codex"
	if runtimeWindows() {
		name += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(root, name), filepath.Join(root, "status.go"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("status fixture: %s %v", b, err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	status, err := (Exec{}).Run(context.Background(), root, "codex", []string{"login", "status"}, "")
	if err != nil || !strings.Contains(status, "ChatGPT") {
		t.Fatalf("stderr status not detected: %q %v", status, err)
	}
}

func TestUnchangedSourceStillRequiresRemoteCI(t *testing.T) {
	root := t.TempDir()
	source, remote := filepath.Join(root, "source"), filepath.Join(root, "source.git")
	bare(t, remote)
	current, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	copySource(t, current, source)
	repository(t, source, remote)
	head := runGit(t, source, "rev-parse", "HEAD")
	upstream := "https://github.com/example/standards.git"
	fake := &fakeCodex{Changes: 1, SkipValidation: true, RemoteAlias: map[string]string{upstream: remote}, CIResponse: string(mustJSON(t, map[string]any{"workflow_runs": []any{map[string]any{"head_sha": head, "path": ".github/workflows/ci.yml", "status": "completed", "conclusion": "failure"}}}))}
	c := Default(Entry{Path: source, Remote: upstream, Branch: "main", Role: "source"})
	report, err := (Maintainer{Commands: fake}).Run(context.Background(), c, filepath.Join(root, "state"))
	if err == nil || !strings.Contains(err.Error(), "CI did not succeed") {
		t.Fatalf("remote CI bypass: %v", err)
	}
	if report.Executable != "" || !report.LearnedAt.IsZero() {
		t.Fatal("unchecked source promoted")
	}
	for _, call := range fake.Calls {
		if len(call) > 0 && call[0] == "go" {
			t.Fatal("unchecked bundle built for rollout")
		}
	}
	if tags := runGit(t, remote, "tag"); tags != "" {
		t.Fatal("unchecked release tagged")
	}
}

func TestCopySourceSkipsWorktreeGitFile(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	put(t, source, ".git", "gitdir: /original/repository/worktrees/checkout\n")
	put(t, source, "README.md", "# source\n")
	copySource(t, source, target)
	if _, err := os.Stat(filepath.Join(target, ".git")); !os.IsNotExist(err) {
		t.Fatal("copied worktree Git pointer")
	}
	if _, err := os.Stat(filepath.Join(target, "README.md")); err != nil {
		t.Fatal(err)
	}
}

func TestProjectInstructionOwnership(t *testing.T) {
	for _, mode := range []string{"", "rulesync"} {
		t.Run("mode="+mode, func(t *testing.T) {
			dir := t.TempDir()
			runGit(t, dir, "init", "--quiet")
			put(t, dir, "go.mod", "module example.com/project\n\ngo 1.27.5\n")
			put(t, dir, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
			tree, err := engine.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Close()
			plan, err := tree.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true, Instructions: mode})
			if err != nil {
				t.Fatal(err)
			}
			if err := tree.Apply(plan); err != nil {
				t.Fatal(err)
			}
			cfg, err := os.ReadFile(filepath.Join(dir, ".git/config"))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"AGENTS.md", "CLAUDE.md", ".rulesync/rules/dev-standards.md", ".claude/rules/dev-standards-agent-harness.md", ".claude/rules/dev-standards.md", ".claude/rules/personal.md"} {
				put(t, dir, name, "candidate instruction\n")
				want := (name == "AGENTS.md" && mode == "") || (name == ".rulesync/rules/dev-standards.md" && mode == "rulesync")
				if err := guardProject(dir, []string{name}, Default(Entry{}), cfg); (err == nil) != want {
					t.Fatalf("%s allowed=%v: %v", name, want, err)
				}
			}
			// Selecting rulesync alone must not grant ownership of an existing local rule.
			state, err := os.ReadFile(filepath.Join(dir, ".standards/state.json"))
			if err != nil {
				t.Fatal(err)
			}
			var owned engine.State
			if err := json.Unmarshal(state, &owned); err != nil {
				t.Fatal(err)
			}
			name := "AGENTS.md"
			if mode == "rulesync" {
				name = ".rulesync/rules/dev-standards.md"
			}
			delete(owned.Files, name)
			put(t, dir, ".standards/state.json", string(engine.JSON(owned)))
			if err := guardProject(dir, []string{name}, Default(Entry{}), cfg); err == nil {
				t.Fatal("unowned instructions accepted")
			}
			delete(owned.Files, ".claude/rules/dev-standards-agent-harness.md")
			put(t, dir, ".standards/state.json", string(engine.JSON(owned)))
			if err := guardProject(dir, []string{".claude/rules/dev-standards-agent-harness.md"}, Default(Entry{}), cfg); err == nil {
				t.Fatal("unowned Claude rule accepted")
			}
		})
	}
}

func TestProjectGuardAllowsClaudeCodeOutputs(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet")
	put(t, dir, "go.mod", "module example.com/project\n\ngo 1.27.5\n")
	put(t, dir, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
	tree, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	plan, err := tree.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true, AITargets: []string{"claudecode"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	cfg, err := os.ReadFile(filepath.Join(dir, ".git/config"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CLAUDE.md", ".claude/settings.json"} {
		if err := guardProject(dir, []string{name}, Default(Entry{}), cfg); err != nil {
			t.Fatalf("%s rejected: %v", name, err)
		}
	}
	if err := guardProject(dir, []string{".claude/settings.local.json"}, Default(Entry{}), cfg); err == nil {
		t.Fatal("personal Claude settings accepted")
	}
}

func TestProjectGuardAllowsVersionLagWorkflow(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet")
	put(t, dir, "go.mod", "module example.com/project\n\ngo 1.27.5\n")
	put(t, dir, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
	tree, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	plan, err := tree.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	cfg, err := os.ReadFile(filepath.Join(dir, ".git/config"))
	if err != nil {
		t.Fatal(err)
	}
	if err := guardProject(dir, []string{".github/workflows/dev-standards-version-lag.yml", ".github/workflows/dev-standards-dependabot-alerts.yml"}, Default(Entry{}), cfg); err != nil {
		t.Fatalf("rollout would stop on the managed workflow: %v", err)
	}
	// A missing file would be rejected by the budget check before the allowlist.
	put(t, dir, ".github/workflows/other.yml", "name: other\n")
	if err := guardProject(dir, []string{".github/workflows/other.yml"}, Default(Entry{}), cfg); err == nil {
		t.Fatal("unmanaged workflow accepted")
	}
}

func TestPrepareShowsAppliedVersionOnlyAfterCheck(t *testing.T) {
	t.Setenv("DEV_STANDARDS_MAINTENANCE", "")
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet")
	put(t, dir, "go.mod", "module example.com/project\n\ngo 1.27.5\n")
	put(t, dir, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
	tree, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	plan, err := tree.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	text, err := Prepare(context.Background(), dir)
	if err != nil || !strings.Contains(text, "適用版: "+bundle.Version) || !strings.Contains(text, "bundle="+bundle.Digest()) {
		t.Fatalf("prepare: %s %v", text, err)
	}
	put(t, dir, ".editorconfig", "user edit\n")
	text, err = Prepare(context.Background(), dir)
	if err == nil || strings.Contains(text, "適用版:") {
		t.Fatalf("failed check reported a validated version: %s %v", text, err)
	}
}

type preparationProbe struct {
	Exec
	calls         []string
	failBootstrap bool
	prepared      bool
}

func (p *preparationProbe) Run(ctx context.Context, dir, exe string, args []string, input string) (string, error) {
	if exe == "mise" {
		p.calls = append(p.calls, strings.Join(args, " "))
		if strings.Join(args, " ") == "run bootstrap" {
			if p.failBootstrap {
				return "", fmt.Errorf("bootstrap failed")
			}
			p.prepared = true
		}
		return "", nil
	}
	if filepath.Base(exe) == "fixture-cli" {
		p.calls = append(p.calls, args[0])
		if args[0] == "verify" && !p.prepared {
			return "", fmt.Errorf("cold dependencies were not prepared")
		}
		return "", nil
	}
	return p.Exec.Run(ctx, dir, exe, args, input)
}
func TestProjectPreparesFreshCloneAndStopsOnBootstrapFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "project")
			remote := filepath.Join(root, "project.git")
			bare(t, remote)
			put(t, project, "go.mod", "module example.com/probe\n\ngo 1.27.5\n")
			put(t, project, "main.go", "package main\nfunc main() {}\n")
			put(t, project, "decision.md", "# 言語\n\n## 要件\n\n複数 OS の CLI。\n\n## 候補\n\nGo と Python。\n\n## 選定理由\n\nGo の単体配布。\n")
			runGit(t, project, "init", "--quiet", "-b", "main")
			tr, err := engine.Open(project)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := tr.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
			if err != nil {
				t.Fatal(err)
			}
			if err = tr.Apply(plan); err != nil {
				t.Fatal(err)
			}
			tr.Close()
			repository(t, project, remote)
			before := runGit(t, remote, "rev-parse", "HEAD")
			probe := &preparationProbe{failBootstrap: fail}
			entry := Entry{Path: project, Remote: remote, Branch: "main", Role: "project"}
			put(t, root, "fixture-cli", "fixture executable")
			binary := filepath.Join(root, "fixture-cli")
			result, err := (Maintainer{}).project(context.Background(), probe, entry, Default(Entry{}), binary, root, 0)
			calls := strings.Join(probe.calls, ";")
			if fail {
				if err == nil || strings.Contains(calls, "verify") {
					t.Fatalf("failure accepted or verification ran: %v %s", err, calls)
				}
			} else {
				if err != nil || result.Status != "unchanged" || strings.Index(calls, "run bootstrap") > strings.Index(calls, "verify") {
					t.Fatalf("preparation order: %v %+v %s", err, result, calls)
				}
			}
			if got := runGit(t, remote, "rev-parse", "HEAD"); got != before {
				t.Fatal("remote changed")
			}
		})
	}
}

func TestResumeRolloutKeepsValidatedSourceUntilProjectsFinish(t *testing.T) {
	for _, tc := range []struct{ sameSource, pending bool }{{true, false}, {false, false}, {true, true}, {false, true}} {
		sameSource, pending := tc.sameSource, tc.pending
		t.Run(fmt.Sprintf("%t-%t", sameSource, pending), func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			sourceRemote := filepath.Join(root, "source.git")
			bare(t, sourceRemote)
			current, err := filepath.Abs("../..")
			if err != nil {
				t.Fatal(err)
			}
			copySource(t, current, source)
			repository(t, source, sourceRemote)
			base := runGit(t, source, "rev-parse", "HEAD")
			previous := base
			if !sameSource {
				previous = strings.Repeat("a", 40)
			}
			project := filepath.Join(root, "project")
			remote := filepath.Join(root, "project.git")
			bare(t, remote)
			put(t, project, "go.mod", "module example.com/resume\n\ngo 1.27.5\n")
			put(t, project, "main.go", "package main\n\nfunc main() {}\n")
			put(t, project, "decision.md", "# 言語\n\n## 要件\n\n複数 OS の CLI。\n\n## 候補\n\nGo と Python。\n\n## 選定理由\n\nGo の単体配布。\n")
			runGit(t, project, "init", "--quiet", "-b", "main")
			tr, err := engine.Open(project)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := tr.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
			if err != nil {
				t.Fatal(err)
			}
			if err = tr.Apply(plan); err != nil {
				t.Fatal(err)
			}
			tr.Close()
			repository(t, project, remote)
			c := Default(Entry{Path: source, Remote: sourceRemote, Branch: "main", Role: "source"})
			c.Projects = []Entry{{Path: project, Remote: remote, Branch: "main", Role: "project"}}
			state := filepath.Join(root, "state")
			previousLearning := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
			previousLedger := Ledger{LearnedAt: previousLearning, Outcomes: []Outcome{{Repository: sourceRemote, Status: "unchanged", Commit: previous}, {Repository: remote, Status: "failed", Detail: "bootstrap interrupted"}}}
			if pending {
				previousLedger.PendingSource = previous
				previousLedger.Outcomes = []Outcome{{Repository: sourceRemote, Status: "failed", Detail: "post-merge CI pending"}}
			}
			put(t, state, "latest.json", string(mustJSON(t, previousLedger)))
			fake := &fakeCodex{Changes: 1, SkipValidation: true}
			report, err := (Maintainer{Commands: fake}).Run(context.Background(), c, state)
			if err != nil {
				t.Fatal(err)
			}
			learned := false
			for _, input := range fake.Inputs {
				learned = learned || strings.Contains(input, "共通開発ルールを自律保守してください")
			}
			if sameSource && !report.LearnedAt.Equal(previousLearning) {
				t.Fatal("resume postponed the overdue weekly review")
			}
			if learned == sameSource {
				t.Fatalf("learning on retry: sameSource=%t learned=%t", sameSource, learned)
			}
			if len(report.Outcomes) != 2 || report.Outcomes[1].Status != "unchanged" {
				t.Fatalf("rollout not finished: %+v", report)
			}
		})
	}
}

func TestProjectCommitUsesPinnedEnvironmentAndKeepsHooks(t *testing.T) {
	if _, err := exec.LookPath("mise"); err != nil {
		t.Skip("mise required")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet", "-b", "main")
	put(t, dir, "mise.toml", "[env]\nMAINTENANCE_HOOK_PROBE = 'ready'\n")
	const subject = "🔧 chore: 保守確認"
	put(t, dir, ".standards/mise.project.toml", "[vars]\nstandards_commit_message = '"+subject+"'\n")
	put(t, dir, "probe.txt", "initial\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	put(t, dir, "probe.txt", "updated\n")
	if _, err := (Exec{}).Run(context.Background(), dir, "mise", []string{"trust", dir}, ""); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(dir, ".git/hooks/pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n[ \"$MAINTENANCE_HOOK_PROBE\" = ready ] || exit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	messageHook := "#!/bin/sh\n[ \"$(head -n 1 \"$1\")\" = '" + subject + "' ] || exit 1\n"
	if err := os.WriteFile(filepath.Join(dir, ".git/hooks/commit-msg"), []byte(messageHook), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAINTENANCE_HOOK_PROBE", "")
	if err := commit(context.Background(), Exec{}, dir, "must fail"); err == nil {
		t.Fatal("hook did not reject unprepared environment")
	}
	if err := commitUsing(context.Background(), Exec{}, dir, "prepared commit", true); err == nil {
		t.Fatal("message hook did not reject the default subject")
	}
	message, err := projectMessage(dir, "prepared commit")
	if err != nil {
		t.Fatal(err)
	}
	if err := commitUsing(context.Background(), Exec{}, dir, message, true); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, dir, "log", "-1", "--format=%s"); got != subject {
		t.Fatal(got)
	}
}

func TestProjectMessageDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		present, invalid  bool
	}{
		{"missing", "", "fallback", false, false},
		{"default", "[vars]\nother = true\n", "fallback", true, false},
		{"declared", "[vars]\nother = 3\nstandards_commit_message = '🔧 chore: 保守確認'\n", "🔧 chore: 保守確認", true, false},
		{"empty", "[vars]\nstandards_commit_message = ''\n", "", true, true},
		{"blank", "[vars]\nstandards_commit_message = '  '\n", "", true, true},
		{"wrong type", "[vars]\nstandards_commit_message = false\n", "", true, true},
		{"multiline", "[vars]\nstandards_commit_message = \"\"\"one\ntwo\"\"\"\n", "", true, true},
		{"nul", "[vars]\nstandards_commit_message = \"one\\u0000two\"\n", "", true, true},
		{"too long", "[vars]\nstandards_commit_message = '" + strings.Repeat("x", 257) + "'\n", "", true, true},
		{"invalid TOML", "[vars\n", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			runGit(t, dir, "init", "--quiet", "-b", "main")
			if tc.present {
				put(t, dir, ".standards/mise.project.toml", tc.input)
			}
			got, err := projectMessage(dir, "fallback")
			if (err != nil) != tc.invalid || got != tc.want {
				t.Fatalf("got %q, error %v", got, err)
			}
		})
	}
}

func TestInvalidProjectMessageStopsBeforePublication(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet", "-b", "main")
	put(t, dir, ".standards/mise.project.toml", "[vars]\nstandards_commit_message = false\n")
	probe := &fakeCodex{}
	_, err := publish(context.Background(), probe, dir, Entry{Role: "project", Remote: "https://github.com/example/project"}, "base", Default(Entry{}))
	if err == nil || len(probe.Calls) != 0 {
		t.Fatalf("invalid subject reached publication: %v calls=%v", err, probe.Calls)
	}
}

type pendingPublishProbe struct {
	fakeCodex
	apiCalls        int
	merged          string
	crashAfterMerge bool
	readiness       []string
	readinessCalls  int
	mergeCalls      int
	workflowPath    string
	createdTitle    string
}

func (p *pendingPublishProbe) Run(ctx context.Context, dir, exe string, args []string, input string) (string, error) {
	if exe != "gh" {
		return p.fakeCodex.Run(ctx, dir, exe, args, input)
	}
	if args[0] == "api" {
		p.apiCalls++
		if p.apiCalls == 2 && p.crashAfterMerge {
			panic("simulated hard termination during post-merge CI")
		}
		sha := strings.Split(strings.Split(args[1], "head_sha=")[1], "&")[0]
		conclusion := "success"
		if p.apiCalls > 1 {
			conclusion = "failure"
		}
		path := p.workflowPath
		if path == "" {
			path = ".github/workflows/ci.yml"
		}
		return fmt.Sprintf(`{"workflow_runs":[{"head_sha":%q,"path":%q,"status":"completed","conclusion":%q}]}`, sha, path, conclusion), nil
	}
	switch strings.Join(args[:2], " ") {
	case "pr list":
		return "[]", nil
	case "pr create":
		for i, arg := range args {
			if arg == "--title" && i+1 < len(args) {
				p.createdTitle = args[i+1]
			}
		}
		return "https://github.com/example/source/pull/1", nil
	case "pr merge":
		p.mergeCalls++
		return "", nil
	case "pr view":
		if args[len(args)-1] == "headRefOid,mergeStateStatus,statusCheckRollup" {
			state := "CLEAN"
			if p.readinessCalls < len(p.readiness) {
				state = p.readiness[p.readinessCalls]
			}
			p.readinessCalls++
			head, err := (Exec{}).Run(ctx, dir, "git", []string{"rev-parse", "HEAD"}, "")
			return fmt.Sprintf(`{"headRefOid":%q,"mergeStateStatus":%q}`, strings.TrimSpace(head), state), err
		}
		return p.merged, nil
	}
	return "", fmt.Errorf("unexpected GitHub operation: %v", args)
}
func TestPublishRetainsMergedCommitWhenPostMergeCIFails(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	bare(t, remote)
	source := filepath.Join(root, "source")
	put(t, source, "file.txt", "content\n")
	repository(t, source, remote)
	base := runGit(t, source, "rev-parse", "HEAD")
	upstream := "https://github.com/example/source"
	probe := &pendingPublishProbe{fakeCodex: fakeCodex{RemoteAlias: map[string]string{upstream: remote}}, merged: strings.Repeat("b", 40)}
	entry := Entry{Path: source, Remote: upstream, Branch: "main", Role: "source"}
	sha, err := publish(context.Background(), probe, source, entry, base, Default(entry))
	if err == nil || sha != probe.merged || probe.apiCalls != 2 {
		t.Fatalf("post-merge checkpoint lost: %s %v (%d calls)", sha, err, probe.apiCalls)
	}
}

func TestProjectPullRequestUsesDeclaredMessage(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	bare(t, remote)
	project := filepath.Join(root, "project")
	const subject = "🔧 chore: 共通ルール更新"
	put(t, project, ".standards/mise.project.toml", "[vars]\nstandards_commit_message = '"+subject+"'\n")
	repository(t, project, remote)
	base := runGit(t, project, "rev-parse", "HEAD")
	upstream := "https://github.com/example/project"
	probe := &pendingPublishProbe{fakeCodex: fakeCodex{RemoteAlias: map[string]string{upstream: remote}}, merged: strings.Repeat("f", 40), workflowPath: ".github/workflows/dev-standards.yml"}
	entry := Entry{Path: project, Remote: upstream, Branch: "main", Role: "project"}
	sha, err := publish(context.Background(), probe, project, entry, base, Default(entry))
	if err == nil || sha != probe.merged || probe.createdTitle != subject || probe.mergeCalls != 1 {
		t.Fatalf("declared subject not used: sha=%s err=%v title=%q merges=%d", sha, err, probe.createdTitle, probe.mergeCalls)
	}
}

func TestPublishWaitsForBranchRequirementsAfterCommonCISucceeds(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	bare(t, remote)
	source := filepath.Join(root, "source")
	put(t, source, "file.txt", "content\n")
	repository(t, source, remote)
	base := runGit(t, source, "rev-parse", "HEAD")
	upstream := "https://github.com/example/source"
	probe := &pendingPublishProbe{fakeCodex: fakeCodex{RemoteAlias: map[string]string{upstream: remote}}, merged: strings.Repeat("e", 40), readiness: []string{"BLOCKED", "CLEAN"}}
	entry := Entry{Path: source, Remote: upstream, Branch: "main", Role: "source"}
	sha, err := publish(context.Background(), probe, source, entry, base, Default(entry))
	// The existing probe deliberately fails post-merge CI. Merge must still have
	// waited for GitHub to confirm all branch requirements on the same head.
	if err == nil || sha != probe.merged || probe.readinessCalls != 2 || probe.mergeCalls != 1 {
		t.Fatalf("branch requirements were not awaited: sha=%s err=%v polls=%d merges=%d", sha, err, probe.readinessCalls, probe.mergeCalls)
	}
}

type mergeStateStub struct{ head, state string }

func (s mergeStateStub) Run(context.Context, string, string, []string, string) (string, error) {
	if s.state == "LEGACY_FAILURE" {
		return fmt.Sprintf(`{"headRefOid":%q,"mergeStateStatus":"BLOCKED","statusCheckRollup":[{"context":"legacy required CI","state":"FAILURE"}]}`, s.head), nil
	}
	if s.state == "FAILURE" || s.state == "CANCELLED" {
		return fmt.Sprintf(`{"headRefOid":%q,"mergeStateStatus":"BLOCKED","statusCheckRollup":[{"name":"other required CI","conclusion":%q}]}`, s.head, s.state), nil
	}
	return fmt.Sprintf(`{"headRefOid":%q,"mergeStateStatus":%q}`, s.head, s.state), nil
}

func TestMergeReadinessRequiresSameHeadAndAllBranchRequirements(t *testing.T) {
	for _, tc := range []struct {
		name, head, state string
		cancel, success   bool
	}{
		{"ready", "candidate", "CLEAN", false, true},
		{"head replaced", "other", "CLEAN", false, false},
		{"conflict", "candidate", "DIRTY", false, false},
		{"draft", "candidate", "DRAFT", false, false},
		{"failed checks", "candidate", "FAILURE", false, false},
		{"legacy failed check", "candidate", "LEGACY_FAILURE", false, false},
		{"cancelled checks", "candidate", "CANCELLED", false, false},
		{"pending optional checks", "candidate", "UNSTABLE", true, false},
		{"missing required check", "candidate", "BLOCKED", true, false},
		{"unknown within budget", "candidate", "UNKNOWN", true, false},
		{"malformed state", "candidate", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			err := waitMergeReady(ctx, mergeStateStub{tc.head, tc.state}, t.TempDir(), "owner/repo", 1, "candidate")
			if (err == nil) != tc.success {
				t.Fatalf("readiness result: %v", err)
			}
			if tc.cancel && !strings.Contains(err.Error(), "context canceled") {
				t.Fatalf("budget cancellation ignored: %v", err)
			}
			if tc.state == "LEGACY_FAILURE" && !strings.Contains(err.Error(), "legacy required CI") {
				t.Fatalf("failed status context was not identified: %v", err)
			}
		})
	}
}

func TestSourceCheckpointSurvivesTerminationBeforePublishReturns(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	bare(t, remote)
	source := filepath.Join(root, "source")
	put(t, source, "file.txt", "content\n")
	repository(t, source, remote)
	upstream := "https://github.com/example/source"
	base := runGit(t, source, "rev-parse", "HEAD")
	probe := &pendingPublishProbe{fakeCodex: fakeCodex{RemoteAlias: map[string]string{upstream: remote}}, merged: strings.Repeat("c", 40), crashAfterMerge: true}
	entry := Entry{Path: source, Remote: upstream, Branch: "main", Role: "source"}
	state := filepath.Join(root, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	crashed := false
	func() {
		defer func() { crashed = recover() != nil }()
		_, _ = publish(context.Background(), probe, source, entry, base, Default(entry), func(sha string) error { return saveLedger(state, Ledger{PendingSource: sha}) })
	}()
	if !crashed {
		t.Fatal("post-merge interruption was not exercised")
	}
	data, err := os.ReadFile(filepath.Join(state, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recorded Ledger
	if err = json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	if recorded.PendingSource != probe.merged {
		t.Fatalf("checkpoint was lost before finish: %+v", recorded)
	}
}

func TestCheckpointFailureStopsBeforePostMergeCI(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	bare(t, remote)
	source := filepath.Join(root, "source")
	put(t, source, "file.txt", "content\n")
	repository(t, source, remote)
	upstream := "https://github.com/example/source"
	base := runGit(t, source, "rev-parse", "HEAD")
	probe := &pendingPublishProbe{fakeCodex: fakeCodex{RemoteAlias: map[string]string{upstream: remote}}, merged: strings.Repeat("d", 40)}
	entry := Entry{Path: source, Remote: upstream, Branch: "main", Role: "source"}
	sha, err := publish(context.Background(), probe, source, entry, base, Default(entry), func(string) error { return fmt.Errorf("checkpoint disk unavailable") })
	if err == nil || !strings.Contains(err.Error(), "checkpoint disk unavailable") || sha != probe.merged || probe.apiCalls != 1 {
		t.Fatalf("checkpoint failure ignored: %s %v calls=%d", sha, err, probe.apiCalls)
	}
}

func TestUnchangedSourceIsCheckpointedBeforeProjectVerification(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	sourceRemote := filepath.Join(root, "source.git")
	bare(t, sourceRemote)
	current, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	copySource(t, current, source)
	repository(t, source, sourceRemote)
	base := runGit(t, source, "rev-parse", "HEAD")
	project := filepath.Join(root, "project")
	remote := filepath.Join(root, "project.git")
	bare(t, remote)
	put(t, project, "go.mod", "module example.com/checkpoint\n\ngo 1.27.5\n")
	put(t, project, "main.go", "package main\n\nfunc main() {}\n")
	put(t, project, "decision.md", "# 言語\n\n## 要件\n\n複数 OS の CLI。\n\n## 候補\n\nGo と Python。\n\n## 選定理由\n\nGo の単体配布。\n")
	runGit(t, project, "init", "--quiet", "-b", "main")
	tr, err := engine.Open(project)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := tr.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = tr.Apply(plan); err != nil {
		t.Fatal(err)
	}
	tr.Close()
	repository(t, project, remote)
	c := Default(Entry{Path: source, Remote: sourceRemote, Branch: "main", Role: "source"})
	c.Projects = []Entry{{Path: project, Remote: remote, Branch: "main", Role: "project"}}
	state := filepath.Join(root, "state")
	put(t, state, "latest.json", string(mustJSON(t, Ledger{LearnedAt: time.Now()})))
	fake := &fakeCodex{Changes: 1, SkipValidation: true, PanicProjectVerification: true}
	crashed := false
	func() {
		defer func() { crashed = recover() != nil }()
		_, _ = (Maintainer{Commands: fake}).Run(context.Background(), c, state)
	}()
	if !crashed {
		t.Fatal("project interruption was not exercised")
	}
	data, err := os.ReadFile(filepath.Join(state, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recorded Ledger
	if err = json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	if recorded.PendingSource != base || len(recorded.Outcomes) != 1 || recorded.Outcomes[0].Status != "unchanged" {
		t.Fatalf("source progress lost: %+v", recorded)
	}
}

func TestProjectGuardRetiredRuleDeletion(t *testing.T) {
	const rule = ".claude/rules/dev-standards-agent-harness.md"
	for _, owned := range []bool{true, false} {
		t.Run(fmt.Sprintf("owned=%v", owned), func(t *testing.T) {
			dir := t.TempDir()
			runGit(t, dir, "init", "--quiet")
			runGit(t, dir, "config", "user.name", "Test")
			runGit(t, dir, "config", "user.email", "test@example.com")
			state := engine.State{SchemaVersion: 1, Files: map[string]engine.Snapshot{}}
			if owned {
				state.Files[rule] = engine.Snapshot{Exists: true, Content: "old rule\n", Mode: 0644}
			}
			put(t, dir, rule, "old rule\n")
			put(t, dir, ".standards/state.json", string(engine.JSON(state)))
			runGit(t, dir, "add", rule, ".standards/state.json")
			runGit(t, dir, "commit", "-m", "initial")
			cfg, err := os.ReadFile(filepath.Join(dir, ".git/config"))
			if err != nil {
				t.Fatal(err)
			}
			if err := guardProject(dir, []string{rule}, Default(Entry{}), cfg); err == nil {
				t.Fatal("retired rule creation or modification accepted")
			}
			if err := os.Remove(filepath.Join(dir, rule)); err != nil {
				t.Fatal(err)
			}
			delete(state.Files, rule)
			put(t, dir, ".standards/state.json", string(engine.JSON(state)))
			if err := guardProject(dir, []string{rule, ".standards/state.json"}, Default(Entry{}), cfg); (err == nil) != owned {
				t.Fatalf("retired rule deletion allowed=%v: %v", owned, err)
			}
			put(t, dir, rule, "new rule\n")
			if err := guardProject(dir, []string{rule}, Default(Entry{}), cfg); err == nil {
				t.Fatal("retired rule reintroduction accepted")
			}
		})
	}
}

func TestRetiredRuleRejectsChangedOrMissingCommittedInputs(t *testing.T) {
	const rule = ".claude/rules/dev-standards-agent-harness.md"
	for _, missing := range []string{"state", "rule", "changed"} {
		t.Run(missing, func(t *testing.T) {
			dir := t.TempDir()
			runGit(t, dir, "init", "--quiet")
			runGit(t, dir, "config", "user.name", "Test")
			runGit(t, dir, "config", "user.email", "test@example.com")
			state := engine.State{SchemaVersion: 1, Files: map[string]engine.Snapshot{rule: {Exists: true, Content: "baseline\n", Mode: 0644}}}
			if missing != "state" {
				put(t, dir, ".standards/state.json", string(engine.JSON(state)))
			}
			if missing != "rule" {
				put(t, dir, rule, "committed human edit\n")
			}
			put(t, dir, "README.md", "initial\n")
			runGit(t, dir, "add", "README.md")
			if missing != "state" {
				runGit(t, dir, "add", ".standards/state.json")
			}
			if missing != "rule" {
				runGit(t, dir, "add", rule)
			}
			runGit(t, dir, "commit", "-m", "initial")
			if _, err := retiredRuleContent(dir); err == nil {
				t.Fatal("accepted missing ownership or committed human edit")
			}
		})
	}
}

// Check のエラーは hook の出力と feedback の記録に残るので、壊れた入力の値を含めない。値は合成したもので、本物ではない。
func TestPrepareNeverRecordsBrokenInputValues(t *testing.T) {
	const marker = "fixtureCredentialMarker"
	t.Setenv("DEV_STANDARDS_MAINTENANCE", "")
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet")
	put(t, dir, "go.mod", "module example.com/project\n\ngo 1.27.5\n")
	put(t, dir, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
	tree, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	plan, err := tree.Plan(engine.Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	put(t, dir, ".standards/tasks.project.toml", "[\"project:lint\"]\nrun = \"curl https://user:"+marker+"@registry.invalid/simple\nnext = ["+marker)
	leaked := func(text string) bool {
		return strings.Contains(text, marker) || strings.Contains(text, "registry.invalid")
	}
	text, err := Prepare(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), ".standards/tasks.project.toml cannot be parsed (line 2)") || leaked(text+err.Error()) {
		t.Fatalf("prepare: %s %v", text, err)
	}
	for _, event := range []string{"SessionStart", "Stop"} {
		result, err := Hook(dir, HookInput{Event: event})
		if err != nil || leaked(string(mustJSON(t, result))) {
			t.Fatalf("%s hook: %v %v", event, result, err)
		}
	}
	records, err := filepath.Glob(filepath.Join(dir, ".standards/cache/feedback/*.json"))
	if err != nil || len(records) == 0 {
		t.Fatalf("the failed check left no feedback: %v %v", records, err)
	}
	for _, record := range records {
		b, err := os.ReadFile(record)
		if err != nil || leaked(string(b)) || !strings.Contains(string(b), "cannot be parsed (line 2)") {
			t.Fatalf("feedback %s: %s %v", record, b, err)
		}
	}
}

// 英数字だけのキーや値も、hook の出力と feedback の記録に残さない。
func TestPrepareNeverRecordsPlainKeysOrValues(t *testing.T) {
	const marker = "fixturecredentialmarker"
	t.Setenv("DEV_STANDARDS_MAINTENANCE", "")
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet")
	config := "[tools]\ngo = \"1.27.5\"\n"
	for _, name := range []string{"bootstrap", "lint", "format", "format:check", "test", "build"} {
		config += "[tasks.\"repo:" + name + "\"]\nrun = \"echo checked\"\n"
	}
	put(t, dir, "mise.toml", config)
	put(t, dir, "package.json", `{"name":"root"}`)
	put(t, dir, "decision.md", "# 言語選定\n\n## 要件\n\n複数の OS で動作する CLI を開発する。\n\n## 候補\n\nGo と Python を配布方法から比較する。\n\n## 選定理由\n\nGo を採用し単体バイナリを配布する。\n")
	tree, err := engine.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	plan, err := tree.Plan(engine.Request{Mode: "adopt", Profile: "mise-project", DecisionPath: "decision.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	leaked := func(text string) bool { return strings.Contains(strings.ToLower(text), marker) }
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	tools, manifest := read(".standards/mise.project.toml"), read(".standards/repository.yml")
	broken := map[string]struct{ content, want string }{
		".standards/mise.project.toml": {strings.Replace(tools, "[tools]\n", "[tools]\n"+marker+" = \"latest\"\n", 1), "every tool in the tools table must be pinned explicitly"},
		".standards/repository.yml":    {strings.Replace(manifest, `"profile": "mise-project"`, `"profile": "`+marker+`"`, 1), "unsupported profile"},
	}
	for name, c := range broken {
		original := read(name)
		if c.content == original {
			t.Fatalf("the fixture did not change %s", name)
		}
		put(t, dir, name, c.content)
		text, err := Prepare(context.Background(), dir)
		if err == nil || !strings.Contains(err.Error(), c.want) || leaked(text+err.Error()) {
			t.Fatalf("prepare with %s: %s %v", name, text, err)
		}
		for _, event := range []string{"SessionStart", "Stop"} {
			result, err := Hook(dir, HookInput{Event: event})
			if err != nil || leaked(string(mustJSON(t, result))) {
				t.Fatalf("%s hook with %s: %v %v", event, name, result, err)
			}
		}
		put(t, dir, name, original)
	}
	records, err := filepath.Glob(filepath.Join(dir, ".standards/cache/feedback/*.json"))
	if err != nil || len(records) != len(broken) {
		t.Fatalf("the failed checks left %d feedback records: %v", len(records), err)
	}
	for _, record := range records {
		if b, err := os.ReadFile(record); err != nil || leaked(string(b)) {
			t.Fatalf("feedback %s: %s %v", record, b, err)
		}
	}
}
