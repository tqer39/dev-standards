# 秘密の値とデプロイの流れを決まった名前と置き場所で扱う

<!-- cspell:words tqer -->

プロダクトの秘密の値（API トークン、OAuth の client secret、webhook の URL など）と、
それを使うデプロイの流れを、決まった名前と置き場所で扱う。
新しいプロダクトを立てるとき、既存のプロダクトの秘密の値を足す・入れ替えるとき、
デプロイのワークフローを書くときに適用する。

## 秘密の値を出さない

- 秘密の値をログ、会話、コマンドの引数、ファイル、PR、issue に出さない。
  エージェントは vault・項目・Secret の名前と構成だけを扱い、値を読み出して表示しない。
- 値を渡すときは標準入力か、子プロセスの環境変数を使う。引数はプロセスの一覧から見える。
- 値を Terraform の変数やリソースに通さない。state に残る。

## 1Password の vault

| vault | 置くもの |
| --- | --- |
| `shared-secrets` | 複数のプロダクトで共通の認証情報（Discord の管理用ボットなど） |
| `<product>-secrets` | そのプロダクトだけで使う値 |

Private vault はサービスアカウントに権限を付けられないので、プロダクトの値の置き場所にしない。
例外は、次のサービスアカウントのトークンの控えだけとする。

## サービスアカウント

- プロダクトごとに 1 つ作り、名前は `<product>` とする。
- 権限は `shared-secrets` と `<product>-secrets` の `read_items` だけ。`write_items` などは付けない。
- 作成後に vault の権限は足せない。`<product>-secrets` の vault を先に作り、そのあとでサービスアカウントを作る。
  権限を変えるときは作り直す。
- サービスアカウントは別のサービスアカウントを作れない。作成は人が手元で 1 回承認して行う。

## キーチェーンとトークンの控え

| もの | 名前 |
| --- | --- |
| キーチェーンのサービス | `<product>-op` |
| キーチェーンのアカウント | `service-account` |
| トークンの控え | Private vault の項目 `<product>-op-service-account` |

手元で使うときは、キーチェーンからトークンを読み、`op` の子プロセスにだけ
`OP_SERVICE_ACCOUNT_TOKEN` で渡す。シェルの環境変数に置いたままにしない。

## 実行物の置き場所

| 作業 | 置き場所 |
| --- | --- |
| 1Password と手元の準備（vault、サービスアカウント、キーチェーン、最初の GitHub Secret） | private の専用リポジトリ `tqer39/secrets-ops` の mise タスク |
| GitHub の設定（リポジトリ、ruleset、environment、variables） | terraform-github |
| Cloudflare と Discord のリソース | 各プロダクトの `infra/` |

dev-standards はこの決まりだけを配り、上の実行物を持たない。
権限の強い処理を、公開リポジトリや自律保守の生成物に載せない。

## デプロイで使う値

- デプロイで使う値は、1Password から Sync のワークフローで GitHub Secrets へ入れる。
  値を手で GitHub Secrets に貼らない。
- Sync のワークフローの置き場所と、GitHub Secrets を書く資格情報は別に決める。決まったらこのルールに追記する。
- Cloudflare のデプロイ用 API トークンはプロダクトごとに分け、`<product>-secrets` に置く。
  権限はそのプロダクトのデプロイに要るものに絞り、トークンを作る権限（API Tokens Write）を持つトークンは使わない。
- 通知は Discord に送る。webhook の URL は `<product>-secrets` に置く。

## 人が残る手順

次の手順はエージェントが自分で行わず、必要になった時点でオーナーに頼む。
頼むときは、手順と、終わったあとに置く vault・項目の名前を伝え、値そのものは受け取らない。

プロダクトごと:

- GitHub OAuth App の作成と、client secret などの値の `<product>-secrets` への登録
- サービスアカウントの作成の承認
- Cloudflare のプロダクト用デプロイトークンの発行
- terraform-github などの PR のマージ

最初の 1 回だけ:

- Cloudflare のアカウントの作成
- Discord の管理用ボットの作成
- `shared-secrets` の作成と共通の値の登録
- ドメインの購入

## 検証の範囲

このルールはエージェントと人の手順であり、1Password、GitHub、Cloudflare の状態を検査しない。
`check` と `verify` は遵守を判定せず、`review_required` と報告する。
