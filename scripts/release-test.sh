#!/usr/bin/env bash
# templates/release/ の公開手順のテスト。GitHub には触れず、ローカルの bare リポジトリと gh のスタブで動かす。
# macOS では標準の /bin/bash（3.2）で、UTF-8 の locale を付けて実行する。
#
# 使い方: scripts/release-test.sh
# 環境変数: RELEASE_TEST_BASH  release.sh を実行する bash（既定は /bin/bash、なければ PATH の bash）
set -euo pipefail

release_dir="$(cd "$(dirname "$0")/../templates/release" && pwd)"
script="${release_dir}/release.sh"
test_bash="${RELEASE_TEST_BASH:-}"
if [ -z "${test_bash}" ]; then
  if [ -x /bin/bash ]; then test_bash=/bin/bash; else test_bash="$(command -v bash)"; fi
fi
utf8_locale="$(grep -i -m 1 -E '^(en_US|C)\.utf-?8$' <<<"$(locale -a 2>/dev/null)" || true)"
[ -n "${utf8_locale}" ] || { echo "release-test: UTF-8 の locale が見つからない" >&2; exit 1; }

root="$(mktemp -d)"
trap 'rm -rf "${root}"' EXIT
failures=0

# gh のスタブ。CI の状態は STUB_CI_STATUS と STUB_CI_CONCLUSION、gh の遅さは STUB_GH_SLEEP、
# Release は印のファイル（中身は「tag draft prerelease」）で表す。
# 遅いスタブは sleep を子として動かす。上限で止めるときに子孫まで止まることを確かめるため。
mkdir -p "${root}/bin"
cat >"${root}/bin/gh" <<'EOF'
#!/bin/sh
case "$1 $2" in
  "run list"|"run view") [ -z "${STUB_GH_SLEEP:-}" ] || sleep "${STUB_GH_SLEEP}" ;;
esac
case "$1 $2" in
  "auth status") exit 0 ;;
  "run list") echo "100 ${STUB_CI_STATUS:-completed}" ;;
  "run view")
    case "$3 $7" in
      "2"*" headSha") echo "${STUB_DISPATCH_SHA:-$(cat "${STUB_STATE}/sha-$3")}" ;;
      2*) echo "completed ${STUB_DISPATCH_CONCLUSION:-success}" ;;
      *) echo "${STUB_CI_CONCLUSION:-success}" ;;
    esac ;;
  "workflow run")
    # 引数は workflow run <file> --repo <repo> --ref <tag> ...。起動した run は 201 から順に番号を振り、
    # 成功するワークフローは Release を作る。
    echo "GH_REPO=${GH_REPO} $*" >>"${STUB_STATE}/dispatch-log"
    n=$(($(cat "${STUB_STATE}/dispatched" 2>/dev/null || echo 0) + 1))
    git ls-remote origin "refs/tags/$7" | cut -f 1 >"${STUB_STATE}/sha-$((200 + n))"
    echo "${n}" >"${STUB_STATE}/dispatched"
    [ -n "${STUB_DISPATCH_NO_URL:-}" ] || echo "https://github.com/${GH_REPO}/actions/runs/$((200 + n))"
    # STUB_DISPATCH_PARTIAL は、Release を作った後で失敗する run を表す。配布物（dist-<tag>）は成功した run だけが作る。
    if [ -n "${STUB_DISPATCH_PARTIAL:-}" ]; then
      echo "$7 false false" >"${STUB_STATE}/release-$7"
    elif [ "${STUB_DISPATCH_CONCLUSION:-success}" = success ]; then
      echo "$7 false false" >"${STUB_STATE}/release-$7"
      : >"${STUB_STATE}/dist-$7"
    fi ;;
  "release view")
    if [ -f "${STUB_STATE}/release-$3" ]; then cat "${STUB_STATE}/release-$3"; else echo "release not found" >&2; exit 1; fi ;;
  "release create") echo "$3 false false" >"${STUB_STATE}/release-$3" ;;
  *) echo "gh stub: unexpected: $*" >&2; exit 1 ;;
esac
EOF
chmod +x "${root}/bin/gh"

git_quiet() {
  git -c user.name=release-test -c user.email=release-test@example.invalid -c init.defaultBranch=main "$@" >/dev/null 2>&1
}

