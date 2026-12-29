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
最初に、利用先で実際に使っている Renovate 設定の場所を確認する。
既存の `renovate.json` または `renovate.json5` の `packageRules` の末尾に、次のルールを追加する。
既存のルールは保持し、後続のルールで除外を上書きしない。

`.github/renovate.json(5)` や `.renovaterc` などを使っている場合は、その既存ファイルに追記する。
この場合、ルートの設定だけを解析する `managed-files` は引き続き `warn` となるため、設定を手動で確認する。
ルートへ移す場合は、既存の設定全体を保持してからルールを追加し、旧ファイルとの扱いを同じ PR で整理する。
Renovate は最初に見つけた設定を使うため、保護ルールだけのルートファイルを新しく作って、
別の場所にある既存設定を隠さない。移行後は、従来の設定も適用されていることをログで確認する。

```json
{
  "packageRules": [
    {
      "matchFileNames": [
        "mise.toml",
        ".github/workflows/dev-standards.yml",
        ".github/workflows/dev-standards-version-lag.yml",
        ".github/workflows/dev-standards-dependabot-alerts.yml"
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

既存利用先で Dependabot 期限通知を追加する版へ更新するときは、既存の除外を保持する。
`matchFileNames` に `.github/workflows/dev-standards-dependabot-alerts.yml` を追加する。
dev-standards は利用先の Renovate 設定を自動で書き換えない。

正本の `.standards/mise.project.toml` を更新したら、同じ PR で `dev-standards plan` と `apply` を実行し、
生成物と状態を揃えてからレビューする。採用版の更新と、ロックに記録されるツールの更新には `plan --upgrade` を使う。
記録されるのは、`mise-project` では `[tools]` のすべて、ほかのプロファイルでは go とその言語の実行系（`python-uv` は uv も）になる。
記録されるツールを変えると、通常の `plan` は `lock does not match this CLI bundle` で止まる。
dev-standards は Renovate 設定を所有せず、書き換えない。

正本の保護ルールは、更新の種類を限定せず `automerge: false` とする。
`matchUpdateTypes` や `groupName` を同じルールに追加すると、この検査では確認できず `warn` になる。
既存の更新グループはそのまま保持し、例の保護ルールを別のルールとして末尾に追加する。

`check` の `managed-files` は設定をオフラインで読み、末尾の無条件・完全一致のルールだけを確認する。
設定値や解析エラーの内容は出力しない。構文不正、読み取り不能、複数の設定ファイル、
64 KiB を超える設定ファイルは `warn` とする。
glob・正規表現・条件付きルール・manager 固有のオブジェクト設定、例のパス以外のファイル指定などで
確認できない場合と、必要なルールがない場合も `warn` とする。
オブジェクト設定のうち `vulnerabilityAlerts` だけは、次の両方を満たせば判定を続ける。

- `enabled` と `automerge` が `false` か未指定である
- ほかのキーは `description`、`platformAutomerge`、`minimumReleaseAge`、`schedule`、`prCreation` だけにしている

脆弱性の更新ではこの値が `packageRules` より優先されるため、`enabled: true` は保護ルールを打ち消すものとして `warn` にする。
プリセットの取得・解決や Renovate 全体の設定検証は行わない。プリセットだけで保護する場合も `warn` が残る。
ルートの両設定ファイルがない場合、`.github/renovate.json(5)`、`.renovaterc`、
`.renovaterc.json(5)`、`package.json` の Renovate 設定は手動確認の `warn` とする。
それらもない場合は、ホスト側の設定や Renovate の有効性を確認できないため `warn` とする。
自動化をまだ導入していなくても、将来生成する共通 CI を含む例と同じパスを保護する。
この検査によって必須チェックの終了コードは変わらない。

`pass` はローカルの保護ルールがあるという意味に限る。ホスト側の force、プリセット、
脆弱性アラートなどによる実効設定の上書きは、Renovate の設定とログで別途確認する。
継承したプリセットの `vulnerabilityAlerts` に `automerge: true` があると、脆弱性の更新では正本の `automerge: false` が効かない。
プリセットから外すか、利用先の設定で `vulnerabilityAlerts.automerge` を `false` にする。
正本が mise マネージャーで検出されることも Dependency Dashboard や抽出ログで確認する。
検出されない場合は mise の `managerFilePatterns` に
`/^[.]standards/mise[.]project[.]toml$/` を追加し、更新 PR が正本を対象にすることを確認する。

`matchFileNames` は依存のファイルだけでなく lockfile にも一致し、重複スラッシュなども
matcher の処理で同一視されうる。この検査はその照合を再実装せず、例の保護対象パスの
完全に一致する表記以外を未対応として扱う。保護ルールの後ろに `mise.lock` など別のファイルの
指定や別表記があれば、干渉しないと断定せず `warn` に戻す。必要な保護ルールを末尾に置く。
安全な除外でも、同じルール内に対象外のファイル名を混ぜると未対応になる。
別ファイルのルールは分けて先に置き、例のパスの保護ルールを末尾に追加する。
大文字小文字の違いや Unicode の別表記も推測せず、例と同じ表記だけを確認する。
