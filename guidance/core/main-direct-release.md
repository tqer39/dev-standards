# 版を固定して使われるリポジトリは main に直接コミットし、mise run release で公開する

<!-- cspell:words tqer ldflags pipefail -->

GitHub Action や CLI のように、利用先が tag や Release の版を固定して使うリポジトリの流れを決める。
`.standards/repository.yml` に `release` を設定したリポジトリにだけ適用する。
設定していないリポジトリは、これまでどおり PR で変更する。

## 決まり

1. 変更は PR を作らず `main` に直接コミットする。
2. push の前に、手元の変更（`origin/main..HEAD`）を敵対的レビュー（Codex など）に通す。
   止める指摘がなくなってから push する。
   検査の設定や除外の変更（[CORE-ACTIONS-SECURITY](actions-security.md) の一覧）も、code owner のレビューの代わりにここで確認する。
3. push の後に、`main` の CI（`release.ciWorkflow` の `release.ciJob`）が通ることを確かめる。
   通らなければ直すコミットを足し、2 からやり直す。
4. 公開は `mise run release -- vX.Y.Z` で行う。先に `--dry-run` で確かめる。

版の tag（`vX.Y.Z`）の付け替え・削除と force push はしない。
大版の tag（`v2` など）を動かすのは、release ワークフローがその大版の最新の版へ動かすときだけにする。
Renovate の PR と、利用先の更新の PR は PR で扱う。

## 公開の手順

`mise run release` は `.standards/release/release.sh` を実行する。tag を作る前に、次をすべて確かめる。

- 版が `vX.Y.Z` の形式で、origin の最新の tag より新しいこと
- `main` ブランチにいて、作業ツリーに未コミットの変更がなく、HEAD が `origin/main` と一致すること
- `release.versionCommand` を設定したときは、対象のコミットに埋め込まれた版が一致すること
- 対象のコミットに対する `release.ciWorkflow` の push の実行で、`release.ciJob` が `success` であること

確かめたコミットに軽量 tag を push し、Release を作り、公開後に確かめる。
途中で止まったら同じコマンドを再実行すると、push 済みの tag から続きを進める。
Release が作成済みでも `verifyCommand` を実行し、失敗すれば `publishCommand` をもう一度呼んでから確かめ直す。
確認が通れば `publishCommand` は呼ばない。`publishCommand` がなければ、確認の失敗で止まる。

## 設定

| キー | 意味 | 省略時 |
| --- | --- | --- |
| `ciWorkflow`・`ciJob` | 成功を求める CI のワークフローのファイル名と集約ジョブ名 | 必須 |
| `versionCommand` | 対象のコミット（`$1`）に埋め込まれた版を `X.Y.Z` で出力するコマンド | 版の一致を確かめない |
| `publishCommand` | tag（`$1`）、前の tag（`$2`）、コミット（`$3`）を受けて Release を作るコマンド | `gh release create` で作る |
| `verifyCommand` | 公開後に tag（`$1`）を受けて利用先からの取得を確かめるコマンド | 確かめない |

既存の release ワークフローで公開するリポジトリは、`publishCommand` に次の形を書く。
ワークフローを tag の上で `workflow_dispatch` で起動し、起動した run の完了と結果を確かめる。
Release ができたことは `release.sh` が確かめる。

```yaml
publishCommand: bash .standards/release/release-dispatch.sh "$1" "$3" release.yml -f version="$1"
```

このとき、ワークフローは tag を作らず、起動した tag を使う。Release がすでにあれば作らずに、残りの手順へ進む。
再開ではワークフローをもう一度起動しうるので、asset の追加や大版の tag の付け替えも、やり直せる形にする。
`verifyCommand` でそれらの結果まで確かめる。確かめない手順の失敗は、再実行では直らない。

Go のモジュールは、`verifyCommand` に `bash .standards/release/release-verify-go.sh "$1" cmd/<name>` を書く。
proxy.golang.org への反映と、`go run <module>/cmd/<name>@vX.Y.Z version` が版を出力することを確かめる。
版を ldflags で埋め込むなど `go run` では版が出ないときは、パッケージを省いて proxy だけを確かめる。

## コマンドを書くときの注意

設定の値は、生成する `release` タスクの `env` に入る。

- mise は `env` の中の変数を、`mise run` の時点の環境で展開する。`${name:-既定値}` は定義がなければ既定値になるので使わない。
  `$name` と `${name}` は、定義がなければ残り、定義があればその値に置き換わる。
  コマンドの中の変数は、環境にありそうにない名前（`release_sha` など）にする。`$1` などの引数は展開されない。
- macOS 標準の Bash 3.2 は、`$name、` のように変数の直後の全角文字の一部を変数名に含める。変数は常に `${name}` と書く。
- `verifyCommand` は `gh api` などの失敗を見逃さないように書く。結果は変数に受け、空なら失敗にする。
  条件の中（`[ "$(gh api ...)" = ... ]` など）で呼ぶと、失敗が空の値になって見逃す。
  新しい大版の最初の公開のように、確かめる tag がまだないときも失敗にする。確認が失敗すると、`release.sh` が再実行の案内を出して止まる。

大版の tag（`v2` など）を確かめる例。その大版の最新の版を公開するときに使う。
古い版を再実行すると、大版の tag は新しい版を指したままなので、この確認は失敗する（公開をもう一度呼んでも直らない）。

```yaml
verifyCommand: >-
  set -euo pipefail; release_major="${1%%.*}"; release_sha="$(gh api "repos/${GH_REPO}/commits/$1" --jq .sha)"; release_major_sha="$(gh api "repos/${GH_REPO}/commits/${release_major}" --jq .sha)" || release_major_sha=""; [ -n "${release_sha}" ] && [ "${release_sha}" = "${release_major_sha}" ] || { echo "release: ${release_major} が $1（${release_sha}）を指していない（${release_major_sha}）" >&2; exit 1; }
```

## 配布と検証の範囲

`release` を設定すると、`plan` と `apply` が `.standards/release/` の手順と `release` タスクを生成する。
`release` タスクを `.standards/tasks.project.toml` や `.standards/mise.project.toml` に定義していると止まる。
`check` と `verify` は流れの遵守を検査せず、判断を `review_required` として報告する。