git_quiet init --bare "${root}/origin.git"
git_quiet clone "${root}/origin.git" "${root}/work"
cd "${root}/work"
git_quiet init --bare "${root}/evil.git"
commit_version() {
  echo "$1" >VERSION
  git add VERSION
  git_quiet commit -m "版 $1"
  git_quiet push origin HEAD:main
}
commit_version 0.0.1
git_quiet push origin "HEAD:refs/tags/v0.0.1"
commit_version 0.0.2

# 引数（$1）は release.sh が渡すので、ここでは展開しない。
# shellcheck disable=SC2016
run_release() {
  env PATH="${root}/bin:${PATH}" LC_ALL="${utf8_locale}" LANG="${utf8_locale}" GH_REPO="${TEST_GH_REPO:-owner/repo}" \
    RELEASE_TEST_REMOTE_URL="${root}/origin.git" RELEASE_TEST_REMOTE_REPO=owner/repo \
    STUB_STATE="${root}" RELEASE_VERSION_CMD="${TEST_VERSION_CMD-git show \"\$1:VERSION\"}" RELEASE_VERIFY_CMD="${TEST_VERIFY_CMD:-echo \"verified \$1\"}" \
    RELEASE_PUBLISH_CMD="${TEST_PUBLISH_CMD:-}" \
    "${test_bash}" "${script}" "$@" 2>&1
}

# 指定した秒数以内に終わったかを確かめる。
expect_within() {
  local name="$1" limit="$2" started="$3" elapsed
  elapsed=$(($(date +%s) - started))
  if [ "${elapsed}" -gt "${limit}" ]; then
    echo "FAIL: ${name} が ${elapsed} 秒かかった（上限 ${limit} 秒）"
    failures=$((failures + 1))
  fi
}

# expect <名前> <期待する終了コード> <出力に含まれるべき文字列> -- <release.sh の引数>
expect() {
  local name="$1" want_status="$2" want_text="$3" out status=0
  shift 4
  out="$(run_release "$@")" || status=$?
  if [ "${status}" -ne "${want_status}" ] || [[ "${out}" != *"${want_text}"* ]]; then
    echo "FAIL: ${name}（終了コード ${status}、期待 ${want_status}）"
    printf '%s\n' "${out}" | sed 's/^/  /'
    failures=$((failures + 1))
  else
    echo "ok: ${name}"
  fi
}

remote_tag() {
  git ls-remote --tags origin "refs/tags/$1" "refs/tags/$1^{}"
}

expect "不正な版の形式" 1 "vX.Y.Z の形式" -- 0.0.2
expect "最新の tag より古い版" 1 "より新しくない" -- v0.0.0
expect "埋め込まれた版の不一致" 1 "埋め込まれた版が 0.0.2" -- v0.0.3
STUB_CI_CONCLUSION=failure expect "CI の失敗" 1 "success ではない: failure" -- v0.0.2
TEST_GH_REPO=other/repo expect "GH_REPO と origin の食い違い" 1 "一致しない" -- v0.0.2
started=$(date +%s)
STUB_CI_STATUS=in_progress RELEASE_CI_TIMEOUT=2 expect "CI の待ちの上限" 1 "以内に終わらない" -- v0.0.2
expect_within "CI の待ちの上限" 6 "${started}"
started=$(date +%s)
STUB_GH_SLEEP=30 RELEASE_CI_TIMEOUT=1 expect "遅い gh と待ちの上限" 1 "以内に取得できない" -- v0.0.2
expect_within "遅い gh と待ちの上限" 3 "${started}"
expect "dry-run" 0 "tag と Release は作っていない" -- v0.0.2 --dry-run
if [ -n "$(git tag -l)" ] || [ -n "$(remote_tag v0.0.2)" ]; then
  echo "FAIL: dry-run が tag を作った"
  failures=$((failures + 1))
fi

echo dirty >untracked.txt
expect "作業ツリーに変更がある" 1 "未コミットの変更" -- v0.0.2
rm untracked.txt

expect "公開" 0 "verified v0.0.2" -- v0.0.2
if [ "$(remote_tag v0.0.2)" != "$(git rev-parse HEAD)	refs/tags/v0.0.2" ] || [ -n "$(git tag -l)" ]; then
  echo "FAIL: origin の tag が確かめたコミットを指す軽量 tag ではない、またはローカルの tag が作られた"
  failures=$((failures + 1))
fi
expect "公開済みからの再実行" 0 "続きから進める" -- v0.0.2

