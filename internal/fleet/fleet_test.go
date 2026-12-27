package fleet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)

func ago(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }

const (
	automated = `{"ai":{"targets":["codexcli"]}}`
	adopted   = "ai:\n  targets: []\n"
)

type fakeRepo struct {
	private, unadopted, noLag, broken bool
	lock, manifest                    string
	pulls                             []string
}

// fake は全部よい状態の GitHub を表す。各テストは 1 か所だけを崩す。
type fake struct {
	mu       sync.Mutex
	viewer   string
	scopes   string
	releases string
	repos    map[string]*fakeRepo
	total    int
	// override は、引数に鍵を含む呼び出しの応答を差し替える。
	override map[string]string
	fail     string
	calls    []string
}

func healthy() *fake {
	return &fake{
		viewer:   "tqer39",
		scopes:   "gist, repo, workflow",
		releases: `[{"tag_name":"v0.4.10","published_at":"` + ago(3*day) + `"},{"tag_name":"v0.4.9","published_at":"` + ago(20*day) + `"}]`,
		repos: map[string]*fakeRepo{
			"auto":  {lock: "0.4.10", manifest: automated},
			"adopt": {lock: "0.4.10", manifest: adopted, private: true},
			"other": {unadopted: true},
		},
		override: map[string]string{},
	}
}

func object1(text string) string {
	b, _ := json.Marshal(map[string]string{"text": text})
	return string(b)
}

func (f *fake) call(_ context.Context, args ...string) ([]byte, error) {
	joined := strings.Join(args, " ")
	f.mu.Lock()
	f.calls = append(f.calls, joined)
	f.mu.Unlock()
	if f.fail != "" && strings.Contains(joined, f.fail) {
		return nil, errors.New("HTTP 500")
	}
	for key, value := range f.override {
		if strings.Contains(joined, key) {
			return []byte(value), nil
		}
	}
	switch {
	case strings.Contains(joined, "--include user"):
		return []byte("HTTP/2.0 200 OK\r\nX-Oauth-Scopes: " + f.scopes + "\r\n\r\n{}"), nil
	case strings.Contains(joined, "/releases?"):
		return []byte(f.releases), nil
	case strings.Contains(joined, "viewer{login}"):
		var nodes []string
		for name, r := range f.repos {
			if r.private && strings.Contains(joined, "privacy=PUBLIC") {
				continue
			}
			standards, lock, manifest, lag := "null", "null", "null", "null"
			if !r.unadopted {
				standards = `{}`
				if r.lock != "" {
					lock = object1(`{"version":"` + r.lock + `"}`)
				}
				manifest = object1(r.manifest)
				if r.manifest == automated && !r.noLag {
					lag = `{}`
				}
			}
			if r.broken {
				nodes = append(nodes, fmt.Sprintf(`{"name":%q}`, name))
				continue
			}
			nodes = append(nodes, fmt.Sprintf(`{"name":%q,"branch":{"name":"release/main"},"standards":%s,"lock":%s,"manifest":%s,"lag":%s}`, name, standards, lock, manifest, lag))
		}
		return fmt.Appendf(nil, `{"data":{"viewer":{"login":%q},"user":{"repositories":{"totalCount":%d,"pageInfo":{"hasNextPage":false},"nodes":[%s]}}}}`, f.viewer, len(nodes)+f.total, strings.Join(nodes, ",")), nil
	case strings.Contains(joined, "pullRequests("):
		for name, r := range f.repos {
			if strings.Contains(joined, "name="+name) {
				return []byte(pullsPage(r.pulls...)), nil
			}
		}
	case strings.Contains(joined, "/runs?event=schedule"):
		return []byte(`{"workflow_runs":[{"conclusion":"success","created_at":"` + ago(2*day) + `"}]}`), nil
	case strings.Contains(joined, "/runs?status=completed") && strings.HasSuffix(joined, "&branch=release%2Fmain"):
		return []byte(`{"workflow_runs":[{"conclusion":"success","created_at":"` + ago(2*day) + `"}]}`), nil
	case strings.Contains(joined, "/actions/workflows/"):
		return []byte(`{"state":"active","created_at":"` + ago(90*day) + `"}`), nil
	}
	return nil, fmt.Errorf("想定外の呼び出し: %s", joined)
}

