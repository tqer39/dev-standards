# Dependabot アラートを期限内に消化する

<!-- cspell:words dependabot -->

Dependabot アラートを open のまま残さない。
アラートごとに、期限までに依存を更新するか、削除するか、理由を書いて dismiss する。
この文書では、アラートが open でなくなることを「消化」と呼ぶ。

## 対象

- Dependabot アラートを有効にしたリポジトリを対象とする。
- dev-standards の利用先は、Dependabot アラートを有効にする。無効のままでは、脆弱性があっても何も届かない。
- もう使っていないリポジトリは、アラートを残したままにせずアーカイブする。
  Dependabot はアーカイブ済みのリポジトリを検査しないので、アーカイブしたリポジトリは対象外とする。

有効かどうかは次のコマンドで確かめる。このエンドポイントは Administration の read 権限が必要。
その権限があり対象リポジトリへアクセスできることを先に確認する。
その条件で有効なら 204、無効なら 404 が返る。権限不足や対象へのアクセス不可でも 404 になり得るため、
404 だけで無効とは判断しない。`vulnerability-alerts: read` だけのワークフローではこの確認 API を使わない。

```sh
gh api -i repos/{owner}/{repo}/vulnerability-alerts
```

有効にするには、リポジトリの管理者が次を実行する。

```sh
gh api -X PUT repos/{owner}/{repo}/vulnerability-alerts
```

## 期限

| 重大度 | 期限 |
| --- | --- |
| critical、high | 起点の日から 7 日以内 |
| medium、low | 起点の日から 30 日以内 |

- 起点の日は、検知の日（アラートの `created_at`）とする。
- 修正版が検知より後に公開されたアラートは、修正版がレジストリに公開された日を起点とする。
  公開が遅れた修正版にも、待機期間を待ってから取り込む日数を残す。
  修正版が出るまでの間は、検知の日からの期限で、削除か dismiss を判断する。
- ここでいう修正版は、アラートの `security_vulnerability.first_patched_version` の版とする。
  脆弱性を直した最初の版にあたる。取り込む予定の版や、最新の版ではない。
- リリースの系統ごとに修正版があるアドバイザリでは、アラートのこの欄は、いま使っている版を含む範囲の修正版を指す。
  別の系統の修正版に上げる場合も、起点はこの欄の版の公開日とする。
- 起点にした公開日は、同じ脆弱性を直す後の版が公開されても変えない。取り込む版を選び直しても変えない。
  アドバイザリが訂正されてこの欄の版が変わった場合だけ、その版の公開日で決め直す。
- dismiss したアラートを open に戻した場合は、戻した日を起点とする。
- 重大度は、アラートの `security_advisory.severity` とする。
- 依存の用途（`runtime` と `development`）で期限を変えない。
- このルールを導入した時点ですでに open のアラートは、導入した日を起点とする。
- 起点の候補が複数あるアラートは、いちばん遅い日を起点とする。

## 消化のしかた

上から順に試す。

1. 依存を修正版に更新する。Renovate か Dependabot の更新 PR を通す。lockfile だけの更新も含む。
2. 使っていない依存なら削除する。
3. 修正版がない場合か、影響しないと確かめた場合だけ、理由を書いて dismiss する。

- 既定ブランチの manifest と lockfile から脆弱な版がなくなると、GitHub がアラートを `fixed` にする。
  更新や削除で直したアラートを、手で閉じない。
- 間接の依存では、更新 PR の自動作成に対応していない場合がある。
  そのときは、パッケージマネージャーで lockfile の該当の依存を修正版に更新する。
- 修正版が major 更新になり、期限内に上げられないことがある。
  そのときは Issue に理由と予定を残し、アラートは open のままにする。dismiss で期限に合わせない。

## dismiss の条件

- dismiss には、理由（`dismissed_reason`）と、確かめた内容（`dismissed_comment`、280 字まで）の両方を書く。
- 使える理由は次の 3 つとする。
  - `not_used`: 脆弱なコードを使っていない。
  - `inaccurate`: アラートが誤っている。
  - `tolerable_risk`: 修正版がなく、影響を確かめたうえで受け入れる。
- `fix_started` と `no_bandwidth` は使わない。「あとで直す」ための dismiss になる。
- 修正版がないことを理由に dismiss したアラートは、修正版が出たら更新する。

```sh
gh api -X PATCH repos/{owner}/{repo}/dependabot/alerts/{number} \
  -f state=dismissed -f dismissed_reason=not_used \
  -f dismissed_comment="確かめた内容"
```

## 確認のしかた

open のアラートは次のコマンドで一覧にする。番号、重大度、検知の日、パッケージ、用途、修正版の順に表示する。

```sh
gh api --paginate "repos/{owner}/{repo}/dependabot/alerts?state=open&per_page=100" \
  --jq '.[] | [.number, .security_advisory.severity, .created_at[0:10],
    .dependency.package.name, .dependency.scope,
    (.security_vulnerability.first_patched_version.identifier // "-")] | @tsv'
```

