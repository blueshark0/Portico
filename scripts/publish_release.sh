#!/usr/bin/env bash
set -euo pipefail

if ! command -v gh >/dev/null 2>&1; then
  echo "gh CLI is required. Install from https://cli.github.com/" >&2
  exit 1
fi

if [ $# -lt 1 ]; then
  echo "Usage: scripts/publish_release.sh <tag> [notes-file]" >&2
  exit 1
fi

TAG="$1"
NOTES="${2:-RELEASE_NOTES.md}"

if [ ! -f "$NOTES" ]; then
  echo "Release notes file '$NOTES' not found" >&2
  exit 1
fi

# 与发布工作流保持一致，此脚本只打包 Linux x86_64 产物。
if [ "$(uname -m)" != "x86_64" ]; then
  echo "Linux release packages must be built on x86_64, got $(uname -m)" >&2
  exit 1
fi

perl -0pi -e "s/const\\s+AppVersion\\s*=\\s*\"[^\"]*\"/const AppVersion = \"$TAG\"/" version_service.go

# 使用发布标签作为包版本，便于 deb 和 rpm 识别升级。
sed -i "s/^version: .*/version: \"${TAG#v}\"/" build/linux/nfpm/nfpm.yaml

echo "==> Building Linux amd64"
env ARCH=amd64 GOARCH=amd64 \
  GIT_COMMITTER_NAME="${GIT_COMMITTER_NAME:-$(git config user.name)}" \
  GIT_COMMITTER_EMAIL="${GIT_COMMITTER_EMAIL:-$(git config user.email)}" \
  wails3 task package ${BUILD_OPTS:-}

mv bin/*.AppImage bin/portico-linux-amd64.AppImage
mv bin/Portico.deb bin/portico-linux-amd64.deb
mv bin/Portico.rpm bin/portico-linux-amd64.rpm
mv bin/Portico.pkg.tar.zst bin/portico-linux-amd64.pkg.tar.zst

ASSETS=(
  "bin/portico-linux-amd64.AppImage"
  "bin/portico-linux-amd64.deb"
  "bin/portico-linux-amd64.rpm"
  "bin/portico-linux-amd64.pkg.tar.zst"
)

for asset in "${ASSETS[@]}"; do
  [ -e "$asset" ] || { echo "Missing asset: $asset" >&2; exit 1; }
  echo "  asset: $asset"
done