func pullsPage(pulls ...string) string {
	return `{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":false},"nodes":[` + strings.Join(pulls, ",") + `]}}}}`
}

func pullJSON(head, state string, age time.Duration, files ...string) string {
	var paths []string
	for _, f := range files {
		paths = append(paths, fmt.Sprintf(`{"path":%q}`, f))
	}
	rollup := "null"
	if state != "" {
		rollup = fmt.Sprintf(`{"state":%q}`, state)
	}
	return fmt.Sprintf(`{"url":"https://example.test/pull/1","createdAt":%q,"headRefName":%q,"files":{"pageInfo":{"hasNextPage":false},"nodes":[%s]},"commits":{"nodes":[{"commit":{"oid":"abc","statusCheckRollup":%s}}]}}`, ago(age), head, strings.Join(paths, ","), rollup)
}

func status(t *testing.T, f *fake, args ...string) (int, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, f.call, now)
	return code, out.String() + errOut.String()
}

func TestHealthyFleetUsesDedicatedExitCode(t *testing.T) {
	for _, args := range [][]string{nil, {"--watch"}, {"--assume-latest", ""}} {
		if code, out := status(t, healthy(), args...); code != ExitHealthy {
			t.Errorf("%v: 終了コード %d\n%s", args, code, out)
		}
	}
	_, out := status(t, healthy())
	if !strings.Contains(out, "adopt 導入") || !strings.Contains(out, "未導入 1 件") {
		t.Fatalf("検査なしの利用先と未導入の件数が要約にありません\n%s", out)
	}
}

