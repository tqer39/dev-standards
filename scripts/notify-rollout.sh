#!/usr/bin/env bash
# 公開の後で dev-standards 番（Orca の automation）を起こす。
# 起こせなくても公開は終わっているので、警告だけを出して必ず成功で終わる。翌日の点検が拾う。
#
# 使い方: scripts/notify-rollout.sh vX.Y.Z
# automation の id は環境変数 DEV_STANDARDS_ROLLOUT_AUTOMATION_ID、
# なければ git config の dev-standards.rolloutAutomationId から読む。
set -uo pipefail

warn() { echo "notify-rollout: 警告: $*。利用先の更新は毎日の点検が始める" >&2; }

id="${DEV_STANDARDS_ROLLOUT_AUTOMATION_ID:-$(git config --get dev-standards.rolloutAutomationId 2>/dev/null)}"
if [ -z "${id}" ]; then
  warn "automation の id が設定されていないので、dev-standards 番を起こさなかった"
elif ! command -v orca >/dev/null 2>&1; then
  warn "orca が見つからないので、dev-standards 番を起こせなかった"
# 応答しない Orca を待ち続けない。
elif perl -e 'alarm 60; exec @ARGV or exit 127' orca automations run "${id}" >/dev/null; then
  echo "notify-rollout: ${1:-} の展開のために dev-standards 番を起こした"
else
  warn "dev-standards 番を起こせなかった"
fi
exit 0
