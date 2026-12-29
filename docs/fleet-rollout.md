# 利用先への展開

公開した版を全利用先へ届ける流れと、その漏れを見つける仕組みを説明する。
定期保守（`maintain`）は使わない。

## 流れ

1. `mise run release -- vX.Y.Z` が公開を確かめた後、dev-standards 番（Orca のボット）の automation を起こす。
2. 番が `dev-standards fleet-status` で遅れている利用先を調べ、利用先ごとに更新 PR を作る。
3. PR は、開発レビュー番のレビューと CI の成功を確かめてからマージする。
4. 同じ automation が毎日 1 回 `fleet-status` を動かし、問題が 1 つでもあれば番を起こす。直るまで毎日起こす。

| 起きるきっかけ | 受け止めるもの |
| --- | --- |
| `mise run release` の最後 | 新しい版の公開 |
| 毎日の点検（Orca の precheck） | 起動の漏れ、更新の漏れ、PR の停滞、検査の停止、点検自体の失敗 |
| `fleet-watch.yml`（週 1 回の Actions） | Mac や Orca が止まり、毎日の点検が動かないとき |

`fleet-watch.yml` は番を起こせず、失敗の通知が GitHub からオーナーに届くだけである。
見えるのは Public の利用先だけなので、Mac や Orca が止まっている間、
Version Lag の検査を持たない Private の利用先の遅れは見つからない。

## 点検（fleet-status）

```sh
mise run build
bin/dev-standards fleet-status
```

読み取りだけを行う。`gh` のログイン（所有者本人、`repo` スコープ）を使い、台帳は使わない。
全リポジトリを読めると確かめられない認証では、点検の失敗として扱う。
archived 以外の全リポジトリから `.standards/` を持つものを毎回探すので、新しい利用先の登録は要らない。

| 種類 | 意味 | 対応 |
| --- | --- | --- |
| `behind` | 適用版が、更新できる最新の Release より古い | 更新 PR を作る |
| `update-pr-failed` | 更新 PR の CI が失敗している | 原因を直す |
| `update-pr-stalled` | 更新 PR が 24 時間以上開いたまま | レビューとマージを進める |
| `renovate-canonical` | 正本だけを上げた Renovate PR が落ちている | 同じブランチで `plan` と `apply` を行う。ロックに記録されるツールの更新は `plan --upgrade` を使う（「ツールだけの更新」の節） |
| `lag-missing`・`lag-disabled`・`lag-stale` | Version Lag の検査がない、無効、8 日以上動いていない | 再生成するか、Actions の画面で有効にする |
| `lag-failed` | 今の適用版で Version Lag が失敗した | 更新するか、原因を直して手動で再実行する |
| `watch-disabled`・`watch-stale` | 控えの `fleet-watch.yml` が動いていない | Actions の画面で有効にする |
| `unknown-version` | 同じ major の公開済みの最新より新しい版が適用されている | 適用版を確かめる |
| `unreadable` | 版、検査、PR のどれかを読めない | 認証と対象のファイルを確かめる |

`update.allowMajor` が `false` の利用先では、別の major の版を更新先にせず、注記だけを出す。
更新 PR は `.standards/lock.json` を変える Renovate 以外の PR、
Renovate の正本 PR は `.standards/mise.project.toml` を変える `renovate/` ブランチの PR として見分ける。

| 終了コード | 意味 |
| --- | --- |
| 10 | 全部よい |
| 1 | 問題がある |
| 2 | 点検に失敗した（認証、通信、時間切れなど） |

`go run` はプログラムの終了コードを 1 に変えるので、終了コードで判断するときは使わない。

## 利用先の更新

利用先のブランチで、更新先の版の CLI を使う。

```sh
dev-standards plan --upgrade --output .standards/plans/upgrade.json
dev-standards apply --plan .standards/plans/upgrade.json
```

`plan` は変更があると終了コード 1 を返す。

**`adopt` で導入した利用先（`ai.targets` が空）に `sync` と `onboard` を使わない。**
どちらも `ai.targets` に `codexcli` を足し、ワークフロー、hooks、AGENTS.md の共通の入口を生成して、導入の形を変えてしまう。

