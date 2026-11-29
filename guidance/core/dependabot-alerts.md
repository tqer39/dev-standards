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

有効かどうかは次のコマンドで確かめる。有効なら 204、無効なら 404 が返る。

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
- 間接の依存には、更新 PR が作られないことがある。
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
日時の更新、`uv lock`、lockfile 全体の差分と修正版の確認を行う。

- medium と low は、待機期間の例外を入れない。
  期限は早くても修正版の公開から 30 日後で、待機期間より長いので、待機期間が過ぎてから取り込む。
- critical と high は、待機期間が過ぎるのを待つと期限を越える場合だけ、例外を入れる。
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
期限を過ぎたアラートを定期のワークフローで検知する仕組みは、この版では生成しない。

## 一次情報

- [Dependabot アラートの REST API](https://docs.github.com/en/rest/dependabot/alerts)
- [Dependabot アラートについて](https://docs.github.com/en/code-security/concepts/supply-chain-security/about-dependabot-alerts)
- [ワークフローの `permissions`](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#permissions)
- [Renovate の `vulnerabilityAlerts`](https://docs.renovatebot.com/configuration-options/#vulnerabilityalerts)
- [Renovate の `osvVulnerabilityAlerts`](https://docs.renovatebot.com/configuration-options/#osvvulnerabilityalerts)
