#!/usr/bin/env bash
# 打包正式 Release（与 build-preview.sh 同款流程，版本号取 v* tag）。
# 用法: build-release.sh <tag> <40-character-commit-sha>
set -euo pipefail

TAG="${1:-}"
COMMIT_SHA="${2:-}"
if [[ ! "${TAG}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]]; then
  echo "usage: $0 <vX.Y.Z tag> <40-character-commit-sha>" >&2
  exit 2
fi
if [[ ! "${COMMIT_SHA}" =~ ^[0-9a-f]{40}$ ]]; then
  echo "usage: $0 <vX.Y.Z tag> <40-character-commit-sha>" >&2
  exit 2
fi

SHORT_SHA="${COMMIT_SHA:0:7}"
BUILD_NUM_TS="$(date -u +%Y%m%d%H%M%S)"
BUILD_TS="$(date -u +%Y%m%dT%H%M%SZ)"
VERSION="${TAG}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"
export CGO_ENABLED=0

# Optional offline tools must be either complete or absent.
OFFLINE_COUNT=0
for command in import-character local-membership local-launcher; do
  if [[ -f "cmd/${command}/main.go" ]]; then
    OFFLINE_COUNT=$((OFFLINE_COUNT + 1))
  fi
done
if [[ "${OFFLINE_COUNT}" != "0" && "${OFFLINE_COUNT}" != "3" ]]; then
  echo "incomplete offline tools: expected all three commands" >&2
  exit 2
fi
if [[ -z "${WITH_OFFLINE_TOOLS:-}" ]]; then
  if [[ "${OFFLINE_COUNT}" == "3" ]]; then
    WITH_OFFLINE_TOOLS=1
  else
    WITH_OFFLINE_TOOLS=0
  fi
fi
if [[ "${WITH_OFFLINE_TOOLS}" == "1" && "${OFFLINE_COUNT}" != "3" ]]; then
  echo "offline build requested but offline commands are missing" >&2
  exit 2
fi

DIST="${ROOT}/dist/release/${VERSION}"
PACKAGE_NAME="RF4-Sheep-Village-Server-${VERSION}-windows-amd64"
STAGE="${DIST}/${PACKAGE_NAME}"
ASSET_NAME="${PACKAGE_NAME}.zip"
ASSET_PATH="${DIST}/${ASSET_NAME}"
RELEASE_NOTES="${DIST}/release-notes.md"

rm -rf "${DIST}"
mkdir -p "${STAGE}/bin" "${STAGE}/certs"

echo "Building ${VERSION} from ${COMMIT_SHA}"
LDFLAGS="-s -w -X 'rf4server/internal/buildinfo.Version=${VERSION}' -X 'rf4server/internal/buildinfo.BuildTs=${BUILD_NUM_TS}' -X 'rf4server/internal/buildinfo.GitCommit=${SHORT_SHA}' -X 'rf4server/internal/buildinfo.SourceDir=${ROOT}'"
for command in gateway gameserver seed; do
  GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" \
    -o "${STAGE}/bin/${command}.exe" "./cmd/${command}"
done
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS} -H=windowsgui" \
  -o "${STAGE}/bin/launcher.exe" ./cmd/launcher

if [[ "${WITH_OFFLINE_TOOLS:-0}" == "1" ]]; then
  for command in import-character local-membership; do
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" \
      -o "${STAGE}/bin/${command}.exe" "./cmd/${command}"
  done
  GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS} -H=windowsgui" \
    -o "${STAGE}/启动游戏.exe" ./cmd/local-launcher
fi

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -sha256 -nodes \
  -keyout "${STAGE}/certs/server.key" -out "${STAGE}/certs/server.crt" \
  -days 3650 -subj "/CN=api.rf4game.ru" \
  -addext "subjectAltName=DNS:api.rf4game.ru,DNS:localhost,IP:127.0.0.1" >/dev/null 2>&1
chmod 600 "${STAGE}/certs/server.key"

sed \
  -e 's/replace-with-shared-random-secret/local-development-tunnel-psk/g' \
  -e 's/replace-with-long-random-secret/local-development-jwt-secret/g' \
  -e 's/replace-with-strong-password/admin123/g' \
  config.example.yaml > "${STAGE}/config.yaml"

python3 tools/stage_preview.py "${STAGE}"

