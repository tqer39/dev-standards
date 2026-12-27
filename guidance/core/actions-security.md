# GitHub Actions のサプライチェーン攻撃対策を導入する

GitHub Actions を使うリポジトリでは、すべてのワークフローに次の対策を導入する。
依存するアクションや PR の内容が改ざんされても、リポジトリの権限と secret に被害が及ばないようにする。
対策は、`zizmor` の判定項目と、人が確認する項目に分かれる。

<!-- cspell:words artipacked zizmor betterleaks betterleaksignore -->
<!-- cspell:words zizmorcore -->

## zizmor が判定する項目

括弧内は、対応する zizmor の監査名を示す。

- 外部のアクションは `uses:` でコミット SHA の全桁に固定する（`unpinned-uses`）。
  タグとブランチは付け替えられるため、固定には使わない。
- ワークフローの `permissions` は `contents: read` などの最小権限にし、書き込み権限はジョブ単位で与える（`excessive-permissions`）。
- `actions/checkout` には `persist-credentials: false` を指定する（`artipacked`）。
- `pull_request_target` と `workflow_run` で、PR のコードを checkout して実行しない（`dangerous-triggers`）。
- `github.event` などの外部入力は `run:` に `${{ }}` で埋め込まず、`env:` を経由して渡す（`template-injection`）。
- secret を使うジョブとリリース用のジョブでは、PR からも書き込めるキャッシュを復元しない（`cache-poisoning`）。

自律保守を導入した利用先では、共通 CI（`dev-standards.yml`）に `supply-chain` ジョブを生成する。
このジョブは、版を固定した zizmor を `--offline --strict-collection --min-severity medium` で実行する。
必須チェックのジョブ（`workflow-result` または `standards-check`）はこのジョブの成功を待ち、失敗すると必須チェックも失敗する。

このジョブは `.github/workflows` 全体を検査し、medium 以上の指摘を警告として報告する。
既存の指摘が残る利用先でも採用版を更新できるよう、全体の指摘だけでは必須チェックを失敗にしない。
ツールの起動・検査エラーは失敗にする。
`--strict-collection` により、構文やスキーマの不正で解析できない入力も失敗にする。
更新前に利用先のワークフローを同じコマンドで検査し、解析エラーを直す。
解析できたワークフローの medium 以上の指摘だけは、全体監査では引き続き警告にする。
生成する `dev-standards.yml`、`dev-standards-version-lag.yml` と `dev-standards-dependabot-alerts.yml` は別に検査し、従来どおり指摘でも失敗にする。

両方の監査は zizmor と起動コマンドの標準出力・標準エラーを破棄し、結果の固定文だけを表示する。
生の診断はソースの行を含み、同じ行にある別の値も公開ログに再掲しうる。
ファイル名や診断のメタデータにも値が入り得るため、それらも転記しない。
全体監査の指摘は固定の warning、起動・監査エラーは固定文と非ゼロ終了で通知する。
生成物３本は指摘でも非ゼロ終了を維持する。詳細は信頼できるローカル環境の非公開端末で確認し、
出力を CI・Issue・PR・artifact に貼らない。後続の secret 検査はすでに出たログを消せない。
利用先が独自の CI やタスクで監査する場合も、標準出力・標準エラーを破棄し、固定文と終了コードで通知する。
ツール取得の失敗も同じ扱いにするため、公開ログだけでは取得・設定・監査のどこが原因かは分からない。
ランナー固有の障害はローカルで再現できない場合もある。

信頼した作業ツリーの非公開端末で、CI と同じ固定版・対象を確認するには次を実行する。
この出力には値が含まれ得るため、公開先へ転記しない。

生成物３本の必須監査:

```sh
mise exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium .github/workflows/dev-standards.yml .github/workflows/dev-standards-version-lag.yml .github/workflows/dev-standards-dependabot-alerts.yml
```

全ワークフローの監査:

```sh
mise exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium .github/workflows
```

dev-standards 自身や、複合アクションも含む `.github` 全体の必須監査:

```sh
mise exec aqua:zizmorcore/zizmor@1.32.0 -- zizmor --offline --strict-collection --min-severity medium .github
```

既存の独自監査では、必須の失敗判定を維持したまま、生の診断を破棄して固定通知に切り替える。
この移行は利用先の CI の正本で行い、`check` の成功だけで出力保護が済んだと判断しない。

## actionlint 1.7.12 との互換性

