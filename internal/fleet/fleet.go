// Package fleet は、公開した版が全利用先に届いているかを読み取りだけで点検する。
package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	bundle "github.com/tqer39/dev-standards"
	"go.yaml.in/yaml/v3"
)

// 終了コードは「全部よい」だけを専用の値にする。
// 道具の不在や構文エラー（0・1・2・127 など）が、問題なしに見えないようにするため。
const (
	ExitHealthy  = 10
	ExitProblems = 1
	ExitError    = 2
)

const (
	day           = 24 * time.Hour
	stalledAfter  = day
	lagStaleAfter = 8 * day
	watchGrace    = 7 * day
	parallel      = 6
	perPage       = 100
)

const (
	watchWorkflow = "fleet-watch.yml"
	lagWorkflow   = "dev-standards-version-lag.yml"
	lockPath      = ".standards/lock.json"
	statePath     = ".standards/state.json"
	canonicalPath = ".standards/mise.project.toml"
	canonicalStep = "Check canonical sources with pinned CLI"
)

// GH は gh を 1 回呼び、標準出力を返す。テストでは偽の応答に差し替える。
type GH func(ctx context.Context, args ...string) ([]byte, error)

type options struct {
	owner, assume string
	watch         bool
}

type problem struct{ kind, detail string }

type consumer struct {
	name, version string
	adoptOnly     bool
	problems      []problem
	notes         []string
}

type report struct {
	latest  string
	assumed bool
	scanned int
	// watch は、Mac や Orca が止まったときの控えである fleet-watch.yml 自身の問題。
	watch     []problem
	consumers []consumer
}

// Run は fleet-status コマンドの本体で、終了コードを返す。
func Run(args []string, out, errOut io.Writer) int {
	return run(args, out, errOut, runGH, time.Now())
}

func run(args []string, out, errOut io.Writer, gh GH, now time.Time) int {
	flags := flag.NewFlagSet("fleet-status", flag.ContinueOnError)
	flags.SetOutput(errOut)
	var o options
	flags.StringVar(&o.owner, "owner", strings.Split(bundle.Repository, "/")[0], "利用先を探す GitHub の所有者")
	flags.StringVar(&o.assume, "assume-latest", "", "最新版を指定の版（X.Y.Z）とみなす。わざと遅れを作る試験用")
	flags.BoolVar(&o.watch, "watch", false, "Public の利用先だけを対象に、7 日以上の遅れと読み取りの失敗だけを調べる（fleet-watch.yml 用）")
	timeout := flags.Duration("timeout", 45*time.Second, "全体の制限時間")
	if err := flags.Parse(args); err != nil {
		return ExitError
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "fleet-status: 余分な引数があります")
		return ExitError
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	r, err := inspect(ctx, gh, o, now)
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("制限時間 %s を超えました: %w", *timeout, err)
		}
		fmt.Fprintln(out, "dev-standards fleet-status: 点検に失敗しました。利用先の状態は確かめられていません。")
		fmt.Fprintln(errOut, "fleet-status:", err)
		return ExitError
	}
	if _, err := io.WriteString(out, r.String()); err != nil {
		return ExitError
	}
	if r.unhealthy() > 0 || len(r.watch) > 0 {
		return ExitProblems
	}
	return ExitHealthy
}

func runGH(ctx context.Context, args ...string) ([]byte, error) {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var out, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "gh", args...)
		cmd.Stdout, cmd.Stderr = &out, &stderr
		// 子孫が出力を開いたままでも、時間切れの後に待ち続けない。
		cmd.WaitDelay = time.Second
		if err = cmd.Run(); err == nil {
			return out.Bytes(), nil
		}
		line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		err = fmt.Errorf("gh: %w: %s", err, line)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

func get(ctx context.Context, gh GH, into any, args ...string) error {
	b, err := gh(ctx, append([]string{"api", "--hostname", "github.com"}, args...)...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return fmt.Errorf("GitHub の応答を解析できません: %w", err)
	}
	return nil
}

type version [3]int

var versionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

