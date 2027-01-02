#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

TARGET_DIR="${TARGET_DIR:-${REPO_ROOT}/third_party/openlist}"
UPSTREAM_URL="${UPSTREAM_URL:-https://github.com/OpenListTeam/OpenList.git}"

if [ -z "${TARGET_DIR}" ] || [ "${TARGET_DIR}" = "/" ]; then
  echo "Invalid TARGET_DIR: ${TARGET_DIR}" >&2
  exit 1
fi

PATCH1="${REPO_ROOT}/patches/series/0001-s1-02-hooks-facade.patch"
PATCH2="${REPO_ROOT}/patches/series/0002-baidu-ctx-and-checkredirect.patch"

if [ ! -f "${PATCH1}" ] || [ ! -f "${PATCH2}" ]; then
  echo "Missing patch series files under ${REPO_ROOT}/patches/series/" >&2
  exit 1
fi

rm -rf "${TARGET_DIR}"
git -c core.autocrlf=false -c core.eol=lf clone --depth 1 --branch v4.2.10 "${UPSTREAM_URL}" "${TARGET_DIR}"
git -C "${TARGET_DIR}" config core.autocrlf false
git -C "${TARGET_DIR}" config core.eol lf
git -C "${TARGET_DIR}" config commit.gpgsign false
git -C "${TARGET_DIR}" -c core.autocrlf=false -c core.eol=lf checkout --detach 7c26f1012c2951441233dce4ef309753fc76165d
BASE_SHA="$(git -C "${TARGET_DIR}" rev-parse HEAD)"
test "${BASE_SHA}" = "7c26f1012c2951441233dce4ef309753fc76165d"

git -C "${TARGET_DIR}" -c core.autocrlf=false -c core.eol=lf apply --whitespace=nowarn < "${PATCH1}"
git -C "${TARGET_DIR}" add -A
GIT_AUTHOR_NAME="lcq3327" \
GIT_AUTHOR_EMAIL="200391359+lcq3327@users.noreply.github.com" \
GIT_AUTHOR_DATE="1796533944 +0800" \
GIT_COMMITTER_NAME="lcq3327" \
GIT_COMMITTER_EMAIL="200391359+lcq3327@users.noreply.github.com" \
GIT_COMMITTER_DATE="1796534004 +0800" \
git -C "${TARGET_DIR}" -c commit.gpgsign=false commit -q --no-verify -m "feat(rockpan): S1-02 add storage/setting hooks and rockpanfacade package"
HEAD1_SHA="$(git -C "${TARGET_DIR}" rev-parse HEAD)"
echo "Hydrated step 1 HEAD=${HEAD1_SHA}"
test "${HEAD1_SHA}" = "69fb77238273e2104fd9453ab5c31a124f50f5fc"

git -C "${TARGET_DIR}" -c core.autocrlf=false -c core.eol=lf apply --whitespace=nowarn < "${PATCH2}"
git -C "${TARGET_DIR}" add -A
GIT_AUTHOR_NAME="lcq3327" \
GIT_AUTHOR_EMAIL="200391359+lcq3327@users.noreply.github.com" \
GIT_AUTHOR_DATE="1798831880 +0000" \
GIT_COMMITTER_NAME="lcq3327" \
GIT_COMMITTER_EMAIL="200391359+lcq3327@users.noreply.github.com" \
GIT_COMMITTER_DATE="1798831880 +0000" \
git -C "${TARGET_DIR}" -c commit.gpgsign=false commit -q --no-verify -m "fix(rockpan): propagate ctx in baidu_netdisk and inject CheckRedirect in rockpanfacade"
HEAD2_SHA="$(git -C "${TARGET_DIR}" rev-parse HEAD)"
echo "Hydrated third_party/openlist HEAD=${HEAD2_SHA}"
test "${HEAD2_SHA}" = "7b1032564244b3038058fed015ceaf969fa0c93f"