# tag は push 済みで Release がない状態からの再開。main が先へ進んでいても tag のコミットで続ける。
commit_version 0.0.3
git_quiet push origin "HEAD:refs/tags/v0.0.3"
git_quiet commit --allow-empty -m "後続"
git_quiet push origin HEAD:main
expect "Release がない状態からの再開" 0 "verified v0.0.3" -- v0.0.3
[ -f "${root}/release-v0.0.3" ] || { echo "FAIL: 再開で Release が作られていない"; failures=$((failures + 1)); }
echo "v0.0.3 true false" >"${root}/release-v0.0.3"
expect "draft の Release" 1 "正式に公開されていない" -- v0.0.3
echo "v0.0.3 false true" >"${root}/release-v0.0.3"
expect "prerelease の Release" 1 "正式に公開されていない" -- v0.0.3 --dry-run
git_quiet push origin "HEAD:refs/tags/v0.0.6"
expect "push 済みの tag の版の不一致" 1 "埋め込まれた版が 0.0.3" -- v0.0.6

git_quiet tag -a v0.0.4 -m 注釈 HEAD
git_quiet push origin refs/tags/v0.0.4
git_quiet tag -d v0.0.4
expect "注釈付き tag" 1 "注釈付き tag" -- v0.0.4

git_quiet push origin "HEAD^{tree}:refs/tags/v0.0.5"
expect "コミット以外を指す tag" 1 "コミット以外" -- v0.0.5

git switch -q -c other
expect "main 以外のブランチ" 1 "main ブランチで実行する" -- v0.0.9
git switch -q main

# origin の送信先・取得先の書き換え。どれも tag を送らずに止まり、別のリポジトリへ何も送らない。
commit_version 0.0.7
expect_no_tag_sent() {
  if [ -n "$(git ls-remote --tags "${root}/evil.git")" ] || [ -n "$(remote_tag v0.0.7)" ]; then
    echo "FAIL: $1 で tag が送られた"
    failures=$((failures + 1))
  fi
}
git config remote.origin.pushurl "${root}/evil.git"
expect "別のリポジトリへの pushurl" 1 "origin の取得先・送信先" -- v0.0.7
expect_no_tag_sent "別のリポジトリへの pushurl"
git config --add remote.origin.pushurl "${root}/origin.git"
expect "複数の pushurl の 1 つが別のリポジトリ" 1 "origin の取得先・送信先" -- v0.0.7
expect_no_tag_sent "複数の pushurl"
git config --unset-all remote.origin.pushurl
git config "url.${root}/evil.git.pushInsteadOf" "${root}/origin.git"
expect "pushInsteadOf による書き換え" 1 "origin の取得先・送信先" -- v0.0.7
expect_no_tag_sent "pushInsteadOf"
git config --unset "url.${root}/evil.git.pushInsteadOf"
git config "url.${root}/evil.git.insteadOf" "${root}/origin.git"
expect "insteadOf による書き換え" 1 "origin の取得先・送信先" -- v0.0.7
expect_no_tag_sent "insteadOf"
git config --unset "url.${root}/evil.git.insteadOf"
expect "書き換えを外した後の公開" 0 "verified v0.0.7" -- v0.0.7

# 既存の release ワークフローを起動して公開する。tag の上で起動し、run の結果と Release を確かめる。
# shellcheck disable=SC2016
dispatch_cmd='bash "'"${release_dir}"'/release-dispatch.sh" "$1" "$3" release.yml -f version="$1"'
commit_version 0.0.8
TEST_PUBLISH_CMD="${dispatch_cmd}" STUB_DISPATCH_CONCLUSION=failure expect "release ワークフローの失敗" 1 "success ではない: failure" -- v0.0.8
[ ! -f "${root}/release-v0.0.8" ] || { echo "FAIL: 失敗した run で Release が作られた"; failures=$((failures + 1)); }
TEST_PUBLISH_CMD="${dispatch_cmd}" expect "release ワークフローの再起動による公開" 0 "verified v0.0.8" -- v0.0.8
if ! grep -q "^GH_REPO=owner/repo workflow run release.yml --repo owner/repo --ref v0.0.8 -f version=v0.0.8$" "${root}/dispatch-log" ||
  [ "$(wc -l <"${root}/dispatch-log")" -ne 2 ]; then
  echo "FAIL: release ワークフローの起動の引数が想定と違う"
  sed 's/^/  /' "${root}/dispatch-log"
  failures=$((failures + 1))
