# 秘密の値とデプロイの流れを決まった名前と置き場所で扱う

<!-- cspell:words tqer kazokubi quilna omnodi -->

プロダクトの秘密の値（API トークン、OAuth の client secret、webhook の URL など）と、
それを使うデプロイの流れを、決まった名前と置き場所で扱う。
新しいプロダクトを立てるとき、既存のプロダクトの秘密の値を足す・入れ替えるとき、
デプロイのワークフローを書くときに適用する。

## 秘密の値を出さない

- 秘密の値をログ、会話、コマンドの引数、ファイル、PR、issue、通知に出さない。
  エージェントは vault・項目・Secret の名前と構成だけを扱い、値を読み出して表示しない。
- 値を渡すときは標準入力か、子プロセスの環境変数を使う。引数はプロセスの一覧から見える。
- 値を Terraform の変数やリソースに通さない。state に残る。

## 1Password の vault

| vault | 置くもの |
| --- | --- |
| `shared-secrets` | 複数のプロダクトで共通の認証情報（Discord の管理用ボットなど）の正本 |
| `<product>-secrets` | そのプロダクトで使う値。共通の値が要るときも、ここに写したものを使う |
| `admin-secrets` | 人のログインでしか読ませない管理用の値（下の一覧） |

プロダクトで共通の値が要るときは、人がその値を `shared-secrets` から `<product>-secrets` へ写す。
エージェントは値を写さない。
どのプロダクトがどの共通の値の写しを持つかは、`tqer39/secrets-ops` の一覧に名前だけで残す。
1Password の Private vault はサービスアカウントに権限を付けられないので、プロダクトの値の置き場所にしない。
管理用の値も Private vault には置かず、専用の vault `admin-secrets` に置く。
`admin-secrets` は、どのサービスアカウントにも読ませない。人のログインでだけ読む。
`admin-secrets` に置くのは、次の 4 つだけとする。

- Cloudflare の発行用トークン（項目 `cloudflare-token-minter`。「Cloudflare のトークン」の節）
- サービスアカウントのトークンの控え（項目 `<product>-op-service-account`。「トークンの置き場所」の節）
- Sync 用の GitHub App の鍵（「デプロイで使う値」の節）
- Sync 用トークンの控え。Cloudflare の Worker 書き込み用トークンの控えは、項目 `<product>-cloudflare-sync` とする。
  その正本は secrets-ops の GitHub environment `<product>` の Secret とする

## サービスアカウント

- プロダクトごとに 1 つ作り、名前は `<product>` とする。
- 権限は `<product>-secrets` の `read_items` だけ。`shared-secrets` は読ませず、`write_items` なども付けない。
- 期限は付けない（`--expires-in` を渡さない）。1Password CLI の `--expires-in` は 90 日未満しか受け付けないため。
- 期限が無い代わりに、トークンが漏れたときは作り直して古いものを消し、サービスアカウントが不要になったときは作り直さずに消す。
  - 漏れたときは、新しいものを待たずに古いサービスアカウントを先に消す。
    消した直後に、そのアカウントで読めた値を発行元で失効させる（下の「漏れたトークンで読めた値を入れ替える」）。
    そのあとで作り直し、新しいトークンを「トークンの置き場所」の 3 か所に置く。置き終わるまで Sync は止まる。
  - 漏れていない作り直し（権限を変えるときなど）は、新しいトークンを 3 か所すべてに置いてから古いものを消す。
  - 作り直しと削除も人の承認 1 回で行う。
- 作成後に vault の権限は足せない。`<product>-secrets` の vault を先に作り、そのあとでサービスアカウントを作る。
  権限を変えるときも作り直す。
- サービスアカウントは別のサービスアカウントを作れない。作成は人が手元で 1 回承認して行う。

### 漏れたトークンで読めた値を入れ替える