dismiss したアラートは、修正版が出ても open に戻らず、この一覧に出ない。
修正版がないことを理由に dismiss したアラートは、次のコマンドで別に確かめる。
修正版の欄が `-` でなくなったアラートは、open に戻して消化する。

```sh
gh api --paginate "repos/{owner}/{repo}/dependabot/alerts?state=dismissed&per_page=100" \
  --jq '.[] | select(.dismissed_reason == "tolerable_risk")
    | [.number, .dependency.package.name,
      (.security_vulnerability.first_patched_version.identifier // "-")] | @tsv'
```

依存を変える作業の開始時と、定期の保守で確認する。期限を過ぎたアラートがあれば、ほかの依存の更新より先に消化する。

## Renovate との関係

共有の Renovate 設定は、脆弱性の修正 PR を次のように扱う。

- `vulnerabilityAlerts` は、GitHub の Dependabot アラートを読んで修正 PR を作る。
  依存グラフと Dependabot アラートが有効で、Renovate のアプリにアラートの読み取り権限があるときだけ働く。
  アラートを無効にしたリポジトリでは、この修正 PR も作られない。
- 修正 PR には Renovate の 14 日の待機（`minimumReleaseAge`）をかけず、スケジュールも待たない。
  `security` のラベルを付け、自動マージの対象にする。
- `osvVulnerabilityAlerts` は、GitHub のアラートとは別に OSV のデータベースを見て修正 PR を作る。
  対象は直接の依存に限る（uv のプロジェクトを除く）。
- Renovate を使うリポジトリでは、更新 PR は Renovate に任せる。
  Dependabot security updates も有効にすると、同じ修正の PR が 2 つ作られる。

修正 PR の CI が失敗したままだと、自動マージされずアラートが残る。失敗した修正 PR は期限内に直す。

## 待機期間との関係

`CORE-DEPENDENCY-INTAKE` は、公開直後の版を取り込まない待機期間を、パッケージマネージャーの設定に書くことを求める。
Renovate の待機は脆弱性の修正 PR にかからないが、パッケージマネージャーの待機（目安は 7 日）はそのまま効く。
修正版の公開から待機期間が過ぎるまで、修正 PR の lockfile の生成は失敗する。
uv の `exclude-newer` が絶対日時の場合は、待機期間が過ぎても日時を進める必要がある。
例外を使わない更新でも、`CORE-DEPENDENCY-INTAKE` の手順で配布物の公開時刻と待機期間を確かめ、
日時の更新、`uv lock`、lockfile 全体の差分と修正版の確認をする。

- medium と low は、待機期間が期限に収まる場合は例外を入れず、待機期間が過ぎてから取り込む。
  待機期間が 30 日を超える設定も、期限を延ばす理由にはしない。
- 重大度によらず、待機期間が過ぎるのを待つと期限を越える場合だけ、該当パッケージに例外を入れる。
  medium と low の 30 日を超える待機期間にも適用する。
- 例外にできるのは、アドバイザリのどの脆弱な範囲にも含まれない版とする。
  `first_patched_version` の版に限らず、同じ脆弱性を直した後の版や、別の系統の修正版も含む。
  例外を入れる前に、取り込む版がこの条件を満たし、公式のリポジトリから公開された版であることを確かめる。
- 取り込む版に後の版を選んでも、期限の起点は変わらない。
- 例外は該当のパッケージだけにする。待機期間そのものを短くしたり、無効にしたりしない。
  install スクリプトの抑止も外さない。
- 例外は、例外にしたパッケージの lockfile にある版がすべて待機期間を過ぎてから外す。
  修正版を取り込んだ直後には外さない。
  pnpm は lockfile を読み込むときにも待機期間を検証するので、それより前に外すと導入が失敗する。
- uv は、例外を外したあとに `uv lock` を実行して `uv.lock` を更新する。
  `exclude-newer` が絶対日時なら、待つだけではその後の修正版は許可されない。
  例外を外す前に、`CORE-DEPENDENCY-INTAKE` の手順で日時を進め、例外を外して再 lock したあとも修正版が残ることを確かめる。

脆弱性の修正のために例外を入れてよい条件は、このルールで決める。
`CORE-DEPENDENCY-INTAKE` は「急ぐ場合」に除外できると書いているが、Dependabot アラートの消化では、上の条件を満たす場合だけを急ぐ場合とする。
`CORE-DEPENDENCY-INTAKE` に従うのは、例外の設定名、lockfile の更新、例外を外す手順の 3 つとする。
この 3 つの書き方がこのルールと食い違う場合は、`CORE-DEPENDENCY-INTAKE` を正とする。

## 配布と検証の範囲

共通指示の配布を有効にした利用先では、このルールを `.standards/rules.md` に配布する。
既存利用先には、採用版の更新計画を確認・適用してから届く。
アラートの有効化と個別の消化は、利用先で行う。

