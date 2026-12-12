# Linear によるプロジェクト管理

<!-- cspell:words tqer quilna kazokubi omnodi rulesync -->

## 共通の運用設定

| 項目 | 設定 |
| --- | --- |
| 管理先 | [Linear ワークスペース tqer39-team](https://linear.app/tqer39-team) |
| チーム / 識別子 | `Solo` / `SOLO` |
| 状態 | `Todo` → `In Progress` → `In Review` → `Done` |
| 実行環境ラベルのグループ | `実行環境` |
| 実行環境ラベル | `Mac Studio`、`Raspberry Pi`、`GitHub Actions` |
| タイムゾーン | `Asia/Tokyo`。経過の日時は `2026-12-12T09:00:00+09:00` のように記載 |
| 依存関係 / 親子関係 | `blocks` / `blocked-by`、`parent` |
| PR の関連付け | ブランチ名か PR 本文に `SOLO-xx`（実際の Issue 番号）を含める |

コードを書く作業やプロジェクトとして管理が必要な作業は、対応するプロジェクトの Linear Issue にする。
共通設定でのリポジトリ対応は次のとおり。ID は接続先で再取得し、名前だけで別チームの同名プロジェクトを選ばない。

| リポジトリ | Linear プロジェクト |
| --- | --- |
| `tqer39/quilna` | `Quilna` |
| `tqer39/dev-standards` | `dev-standards` |
| `tqer39/tts-partner` | `TTS Partner` |
| `tqer39/kazokubi` | `kazokubi` |
| `tqer39/omnodi` | `Omnodi` |
| `tqer39/dotfiles` | `dotfiles` |
| `tqer39/vulnerability-catalog` | `個人のセキュリティ対策` |
| `tqer39/agent-telemetry` | `agent-telemetry` |
| `tqer39/knowledge` | `情報収集` |
| `tqer39/orca-agent-map` | `orca-agent-map` |
| `tqer39/notifications` | `notifications` |
| `tqer39/terraform-github` | `terraform-github` |

対象内の利用先は、固有の `docs/project-management.md` がなければ採用版のこの文書を参照する。
固有設定はこの文書へのリンクと相違点だけでもよい。上表にないリポジトリは、利用先の固有設定で対応を確認してから追跡する。
ワークスペース、チーム、プロジェクト、ラベルの新設や公開範囲の変更を暗黙に行わない。

## エージェントの更新手順

Claude・Codex・Orca のボットは [共通ルール](../guidance/core/project-tracking.md) に従う。
主担当が既存 Issue を検索・再利用し、開始・進捗・終了の更新を集約する。
委譲された子作業や読み取り専用レビューは主担当に結果を返す。
開始時は対象プロジェクト、受入条件、実行環境ラベルを確認して `In Progress` にする。
実際に作業・検証する環境のラベルを選び、異なる環境での実行が必要なら Issue を分けるか経過に対象環境を明記する。
依存作業は `blocks` / `blocked-by`、親子作業は `parent` で設定する。
PR を作成したら `In Review` にし、ブランチ名か PR 本文に実際の `SOLO-xx` を記載する。
本文で参照だけの場合は `Refs SOLO-xx`、マージで全条件を満たす場合だけ `Fixes SOLO-xx` を使う。
連携が保存されたことを読み直し、未マージの変更や残条件がある作業は `Done` にしない。

経過のコメントには次の内容を含める。変化のない項目を機械的に繰り返さない。

```markdown
## 進捗（日時とタイムゾーン）

- 今回の範囲・実行環境:
- 完了した条件と証拠:
- 検証結果・対象コミット（未コミットならその旨）:
- 残条件・阻害要因・依存先:
- 次の行動:
- Linear の状態・ラベル・関係の反映結果:
```

保留や中止は実際のチーム設定を確認して記録する。`blocked-by` は依存関係であり、状態の代用にしない。
専用の保留状態がなければ現在の段階を保って阻害要因を記す。中止状態が未設定なら理由と未反映を報告する。
PR 連携、親子 Issue の自動完了が受入条件より先に完了へ移さないか確認する。
公開や利用者確認が必要な作業は、その証拠が揃ったときだけ完了にする。

## 2026-12-12 の切り替えと利用先への配布

オーナーの決定により、Issue #57 で導入した GitHub Projects「開発プロジェクト横断進捗」から Linear へ切り替える。
以後、作業の進捗を GitHub Projects へ記録しない。既存の未完了分の移行と移行後の旧 Project 削除は別作業とする。
この変更で旧 Project の削除や GitHub Issue の一括変更は行わない。

固有値はこれまでと同じく利用先管理の文書に置き、共通ルール・プロファイルには埋め込まない。
既存利用先の固有文書は自動で置換されないため、旧管理先・状態・権限の説明を Linear 用に更新する。
新ルールは採用版の更新計画を確認・適用し、生成される `.standards/rules.md` を通じて利用先へ配る。
rulesync 利用先では生成後に `AGENTS.md` など採用エージェントの入口も再生成して確認する。
各エージェントから Linear に接続できるか、対象チーム・プロジェクト・実行環境ラベルと書き込み権限も確認する。
ローカル変更だけでは既存利用先への配布や Linear 更新が完了したとは扱わない。

## 検証条件

- 初回適用で Linear の共通ルールが配布され、同じ入力の再適用計画が差分ゼロになる。
- 旧ルールからの更新でも Linear に切り替わり、利用先の固有文書と無関係な設定を保持する。
- 生成物の手編集を衝突として扱い、書き込み失敗時にも上書きしない。
- `check` は Linear 更新を検証済みとせず、`review_required` を返す。
- Linear 上の状態、プロジェクト、実行環境ラベル、依存・親子関係と PR の関連付けを更新後に読み直す。
- `mise run check`、`mise run test:race`、`mise run session:verify`、`mise run standards:finish` を実行する。

操作仕様は [GitHub 連携](https://linear.app/docs/github)、
[親子 Issue](https://linear.app/docs/parent-and-sub-issues)、[Issue のプロパティ](https://linear.app/docs/issue-properties-home)を参照する。
