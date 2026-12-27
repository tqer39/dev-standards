# dev-standards の開発ルール

回答と Markdown 文書は日本語にする。
README.md と docs/decisions/0001-implementation-language.md を読んでから変更する。

- 利用先の既存設定と無関係な変更を保持する。
- 変更計画と再生成の検証を経由し、未検証の処理を成功として扱わない。
- CLI の動作変更には初回適用、再適用、衝突、失敗時の回帰テストを追加する。
- 検証は mise run check と mise run test:race を実行する。
- 依存変更では mise run security:check も実行する。
- push 前に git diff --check と最終差分を確認する。
- dev-standards 本体の変更は PR を作らず main に直接コミットする。push の前に手元の変更（`origin/main..HEAD`）を敵対的レビュー（開発レビュー番、または Codex のレビュー）に通し、止める指摘がなくなってから push する。
- push 後は main の CI（workflow-result）が通ることを確かめ、通らなければ直すコミットを足す。公開は README.md の「dev-standards 本体の更新と公開」に従い `mise run release` で行う（CI の成功は release が確かめる）。公開後の利用先の更新は `docs/fleet-rollout.md` に従う。Renovate の PR と利用先の更新 PR は従来どおり PR で扱う。
- AI が実装した PR の本文は `guidance/core/ai-disclosure.md` に従い、先頭に明示文を記載する。

## 通常開発と自律保守

- 開始時に `mise run standards:prepare`、終了前に `mise run session:verify` と `mise run standards:finish` を実行する。
- `docs/project-management.md` と `guidance/core/project-tracking.md` に従い、作業開始・進捗・終了時に tqer39/roadmap のタスクを更新する。
- 自律保守の原則と初回設定は `docs/autonomous-maintenance.md` を参照する。
- 共通の問題は観測と根拠だけを `dev-standards feedback` に記録する。
- 定期保守（`maintain`）は止めている。利用先の更新は、公開と毎日の点検で起きる dev-standards 番が PR で行う。
- 初期の保守エージェントはルール・説明・プロファイル・テンプレートを更新する。権限・検証・保守機構のコードを自ら緩和しない。
