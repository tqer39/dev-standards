#!/usr/bin/env bash
# main の HEAD を検証してから tag と GitHub Release を作る、リポジトリに依存しない公開手順。
# tag は ruleset で付け替え・削除できないため、作る前の確認を厚くし、
# 途中で止まったら同じコマンドの再実行で続きから進める。
#
# 使い方: scripts/release.sh vX.Y.Z [--dry-run]
#   通常は mise run release -- vX.Y.Z [--dry-run] から呼ぶ。
#
# リポジトリ固有の部分は環境変数で差し替える（mise task の env に書く）。
#   RELEASE_CI_WORKFLOW    確かめる CI のワークフローのファイル名（既定 ci.yml）
#   RELEASE_CI_JOB         成功を求める集約ジョブ名（既定 workflow-result）
#   RELEASE_CI_TIMEOUT     CI の走行中に待つ上限秒数（既定 2700）
#   RELEASE_VERSION_CMD    対象コミット（$1）に埋め込まれた版を X.Y.Z で出力するコマンド。
#                          空なら版の埋め込みを確かめない（tag から版が決まる場合）。
#   RELEASE_PUBLISH_CMD    tag（$1）、前の tag（$2）、コミット（$3）を受けて Release を作るコマンド。
#                          空なら gh release create で作る。既存の release ワークフローを
#                          workflow_dispatch で起動する場合などに差し替える。
#   GH_REPO                GitHub のリポジトリ（owner/name）。空なら origin から決める。
#   RELEASE_VERIFY_CMD     公開後に tag（$1）を受けて利用先からの取得を確かめるコマンド。空なら省く。
set -euo pipefail

usage() {
  echo "usage: scripts/release.sh vX.Y.Z [--dry-run]" >&2
  exit 2
}

tag=""
dry_run=false
for arg in "$@"; do
  case "$arg" in
    --dry-run) dry_run=true ;;
    -*) usage ;;
    *) [ -z "$tag" ] || usage; tag="$arg" ;;
  esac
done
[ -n "$tag" ] || usage

ci_workflow="${RELEASE_CI_WORKFLOW:-ci.yml}"
ci_job="${RELEASE_CI_JOB:-workflow-result}"
ci_timeout="${RELEASE_CI_TIMEOUT:-2700}"
version_cmd="${RELEASE_VERSION_CMD:-}"
publish_cmd="${RELEASE_PUBLISH_CMD:-}"
verify_cmd="${RELEASE_VERIFY_CMD:-}"

fail() {
  echo "release: 中止: $*" >&2
  exit 1
}
info() {
  echo "release: $*"
}

cd "$(git rev-parse --show-toplevel)"