`check` と `verify` はアラートを判定せず、`review_required` と報告する。
`check` はリポジトリ内のファイルだけを読み、ネットワークと認証を使わない。
同じ入力なら、手元でも CI でも同じ結果になる。
アラートは GitHub の API でしか読めず、結果が時刻とともに変わるので、`check` には入れない。

GitHub Actions では、ワークフローの `permissions` に `vulnerability-alerts: read` を書くと、
`GITHUB_TOKEN` で Dependabot アラートを読める。`security-events` は code scanning のアラートの権限で、
Dependabot アラートは読めない。
自律保守を有効にした利用先には、独立した
`.github/workflows/dev-standards-dependabot-alerts.yml` を生成する。
毎日 00:43 UTC と手動実行で open のアラートを全ページ取得し、期限を過ぎたものがあればジョブを失敗させる。
GitHub の Actions 通知を使い、Issue は自動作成しない。期限切れがなければ何も出さず成功する。
アラートが無効、権限不足、通信失敗、期限の判定不能は成功にせず、確認が必要なことを固定文で知らせる。
読み取りの失敗だけでは無効と権限不足を断定せず、両方の確認を案内する。
アラート番号と期限だけを表示し、API 応答や例外の本文、URL、パッケージ名、認証情報は表示しない。
利用先の既存ファイルは所有権の衝突として保護する。共通指示だけの利用先には生成しない。
既存利用先では、採用版の更新時に Renovate の生成物保護へこのワークフローのパスも追加する。
設定の正本と例は [Renovate のルール](renovate-grouping.md)を参照する。
actionlint 1.7.12 を使う利用先では、新しい権限の未認識により独自の検査が失敗する。
採用版の更新前に [限定した互換性設定](actions-security.md#actionlint-1712-との互換性)を既存設定へ追加するか、対応版へ更新する。

Actions 自体を無効にした場合や、公開リポジトリで 60 日間活動がなく schedule が停止した場合は、この通知も動かない。
schedule の通知先は、cron を最後に変更したアカウントとなる。
採用時にそのアカウントの通知設定と受信者を確認し、ワークフローの停止も別に確認する。

期限判定は既定ブランチで行い、導入日はその first-parent の全履歴から
`CORE-DEPENDABOT-ALERTS` を `.standards/rules.md` へ最初に入れたコミットの日時を使う。
マージで導入した場合は、作業ブランチの日時ではなく取り込んだマージコミットの日時を使う。
再適用やワークフローの追加で導入日をリセットしない。
`ci.nodePreflight` を設定した利用先では、checkout の直後に起動ブランチを事前検査する。
その後、既定ブランチへ切り替え、固定した mise で Node.js だけを準備し、`npm ci --ignore-scripts` を実行する。
これは利用先の CI 安全性検査に合わせる処理で、期限判定の Python は npm の依存を使わない。
導入やブランチの切り替えに失敗した場合も、通知ジョブは失敗する。
事前検査を設定していない利用先には、この導入手順を追加しない。
再オープンは、REST API の「最後に状態が変わった日時」である `updated_at` を候補に含める。
修正版の公開日は `first_patched_version` の版だけを調べる。
npm は公式レジストリの `time`、PyPI はその版の配布物の最初の `upload_time_iso_8601` を使う。
Go、Maven、NuGet、Rust、RubyGems は deps.dev の `publishedAt`（レジストリが報告した公開日時）を使う。
検知日・導入日・再オープン日だけで期限内と分かる場合は、公開日を問い合わせず成功する。
それらの期限を過ぎていて公開日が取得できない版・エコシステムでは、検知日を代用せず
期限の判定不能として失敗させ、個別に確認する。未知の重大度や未来の起点も成功にしない。
修正版がない場合は検知日・導入日・再オープン日の候補で判定する。

この通知はルール違反の確定ではなく、期限を過ぎた open アラートの再確認を求める。
major 更新の延期を Issue に記録したアラートも、理由と予定を忘れないよう通知に含める。
Issue の存在だけで無期限に通知を抑止したり、自動で dismiss したりはしない。
`check` と `verify` の `review_required` は維持し、個別の消化・延期の妥当性は人が確認する。

## 一次情報

- [Dependabot アラートの REST API](https://docs.github.com/en/rest/dependabot/alerts)
- [Dependabot アラートについて](https://docs.github.com/en/code-security/concepts/supply-chain-security/about-dependabot-alerts)
- [ワークフローの `permissions`](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#permissions)
- [PyPI の JSON API](https://docs.pypi.org/api/json/)
- [deps.dev の公開日時](https://docs.deps.dev/api/v3/#getversion)
- [Renovate の `vulnerabilityAlerts`](https://docs.renovatebot.com/configuration-options/#vulnerabilityalerts)
- [Renovate の `osvVulnerabilityAlerts`](https://docs.renovatebot.com/configuration-options/#osvvulnerabilityalerts)