サービスアカウントを消しても、すでに読み出された値は使える。
`<product>-secrets` の値はすべて漏れたものとして扱い、次の順で入れ替える。

1. 古いサービスアカウントを消した直後に、`<product>-secrets` の項目を名前で一覧にする。
2. サービスアカウントの作り直しを待たずに、発行元で古い値を失効させる。
   Cloudflare のデプロイ用トークン、GitHub App の client secret と秘密鍵、webhook の URL などが当たる。
   `shared-secrets` から写した共通の値も、ここで失効させる。
   古い値を最後に失効させる「共通の値を入れ替える」の順は、漏れていないときだけ使う。
3. 新しい値を作り、`<product>-secrets` を更新する。発行元のない値（Cookie の署名の鍵など）も作り直す。
   共通の値は `shared-secrets` の正本を更新し、写しを持つ全プロダクトの `<product>-secrets` の写しも更新する。
4. 新しいサービスアカウントのトークンを置いたあとで Sync を流し、すべての配布先が新しい値になったことを確かめる。
   共通の値を入れ替えたときは、写しを持つ全プロダクトの Sync を流す。
   発行元のない古い値は、このとき使えなくなる。

失効から Sync の成功までは、その値を使う機能が止まる。共通の値では、写しを持つほかのプロダクトも止まる。

失効と入れ替えが一覧のすべての値で終わるまで、対応を終えたことにしない。

#### 移行が済んでいないプロダクトの読み替え

「既存のプロダクトの移行」の表で、リポジトリに 1Password のトークンを置くことを認めたプロダクトは、次のように読み替える。

- 新しいトークンは、3 か所に加えて、表で認めたリポジトリの GitHub Secrets にも置く。
  もう使っていなければ、そこには置かず、残っている古いトークンを消す。
- 1Password の項目を作り直したら、その項目を指す `op://` の参照も直す。
- Sync がまだ配らない値は、その値を 1Password から読むワークフローを動かして確かめる。
  認証の段が飛ばされた実行は、成功していても確認にならない。

## トークンの置き場所

1Password を読めるトークン（`OP_SERVICE_ACCOUNT_TOKEN`）は、次の 3 か所にだけ置く。

| 置き場所 | 名前 |
| --- | --- |
| private の `tqer39/secrets-ops` の GitHub Secrets | プロダクトごとの environment に置く |
| 手元のキーチェーン | サービス `<product>-op`、アカウント `service-account` |
| トークンの控え | `admin-secrets` の項目 `<product>-op-service-account` |

プロダクトのリポジトリ（roadmap など）の GitHub Secrets には置かない。
「既存のプロダクトの移行」の表でリポジトリに置くことを認めたものだけは、移行が済むまでの例外とする。
手元で使うときは、キーチェーンからトークンを読み、`op` の子プロセスにだけ
`OP_SERVICE_ACCOUNT_TOKEN` で渡す。シェルの環境変数に置いたままにしない。

## 実行物の置き場所

| 作業 | 置き場所 |
| --- | --- |
| 1Password と手元の準備（vault、サービスアカウント、キーチェーン、secrets-ops の environment） | private の専用リポジトリ `tqer39/secrets-ops` の mise タスク |
| 1Password からプロダクトへの Sync のワークフロー | `tqer39/secrets-ops` |
| GitHub の設定（リポジトリ、ruleset、environment、variables） | terraform-github |
| Discord のチャンネルと webhook | `tqer39/secrets-ops` の mise タスク、または人の操作 |
| Cloudflare のリソース | 各プロダクトの `infra/` |

Custom Domain は各プロダクトの `infra/` の Terraform だけが持つ。
デプロイ（wrangler）の設定に routes や Custom Domain を書かず、二重に管理しない。

