#!/usr/bin/env bash
# 既存の release ワークフローを workflow_dispatch で起動して公開する。release.sh の RELEASE_PUBLISH_CMD から呼ぶ。
# ワークフローは push 済みの tag の上で起動し、確かめたコミットで動いた run の完了と結果を確かめる。
# Release ができたことは、呼び出し元の release.sh が確かめる。
#
# 使い方: bash release-dispatch.sh <tag> <コミット> <ワークフローのファイル名> [gh workflow run に渡す引数...]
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
run_until_deadline gh workflow run "${workflow}" --repo "${GH_REPO}" --ref "${tag}" "$@" >/dev/null ||
  fail "${workflow} を起動できない"
info "${workflow} を ${tag} で起動した"

# 起動の前からあった run を除き、新しい run を待つ。
run_id=""
while [ -z "${run_id}" ]; do
  ids="$(dispatch_runs)" || fail "${workflow} の run を ${timeout} 秒以内に取得できない"
  for id in ${ids}; do
    case "${before}" in
      *" ${id} "*) ;;
      *) run_id="${id}"; break ;;
    esac
  done
  [ -n "${run_id}" ] && break
  [ "$(deadline_remaining)" -gt 0 ] || fail "起動した ${workflow} の run が ${timeout} 秒以内に見つからない"
  sleep_until_deadline 5
done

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