[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "版は vX.Y.Z の形式で指定する: $tag"
version="${tag#v}"

gh auth status >/dev/null 2>&1 || fail "gh が認証されていない（gh auth login）"
repo="${GH_REPO:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}" || fail "origin の GitHub リポジトリを特定できない"

# 既存の tag は付け替えできないので、ローカルと食い違う tag があればここで止まる。
git fetch --quiet --tags origin main || fail "origin から main と tag を取得できない（ローカルの tag が origin と食い違っていないか確認する）"

version_tags() {
  git ls-remote --tags --refs origin 'v*' | sed -n 's#^[0-9a-f]*\trefs/tags/\(v[0-9]*\.[0-9]*\.[0-9]*\)$#\1#p' | sort -V
}

# 注釈付きでも軽量でも、tag が指すコミットを返す。
remote_tag_commit() {
  git ls-remote --tags origin "refs/tags/$1" "refs/tags/$1^{}" | awk '{ c = $1 } $2 ~ /\^\{\}$/ { p = $1 } END { print (p != "" ? p : c) }'
}

check_embedded_version() {
  local embedded
  [ -n "$version_cmd" ] || return 0
  embedded="$(bash -c "$version_cmd" release "$1")" || fail "埋め込まれた版を読めない（RELEASE_VERSION_CMD）"
  [ "$embedded" = "$version" ] || fail "埋め込まれた版が ${embedded:-空}。$version に上げたコミットを main に push してから実行する"
  info "埋め込まれた版: $embedded"
}

# CI ワークフローの push イベントの最新の実行で、集約ジョブが success であることを確かめる。
# 走行中なら RELEASE_CI_TIMEOUT 秒まで待つ。
check_ci() {
  local sha="$1" waited=0 run status conclusion
  while :; do
    run="$(gh run list --repo "$repo" --workflow "$ci_workflow" --event push --commit "$sha" --limit 20 \
      --json databaseId,status,createdAt --jq 'sort_by(.createdAt) | last | select(. != null) | "\(.databaseId) \(.status)"')"
    [ -n "$run" ] || fail "$sha に対する CI（$ci_workflow、push）の実行がない。main へ push したコミットか確認する"
    status="${run#* }"
    [ "$status" = completed ] && break
    if [ "$waited" -ge "$ci_timeout" ]; then
      fail "CI（run ${run%% *}）が ${ci_timeout} 秒以内に終わらない。終わってから再実行する"
    fi
    info "CI（run ${run%% *}）が $status。終わるまで待つ（${waited}/${ci_timeout} 秒）"
    sleep 30
    waited=$((waited + 30))
  done
  conclusion="$(gh run view "${run%% *}" --repo "$repo" --json jobs --jq ".jobs[] | select(.name == \"$ci_job\") | .conclusion")"
  [ "$conclusion" = success ] || fail "CI（run ${run%% *}）の $ci_job が success ではない: ${conclusion:-なし}"
  info "CI: run ${run%% *} の $ci_job は success"
}

release_exists() {
  gh release view "$tag" --repo "$repo" >/dev/null 2>&1
}

# 既定の公開方法。前の tag からのコミット一覧をリリースノートにする。
gh_release_create() {
  local previous="$2" target="$3" notes latest_flag=--latest
  notes="$(mktemp)"
  if [ -n "$previous" ]; then
    { echo "## 変更"; echo; git log --no-merges --format='- %s (%h)' "$previous..$target"; echo; echo "前の版: $previous"; } >"$notes"
  else
    echo "初回の公開。" >"$notes"
  fi
  [ "$(version_tags | tail -n 1)" = "$tag" ] || latest_flag=--latest=false
  gh release create "$tag" --repo "$repo" --verify-tag --title "$tag" --notes-file "$notes" "$latest_flag"
  rm -f "$notes"
}

latest="$(version_tags | tail -n 1)"
target="$(remote_tag_commit "$tag")"

if [ -n "$target" ]; then
  # tag は push 済み。付け替えられないので、その tag が指すコミットで続きを進める。
  info "$tag は origin に push 済み（$target）。続きから進める"
  check_embedded_version "$target"
  check_ci "$target"
else
  # ここから先で tag を作る。作った後は直せないので、すべての確認をここで済ませる。
  if [ -n "$latest" ]; then
    [ "$(printf '%s\n%s\n' "$latest" "$tag" | sort -V | tail -n 1)" = "$tag" ] || fail "$tag が最新の tag $latest より新しくない"
  fi
  info "版: $tag（最新の tag: ${latest:-なし}）"

  [ "$(git branch --show-current)" = main ] || fail "main ブランチで実行する（現在: $(git branch --show-current || true)）"
  [ -z "$(git status --porcelain)" ] || fail "作業ツリーに未コミットの変更がある"
  target="$(git rev-parse HEAD)"
  [ "$target" = "$(git rev-parse origin/main)" ] || fail "HEAD が origin/main と一致しない（push または pull する）"
  info "対象コミット: $target（main = origin/main）"

  check_embedded_version "$target"

  if local_commit="$(git rev-parse -q --verify "refs/tags/$tag^{commit}")"; then
    [ "$local_commit" = "$target" ] || fail "ローカルの tag $tag が別のコミット（$local_commit）を指している"
  fi

  check_ci "$target"
fi

if $dry_run; then
  if [ -n "$(remote_tag_commit "$tag")" ]; then
    info "dry-run: tag は作成済み"
  else
    info "dry-run: tag $tag を $target に作って push する"
  fi
  if release_exists; then
    info "dry-run: GitHub Release $tag は作成済み"
  else
    info "dry-run: GitHub Release $tag を作る"
  fi
  [ -z "$verify_cmd" ] || info "dry-run: 公開後の確認（RELEASE_VERIFY_CMD）を実行する"
  info "dry-run: 確認だけで終了した。tag と Release は作っていない"
  exit 0
fi

if [ -z "$(remote_tag_commit "$tag")" ]; then
  git rev-parse -q --verify "refs/tags/$tag" >/dev/null || git tag "$tag" "$target"
  git push origin "refs/tags/$tag"
  info "tag $tag を push した"
fi
# 確認の後に別の実行が同じ tag を別のコミットへ作っていたら、確認していないコミットを公開しない。
pushed="$(remote_tag_commit "$tag")"
[ "$pushed" = "$target" ] || fail "origin の tag $tag が確認したコミット $target ではなく ${pushed:-なし} を指している"

if release_exists; then
  info "GitHub Release $tag は作成済み"
else
  git fetch --quiet origin "refs/tags/$tag"
  previous="$(version_tags | awk -v t="$tag" '$0 == t { print prev; exit } { prev = $0 }')"
  if [ -n "$publish_cmd" ]; then
    bash -c "$publish_cmd" release "$tag" "$previous" "$target"
  else
    gh_release_create "$tag" "$previous" "$target"
  fi
  release_exists || fail "GitHub Release $tag を確認できない。作成を待ってから再実行する"
  info "GitHub Release $tag を作った"
fi

if [ -n "$verify_cmd" ]; then
  bash -c "$verify_cmd" release "$tag"
fi
info "$tag の公開を確かめた"