func parseVersion(s string) (version, bool) {
	var v version
	m := versionPattern.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func (v version) less(w version) bool {
	for i := range v {
		if v[i] != w[i] {
			return v[i] < w[i]
		}
	}
	return false
}

func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

type release struct {
	version   version
	published time.Time
}

func releases(ctx context.Context, gh GH) ([]release, error) {
	var all []release
	for page := 1; ; page++ {
		var raw []struct {
			Tag        string    `json:"tag_name"`
			Draft      bool      `json:"draft"`
			Prerelease bool      `json:"prerelease"`
			Published  time.Time `json:"published_at"`
		}
		if err := get(ctx, gh, &raw, fmt.Sprintf("repos/%s/releases?per_page=%d&page=%d", bundle.Repository, perPage, page)); err != nil {
			return nil, err
		}
		if raw == nil {
			return nil, errors.New("Release の一覧がありません")
		}
		for _, r := range raw {
			if r.Tag == "" || (!r.Draft && r.Published.IsZero()) {
				return nil, errors.New("内容を読めない Release があります")
			}
			if v, ok := parseVersion(strings.TrimPrefix(r.Tag, "v")); ok && !r.Draft && !r.Prerelease {
				all = append(all, release{v, r.Published})
			}
		}
		if len(raw) < perPage {
			break
		}
	}
	if len(all) == 0 {
		return nil, errors.New("公開された版が見つかりません")
	}
	sort.Slice(all, func(i, j int) bool { return all[i].version.less(all[j].version) })
	return all, nil
}

// nullable は、値が null の項目と、応答に含まれていない項目を区別する。
// 欠けた項目を null と同じに扱うと、読めなかった利用先が未導入に見えてしまう。
type nullable[T any] struct {
	present bool
	value   *T
}

func (n *nullable[T]) UnmarshalJSON(b []byte) error {
	n.present = true
	return json.Unmarshal(b, &n.value)
}

type object struct {
	Text string `json:"text"`
}

type repository struct {
	Name      string `json:"name"`
	Branch    *struct{ Name string }
	Standards nullable[object] `json:"standards"`
	Lock      *object          `json:"lock"`
	Manifest  *object          `json:"manifest"`
	Lag       *object          `json:"lag"`
}

const repositoriesQuery = `query($owner:String!,$privacy:RepositoryPrivacy,$after:String){
  viewer{login}
  user(login:$owner){repositories(first:50,after:$after,ownerAffiliations:OWNER,isArchived:false,privacy:$privacy){
    totalCount pageInfo{hasNextPage endCursor}
    nodes{name branch:defaultBranchRef{name}
      standards:object(expression:"HEAD:.standards"){__typename}
      lock:object(expression:"HEAD:.standards/lock.json"){... on Blob{text}}
      manifest:object(expression:"HEAD:.standards/repository.yml"){... on Blob{text}}
      lag:object(expression:"HEAD:.github/workflows/dev-standards-version-lag.yml"){__typename}}}}}`

// requireFullAccess は、所有者の全リポジトリを読める認証であることを確かめる。
// 対象を選べる認証では、見えない Private の利用先が件数にも現れず、黙って消える。
func requireFullAccess(ctx context.Context, gh GH) error {
	b, err := gh(ctx, "api", "--hostname", "github.com", "--include", "user")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		if !strings.EqualFold(name, "X-Oauth-Scopes") {
			continue
		}
		for _, scope := range strings.Split(value, ",") {
			if strings.TrimSpace(scope) == "repo" {
				return nil
			}
		}
	}
	return errors.New("gh の認証に repo スコープを確かめられないので、Private の利用先を読み切れたと言えません")
}

// pageInfo は、欠けた応答を「続きなし」と読み違えないように、値の有無も持つ。
type pageInfo struct {
	HasNextPage *bool
	EndCursor   string
}

func (p *pageInfo) next(after string) (string, bool, error) {
	if p == nil || p.HasNextPage == nil {
		return "", false, errors.New("一覧の続きの有無を読めません")
	}
	if !*p.HasNextPage {
		return "", false, nil
	}
	if p.EndCursor == "" || p.EndCursor == after {
		return "", false, errors.New("一覧の続きを読めません")
	}
	return p.EndCursor, true, nil
}