fi
TEST_PUBLISH_CMD="${dispatch_cmd}" expect "release ワークフローの公開済みからの再実行" 0 "作成済み" -- v0.0.8
[ "$(wc -l <"${root}/dispatch-log")" -eq 2 ] || { echo "FAIL: 公開済みで release ワークフローを起動した"; failures=$((failures + 1)); }

# 起動先を変える引数は受け付けない。run は gh workflow run が返す URL でだけ特定する。
commit_version 0.0.9
# shellcheck disable=SC2016
TEST_PUBLISH_CMD='bash "'"${release_dir}"'/release-dispatch.sh" "$1" "$3" release.yml --ref main' \
  expect "release ワークフローの起動先を変える引数" 1 "入力の指定" -- v0.0.9
TEST_PUBLISH_CMD="${dispatch_cmd}" STUB_DISPATCH_NO_URL=1 STUB_DISPATCH_CONCLUSION=failure \
  expect "run の URL が返らない" 1 "URL を返さない" -- v0.0.9
TEST_PUBLISH_CMD="${dispatch_cmd}" STUB_DISPATCH_SHA=0000000 STUB_DISPATCH_CONCLUSION=failure \
  expect "別のコミットで動いた run" 1 "確かめたコミット" -- v0.0.9
TEST_PUBLISH_CMD="${dispatch_cmd}" expect "URL の run による公開" 0 "verified v0.0.9" -- v0.0.9

# 版の埋め込みがないリポジトリは、版の一致を確かめずに公開する（VERSION は 0.0.9 のまま）。
git_quiet commit --allow-empty -m "版の埋め込みなし"
git_quiet push origin HEAD:main
expect "版の埋め込みの確認あり" 1 "埋め込まれた版が 0.0.9" -- v0.0.10
# push.followTags が有効でも、手元の注釈付き tag を一緒に送らない。
git config push.followTags true
git_quiet tag -a extra -m 注釈 HEAD
TEST_VERSION_CMD="" expect "版の埋め込みの確認なし" 0 "verified v0.0.10" -- v0.0.10
if [ -n "$(remote_tag extra)" ]; then
  echo "FAIL: 指定していない tag を送った"
  failures=$((failures + 1))
fi
git_quiet tag -d extra
git config --unset push.followTags

# push 済みの tag からの再開でも、main に含まれないコミットは公開しない。
git switch -q -c side
git_quiet commit --allow-empty -m "main にないコミット"
git_quiet push origin "HEAD:refs/tags/v0.0.20"
git switch -q main
TEST_VERSION_CMD="" expect "main に含まれない tag からの再開" 1 "origin/main に含まれない" -- v0.0.20

# Release を作った後で公開の手順が失敗した版は、再開で公開後の確認が失敗する間、公開をもう一度呼ぶ。
# shellcheck disable=SC2016
dist_verify='test -f "${STUB_STATE}/dist-$1" && echo "verified $1"'
dispatches() { wc -l <"${root}/dispatch-log" | tr -d ' '; }
TEST_VERSION_CMD="" TEST_PUBLISH_CMD="${dispatch_cmd}" TEST_VERIFY_CMD="${dist_verify}" STUB_DISPATCH_PARTIAL=1 STUB_DISPATCH_CONCLUSION=failure \
  expect "Release を作った後で失敗した run" 1 "success ではない: failure" -- v0.0.21
[ -f "${root}/release-v0.0.21" ] || { echo "FAIL: 途中で失敗する run の Release がない"; failures=$((failures + 1)); }
before="$(dispatches)"
TEST_VERSION_CMD="" TEST_PUBLISH_CMD="${dispatch_cmd}" TEST_VERIFY_CMD="${dist_verify}" \
  expect "途中失敗の dry-run" 0 "失敗すれば公開（RELEASE_PUBLISH_CMD）をもう一度呼ぶ" -- v0.0.21 --dry-run
TEST_VERSION_CMD="" TEST_PUBLISH_CMD="${dispatch_cmd}" TEST_VERIFY_CMD="${dist_verify}" \
  expect "途中失敗からの再開で公開をもう一度呼ぶ" 0 "verified v0.0.21" -- v0.0.21