`.standards/mise.project.toml` の `[tools]` に dev-standards の CLI を固定している利用先では、
`plan --upgrade` がその固定版も更新先の版に上げる。README や CI など、ほかの場所に書いた版は手で直す。
タスクの中で CLI を固定している利用先（`go install` のコミット SHA など）の版は上がらないので、`.standards/lock.json` の版を読む形にする。

CLI を `mise.toml` に固定していない利用先では、`mise exec` ではなく
`mise run -t go:github.com/tqer39/dev-standards/cmd/dev-standards@<版> <タスク>` で動かす。
`mise exec` で指定した版は中の `mise run` に伝わらず、`No version is set for shim` で失敗する。

### ツールだけの更新

`.standards/mise.project.toml` の `[tools]` だけを変えたときに使う `plan` は、
変えたツールが `.standards/lock.json` に記録されるかで決まる。記録されるツールはプロファイルで違う。

| プロファイル | `lock.json` に記録されるツール | キー |
| --- | --- | --- |
| `go` | go | `goVersion` |
| `python-uv` | python、uv、go | `pythonVersion`、`uvVersion`、`goVersion` |
| `node-npm` | node、go | `nodeVersion`、`goVersion` |
| `mise-project` | `[tools]` のすべて | `projectToolsSha256`、`goVersion` |

- 記録されるツールを変えたときは `plan --upgrade` を使う。通常の `plan` は
  `lock does not match this CLI bundle` で止まる。
- 記録されないツールを変えたときは、通常の `plan` でよい。`lock.json` は変わらない。

たとえば `mise-project` の update-license-year では、shellcheck だけの更新でも `plan --upgrade` が要る。
`python-uv` の agent-telemetry では、lefthook や node の更新で `lock.json` は変わらない。

`plan --upgrade` は、使う CLI の版を適用版にする。ツールだけを更新するときは、適用中の版と同じ CLI を使う。

最初の 1 件（agent-telemetry）で問題がないことを確かめてから、残りを進める。

## Orca の automation

dev-standards 番に、毎日 1 回の automation を 1 つ作る。
Orca の precheck は、終了コード 0 なら番を起こし、0 以外と時間切れなら起こさない。
次の 1 行は、`fleet-status` が 10 を返したときだけ番を起こさず、道具の不在や時間切れを含むそれ以外では番を起こす。

<!-- fleet-precheck: scripts/fleet-test.sh がこのブロックを取り出して確かめる -->

```sh
export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"; /usr/bin/perl -e '$p = fork; defined $p or exit 2; if (!$p) { setpgrp; exec @ARGV; exit 127 } $SIG{ALRM} = sub { kill KILL => -$p; exit 2 }; alarm 90; waitpid $p, 0; exit($? == 2560 ? 10 : 2)' mise exec go@1.27.5 go:github.com/tqer39/dev-standards/cmd/dev-standards@0.4.57 -- dev-standards fleet-status; [ $? -eq 10 ] && exit 1; exit 0
```

- `--precheck-timeout` は 120 にする。この行は 90 秒で自分から打ち切り、番を起こす。
- CLI は公開した tag から mise が取得するので、手元の checkout の状態に左右されない。
- 版は固定のままでよい。最新の版は毎回 GitHub から読む。`fleet-status` 自体を直したときだけ上げる。
- 作った後に、`mise exec` 以降を手で 1 回動かし、CLI を先に取得しておく。
- 番も同じ `mise exec` のコマンドで現状を読み直す。

`mise run release` が起こす automation の id は、次のどちらかで渡す。環境変数が優先される。

```sh
export DEV_STANDARDS_ROLLOUT_AUTOMATION_ID=<id>
git config --global dev-standards.rolloutAutomationId <id>
```

設定がないときや起こせなかったときは、警告を出して公開は成功で終える。翌日の点検が番を起こす。
`orca automations run` は precheck を通らないので、公開のたびに必ず番が起きる。

## わざと遅れを作る試験

本番の利用先は古くしない。最新版を実在しない版とみなして確かめる。

```sh
bin/dev-standards fleet-status --assume-latest 0.4.999
gh workflow run fleet-watch.yml -R tqer39/dev-standards -f assume-latest=0.4.999
```

番が起きることは、precheck の `fleet-status` に同じ引数を足した試験用の automation を、時刻で動かして確かめる。
手動の実行（Run now と `orca automations run`）は precheck を飛ばすので、この試験には使えない。
