package engine

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
)

func TestDependabotWorkflowDelivery(t *testing.T) {
	tree := adoptWithAutomation(t)
	workflow := read(t, tree.Root, dependabotWorkflowPath)
	for _, line := range strings.Split(workflow, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatal("生成 YAML に行末空白がある")
		}
	}
	doc := parseWorkflow(t, workflow)
	if !reflect.DeepEqual(doc.Permissions, map[string]string{"contents": "read", "vulnerability-alerts": "read"}) {
		t.Fatalf("権限が過剰か不足: %v", doc.Permissions)
	}
	if strings.Contains(workflow, "secrets.") || !strings.Contains(workflow, "persist-credentials: false") || !strings.Contains(workflow, "fetch-depth: 0") {
		t.Fatal("認証か履歴の設定が不正")
	}
	events := doc.On.(map[string]any)
	if len(events) != 2 || events["schedule"] == nil {
		t.Fatalf("想定外の起動条件: %v", events)
	}
	if _, ok := events["workflow_dispatch"]; !ok {
		t.Fatal("手動起動がない")
	}
	if !strings.Contains(read(t, tree.Root, ".gitattributes"), "/"+dependabotWorkflowPath+" text eol=lf") {
		t.Fatal("改行の固定がない")
	}
	commit(t, tree.Root)
	p, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(p.Changes) != 0 || len(p.Conflicts) != 0 {
		t.Fatalf("再適用が安定しない: %+v %v", p, err)
	}
	write(t, tree.Root, dependabotWorkflowPath, workflow+"# 利用先の編集\n")
	p, err = tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(p.Conflicts) != 1 {
		t.Fatalf("直接編集を保護しない: %+v %v", p, err)
	}
	plain := fixture(t)
	adopt(t, plain)
	if _, err := os.Stat(filepath.Join(plain.Root, dependabotWorkflowPath)); !os.IsNotExist(err) {
		t.Fatal("自律保守を選んでいない利用先に生成された")
	}
}

func TestDependabotIntroductionUsesMainlineMergeDate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成ワークフローは Linux で実行する")
	}
	_, err := exec.LookPath("python3")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI では python3 が必要")
		}
		t.Skip("python3 がない")
	}
	tree := fixture(t)
	commit(t, tree.Root)
	gitIn(t, tree.Root, nil, "branch", "adoption-base")
	gitIn(t, tree.Root, nil, "checkout", "-b", "adoption")
	adoptWithTree := func() {
		p, err := tree.Plan(Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := tree.Apply(p); err != nil {
			t.Fatal(err)
		}
	}
	adoptWithTree()
	commit(t, tree.Root)
	gitIn(t, tree.Root, []string{"GIT_COMMITTER_DATE=2026-01-01T00:00:00Z"}, "commit", "--amend", "--no-edit")
	gitIn(t, tree.Root, nil, "checkout", "adoption-base")
	gitIn(t, tree.Root, []string{"GIT_COMMITTER_DATE=2026-02-01T00:00:00Z"}, "merge", "--no-ff", "adoption", "-m", "ルールを導入する")
	for _, extra := range []bool{false, true} {
		if extra {
			write(t, tree.Root, "other.txt", "無関係な変更\n")
			gitIn(t, tree.Root, nil, "add", "other.txt")
			gitIn(t, tree.Root, []string{"GIT_COMMITTER_DATE=2026-03-01T00:00:00Z"}, "commit", "-m", "別の変更を追加する")
		}
		out, err := runWorkflowStep(t, tree.Root, "python3 - <<'PYTHON'\n__name__ = 'test'\n"+dependabotScript+"\nprint(introduced_at().isoformat())\nPYTHON\n", nil)
		if err != nil || strings.TrimSpace(out) != "2026-02-01T00:00:00+00:00" {
			t.Fatalf("導入日の履歴が不正: %v %s", err, out)
		}
	}
}

