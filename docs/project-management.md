# tqer39/roadmap によるプロジェクト管理

<!-- cspell:words tqer -->

## 共通の運用設定

| 項目 | 設定 |
| --- | --- |
| 管理先 | [tqer39/roadmap](https://github.com/tqer39/roadmap)（Private） |
| 正本 | roadmap の取り組み（initiative）とタスク |
| 書き方 | roadmap の [`AGENTS.md`](https://github.com/tqer39/roadmap/blob/main/AGENTS.md) に従う |
| 使わない管理先 | Linear、GitHub Projects「開発プロジェクト横断進捗」 |

コードを書く作業やプロジェクトとして管理が必要な作業は、roadmap の取り組みのタスクにする。
取り組みの作り方、タスクの状態、依存関係、親子関係、PR の関連付けは roadmap の `AGENTS.md` を参照する。
roadmap の CLI と MCP は作り直しの途中なので、使い方をこの文書や利用先の文書へ書き写さない。

対象内の利用先は、固有の `docs/project-management.md` がなければ採用版のこの文書を参照する。
固有設定はこの文書へのリンクと相違点だけでもよい。
固有設定がない利用先は、roadmap にそのリポジトリを扱う取り組みがある場合だけ対象とする。
取り組みを確認できなければ対象外として扱い、タスクや取り組みを作らずにユーザーへ報告する。

管理先を roadmap とすることと、Linear には書かないことは、共通ルールが固有設定より優先する。
固有設定は、roadmap の中の取り組みとの対応と完了条件にだけ適用する。
旧管理先（Linear や GitHub Projects）だけを書いた固有文書が残っている場合は、
roadmap にそのリポジトリを扱う取り組みがあると確かめられるときだけ roadmap を更新する。
確かめられなければ roadmap も旧管理先も更新せず、固有文書の更新が必要なことを報告して止める。
取り組みの新設や roadmap の公開範囲の変更は、roadmap の決まりに従い、暗黙に行わない。

## エージェントの更新手順

Claude・Codex・Orca のボットは [共通ルール](../guidance/core/project-tracking.md) に従う。
主担当が既存のタスクを確認・再利用し、開始・進捗・終了の更新を集約する。
委譲された子作業や読み取り専用レビューは主担当に結果を返す。
roadmap を読めない、または書き込めない場合は、未反映の内容を報告し、Linear などへ代わりに書かない。

## 2026-12-12 の切り替えと利用先への配布

オーナーの指示により、進捗管理の管理先を Linear から tqer39/roadmap へ切り替える。
以後、Linear と GitHub Projects へ作業の進捗を記録しない。

固有値はこれまでと同じく利用先管理の文書に置き、共通ルール・プロファイルには埋め込まない。
既存利用先の固有文書は自動で置換されないため、Linear の管理先・状態・ラベルの説明を roadmap 用に更新する。
新ルールは採用版の更新計画を確認・適用し、生成される `.standards/rules.md` を通じて利用先へ配る。
rulesync 利用先では生成後に `AGENTS.md` など採用エージェントの入口も再生成して確認する。
ローカル変更だけでは既存利用先への配布や roadmap の更新が完了したとは扱わない。

## 検証条件

- 初回適用で roadmap の共通ルールが配布され、同じ入力の再適用計画が差分ゼロになる。
- 旧ルールからの更新でも roadmap に切り替わり、利用先の固有文書と無関係な設定を保持する。
- 生成物の手編集を衝突として扱い、書き込み失敗時にも上書きしない。
- `check` は roadmap の更新を検証済みとせず、`review_required` を返す。
- `mise run check`、`mise run test:race`、`mise run session:verify`、`mise run standards:finish` を実行する。