func TestProblems(t *testing.T) {
	failedRun := `{"workflow_runs":[{"conclusion":"failure","created_at":"` + ago(day) + `","html_url":"https://example.test/run","head_sha":"old"}]}`
	lockAt := func(v string) string {
		return `{"content":"` + base64.StdEncoding.EncodeToString([]byte(`{"version":"`+v+`"}`)) + `"}`
	}
	job := func(step string) string { return `{"steps":[{"name":"` + step + `","conclusion":"failure"}]}` }
	checks := `{"total_count":1,"check_runs":[{"id":7,"status":"completed","conclusion":"failure","app":{"slug":"github-actions"}}]}`
	for name, c := range map[string]struct {
		change func(*fake)
		want   string // 空なら問題なし
	}{
		"版が古い":              {func(f *fake) { f.repos["auto"].lock = "0.4.9" }, "behind"},
		"adopt の版が古い":       {func(f *fake) { f.repos["adopt"].lock = "0.4.9" }, "behind"},
		"公開より新しい":           {func(f *fake) { f.repos["auto"].lock = "0.5.0" }, "unknown-version"},
		"lock がない":          {func(f *fake) { f.repos["auto"].lock = "" }, "unreadable"},
		"lock の版が不正":        {func(f *fake) { f.repos["auto"].lock = "latest" }, "unreadable"},
		"repository.yml が空": {func(f *fake) { f.repos["auto"].manifest = "" }, "unreadable"},
		"検査がない":             {func(f *fake) { f.repos["auto"].noLag = true }, "lag-missing"},
		"検査が無効":             {func(f *fake) { f.override["auto/actions/workflows/"+lagWorkflow] = `{"state":"disabled_inactivity"}` }, "lag-disabled"},
		"検査が動いていない": {func(f *fake) {
			f.override["auto/actions/workflows/"+lagWorkflow+"/runs?event=schedule"] = `{"workflow_runs":[{"created_at":"` + ago(9*day) + `"}]}`
		}, "lag-stale"},
		"検査が一度も動いていない": {func(f *fake) {
			f.override["auto/actions/workflows/"+lagWorkflow+"/runs?event=schedule"] = `{"workflow_runs":[]}`
		}, "lag-stale"},
		"今の版で検査が失敗": {func(f *fake) {
			f.override["/runs?status=completed"] = failedRun
			f.override["lock.json?ref=old"] = lockAt("0.4.10")
		}, "lag-failed"},
		"更新前の版での失敗は残っていてよい": {func(f *fake) {
			f.override["/runs?status=completed"] = failedRun
			f.override["lock.json?ref=old"] = lockAt("0.4.9")
		}, ""},
		"検査の状態を読めない":    {func(f *fake) { f.fail = "/runs?status=completed" }, "unreadable"},
		"控えが無効":         {func(f *fake) { f.override["/actions/workflows/"+watchWorkflow] = `{"state":"disabled_manually"}` }, "watch-disabled"},
		"控えが動いていない":     {func(f *fake) { f.override["/actions/workflows/"+watchWorkflow+"/runs"] = `{"workflow_runs":[]}` }, "watch-stale"},
		"控えを読めない":       {func(f *fake) { f.fail = "/actions/workflows/" + watchWorkflow }, "unreadable"},
		"PR を読めない":      {func(f *fake) { f.fail = "name=auto" }, "unreadable"},
		"PR の一部を読めない":   {func(f *fake) { f.repos["auto"].pulls = []string{"null"} }, "unreadable"},
		"更新 PR の CI 失敗": {func(f *fake) { f.repos["adopt"].pulls = []string{pullJSON("chore/up", "FAILURE", time.Hour, lockPath)} }, "update-pr-failed"},
		"更新 PR の停滞": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("chore/up", "SUCCESS", 25*time.Hour, lockPath)}
		}, "update-pr-stalled"},
		"更新 PR が新しい": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("chore/up", "PENDING", 23*time.Hour, lockPath)}
		}, ""},
		"検査の結果の一覧がない": {func(f *fake) { f.override["/runs?status=completed"] = `{}` }, "unreadable"},
		"定期実行の一覧がない": {func(f *fake) {
			f.override["auto/actions/workflows/"+lagWorkflow+"/runs?event=schedule"] = `{"workflow_runs":null}`
		}, "unreadable"},
		"PR の一覧がない": {func(f *fake) { f.override["name=auto"] = `{"data":{"repository":{}}}` }, "unreadable"},
		"許可していない major": {func(f *fake) {
			f.releases = strings.Replace(f.releases, "[", `[{"tag_name":"v1.0.0","published_at":"`+ago(30*day)+`"},`, 1)
		}, ""},
		"別の major の陰に隠れた未公開の版": {func(f *fake) {
			f.releases = strings.Replace(f.releases, "[", `[{"tag_name":"v1.0.0","published_at":"`+ago(30*day)+`"},`, 1)
			f.repos["auto"].lock = "0.4.11"
		}, "unknown-version"},
		"CI の状態が欠けた PR": {func(f *fake) {
			f.repos["auto"].pulls = []string{strings.Replace(pullJSON("chore/up", "", time.Hour, lockPath), `,"statusCheckRollup":null`, "", 1)}
		}, "unreadable"},
		"CI のない PR": {func(f *fake) { f.repos["auto"].pulls = []string{pullJSON("chore/up", "", time.Hour, lockPath)} }, ""},
		"許可した major": {func(f *fake) {
			f.releases = strings.Replace(f.releases, "[", `[{"tag_name":"v1.0.0","published_at":"`+ago(30*day)+`"},`, 1)
			f.repos["adopt"].manifest += "update:\n  allowMajor: true\n"
		}, "behind"},
		"関係のない PR": {func(f *fake) { f.repos["auto"].pulls = []string{pullJSON("feat/x", "FAILURE", 90*day, "main.go")} }, ""},
		"正本だけの Renovate PR": {func(f *fake) {
			f.repos["adopt"].pulls = []string{pullJSON("renovate/node", "FAILURE", time.Hour, canonicalPath)}
		}, "renovate-canonical"},
		"再生成済みでも正本の検査で失敗": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("renovate/node", "FAILURE", time.Hour, canonicalPath, statePath)}
			f.override["/check-runs?"], f.override["/actions/jobs/7"] = checks, job(canonicalStep)
		}, "renovate-canonical"},
		"チェックの件数が欠けている": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("renovate/node", "FAILURE", time.Hour, canonicalPath, statePath)}
			f.override["/check-runs?"] = `{"check_runs":[]}`
		}, "unreadable"},
		"チェックの内容が欠けている": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("renovate/node", "FAILURE", time.Hour, canonicalPath, statePath)}
			f.override["/check-runs?"] = `{"total_count":1,"check_runs":[{"id":7}]}`
		}, "unreadable"},
		"再生成済みで別の理由の失敗": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("renovate/node", "FAILURE", time.Hour, canonicalPath, statePath, lockPath)}
			f.override["/check-runs?"], f.override["/actions/jobs/7"] = checks, job("mise run lint")
		}, ""},
		"失敗していない Renovate PR": {func(f *fake) {
			f.repos["auto"].pulls = []string{pullJSON("renovate/node", "SUCCESS", 90*day, canonicalPath)}
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := healthy()
			c.change(f)
			code, out := status(t, f)
			if c.want == "" {
				if code != ExitHealthy {
					t.Fatalf("終了コード %d\n%s", code, out)
				}
				return
			}
			if code != ExitProblems || strings.Count(out, "  - [")+strings.Count(out, "控え [") != 1 || !strings.Contains(out, "["+c.want+"]") {
				t.Fatalf("%s だけを知らせるはずが、終了コード %d\n%s", c.want, code, out)
			}
		})
	}
}