func beforeDependabotWorkflow(t *testing.T, tree *Tree) {
	t.Helper()
	var state State
	if err := json.Unmarshal([]byte(read(t, tree.Root, ".standards/state.json")), &state); err != nil {
		t.Fatal(err)
	}
	delete(state.Files, dependabotWorkflowPath)
	write(t, tree.Root, ".standards/state.json", string(JSON(state)))
	for _, path := range []string{".standards/lock.json", ".standards/repository.yml"} {
		write(t, tree.Root, path, strings.ReplaceAll(read(t, tree.Root, path), bundle.Version, "0.4.45"))
	}
	if err := os.Remove(filepath.Join(tree.Root, dependabotWorkflowPath)); err != nil {
		t.Fatal(err)
	}
	commit(t, tree.Root)
}

func TestDependabotWorkflowUpgradeAndConflict(t *testing.T) {
	for _, conflicting := range []bool{false, true} {
		tree := adoptWithAutomation(t)
		beforeDependabotWorkflow(t, tree)
		if conflicting {
			write(t, tree.Root, dependabotWorkflowPath, "name: 利用先の既存ファイル\n")
		}
		p, err := tree.Plan(Request{Mode: "upgrade", Automation: true})
		if conflicting {
			if err == nil || read(t, tree.Root, dependabotWorkflowPath) != "name: 利用先の既存ファイル\n" {
				t.Fatal("既存ファイルを保護しない")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		before := read(t, tree.Root, ".standards/state.json")
		injected := errors.New("書き込み失敗")
		if err := tree.apply(p, func(i int) error {
			if i == 1 {
				return injected
			}
			return nil
		}); !errors.Is(err, injected) {
			t.Fatalf("失敗を返さない: %v", err)
		}
		if read(t, tree.Root, ".standards/state.json") != before {
			t.Fatal("失敗で所有権を変更した")
		}
		if _, err := os.Stat(filepath.Join(tree.Root, dependabotWorkflowPath)); !os.IsNotExist(err) {
			t.Fatal("失敗後にワークフローが残った")
		}
		if err := tree.Apply(p); err != nil {
			t.Fatal(err)
		}
		if read(t, tree.Root, dependabotWorkflowPath) != dependabotWorkflowFor(defaultManifest()) {
			t.Fatal("更新でワークフローが生成されない")
		}
	}
}

func TestDependabotDetection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成ワークフローは Linux で実行する")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI では python3 が必要")
		}
		t.Skip("python3 がない")
	}
	// 配布するスクリプトそのものに HTTP 境界だけ差し替えて実データ形状を渡す。
	script := "__name__ = 'test'\n" + dependabotScript + `
import copy
import contextlib
import io
import unittest
from unittest.mock import patch

class Detection(unittest.TestCase):
    def setUp(self):
        release_date.cache_clear()
        self.alert = {
            'number': 7, 'created_at': '2026-01-01T00:00:00Z',
            'updated_at': '2026-01-01T00:00:00Z',
            'security_advisory': {'severity': 'high', 'description': 'SECRET'},
            'security_vulnerability': {'first_patched_version': {'identifier': '2.0.0'},
                                       'package': {'ecosystem': 'npm', 'name': '@scope/pkg'}}}
        self.intro = date('2025-12-01T00:00:00Z')

    def test_deadlines(self):
        for severity, days in [('critical', 7), ('high', 7), ('medium', 30), ('low', 30)]:
            self.alert['security_advisory']['severity'] = severity
            self.assertEqual(deadline(self.alert, self.intro, None), date('2026-01-01T00:00:00Z') + datetime.timedelta(days=days))

    def test_latest_origin(self):
        publication = date('2026-02-01T00:00:00Z')
        self.assertEqual(deadline(self.alert, self.intro, publication), date('2026-02-08T00:00:00Z'))
        self.alert['updated_at'] = '2026-03-01T00:00:00Z'
        self.assertEqual(deadline(self.alert, self.intro, publication), date('2026-03-08T00:00:00Z'))
        self.assertEqual(deadline(self.alert, date('2026-04-01T00:00:00Z'), publication), date('2026-04-08T00:00:00Z'))

    def test_registry_first_patched(self):
        with patch('__main__.get_json', return_value=({'time': {'2.0.0': '2026-02-01T00:00:00Z', '3.0.0': '2026-03-01T00:00:00Z'}}, '')) as fetch:
            self.assertEqual(published_at(self.alert), date('2026-02-01T00:00:00Z'))
            self.assertEqual(fetch.call_args.args, ('https://registry.npmjs.org/%40scope%2Fpkg',))
        self.alert['security_vulnerability']['first_patched_version'] = None
        self.assertIsNone(published_at(self.alert))

    def test_depsdev_go_and_cache(self):
        with patch('__main__.get_json', return_value=({'publishedAt': '2026-02-01T00:00:00Z'}, '')) as fetch:
            self.assertEqual(release_date('go', 'golang.org/x/text', '0.1.0'), date('2026-02-01T00:00:00Z'))
            release_date('go', 'golang.org/x/text', '0.1.0')
            self.assertEqual(fetch.call_count, 1)
            self.assertEqual(fetch.call_args.args, ('https://api.deps.dev/v3/systems/GO/packages/golang.org%2Fx%2Ftext/versions/v0.1.0',))
        with self.assertRaises(ValueError):
            release_date('unsupported', 'SECRET', 'SECRET')

    def test_pypi_earliest_distribution(self):
        self.alert['security_vulnerability']['package']['ecosystem'] = 'pip'
        with patch('__main__.get_json', return_value=({'urls': [{'upload_time_iso_8601': '2026-02-02T00:00:00Z'}, {'upload_time_iso_8601': '2026-02-01T00:00:00Z'}]}, '')):
            self.assertEqual(published_at(self.alert), date('2026-02-01T00:00:00Z'))

    def test_pagination(self):
        next_url = 'https://api.github.com/repos/owner/repo/dependabot/alerts?after=cursor'
        with patch('__main__.get_json', side_effect=[([self.alert], '<' + next_url + '>; rel="next"'), ([self.alert], '')]) as fetch:
            self.assertEqual(len(alerts('owner/repo', 'TOKEN')), 2)
            self.assertEqual(fetch.call_args.args, (next_url, 'TOKEN'))
        with patch('__main__.get_json', return_value=([], '<https://evil.example/?x=SECRET>; rel="next"')):
            with self.assertRaises(ValueError):
                alerts('owner/repo', 'TOKEN')
        with patch.dict(os.environ, {'GITHUB_REPOSITORY_ID': '123'}), patch('__main__.get_json', side_effect=[([], '<https://api.github.com/repositories/123/dependabot/alerts?after=x>; rel="next"'), ([], '')]):
            self.assertEqual(alerts('owner/repo', 'TOKEN'), [])
        url = 'https://api.github.com/repos/owner/repo/dependabot/alerts?state=open&per_page=100'
        with patch('__main__.get_json', return_value=([], '<' + url + '>; rel="next"')):
            with self.assertRaises(ValueError):
                alerts('owner/repo', 'TOKEN')

    def run_main(self, entries=None, error=None, publication=None):
        output = io.StringIO()
        with patch.dict(os.environ, {'GITHUB_REPOSITORY': 'owner/repo', 'GH_TOKEN': 'TOKEN'}), patch('__main__.alerts', return_value=entries, side_effect=error), patch('__main__.introduced_at', return_value=self.intro), patch('__main__.published_at', return_value=publication), contextlib.redirect_stdout(output):
            code = main()
        self.assertNotIn('SECRET', output.getvalue())
        self.assertNotIn('TOKEN', output.getvalue())
        return code, output.getvalue()

    def test_empty_quiet(self):
        self.assertEqual(self.run_main([]), (0, ''))

    def test_overdue(self):
        code, output = self.run_main([self.alert])
        self.assertEqual(code, 1)
        self.assertIn('#7', output)
        self.assertIn('major', output)

    def test_api_failure_redacted(self):
        self.assertEqual(self.run_main(error=Exception('SECRET TOKEN'))[0], 1)

    def test_not_yet_due(self):
        self.alert['created_at'] = datetime.datetime.now(UTC).isoformat()
        self.assertEqual(self.run_main([self.alert]), (0, ''))

    def test_future_and_unknown_severity(self):
        self.assertEqual(self.run_main([self.alert], publication=date('2999-01-01T00:00:00Z'))[0], 1)
        self.alert['security_advisory']['severity'] = 'SECRET'
        self.assertEqual(self.run_main([self.alert])[0], 1)

    def test_exact_deadline(self):
        real_datetime = datetime.datetime
        for timestamp, expected in [('2026-01-07T23:59:59Z', 0), ('2026-01-08T00:00:00Z', 1)]:
            class Clock(real_datetime):
                @classmethod
                def now(cls, tz=None):
                    return date(timestamp)
            with patch('__main__.datetime.datetime', Clock):
                self.assertEqual(self.run_main([self.alert])[0], expected)

    def test_missing_publication_only_matters_after_earliest_deadline(self):
        with patch.dict(os.environ, {'GITHUB_REPOSITORY': 'owner/repo', 'GH_TOKEN': 'TOKEN'}), patch('__main__.alerts', return_value=[self.alert]), patch('__main__.introduced_at', return_value=datetime.datetime.now(UTC)), patch('__main__.published_at', side_effect=ValueError('SECRET')) as publication:
            self.assertEqual(main(), 0)
            publication.assert_not_called()
        output = io.StringIO()
        with patch.dict(os.environ, {'GITHUB_REPOSITORY': 'owner/repo', 'GH_TOKEN': 'TOKEN'}), patch('__main__.alerts', return_value=[self.alert]), patch('__main__.introduced_at', return_value=self.intro), patch('__main__.published_at', side_effect=ValueError('SECRET')), contextlib.redirect_stdout(output):
            self.assertEqual(main(), 1)
        self.assertNotIn('SECRET', output.getvalue())

    def test_invalid_alert_redacted(self):
        self.alert['number'] = '::error::SECRET'
        self.assertEqual(self.run_main([self.alert])[0], 1)
        self.assertEqual(self.run_main(['SECRET'])[0], 1)

unittest.main()
`
	// unittest.mock は実行モジュールを参照するため __name__ を戻す。
	script = strings.Replace(script, "import copy\n", "__name__ = '__main__'\nimport copy\n", 1)
	cmd := exec.Command(python, "-c", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("期限判定の回帰: %v\n%s", err, out)
	}
}

func TestDependabotGeneratedStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("生成ワークフローは Linux で実行する")
	}
	doc := parseWorkflow(t, dependabotWorkflowFor(defaultManifest()))
	steps := doc.Jobs["dependabot-alerts"].Steps
	script := steps[len(steps)-1].Run
	out, err := runWorkflowStep(t, t.TempDir(), script, []string{"GITHUB_REPOSITORY=", "GH_TOKEN="})
	if err == nil || strings.TrimSpace(out) != "::error::Dependabot アラートを取得できません。有効化と vulnerability-alerts: read を確認してください。" {
		t.Fatalf("生成ステップの実行と失敗通知が不正: %v %s", err, out)
	}
}

func TestDependabotPreflightSelectsDefaultBranchWithoutPrintingValues(t *testing.T) {
	tree := fixture(t)
	commit(t, tree.Root)
	gitIn(t, tree.Root, nil, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	head := func() string {
		t.Helper()
		cmd := exec.Command("git", "rev-parse", "HEAD")
		cmd.Dir = tree.Root
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	base := head()
	write(t, tree.Root, "manual.txt", "手動起動のブランチ\n")
	commit(t, tree.Root)
	m := defaultManifest()
	m.CI.NodePreflight = "scripts/check.mjs"
	step := parseSupplyChain(t, dependabotWorkflowFor(m)).Jobs["dependabot-alerts"].Steps[2].Run
	event := filepath.Join(tree.Root, "event.json")
	write(t, tree.Root, "event.json", `{"repository":{"default_branch":"trunk"}}`)
	out, err := runWorkflowStep(t, tree.Root, step, []string{"GITHUB_EVENT_PATH=" + event})
	if err != nil || out != "" || head() != base {
		t.Fatalf("既定ブランチへ切り替わらない: %v %s", err, out)
	}
	for _, content := range []string{`{"repository":{"default_branch":"private-marker"}}`, `{"repository":`, `{}`} {
		write(t, tree.Root, "event.json", content)
		out, err := runWorkflowStep(t, tree.Root, step, []string{"GITHUB_EVENT_PATH=" + event})
		if err == nil || strings.TrimSpace(out) != "::error::既定ブランチを選択できません。" {
			t.Fatalf("失敗と値の秘匿を維持しない: %v %s", err, out)
		}
	}
}
