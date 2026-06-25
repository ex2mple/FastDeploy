#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${BIN_DIR:-"${ROOT_DIR}/bin"}"
VERSION="${VERSION:-"$(git -C "${ROOT_DIR}" describe --tags --dirty --always 2>/dev/null || echo dev)"}"
COMMIT="${COMMIT:-"$(git -C "${ROOT_DIR}" rev-parse --short HEAD 2>/dev/null || echo none)"}"
BUILT="${BUILT:-"$(date -u +%Y-%m-%dT%H:%M:%SZ)"}"

LDFLAGS="-s -w"
LDFLAGS="${LDFLAGS} -X fastdeploy/internal/version.Version=${VERSION}"
LDFLAGS="${LDFLAGS} -X fastdeploy/internal/version.Commit=${COMMIT}"
LDFLAGS="${LDFLAGS} -X fastdeploy/internal/version.Built=${BUILT}"

mkdir -p "${BIN_DIR}"

echo "building fd ${VERSION} (${COMMIT}, ${BUILT})"
go build -trimpath -ldflags "${LDFLAGS}" -o "${BIN_DIR}/fd" "${ROOT_DIR}/cmd/fd"
go build -trimpath -ldflags "${LDFLAGS}" -o "${BIN_DIR}/fast-deploy" "${ROOT_DIR}/cmd/fast-deploy"

echo "building fastdeployd linux/amd64 ${VERSION} (${COMMIT}, ${BUILT})"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o "${BIN_DIR}/fastdeployd" "${ROOT_DIR}/cmd/fastdeployd"

"${BIN_DIR}/fd" version
if [[ "$(go env GOOS)/$(go env GOARCH)" == "linux/amd64" ]]; then
  "${BIN_DIR}/fastdeployd" version
else
  file "${BIN_DIR}/fastdeployd"
fi