Custom Domain は、Worker の最初のデプロイのあとでないと付けられない（Cloudflare の code 100124 で失敗する）。
そのため `infra/` の最初の Terraform apply は Custom Domain なしで行い、Worker・D1・KV などだけを作る。
Worker の最初のデプロイを終えて本番の版と binding を確かめてから、Custom Domain を足して apply し直す。
ドメインを足す plan には、Custom Domain の作成だけが出ることを確かめる。

Discord のチャンネルと webhook は、各プロダクトの `infra/` では作らない。
管理用ボットのトークンは `shared-secrets` にあり、プロダクトのサービスアカウントは読めないため。
作ったあとは、webhook の URL だけを `<product>-secrets` に入れる。

dev-standards はこの決まりだけを配り、上の実行物を持たない。
権限の強い処理を、公開リポジトリや自律保守の生成物に載せない。

## デプロイで使う値

- Sync のワークフローは、プロダクトのサービスアカウントで `<product>-secrets` を読み、次の 2 つの配布先に入れる。
  プロダクトのリポジトリに入るのは、Sync が入れた値（Cloudflare のトークンなど）だけとする。

  | 配布先 | 入れる値の例 | 入れない値 |
  | --- | --- | --- |
  | CI 用（プロダクトのリポジトリの GitHub Secrets） | Cloudflare のデプロイ用トークン | Worker の実行時の値 |
  | Worker の実行時用（Worker の secret） | GitHub App の client secret、Cookie の署名の鍵 | Cloudflare のデプロイ用トークン |

- 配布先ごとに入れてよいキーを、secrets-ops の一覧で名前だけで決める。
  Sync は一覧にないキーを入れない。1 つのキーを両方の配布先に入れない。
- 値は secrets-ops の Sync で入れる。手で GitHub Secrets や Worker の secret に貼らない。
  1Password の値を変えたら Sync を流す。
- Sync が GitHub Secrets や Worker の secret を書く資格情報は、プロダクトのサービスアカウントが届かない場所に分ける。
  - secrets-ops の側にだけ置き、どの `<product>-secrets` にも、どのサービスアカウントが読める vault にも置かない。
    控え（GitHub App の鍵、Sync 用トークンの控え）は `admin-secrets` に置く。
  - 権限は、書き込みに使う API が受け付ける最小のものを配布先ごとに使う。

    | 配布先 | 資格情報の権限 | 絞り方 |
    | --- | --- | --- |
    | CI 用（GitHub Secrets） | GitHub App の Repository permission「Secrets: write」（Metadata: read は自動で付く） | App は対象のリポジトリだけにインストールし、実行のたびにトークンを対象の 1 リポジトリに絞る |
    | Worker の実行時用（Worker の secret） | Cloudflare の Worker の secret の更新 API が受け付ける権限のうち、Individual Workers Editor | 対象の Worker だけに付ける。Workers Scripts Write など、アカウントのすべての Worker に及ぶ権限は使わない |

  - 上の権限では Secret 名までは絞れない。Secret 名ごとの制限は、Sync の許可リスト（secrets-ops の一覧）で行う。
- Cloudflare のデプロイ用 API トークンはプロダクトごとに分け、`<product>-secrets` に置く。
  権限はそのプロダクトのデプロイに要るものに絞り、トークンを作る権限（API Tokens Write）を持つトークンは使わない。
  ただし D1 の権限はアカウント単位でしか絞れない。
  同じアカウントのほかのプロダクトの D1 は、トークンを分けても守りきれない。これは受け入れたうえで分ける。
  トークンの種類と権限は次の節に従う。
- Sync の結果は、Discord の Sync 専用のチャンネルへ通知する。通知には値も `op://` などの参照も載せない。
- プロダクトの通知の webhook の URL は `<product>-secrets` に置く。

## Cloudflare のトークン

Cloudflare のトークンは役目ごとに分ける。

