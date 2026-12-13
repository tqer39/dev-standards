# 版を固定して使われるリポジトリは main に直接コミットし、mise run release で公開する

<!-- cspell:words tqer ldflags -->

GitHub Action や CLI のように、利用先が tag や Release の版を固定して使うリポジトリの流れを決める。
`.standards/repository.yml` に `release` を設定したリポジトリにだけ適用する。
設定していないリポジトリは、これまでどおり PR で変更する。

## 決まり

1. 変更は PR を作らず `main` に直接コミットする。
2. push の前に、手元の変更（`origin/main..HEAD`）を敵対的レビュー（Codex など）に通す。
   止める指摘がなくなってから push する。
3. push の後に、`main` の CI（`release.ciWorkflow` の `release.ciJob`）が通ることを確かめる。
   通らなければ直すコミットを足し、2 からやり直す。
4. 公開は `mise run release -- vX.Y.Z` で行う。先に `--dry-run` で確かめる。

tag の付け替え・削除と force push はしない。Renovate の PR と、利用先の更新の PR は PR で扱う。

## 公開の手順

`mise run release` は `.standards/release/release.sh` を実行する。tag を作る前に、次をすべて確かめる。

- 版が `vX.Y.Z` の形式で、origin の最新の tag より新しいこと
- `main` ブランチにいて、作業ツリーに未コミットの変更がなく、HEAD が `origin/main` と一致すること
- `release.versionCommand` を設定したときは、対象のコミットに埋め込まれた版が一致すること
- 対象のコミットに対する `release.ciWorkflow` の push の実行で、`release.ciJob` が `success` であること

確かめたコミットに軽量 tag を push し、Release を作り、公開後に確かめる。
途中で止まったら同じコマンドを再実行すると、push 済みの tag から続きを進める。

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

このとき、ワークフローは tag を作らず、起動した tag を使う。Release がすでにあれば作らない。

Go のモジュールは、`verifyCommand` に `bash .standards/release/release-verify-go.sh "$1" cmd/<name>` を書く。
proxy.golang.org への反映と、`go run <module>/cmd/<name>@vX.Y.Z version` が版を出力することを確かめる。
版を ldflags で埋め込むなど `go run` では版が出ないときは、パッケージを省いて proxy だけを確かめる。

## 配布と検証の範囲

`release` を設定すると、`plan` と `apply` が `.standards/release/` の手順と `release` タスクを生成する。
`release` タスクを `.standards/tasks.project.toml` や `.standards/mise.project.toml` に定義していると止まる。
`check` と `verify` は流れの遵守を検査せず、判断を `review_required` として報告する。
