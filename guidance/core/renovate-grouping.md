# Renovate の更新を同じカテゴリでまとめる

<!-- cspell:words renovaterc -->

Renovate の PR ごとに CI が実行されるので、同じカテゴリの依存はなるべく１つの PR にまとめる。
GitHub Actions、テストツール、lint と format のツール、同じ製品のパッケージと型定義などを単位にする。

```json
{
  "packageRules": [
    {
      "groupName": "GitHub Actions",
      "matchManagers": ["github-actions"],
      "matchUpdateTypes": ["minor", "patch"]
    }
  ]
}
```

まとめるのは minor と patch にし、影響の大きい major は別の PR に分ける。
無関係な依存まで１つにまとめない。１件の失敗で PR 全体が止まり、原因の切り分けも難しくなる。
脆弱性の修正は、まとめる対象の更新を待たずに適用する。

複数のリポジトリに共通するまとめ方は共有の Renovate 設定に置き、固有の依存だけを各リポジトリの設定に書く。
`check` はこの内容を判定せず、`review_required` と報告する。

## Dev Standards の生成物を更新対象から外す

`mise.toml` と共通 CI は生成物なので、Renovate から直接更新すると `.standards/state.json` と食い違う。
利用先の `renovate.json` または `renovate.json5` の `packageRules` の末尾に、次のルールを追加する。
既存のルールは保持し、後続のルールで除外を上書きしない。

```json
{
  "packageRules": [
    {
      "matchFileNames": [
        "mise.toml",
        ".github/workflows/dev-standards.yml",
        ".github/workflows/dev-standards-version-lag.yml"
      ],
      "enabled": false
    },
    {
      "matchFileNames": [".standards/mise.project.toml"],
      "automerge": false
    }
  ]
}
```

正本の `.standards/mise.project.toml` を更新したら、同じ PR で `dev-standards plan` と `apply` を実行し、
生成物と状態を揃えてからレビューする。採用版の更新には `plan --upgrade` を使う。
dev-standards は Renovate 設定を所有せず、書き換えない。

`check` の `managed-files` は設定をオフラインで読み、末尾の無条件・完全一致のルールだけを確認する。
設定値や解析エラーの内容は出力しない。構文不正、読み取り不能、複数の設定ファイル、
64 KiB を超える設定ファイル、
glob・正規表現・条件付きルール・manager 固有のオブジェクト設定などで確認できない場合と、必要なルールがない場合は `warn` とする。
プリセットの取得・解決や Renovate 全体の設定検証は行わない。プリセットだけで保護する場合も `warn` が残る。
ルートの両設定ファイルがない場合、`.github/renovate.json(5)`、`.renovaterc`、
`.renovaterc.json(5)`、`package.json` の Renovate 設定は手動確認の `warn` とする。
それらもない場合は、ホスト側の設定や Renovate の有効性を確認できないため `warn` とする。
自動化をまだ導入していなくても、将来生成する共通 CI を含む同じ 3 パスを保護する。
この検査によって必須チェックの終了コードは変わらない。

`pass` はローカルの保護ルールがあるという意味に限る。ホスト側の force、プリセット、
脆弱性アラートなどによる実効設定の上書きは、Renovate の設定とログで別途確認する。
正本が mise マネージャーで検出されることも Dependency Dashboard や抽出ログで確認する。
検出されない場合は mise の `managerFilePatterns` に
`/^[.]standards/mise[.]project[.]toml$/` を追加し、更新 PR が正本を対象にすることを確認する。
