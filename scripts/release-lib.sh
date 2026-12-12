# shellcheck shell=bash
# release.sh と release-verify-go.sh が読み込む、期限つきの待機の部品。
# macOS には timeout コマンドがないので、Bash 3.2 で動く監視用のサブシェルで止める。

# deadline_start <秒>: 今から <秒> 後を全体の期限にする。
deadline_start() {
  deadline=$(($(date +%s) + $1))
}

# deadline_remaining: 期限までの残り秒数を出力する（0 以下なら 0）。
deadline_remaining() {
  local left=$((deadline - $(date +%s)))
  [ "${left}" -gt 0 ] || left=0
  echo "${left}"
}

# run_until_deadline <コマンド...>: 期限までの残り時間を上限にコマンドを実行する。
# 上限を超えたらコマンドとその子プロセスを TERM で止め、0 以外を返す。残り時間がなければ実行しない。
# 標準出力は一時ファイルに受けてから出す。止めた後に残った子プロセスがパイプを開いたままだと、
# $(...) で呼んだ側がその終了まで待たされるため。
run_until_deadline() {
  local left pid watcher out status=0
  left="$(deadline_remaining)"
  [ "${left}" -gt 0 ] || return 124
  out="$(mktemp)"
  "$@" >"${out}" &
  pid=$!
  # 親を先に止める。子を先に止めると、親が次の処理へ進んでしまう。kids は PID の並びなので分割する。
  # shellcheck disable=SC2086
  (sleep "${left}"; kids="$(pgrep -P "${pid}")"; kill -TERM "${pid}"; [ -z "${kids}" ] || kill -TERM ${kids}) >/dev/null 2>&1 &
  watcher=$!
  wait "${pid}" || status=$?
  kill "${watcher}" 2>/dev/null || true
  wait "${watcher}" 2>/dev/null || true
  cat "${out}"
  rm -f "${out}"
  return "${status}"
}

# sleep_until_deadline <秒>: 期限を超えない範囲で <秒> 待つ。
sleep_until_deadline() {
  local left
  left="$(deadline_remaining)"
  [ "${left}" -lt "$1" ] || left="$1"
  sleep "${left}"
}