// repositories は台帳を使わず、毎回すべてのリポジトリを読む。
func repositories(ctx context.Context, gh GH, o options) ([]repository, error) {
	var all []repository
	after := ""
	for {
		args := []string{"graphql", "-f", "query=" + repositoriesQuery, "-f", "owner=" + o.owner}
		if o.watch {
			args = append(args, "-f", "privacy=PUBLIC")
		}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		var page struct {
			Data struct {
				Viewer struct{ Login string }
				User   *struct {
					Repositories struct {
						TotalCount int
						PageInfo   *pageInfo
						Nodes      []*repository
					}
				}
			}
			Errors []json.RawMessage
		}
		if err := get(ctx, gh, &page, args...); err != nil {
			return nil, err
		}
		if len(page.Errors) > 0 || page.Data.User == nil {
			return nil, errors.New("リポジトリの一覧を読み切れませんでした")
		}
		// 別のアカウントや権限の足りない認証では、Private の利用先が黙って一覧から消える。
		if !o.watch && !strings.EqualFold(page.Data.Viewer.Login, o.owner) {
			return nil, fmt.Errorf("gh の認証が %s ではないので、Private の利用先を確かめられません", o.owner)
		}
		found := page.Data.User.Repositories
		for _, r := range found.Nodes {
			if r == nil || r.Name == "" || !r.Standards.present {
				return nil, errors.New("読めないリポジトリが一覧にあります")
			}
			all = append(all, *r)
		}
		next, more, err := found.PageInfo.next(after)
		if err != nil {
			return nil, err
		}
		if !more {
			if len(all) != found.TotalCount {
				return nil, fmt.Errorf("リポジトリ %d 件のうち %d 件しか読めませんでした", found.TotalCount, len(all))
			}
			return all, nil
		}
		after = next
	}
}

func inspect(ctx context.Context, gh GH, o options, now time.Time) (*report, error) {
	published, err := releases(ctx, gh)
	if err != nil {
		return nil, err
	}
	latest := published[len(published)-1].version
	if o.assume != "" {
		v, ok := parseVersion(o.assume)
		if !ok {
			return nil, errors.New("--assume-latest は X.Y.Z の形で指定してください")
		}
		latest = v
	}
	if !o.watch {
		if err := requireFullAccess(ctx, gh); err != nil {
			return nil, err
		}
	}
	repos, err := repositories(ctx, gh, o)
	if err != nil {
		return nil, err
	}
	r := &report{latest: latest.String(), assumed: o.assume != "", scanned: len(repos)}
	var targets []repository
	for _, repo := range repos {
		if repo.Standards.value != nil {
			targets = append(targets, repo)
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("利用先が 1 つも見つかりません")
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Name < targets[j].Name })
	r.consumers = make([]consumer, len(targets))
	var wait sync.WaitGroup
	slots := make(chan struct{}, parallel)
	for i, repo := range targets {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			r.consumers[i] = examine(ctx, gh, o, now, latest, published, repo)
		}()
	}
	if !o.watch {
		add := func(kind, format string, args ...any) {
			r.watch = append(r.watch, problem{kind, fmt.Sprintf(format, args...)})
		}
		if _, err := examineSchedule(ctx, gh, now, "repos/"+bundle.Repository+"/actions/workflows/"+watchWorkflow, "watch", watchWorkflow, add); err != nil {
			add("unreadable", "%s の状態を読めません: %v", watchWorkflow, err)
		}
	}
	wait.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r, nil
}

func lockVersion(text string) (version, error) {
	var lock struct{ Version string }
	if err := json.Unmarshal([]byte(text), &lock); err != nil {
		return version{}, errors.New(lockPath + " を解析できません")
	}
	v, ok := parseVersion(lock.Version)
	if !ok {
		return version{}, errors.New(lockPath + " の版が X.Y.Z ではありません")
	}
	return v, nil
}

