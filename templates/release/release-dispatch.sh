#!/usr/bin/env bash
# 既存の release ワークフローを workflow_dispatch で起動して公開する。release.sh の RELEASE_PUBLISH_CMD から呼ぶ。
# ワークフローは push 済みの tag の上で起動し、起動した run が確かめたコミットで動いて成功したことを確かめる。
# run は gh workflow run が返す URL で特定する。URL が返らない古い gh では、起動の前後の差分が
# 1 つに決まるときだけ使い、並行して起動された run と取り違えないようにする。
# Release ができたことは、呼び出し元の release.sh が確かめる。
#
# 使い方: bash release-dispatch.sh <tag> <コミット> <ワークフローのファイル名> [-f|-F|--field|--raw-field <key=value>...]
#   入力の指定のほかは受け付けない。--ref や --repo で起動先を変えられないようにするため。
#   例: RELEASE_PUBLISH_CMD='bash .standards/release/release-dispatch.sh "$1" "$3" release.yml -f version="$1"'
# 環境変数: GH_REPO                  操作するリポジトリ（release.sh が渡す）
#           RELEASE_DISPATCH_TIMEOUT  起動から完了までを待つ上限秒数（既定 3600）。gh の実行時間を含む。
set -euo pipefail
# shellcheck source=templates/release/release-lib.sh
. "$(cd "$(dirname "$0")" && pwd)/release-lib.sh"

[ "$#" -ge 3 ] || { echo "usage: release-dispatch.sh <tag> <commit> <workflow> [gh workflow run args...]" >&2; exit 2; }
tag="$1"
commit="$2"
workflow="$3"
shift 3
timeout="${RELEASE_DISPATCH_TIMEOUT:-3600}"
: "${GH_REPO:?GH_REPO が必要（release.sh から呼ぶ）}"

fail() {
  echo "release: 中止: $*" >&2
  exit 1
}

inputs=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    -f | -F | --field | --raw-field)
      [ "$#" -ge 2 ] || fail "$1 に値がない"
      inputs+=("$1" "$2")
      shift 2 ;;
    --field=* | --raw-field=*) inputs+=("$1"); shift ;;
    *) fail "release-dispatch.sh は入力の指定（-f、-F、--field、--raw-field）だけを受け付ける: $1" ;;
  esac
done
info() {
  echo "release: $*"
}

# 確かめたコミットで動いた workflow_dispatch の run の ID を出力する。
dispatch_runs() {
  run_until_deadline gh run list --repo "${GH_REPO}" --workflow "${workflow}" --event workflow_dispatch --commit "${commit}" \
    --limit 50 --json databaseId --jq '.[].databaseId'
}

deadline_start "${timeout}"
before="$(dispatch_runs)" || fail "${workflow} の run を ${timeout} 秒以内に取得できない"
# ID の並びを空白区切りにそろえ、前後に空白を付けて照合しやすくする。
# shellcheck disable=SC2086
before=" $(printf '%s ' ${before})"
# Bash 3.2 は set -u の下で空の配列を展開できないので、${inputs[@]+...} で渡す。
dispatched="$(run_until_deadline gh workflow run "${workflow}" --repo "${GH_REPO}" --ref "${tag}" ${inputs[@]+"${inputs[@]}"} 2>&1)" ||
  fail "${workflow} を起動できない"
info "${workflow} を ${tag} で起動した"

run_id="$(echo "${dispatched}" | sed -n 's#^.*/actions/runs/\([0-9][0-9]*\).*$#\1#p' | head -n 1)"
# URL が返らないときは、起動の前からあった run を除いた新しい run が 1 つだけ現れるのを待つ。
while [ -z "${run_id}" ]; do
  ids="$(dispatch_runs)" || fail "${workflow} の run を ${timeout} 秒以内に取得できない"
  found=""
  for id in ${ids}; do
    case "${before}" in
      *" ${id} "*) ;;
      *) found="${found} ${id}" ;;
    esac
  done
  case "${found}" in
    "") ;;
    " "*" "*) fail "${workflow} の新しい run が複数ある（${found# }）。どれを起動したか決められない。GitHub で確かめる" ;;
    *) run_id="${found# }"; break ;;
  esac
  [ "$(deadline_remaining)" -gt 0 ] || fail "起動した ${workflow} の run が ${timeout} 秒以内に見つからない"
  sleep_until_deadline 5
done

head_sha="$(run_until_deadline gh run view "${run_id}" --repo "${GH_REPO}" --json headSha --jq .headSha)" ||
  fail "${workflow}（run ${run_id}）を ${timeout} 秒以内に取得できない"
[ "${head_sha}" = "${commit}" ] || fail "${workflow}（run ${run_id}）が確かめたコミット ${commit} ではなく ${head_sha:-不明} で動いている"

while :; do
  result="$(run_until_deadline gh run view "${run_id}" --repo "${GH_REPO}" --json status,conclusion --jq '"\(.status) \(.conclusion)"')" ||
    fail "${workflow}（run ${run_id}）の状態を ${timeout} 秒以内に取得できない"
  status="${result%% *}"
  [ "${status}" = completed ] && break
  [ "$(deadline_remaining)" -gt 0 ] || fail "${workflow}（run ${run_id}）が ${timeout} 秒以内に終わらない。終わってから再実行する"
  info "${workflow}（run ${run_id}）が ${status}。終わるまで待つ（残り $(deadline_remaining) 秒）"
  sleep_until_deadline 30
done
conclusion="${result#* }"
[ "${conclusion}" = success ] ||
  fail "${workflow}（run ${run_id}）が success ではない: ${conclusion:-なし}。GitHub で直してから再実行する"
info "${workflow}: run ${run_id} は success"