dev-standards 本体と生成 CI は actionlint を実行しない。
利用先で別に実行する actionlint 1.7.12 は、GitHub が対応する `vulnerability-alerts: read` を未認識として失敗する。
対応版への更新を確認するか、既存の `.github/actionlint.yaml` または `.github/actionlint.yml` に、
次のファイルと診断だけに限定した互換性設定を追加する。既存の設定を保持し、同名のファイルを新規生成して上書きしない。

```yaml
paths:
  .github/workflows/dev-standards-dependabot-alerts.yml:
    ignore:
      - '^unknown permission scope "vulnerability-alerts"\.'
```

`paths` がすでにあればその中へ追加し、同じ対象パスがすでにあれば既存の `ignore` に追記する。
permissions 全体や全ワークフローを除外せず、別の権限の誤記・別ファイルの診断は失敗のまま維持する。
この設定は権限を増やさない。`vulnerability-alerts: read` の固定、生成物の再生成照合と zizmor の必須監査も維持する。
利用先の CI とローカルで同じ設定を読み、対応版で診断が消えたらこの互換性設定を外す。
dev-standards は利用先が所有する actionlint 設定を自動変更しない。採用版の更新前に利用先で整える。

設定形式は [actionlint 1.7.12 の公式文書](https://github.com/rhysd/actionlint/blob/v1.7.12/docs/config.md)を参照する。

## 検査ツールのキャッシュ

検査ツールの配置先とキャッシュキーはプロジェクトのツールから分離する。
キーには OS、CPU、mise、zizmor、betterleaks の版を含め、前方一致の復元は使わない。
Actions が部分一致で復元したキャッシュは、ツールを起動する前に破棄する。
キャッシュの保存は検査に成功した既定ブランチへの push だけとし、PR は復元だけを行う。
タグでは復元しない。リリースや secret を扱うジョブで、このキャッシュを共有しない。
`ci.nodePreflight` を設定した利用先では、キャッシュを禁止する既存の安全性検査を維持するため、
検査ツールのキャッシュを生成しない。

## 人が確認する項目

zizmor の成功だけでは判断できないので、ワークフローを追加・変更するときに差分と照合する。

- 固定した SHA の行末に版をコメントで残し、SHA がその版のコミットであること。
- 書き込み権限を与えたジョブと、`persist-credentials: false` を外したジョブが、その権限と認証情報を実際に必要とすること。
- クラウドへの認証に、長期のアクセスキーではなく OIDC を使うこと。
- 依存の更新に Renovate の `minimumReleaseAge` で待機期間を設け、公開直後の版を取り込まないこと。
  脆弱性の修正は待機の対象から外す。
- zizmor の指摘を `.github/zizmor.yml` や `# zizmor: ignore[...]` で除外する場合は、除外する理由。
- 利用先が書いたワークフローも、「zizmor が判定する項目」を満たすこと。
  全体検査の警告が出たら非公開のローカル端末で詳細を確認し、指摘を修正するか、残す根拠をレビューする。
  全体検査が必須になるまでは、警告の有無にかかわらず全差分を人が照合する。

## 全ワークフローの検査を必須にする条件

利用先は、次の条件を満たしてから、自分の CI で `.github` 全体を検査する。
共通 CI は生成物なので、直接編集して対象を広げない。

- `zizmor --offline --strict-collection --min-severity medium .github` の指摘が 0 件になっている。
  意図して残す指摘は、理由とともに除外を設定してある。
- zizmor の版を `mise.toml` などで固定し、Renovate の待機期間を経て更新する。

共通 CI の全体検査を必須の失敗判定へ変えるのは、共通 CI を持つすべての利用先で 1 つ目の条件を確認した後にする。
すでに全体検査を必須にしている利用先は、そのジョブを維持する。共通 CI の警告検査で置き換えると検査が弱まる。
共通 CI を持たない利用先には `supply-chain` ジョブが届かないので、同じ検査を自分の CI で実行する。

## secret の検査

`supply-chain` ジョブは、版を固定した betterleaks で作業ツリーの secret も検査する。
過去の誤検知を拾わないよう、全履歴は対象にしない。

ジョブは、成功・失敗の固定文だけを表示し、betterleaks とツール起動の標準出力・標準エラーを破棄する。
検出結果のテンプレートでファイル名やルール ID だけに絞っても、それ自体に秘密情報が含まれうる。
不正な正規表現の診断も値を含むため、`--redact` だけには頼らない。
失敗時は検出と設定・起動エラーをログから区別できないが、非ゼロ終了は維持する。
詳細は信頼できるローカル環境の非公開端末で調べ、出力を CI・Issue・PR・artifact に貼らない。
利用先が自分の CI やタスクで実行する場合も同じ扱いにし、`--verbose` を付けない。
公開ログの秘匿はこの検査コマンドの出力に限る。別のタスク・シェルの追跡出力・利用先が改変した
ワークフローやツールからの漏出までは防げない。実際の secret を公開リポジトリに置かない。

非公開端末で詳細を調べるときは、信頼した作業ツリーに対して
次のコマンドを実行する。保存先は先に権限を制限して作り、`umask 077` を設定する。

```sh
mise exec aqua:betterleaks/betterleaks@1.10.1 -- betterleaks dir --no-banner --redact \
  --unsafe-auto-load-config --report-format json --report-path /非公開の保存先/report.json .
```

JSON にはファイル名、ルール ID、行の内容が含まれうる。診断も秘密として扱い、調査後に報告ファイルを削除する。

- 実際の secret を検出した場合は、除外せず、先に失効と差し替えを行う。
- 文書の例やテストの固定値などの誤検知は、リポジトリのルートの `.betterleaks.toml` か、
  該当行の `betterleaks:allow` コメントで除外する。`.betterleaks.toml` があれば、ジョブはそれを読み込む。
- `.betterleaks.toml` には、`[extend]` の `useDefault = true` を必ず書く。
  これがない設定は既定のルールを置き換えるので、除外だけを書くと何も検出しなくなる。
- 共通 CI は既存の除外を維持するため `--unsafe-auto-load-config` を使う。
  `.betterleaks.toml` がなければ `.gitleaks.toml` も読みうる。
  PR 自身が検出ルールを置き換えたり検出を除外したりできるので、CI の成功だけでマージしない。
- 設定ファイル、`extend` で参照するファイル、`.betterleaksignore`、`.gitleaksignore`、`betterleaks:allow` と
  `gitleaks:allow` コメント、検査ワークフローの変更は、必ず差分レビューの対象にする。
  除外対象が実際の secret でないこと、`useDefault = true`、除外の範囲、追加ルールを確認する。
  設定変更と secret の追加を同じ PR に入れて検出を回避する変更を受け入れない。
  betterleaks 1.10.1 は `.betterleaksignore` を優先し、なければ `.gitleaksignore` を読む。
  fingerprint の追加・変更・削除もレビューし、片方のファイルだけを保護しない。
- 次の CODEOWNERS の例を利用先の `.github/CODEOWNERS` に既存設定を保持して追加する。
  `@security-team` は実際のレビュー担当へ置き換え、ブランチ保護で code owner のレビューを必須にする。
  行内除外は任意のファイルに書けるため、この例だけで全件を機械的に保護できるわけではない。
  全差分で除外コメントも確認する。設定の所有者だけを自動判定する仕組みは今回追加しない。
- [PROCESS-MAIN-DIRECT-RELEASE](main-direct-release.md) に従い `main` に直接コミットするリポジトリでは、
  code owner のレビューを必須にしない。push 前の敵対的レビューと push 後の CI の確認で代える。
  敵対的レビューでは、上に挙げた設定・除外コメント・検査ワークフローの変更を必ず対象に含め、同じ観点で確認する。
  Renovate などの PR で変えるときは、その PR の差分レビューで確認する。

```text
/.betterleaks.toml @security-team
/.gitleaks.toml @security-team
/.betterleaksignore @security-team
/.gitleaksignore @security-team
/.github/CODEOWNERS @security-team
```

参照先の設定も CODEOWNERS に追加する。生成 CI の変更は既存のレビュー手順で確認し、
設定変更のない通常の版更新に、新しい code owner 承認ゲートを追加しない。
mise の環境変数や設定ファイルの指定によっても検査を変えられるため、
`mise.toml`、`.standards/mise.project.toml`、`.standards/state.json` も差分レビューで照合する。
base の設定だけを使う方式では、同じ PR で必要になる
正当な除外が効かず、既存利用先の更新を止めるため、今回はレビューを必須にする方式を採る。
これは設定変更を技術的に拒否する仕組みではなく、ブランチ保護とレビューの運用が必要となる。
`main` に直接コミットするリポジトリでは、敵対的レビューと CI の確認の運用が必要となる。

`.betterleaks.toml` で文書の例を除外する場合は、次のように書く。

```toml
[extend]
useDefault = true

[[allowlists]]
description = "文書に載せた例示用の値"
paths = ['''^docs/example\.md$''']
```

## check の扱い

`check` はこの一覧を判定せず、`review_required` と報告する。
`supply-chain` ジョブの成功は生成ワークフローの必須検査と作業ツリーの secret についての判定であり、
利用先のワークフロー全体がこのルールに適合することを示さない。