func examine(ctx context.Context, gh GH, o options, now time.Time, latest version, published []release, repo repository) consumer {
	c := consumer{name: repo.Name, version: "不明"}
	add := func(kind, format string, args ...any) {
		c.problems = append(c.problems, problem{kind, fmt.Sprintf(format, args...)})
	}
	if repo.Branch == nil || repo.Branch.Name == "" || repo.Lock == nil || repo.Manifest == nil {
		add("unreadable", ".standards はありますが、既定ブランチ、lock.json、repository.yml のどれかを読めません")
		return c
	}
	applied, err := lockVersion(repo.Lock.Text)
	if err != nil {
		add("unreadable", "%v", err)
		return c
	}
	c.version = applied.String()
	var manifest struct {
		AI struct {
			Targets []string `yaml:"targets"`
		} `yaml:"ai"`
		Update struct {
			AllowMajor bool `yaml:"allowMajor"`
		} `yaml:"update"`
	}
	if err := yaml.Unmarshal([]byte(repo.Manifest.Text), &manifest); err != nil || strings.TrimSpace(repo.Manifest.Text) == "" {
		add("unreadable", ".standards/repository.yml を解析できません")
		return c
	}
	c.adoptOnly = len(manifest.AI.Targets) == 0
	// Version Lag と同じく、許可していない major の版は更新先にしない。試験用の版は常に更新先にする。
	target, since := applied, time.Time{}
	// 0.4.52 以前は tag だけで Release がないので、同じ major の公開版の上限と比べて未公開の版を見分ける。
	newest := latest
	if o.assume != "" {
		target = latest
	}
	for _, p := range published {
		if o.assume == "" && p.version[0] == applied[0] {
			newest = p.version
		}
		if o.assume != "" || !applied.less(p.version) || (!manifest.Update.AllowMajor && p.version[0] != applied[0]) {
			continue
		}
		if target.less(p.version) {
			target = p.version
		}
		if since.IsZero() || p.published.Before(since) {
			since = p.published
		}
	}
	if target.less(latest) {
		c.notes = append(c.notes, fmt.Sprintf("最新 %s への major 更新は update.allowMajor で許可されていない", latest))
	}
	switch {
	case newest.less(applied):
		add("unknown-version", "公開済みの %s より新しい版が適用されています", newest)
	case applied.less(target):
		if o.watch && o.assume == "" && now.Sub(since) < watchGrace {
			c.notes = append(c.notes, "遅れは 7 日未満")
		} else {
			add("behind", "%s → %s に更新が必要", applied, target)
		}
	}
	if o.watch {
		return c
	}
	if c.adoptOnly {
		c.notes = append(c.notes, "Version Lag の検査なし（adopt 導入。版はこの点検だけが見る）")
	} else if repo.Lag == nil {
		add("lag-missing", "生成されるはずの %s がありません", lagWorkflow)
	} else if err := examineLag(ctx, gh, o, now, applied, repo.Name, repo.Branch.Name, add); err != nil {
		add("unreadable", "Version Lag の状態を読めません: %v", err)
	}
	if err := examinePulls(ctx, gh, o, now, repo.Name, add); err != nil {
		add("unreadable", "PR を読めません: %v", err)
	}
	return c
}

type addProblem func(kind, format string, args ...any)

// examineSchedule は、週 1 回の定期実行が有効で、実際に動いているかを調べる。
func examineSchedule(ctx context.Context, gh GH, now time.Time, workflow, kind, label string, add addProblem) (bool, error) {
	var w struct {
		State   string    `json:"state"`
		Created time.Time `json:"created_at"`
	}
	if err := get(ctx, gh, &w, workflow); err != nil {
		return false, err
	}
	if w.State != "active" {
		add(kind+"-disabled", "%s が無効です（%s）", label, w.State)
		return false, nil
	}
	var scheduled runs
	if err := get(ctx, gh, &scheduled, workflow+"/runs?event=schedule&per_page=1"); err != nil {
		return false, err
	}
	if scheduled.Runs == nil {
		return false, errors.New("定期実行の一覧がありません")
	}
	last := w.Created
	if len(scheduled.Runs) > 0 {
		last = scheduled.Runs[0].Created
	}
	if now.Sub(last) > lagStaleAfter {
		add(kind+"-stale", "%s の定期実行が %s から動いていません", label, last.UTC().Format("2006-01-02"))
	}
	return true, nil
}

type runs struct {
	Runs []struct {
		Conclusion string    `json:"conclusion"`
		Created    time.Time `json:"created_at"`
		URL        string    `json:"html_url"`
		SHA        string    `json:"head_sha"`
	} `json:"workflow_runs"`
}