func TestInspectionFailureIsNeverHealthy(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fake)
		args   []string
	}{
		"版を読めない":       {change: func(f *fake) { f.fail = "/releases?" }},
		"公開版がない":       {change: func(f *fake) { f.releases = `[{"tag_name":"v9.9.9","draft":true}]` }},
		"一覧を読めない":      {change: func(f *fake) { f.fail = "viewer{login}" }},
		"一覧が一部だけ":      {change: func(f *fake) { f.total = 1 }},
		"一覧にエラーがある":    {change: func(f *fake) { f.override["viewer{login}"] = `{"data":{"user":null},"errors":[{}]}` }},
		"別のアカウント":      {change: func(f *fake) { f.viewer = "someone" }},
		"repo スコープがない": {change: func(f *fake) { f.scopes = "public_repo, gist" }},
		"スコープを確かめられない": {change: func(f *fake) { f.override["--include user"] = "HTTP/2.0 200 OK\r\n\r\n{}" }},
		"続きの有無がない": {change: func(f *fake) {
			f.override["viewer{login}"] = `{"data":{"viewer":{"login":"tqer39"},"user":{"repositories":{"nodes":[]}}}}`
		}},
		"利用先がない":              {change: func(f *fake) { f.repos = map[string]*fakeRepo{"p": {private: true, unadopted: true}} }},
		"応答が JSON でない":        {change: func(f *fake) { f.releases = "<html>" }},
		"--assume-latest が不正": {args: []string{"--assume-latest", "v1"}},
		"不明な引数":               {args: []string{"--nope"}},
		"余分な引数":               {args: []string{"extra"}},
		"help":                {args: []string{"--help"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := healthy()
			if c.change != nil {
				c.change(f)
			}
			if code, out := status(t, f, c.args...); code != ExitError {
				t.Fatalf("終了コード %d\n%s", code, out)
			}
		})
	}
}

func TestPartialResponsesAreNeverHealthy(t *testing.T) {
	f := healthy()
	f.repos["other"].broken = true
	if code, out := status(t, f); code != ExitError {
		t.Fatalf("standards の欠けたリポジトリを未導入にしました: %d\n%s", code, out)
	}
	for name, second := range map[string]string{"null": `null`, "tag_name がない": `[{}]`, "公開日がない": `[{"tag_name":"v0.4.10"}]`} {
		f := healthy()
		page := strings.Repeat(`{"tag_name":"v0.4.10","published_at":"`+ago(day)+`"},`, perPage)
		f.override["/releases?per_page=100&page=1"] = "[" + strings.TrimSuffix(page, ",") + "]"
		f.releases = second
		if code, out := status(t, f); code != ExitError {
			t.Fatalf("%s: 読み切れない Release の一覧を受け入れました: %d\n%s", name, code, out)
		}
	}
}

func TestTimeoutIsNeverHealthy(t *testing.T) {
	var out, errOut bytes.Buffer
	blocked := func(ctx context.Context, _ ...string) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }
	if code := run([]string{"--timeout", "10ms"}, &out, &errOut, blocked, now); code != ExitError || !strings.Contains(errOut.String(), "制限時間") {
		t.Fatalf("終了コード %d %s", code, errOut.String())
	}
}

func TestAssumeLatestMarksEveryConsumer(t *testing.T) {
	code, out := status(t, healthy(), "--assume-latest", "0.4.999")
	if code != ExitProblems || strings.Count(out, "[behind]") != 2 {
		t.Fatalf("終了コード %d\n%s", code, out)
	}
	if code, out = status(t, healthy(), "--watch", "--assume-latest", "0.4.999"); code != ExitProblems || strings.Count(out, "[behind]") != 1 {
		t.Fatalf("控えでは猶予を挟まず Public だけを知らせるはずが、終了コード %d\n%s", code, out)
	}
}

