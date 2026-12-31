#!/usr/bin/env bash
set -euo pipefail

mode="${1:-}"
version="${2:-}"
tag="v${version}"

case "$mode" in
    check|publish) ;;
    *) echo '用法: release-git-tag.sh <check|publish> <版本>' >&2; exit 2 ;;
esac
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "自动 Git tag 需要 x.y.z 版本: $version" >&2
    exit 2
fi

branch="$(git symbolic-ref --quiet --short HEAD)" || {
    echo '自动 Git tag 需要当前处于分支上' >&2
    exit 2
}
if [[ -n "$(git status --porcelain --untracked-files=normal)" ]]; then
    echo '发布前须提交所有工作区改动，确保 tag 对应当前代码' >&2
    exit 2
fi
if git show-ref --verify --quiet "refs/tags/$tag"; then
    echo "本地 tag 已存在: $tag" >&2
    exit 2
fi
remote_tag="$(git ls-remote --tags origin "refs/tags/$tag")" || {
    echo "无法检查 origin 上的 tag: $tag" >&2
    exit 2
}
if [[ -n "$remote_tag" ]]; then
    echo "远端 tag 已存在: $tag" >&2
    exit 2
fi

if [[ "$mode" == publish ]]; then
    git push origin "HEAD:refs/heads/$branch"
    git tag -a "$tag" -m "Release $tag"
    git push origin "refs/tags/$tag"
fi