# 制品内自带的 version.json：结构与仓库根完全一致（schema/stable/preview），
# 只把本次构建写进 stable 通道，根文件里另一个通道原样带过去。
python3 - "${VERSION}" "${BUILD_NUM_TS}" "${ASSET_NAME}" "${ROOT}/version.json" "${STAGE}/version.json" <<'PY'
import json, os, sys
from datetime import datetime, timezone

version, build_ts, asset_name, src, dst = sys.argv[1:6]
base = "https://github.com/" + os.environ.get("GITHUB_REPOSITORY", "6x6m6x/RF4-Sheep-Village-Server")
with open(src, encoding="utf-8") as f:
    data = json.load(f)
if data.get("schema") != 1:
    raise SystemExit(f"unexpected schema in {src}: {data.get('schema')!r}")
# 字段集合与顺序不能变：客户端按仓库根那份结构解析。
data["stable"] = {
    "version": version,
    "build_ts": build_ts,
    "released_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "notes_url": f"{base}/releases/tag/{version}",
    "download_url": f"{base}/releases/latest",
    "download_mirror_url": (
        "https://gh-proxy.com/" + base + f"/releases/download/{version}/{asset_name}"
    ),
}
with open(dst, "w", encoding="utf-8") as f:
    json.dump(data, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY

cat > "${STAGE}/QUICKSTART.txt" <<EOF
RF4 Sheep Village Server ${VERSION} - Quick Start

Commit: ${COMMIT_SHA}
Supported client: 4.0.25034

This is a LAN server simulator. Trusted LAN clients can connect; do NOT expose
it to the public Internet.

1. Install the certificate
   Double-click certs\server.crt and choose "Install Certificate".
   Store it in "Current User" or "Local Computer", then place it in
   "Trusted Root Certification Authorities".
   The bundled certificate is for private LAN use only.

2. Edit hosts (on every client that connects)
   Edit as Administrator:
   C://Windows//System32//drivers//etc//hosts
   Add:
   127.0.0.1 api.rf4game.ru
   127.0.0.1 api.rf4game.com
   Use the server machine's LAN IP instead of 127.0.0.1 for remote clients.

3. Start the server
   Double-click "start-server.cmd", or run bin\launcher.exe.
   Control center: http://127.0.0.1:9500 (service control + admin panel)
   Default admin: admin / admin123

4. Notes
   - First start creates the data directory and imports static data.
   - Never share config.yaml, certs, or data.

EOF

printf '@echo off\r\ncd /d "%%~dp0"\r\nstart "" "bin\\launcher.exe"\r\n' > "${STAGE}/start-server.cmd"

cat > "${RELEASE_NOTES}" <<EOF
# RF4 Sheep Village Server ${VERSION}

- Branch: main
- Commit: ${COMMIT_SHA}
- Short commit: ${SHORT_SHA}
- Build time (UTC): ${BUILD_TS}
- Built by: GitHub Actions

## Package contents

- Windows x64 executables and launcher
- config.yaml and config.example.yaml
- server_data static assets
- certs for private LAN use
- README, LICENSE, NOTICE, docs
- QUICKSTART.txt, start-server.cmd
- version.json

## Feedback

- GitHub Issues: https://github.com/${GITHUB_REPOSITORY:-6x6m6x/RF4-Sheep-Village-Server}/issues

## Recent commits

$(git log --invert-grep --grep='^chore(release):'  --format='- @%h %s')
EOF

cp "${RELEASE_NOTES}" "${STAGE}/RELEASE_NOTES.md"

if [[ -e "${STAGE}/bin/admin.exe" ]]; then
  echo "refusing to package standalone admin.exe; admin is embedded in launcher" >&2
  exit 1
fi

if find "${STAGE}" -type f \( -name 'rf4server.db' -o -name '*.db-wal' -o -name '*.db-shm' \) | grep -q .; then
  echo "refusing to package runtime save files" >&2
  exit 1
fi

(cd "${DIST}" && zip -qr "${ASSET_NAME}" "${PACKAGE_NAME}")
ASSET_SHA256="$(sha256sum "${ASSET_PATH}" | awk '{print $1}')"

if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  {
    echo "version=${VERSION}"
    echo "build_ts=${BUILD_NUM_TS}"
    echo "asset_path=${ASSET_PATH}"
    echo "asset_name=${ASSET_NAME}"
    echo "asset_sha256=${ASSET_SHA256}"
    echo "release_notes=${RELEASE_NOTES}"
  } >> "${GITHUB_OUTPUT}"
fi

echo "PACKAGE=${ASSET_PATH}"
echo "SHA256=${ASSET_SHA256}"
