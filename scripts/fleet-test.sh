#!/usr/bin/env bash
# docs/fleet-rollout.md の precheck の 1 行と、scripts/notify-rollout.sh のテスト。
# Orca と GitHub には触れず、mise と orca のスタブで動かす。
#
# 使い方: scripts/fleet-test.sh
set -euo pipefail

repo="$(cd "$(dirname "$0")/.." && pwd)"
root="$(mktemp -d)"
trap 'rm -rf "${root}"' EXIT
mkdir -p "${root}/bin" "${root}/empty"
failures=0

check() {
  local name="$1" want="$2" got="$3"
  if [ "${want}" = "${got}" ]; then
    echo "ok: ${name}"
  else
    echo "FAIL: ${name}（期待 ${want}、実際 ${got}）"
    failures=$((failures + 1))
  fi
}

# 文書に書いた 1 行をそのまま取り出す。貼り付けるものと確かめるものを分けない。
line="$(awk '/^<!-- fleet-precheck/ { found = 1 } found && /^export PATH/ { print; exit }' "${repo}/docs/fleet-rollout.md")"
[ -n "${line}" ] || { echo "fleet-test: precheck の 1 行が見つからない" >&2; exit 1; }
prefix='export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"'
[ "${line#"${prefix}"}" != "${line}" ] || { echo "fleet-test: precheck の PATH が想定と違う" >&2; exit 1; }

# precheck は、Orca と同じく終了コードだけで判断する。0 なら番が起き、1 なら起きない。
precheck() {
  local shell="$1" stubs="$2" seconds="${3:-90}" command status=0
  command="export PATH=\"${stubs}:/usr/bin:/bin\"${line#"${prefix}"}"
  command="${command/alarm 90/alarm ${seconds}}"
  "${shell}" -c "${command}" >/dev/null 2>&1 || status=$?
  echo "${status}"
}

cat >"${root}/bin/mise" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >"${STUB_ARGS}"
[ -z "${STUB_SLEEP:-}" ] || { sleep "${STUB_SLEEP}" & wait; }
[ -z "${STUB_KILL:-}" ] || kill -9 $$
exit "${STUB_EXIT}"
EOF
chmod +x "${root}/bin/mise"
export STUB_ARGS="${root}/args"

shells=(/bin/sh "$(command -v bash)")
if command -v zsh >/dev/null 2>&1; then shells+=("$(command -v zsh)"); fi
for shell in "${shells[@]}"; do
  check "${shell}: 全部よいときだけ起こさない" 1 "$(STUB_EXIT=10 precheck "${shell}" "${root}/bin")"
  for code in 0 1 2 126 127; do
    check "${shell}: 終了コード ${code} では起こす" 0 "$(STUB_EXIT="${code}" precheck "${shell}" "${root}/bin")"
  done
  check "${shell}: 強制終了では起こす" 0 "$(STUB_EXIT=10 STUB_KILL=1 precheck "${shell}" "${root}/bin")"
  check "${shell}: mise がなければ起こす" 0 "$(precheck "${shell}" "${root}/empty")"
done
started=$(date +%s)
check "時間切れでは起こす" 0 "$(STUB_EXIT=10 STUB_SLEEP=41 precheck /bin/sh "${root}/bin" 1)"
check "時間切れで待ち続けない" yes "$([ $(($(date +%s) - started)) -lt 10 ] && echo yes || echo no)"
check "時間切れで子孫も止める" "" "$(pgrep -f '^sleep 41$' || true)"
check "precheck が呼ぶコマンド" yes "$(grep -Eq '^exec go@[0-9.]+ go:github.com/tqer39/dev-standards/cmd/dev-standards@[0-9]+\.[0-9]+\.[0-9]+ -- dev-standards fleet-status$' "${STUB_ARGS}" && echo yes || echo no)"

# notify-rollout.sh は、どの場合も成功で終わる。
cat >"${root}/bin/orca" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"${STUB_ORCA_LOG}"
exit "${STUB_ORCA_EXIT:-0}"
EOF
chmod +x "${root}/bin/orca"
export STUB_ORCA_LOG="${root}/orca-log" GIT_CONFIG_GLOBAL="${root}/gitconfig" GIT_CONFIG_NOSYSTEM=1
unset DEV_STANDARDS_ROLLOUT_AUTOMATION_ID
notify() {
  local want="$1" name="$2" out status=0
  : >"${STUB_ORCA_LOG}"
  out="$(cd "${root}" && PATH="${notify_path:-${root}/bin:/usr/bin:/bin}" "$(command -v bash)" "${repo}/scripts/notify-rollout.sh" v0.0.1 2>&1)" || status=$?
  check "${name}: 成功で終わる" 0 "${status}"
  check "${name}: 呼び出し" "${want}" "$(cat "${STUB_ORCA_LOG}")"
  case "${name}" in
    起こす*) check "${name}: 警告しない" no "$(grep -q 警告 <<<"${out}" && echo yes || echo no)" ;;
    *) check "${name}: 警告する" yes "$(grep -q 警告 <<<"${out}" && echo yes || echo no)" ;;
  esac
}
notify "" "id がない"
DEV_STANDARDS_ROLLOUT_AUTOMATION_ID=from-env notify "automations run from-env" "起こす（環境変数）"
DEV_STANDARDS_ROLLOUT_AUTOMATION_ID=from-env STUB_ORCA_EXIT=1 notify "automations run from-env" "orca の失敗"
git config --global dev-standards.rolloutAutomationId from-config
notify "automations run from-config" "起こす（git config）"
DEV_STANDARDS_ROLLOUT_AUTOMATION_ID=from-env notify "automations run from-env" "起こす（環境変数を優先）"
notify_path="${root}/empty:/usr/bin:/bin" notify "" "orca がない"

[ "${failures}" -eq 0 ] || { echo "fleet-test: ${failures} 件失敗" >&2; exit 1; }