func examineLag(ctx context.Context, gh GH, o options, now time.Time, applied version, name, branch string, add addProblem) error {
	base := "repos/" + o.owner + "/" + name
	workflow := base + "/actions/workflows/" + lagWorkflow
	active, err := examineSchedule(ctx, gh, now, workflow, "lag", "Version Lag", add)
	if err != nil || !active {
		return err
	}
	// 別のブランチで手動実行した結果は、既定ブランチの状態を表さない。
	var finished runs
	if err := get(ctx, gh, &finished, workflow+"/runs?status=completed&per_page=1&branch="+url.QueryEscape(branch)); err != nil {
		return err
	}
	if finished.Runs == nil {
		return errors.New("実行結果の一覧がありません")
	}
	if len(finished.Runs) == 0 || finished.Runs[0].Conclusion == "success" {
		return nil
	}
	failed := finished.Runs[0]
	// 更新する前の版で落ちた記録は次の定期実行まで残るので、今と同じ版での失敗だけを問題にする。
	var file struct {
		Content []byte `json:"content"`
	}
	if err := get(ctx, gh, &file, base+"/contents/"+lockPath+"?ref="+failed.SHA); err != nil {
		return err
	}
	then, err := lockVersion(string(file.Content))
	if err != nil {
		return err
	}
	if then == applied {
		add("lag-failed", "Version Lag の最後の結果が %s です: %s", failed.Conclusion, failed.URL)
	}
	return nil
}

const pullsQuery = `query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){
  pullRequests(states:OPEN,first:50,after:$after){pageInfo{hasNextPage endCursor}
    nodes{number url createdAt headRefName files(first:100){pageInfo{hasNextPage endCursor} nodes{path}}
      commits(last:1){nodes{commit{oid statusCheckRollup{state}}}}}}}}`

const filesQuery = `query($owner:String!,$name:String!,$number:Int!,$after:String){repository(owner:$owner,name:$name){
  pullRequest(number:$number){files(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{path}}}}}`

type files struct {
	PageInfo *pageInfo
	Nodes    []struct{ Path string }
}

type pull struct {
	Number    int
	URL       string
	CreatedAt time.Time
	Head      string `json:"headRefName"`
	Files     *files
	Commits   struct {
		Nodes []struct {
			Commit struct {
				OID    string
				Rollup nullable[struct{ State string }] `json:"statusCheckRollup"`
			}
		}
	}
}

func (p pull) touches(path string) bool {
	for _, f := range p.Files.Nodes {
		if f.Path == path {
			return true
		}
	}
	return false
}

func (p pull) failed() bool {
	rollup := p.Commits.Nodes[0].Commit.Rollup.value
	if rollup == nil {
		return false
	}
	state := rollup.State
	return state == "FAILURE" || state == "ERROR"
}

func examinePulls(ctx context.Context, gh GH, o options, now time.Time, name string, add addProblem) error {
	after := ""
	for {
		args := []string{"graphql", "-f", "query=" + pullsQuery, "-f", "owner=" + o.owner, "-f", "name=" + name}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		var page struct {
			Data struct {
				Repository *struct {
					PullRequests struct {
						PageInfo *pageInfo
						Nodes    []*pull
					}
				}
			}
			Errors []json.RawMessage
		}
		if err := get(ctx, gh, &page, args...); err != nil {
			return err
		}
		if len(page.Errors) > 0 || page.Data.Repository == nil {
			return errors.New("PR の一覧を読み切れませんでした")
		}
		pulls := page.Data.Repository.PullRequests
		if pulls.Nodes == nil {
			return errors.New("PR の一覧がありません")
		}
		for _, p := range pulls.Nodes {
			if p == nil || p.Head == "" || p.Files == nil || len(p.Commits.Nodes) == 0 || !p.Commits.Nodes[0].Commit.Rollup.present {
				return errors.New("内容を読めない PR があります")
			}
			if err := readFiles(ctx, gh, o.owner, name, p); err != nil {
				return err
			}
			if err := examinePull(ctx, gh, o, now, name, *p, add); err != nil {
				return err
			}
		}
		next, more, err := pulls.PageInfo.next(after)
		if err != nil || !more {
			return err
		}
		after = next
	}
}

// readFiles は、100 件を超える変更ファイルの続きを読み足す。
func readFiles(ctx context.Context, gh GH, owner, name string, p *pull) error {
	current, after := p.Files, ""
	for {
		if current.Nodes == nil {
			return errors.New("PR の変更ファイルの一覧がありません")
		}
		next, more, err := current.PageInfo.next(after)
		if err != nil || !more {
			return err
		}
		after = next
		var page struct {
			Data struct {
				Repository *struct {
					PullRequest *struct{ Files *files }
				}
			}
			Errors []json.RawMessage
		}
		if err := get(ctx, gh, &page, "graphql", "-f", "query="+filesQuery, "-f", "owner="+owner, "-f", "name="+name, "-F", fmt.Sprintf("number=%d", p.Number), "-f", "after="+after); err != nil {
			return err
		}
		if len(page.Errors) > 0 || page.Data.Repository == nil || page.Data.Repository.PullRequest == nil || page.Data.Repository.PullRequest.Files == nil {
			return errors.New("PR の変更ファイルを読み切れませんでした")
		}
		current = page.Data.Repository.PullRequest.Files
		p.Files.Nodes = append(p.Files.Nodes, current.Nodes...)
	}
}