| トークン | 権限 | 期限 | 置き場所 |
| --- | --- | --- | --- |
| 発行用 | アカウント所有。Account API Tokens Write だけ | 1 年 | `admin-secrets` の `cloudflare-token-minter` |
| infra | Terraform が作るリソースに要るもの | 1 時間 | 保存しない |
| デプロイ用 | 対象の Worker だけに付けた Editor と、D1 Write。zone の権限は付けない | 1 年 | `<product>-secrets` |
| Sync 用（Worker 書き込み用） | 対象の Worker だけに付けた Editor だけ | 1 年 | 正本は secrets-ops の GitHub environment `<product>` の Secret、控えは `admin-secrets` の `<product>-cloudflare-sync` |

- 発行用トークンは、ほかのトークンを作るためだけに使う。人が作り、期限が来る前に作り直す。
  Terraform の実行やデプロイには使わない。
- infra トークンは、Terraform を流すたびに発行用トークンから作り、実行が終わったら消す。
  値は子プロセスの環境変数で Terraform に渡し、変数やファイルに残さない。
- デプロイ用と Sync 用のトークンは、Terraform で作らない。state に値が残る。
- Sync 用のトークンは、デプロイ用のトークンと分ける。プロダクトのサービスアカウントとプロダクトのリポジトリから読めない場所に置く。
  個別の Worker の Editor は secret 以外（コードなど）も更新できるので、分けてもコードの書き換えまでは防げない。

## 共通の値を入れ替える

`shared-secrets` の正本だけを更新しても、`<product>-secrets` に写した値は変わらない。
共通の値は次の順で入れ替える。漏れたときは、古い値を先に失効させる（「漏れたトークンで読めた値を入れ替える」）。

1. 新しい値を作り、`shared-secrets` の正本を更新する。
2. secrets-ops の一覧で写しを持つプロダクトを確かめ、そのすべての `<product>-secrets` の写しを更新する。
3. 各プロダクトの Sync を流し、成功したことを確かめる。
4. すべてのプロダクトで確かめたあとで、古い値を失効させる。

## 既存のプロダクトの移行

次のリポジトリは、移行が済むまでの猶予として、表のやり方だけを今の形のまま続けてよい。

| リポジトリ | 猶予で認めるやり方 | 移す時期 |
| --- | --- | --- |
| kazokubi、quilna | リポジトリに 1Password のトークンを置き、デプロイで 1Password から直接読む | secrets-ops の Sync が動いてから |
| omnodi | `update-icons.yml` が使う `OP_SERVICE_ACCOUNT_TOKEN` を、omnodi の GitHub Secrets に置く | 別の作業で移す |
| notifications | `scripts/setup_oauth.py` が、認証情報を手元の `token.pickle` に書き出す | 別の作業で移す |

表にないリポジトリや、表のリポジトリの新しい用途には猶予を認めない。
移行は各プロダクトの担当が行い、済んだものは表から外す。

## 人が残る手順

次の手順はエージェントが自分で行わず、必要になった時点でオーナーに頼む。
頼むときは、手順と、終わったあとに置く vault・項目の名前を伝え、値そのものは受け取らない。

プロダクトごと:

- ログイン用の GitHub App の作成の画面での承認（manifest のクリック）
- サービスアカウントの作成、漏れたときの作り直し、不要になったときの削除の承認
- サービスアカウントのトークンが漏れたときの、`<product>-secrets` の値の失効と入れ替え
- 共通の値を `shared-secrets` から `<product>-secrets` へ写すことと、入れ替えのときの写しの更新
- Terraform の plan を見て apply を承認する
- terraform-github などの PR のマージ

最初の 1 回だけ:

- Cloudflare のアカウントの作成
- Cloudflare の発行用トークンの作成（年 1 回の作り直し）
- Discord の管理用ボットの作成
- `shared-secrets` の作成と共通の値の登録
- ドメインの購入

## 検証の範囲

このルールはエージェントと人の手順であり、1Password、GitHub、Cloudflare の状態を検査しない。
`check` と `verify` は遵守を判定せず、`review_required` と報告する。