func TestWatchReportsOnlyOverduePublicConsumers(t *testing.T) {
	f := healthy()
	f.repos["auto"].lock = "0.4.9" // 0.4.10 の公開から 3 日
	f.repos["auto"].pulls = []string{pullJSON("chore/up", "FAILURE", 90*day, lockPath)}
	if code, out := status(t, f, "--watch"); code != ExitHealthy || strings.Contains(out, "adopt ") {
		t.Fatalf("猶予の間は成功するはずが、終了コード %d\n%s", code, out)
	}
	// 新しい版が続けて出ても、最も古い未適用版から数える。
	f.repos["auto"].lock = "0.4.8"
	if code, out := status(t, f, "--watch"); code != ExitProblems {
		t.Fatalf("7 日を過ぎた遅れを知らせるはずが、終了コード %d\n%s", code, out)
	}
}

func TestReadsEveryPage(t *testing.T) {
	f := healthy()
	first := strings.Replace(pullsPage(), `"hasNextPage":false`, `"hasNextPage":true,"endCursor":"c1"`, 1)
	gh := func(ctx context.Context, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "pullRequests(") && strings.Contains(joined, "name=auto") {
			if strings.Contains(joined, "after=c1") {
				return []byte(pullsPage(pullJSON("chore/up", "FAILURE", time.Hour, lockPath))), nil
			}
			return []byte(first), nil
		}
		return f.call(ctx, args...)
	}
	var out bytes.Buffer
	if code := run(nil, &out, &out, gh, now); code != ExitProblems || !strings.Contains(out.String(), "update-pr-failed") {
		t.Fatalf("2 ページ目の PR を見落としました: %d\n%s", code, out.String())
	}
}

func TestReadsEveryFileOfPullRequest(t *testing.T) {
	f := healthy()
	first := strings.Replace(pullJSON("chore/up", "FAILURE", time.Hour, "a.go"), `"hasNextPage":false`, `"hasNextPage":true,"endCursor":"f1"`, 1)
	f.repos["auto"].pulls = []string{first}
	f.override["pullRequest(number"] = `{"data":{"repository":{"pullRequest":{"files":{"pageInfo":{"hasNextPage":false},"nodes":[{"path":"` + lockPath + `"}]}}}}}`
	if code, out := status(t, f); code != ExitProblems || !strings.Contains(out, "update-pr-failed") {
		t.Fatalf("101 件目以降のファイルを見落としました: %d\n%s", code, out)
	}
	f.override["pullRequest(number"] = `{"data":{"repository":{"pullRequest":{}}}}`
	if code, out := status(t, f); code != ExitProblems || !strings.Contains(out, "unreadable") {
		t.Fatalf("読み切れない変更ファイルを正常にしました: %d\n%s", code, out)
	}
}

func TestReadsEveryRelease(t *testing.T) {
	f := healthy()
	var many []string
	for i := range perPage {
		many = append(many, fmt.Sprintf(`{"tag_name":"v0.3.%d","published_at":%q}`, i, ago(day)))
	}
	f.override["/releases?per_page=100&page=1"] = "[" + strings.Join(many, ",") + "]"
	f.repos["auto"].lock = "0.4.9"
	if code, out := status(t, f); code != ExitProblems || !strings.Contains(out, "0.4.9 → 0.4.10") {
		t.Fatalf("2 ページ目の Release を見落としました: %d\n%s", code, out)
	}
}

func TestRunGHRetriesOnceAndStopsAtDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("シェルのスタブを使う")
	}
	dir := t.TempDir()
	stub := func(body string) {
		if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	marker := filepath.Join(dir, "called")
	stub(`[ -f "` + marker + `" ] && { echo ok; exit 0; }; : >"` + marker + `"; echo 'HTTP 502' >&2; exit 1`)
	if b, err := runGH(context.Background(), "api"); err != nil || strings.TrimSpace(string(b)) != "ok" {
		t.Fatalf("一時的な失敗を 1 回やり直すはず: %v %s", err, b)
	}
	stub(`sleep 20`)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := runGH(ctx, "api"); err == nil || time.Since(started) > 10*time.Second {
		t.Fatalf("制限時間で止まるはず: %v %s", err, time.Since(started))
	}
}