[ "$(dispatches)" -eq $((before + 1)) ] || { echo "FAIL: 再開で release ワークフローを 1 回起動していない"; failures=$((failures + 1)); }
[ "$(remote_tag v0.0.21)" = "$(git rev-parse HEAD)	refs/tags/v0.0.21" ] || { echo "FAIL: 再開で tag が変わった"; failures=$((failures + 1)); }
TEST_VERSION_CMD="" TEST_PUBLISH_CMD="${dispatch_cmd}" TEST_VERIFY_CMD="${dist_verify}" \
  expect "確認が通る公開済みからの再実行" 0 "verified v0.0.21" -- v0.0.21
[ "$(dispatches)" -eq $((before + 1)) ] || { echo "FAIL: 確認が通る公開済みで release ワークフローを起動した"; failures=$((failures + 1)); }

# 公開後の確認の失敗は、再実行の案内を出して止まる。既定の公開は作成済みの Release をやり直さない。
git_quiet commit --allow-empty -m "公開後の確認の失敗"
git_quiet push origin HEAD:main
TEST_VERSION_CMD="" TEST_VERIFY_CMD="${dist_verify}" expect "公開後の確認の失敗の案内" 1 "同じ版で再実行する（mise run release -- v0.0.22）" -- v0.0.22
TEST_VERSION_CMD="" TEST_VERIFY_CMD="${dist_verify}" expect "既定の公開で確認が失敗する再開" 1 "GitHub で直してから再実行する" -- v0.0.22

# release-verify-go.sh は、Go の場所を決める処理も期限の中で行う。
mkdir -p "${root}/gobin" "${root}/gomod"
printf '#!/bin/sh\nsleep 30\n' >"${root}/gobin/go"
chmod +x "${root}/gobin/go"
git_quiet init "${root}/gomod"
echo "module example.com/m" >"${root}/gomod/go.mod"
started=$(date +%s)
out="$(cd "${root}/gomod" && env PATH="${root}/gobin:${PATH}" RELEASE_PROXY_TIMEOUT=1 \
  "${test_bash}" "${release_dir}/release-verify-go.sh" v0.0.1 cmd/m 2>&1)" && status=0 || status=$?
if [ "${status}" -eq 0 ] || [[ "${out}" != *"Go の場所を 1 秒以内に決められない"* ]]; then
  echo "FAIL: 遅い go env の上限（終了コード ${status}）"
  printf '%s\n' "${out}" | sed 's/^/  /'
  failures=$((failures + 1))
else
  echo "ok: 遅い go env の上限"
fi
expect_within "遅い go env の上限" 3 "${started}"

# run_until_deadline は、上限で孫のプロセスまで止め、$(...) で呼んだ側を待たせない。
started=$(date +%s)
# shellcheck disable=SC2016
out="$("${test_bash}" -c '. "$1"; deadline_start 1; run_until_deadline sh -c "sh -c \"sleep 37; :\"; :"' release \
  "${release_dir}/release-lib.sh" 2>&1)" && status=0 || status=$?
if [ "${status}" -eq 0 ] || pgrep -f "sleep 37" >/dev/null; then
  echo "FAIL: 上限で孫のプロセスを止める（終了コード ${status}）"
  printf '%s\n' "${out}" | sed 's/^/  /'
  failures=$((failures + 1))
else
  echo "ok: 上限で孫のプロセスを止める"
fi
expect_within "上限で孫のプロセスを止める" 3 "${started}"

# TERM を無視する子孫も KILL で止め、上限を超えたことを 124 で返す。親は TERM で先に終わる。
started=$(date +%s)
# shellcheck disable=SC2016
out="$("${test_bash}" -c '. "$1"; deadline_start 1; run_until_deadline sh -c "(trap \"\" TERM; sleep 38; :) & wait"' release \
  "${release_dir}/release-lib.sh" 2>&1)" && status=0 || status=$?
if [ "${status}" -ne 124 ] || pgrep -f "sleep 38" >/dev/null; then
  echo "FAIL: TERM を無視するコマンドの上限（終了コード ${status}）"
  failures=$((failures + 1))
else
  echo "ok: TERM を無視するコマンドの上限"
fi
expect_within "TERM を無視するコマンドの上限" 5 "${started}"

# shellcheck disable=SC2016
echo "release-test: bash=$("${test_bash}" -c 'echo "${BASH_VERSION}"') locale=${utf8_locale}"
[ "${failures}" -eq 0 ] || { echo "release-test: ${failures} 件失敗" >&2; exit 1; }
