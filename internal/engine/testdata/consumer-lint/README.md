# 利用先の文章検査の固定設定

`.textlintrc.json` と `dict/prh-tts-partner.yml` は、tts-partner の
`53ebce48dabea24509f055f3a0c9cf8aa7f49a6f` から `gh api` で取得したものです。
設定と辞書を緩めず、生成した `.standards/rules.md` を検査します。
辞書のプロジェクト名を含むコメントだけ一般化し、判定条件は変えていません。
直接依存の版も同コミットの宣言に合わせています。使われていない JTF preset は直接依存に追加しません。

`textlint` が依存する glob 13 は、minimatch の脆弱な版を取り込むため、glob 14.0.6 に固定します。
利用先と同じ設定で更新前の 14 件のエラーを再現し、guidance の修正後に 0 件となることを確認します。
`npm audit` でも脆弱性が 0 件であることを確認します。

`mise run bootstrap` が `npm ci --ignore-scripts` で導入し、`mise run check` の Go テストが実行します。
test と race の入口も導入タスクへ依存し、新しい checkout でも依存を準備します。
Linux と macOS の CI で同じ検査を行い、依存がなければ検証を成功にしません。

同じ testdata にある `check-workflow-preflight.mjs` は、生成物が守る事前検査の条件です。
非公開の利用先の検査コードや運用情報は含めません。
この PR の手動検証では、kazokubi の `1e137f815bc6a8505e9fad336fe4b7fb124ce0b4` から検査を取得し、
生成した 3 本を元のファイル名で検査して成功を確認しました。利用先の既存の判定は変更していません。
回帰テストは生成側の事前検査の契約だけを扱い、利用先の検査全体に適合したという証拠にはしません。