func examinePull(ctx context.Context, gh GH, o options, now time.Time, name string, p pull, add addProblem) error {
	if !strings.HasPrefix(p.Head, "renovate/") {
		if !p.touches(lockPath) {
			return nil
		}
		if p.failed() {
			add("update-pr-failed", "更新 PR の CI が失敗しています: %s", p.URL)
		} else if now.Sub(p.CreatedAt) > stalledAfter {
			add("update-pr-stalled", "更新 PR が 24 時間以上開いたままです: %s", p.URL)
		}
		return nil
	}
	if !p.touches(canonicalPath) || !p.failed() {
		return nil
	}
	stale := !p.touches(statePath)
	if !stale {
		// 再生成済みでも、正本の検査で落ちていれば drift か lock の不一致が残っている。
		var err error
		if stale, err = canonicalCheckFailed(ctx, gh, o.owner, name, p.Commits.Nodes[0].Commit.OID); err != nil {
			return err
		}
	}
	if stale {
		add("renovate-canonical", "正本だけを上げた Renovate PR が落ちています。plan と apply が必要です: %s", p.URL)
	}
	return nil
}

func canonicalCheckFailed(ctx context.Context, gh GH, owner, name, sha string) (bool, error) {
	base := "repos/" + owner + "/" + name
	var checks struct {
		Total *int `json:"total_count"`
		Runs  []struct {
			ID         int64
			Status     string
			Conclusion string
			App        struct{ Slug string }
		} `json:"check_runs"`
	}
	if err := get(ctx, gh, &checks, base+"/commits/"+sha+"/check-runs?filter=latest&per_page=100"); err != nil {
		return false, err
	}
	if checks.Runs == nil || checks.Total == nil || *checks.Total != len(checks.Runs) {
		return false, errors.New("チェックの一覧を読み切れませんでした")
	}
	for _, c := range checks.Runs {
		if c.ID == 0 || c.App.Slug == "" || c.Status == "" || (c.Status == "completed" && c.Conclusion == "") {
			return false, errors.New("内容を読めないチェックがあります")
		}
		if c.App.Slug != "github-actions" || c.Conclusion != "failure" {
			continue
		}
		// GitHub Actions の check run の id は job の id と同じ。
		var job struct {
			Steps []struct{ Name, Conclusion string }
		}
		if err := get(ctx, gh, &job, fmt.Sprintf("%s/actions/jobs/%d", base, c.ID)); err != nil {
			return false, err
		}
		if job.Steps == nil {
			return false, errors.New("失敗したジョブの手順を読めません")
		}
		for _, s := range job.Steps {
			if s.Name == canonicalStep && s.Conclusion == "failure" {
				return true, nil
			}
		}
	}
	return false, nil
}

func (r *report) unhealthy() int {
	n := 0
	for _, c := range r.consumers {
		if len(c.problems) > 0 {
			n++
		}
	}
	return n
}

func (r *report) String() string {
	var b strings.Builder
	assumed := ""
	if r.assumed {
		assumed = "（--assume-latest による試験）"
	}
	fmt.Fprintf(&b, "dev-standards fleet-status: 最新 %s%s、利用先 %d 件のうち問題あり %d 件（調べたリポジトリ %d 件、未導入 %d 件）\n",
		r.latest, assumed, len(r.consumers), r.unhealthy(), r.scanned, r.scanned-len(r.consumers))
	for _, p := range r.watch {
		fmt.Fprintf(&b, "- dev-standards の控え [%s] %s\n", p.kind, p.detail)
	}
	for _, c := range r.consumers {
		status := "OK"
		if len(c.problems) > 0 {
			status = "問題あり"
		}
		fmt.Fprintf(&b, "- %s %s %s\n", c.name, c.version, status)
		for _, p := range c.problems {
			fmt.Fprintf(&b, "  - [%s] %s\n", p.kind, p.detail)
		}
		for _, n := range c.notes {
			fmt.Fprintf(&b, "  - 注記: %s\n", n)
		}
	}
	return b.String()
}
