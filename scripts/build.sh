#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${BIN_DIR:-"${ROOT_DIR}/bin"}"
VERSION="${VERSION:-"$(git -C "${ROOT_DIR}" describe --tags --dirty --always 2>/dev/null || echo dev)"}"
COMMIT="${COMMIT:-"$(git -C "${ROOT_DIR}" rev-parse --short HEAD 2>/dev/null || echo none)"}"
BUILT="${BUILT:-"$(date -u +%Y-%m-%dT%H:%M:%SZ)"}"

LDFLAGS="-s -w"
LDFLAGS="${LDFLAGS} -X github.com/ex2mple/FastDeploy/internal/version.Version=${VERSION}"
LDFLAGS="${LDFLAGS} -X github.com/ex2mple/FastDeploy/internal/version.Commit=${COMMIT}"
LDFLAGS="${LDFLAGS} -X github.com/ex2mple/FastDeploy/internal/version.Built=${BUILT}"

if [[ "${1:-}" == "release" ]]; then
  DIST_DIR="${ROOT_DIR}/dist"
  rm -rf "${DIST_DIR}" && mkdir -p "${DIST_DIR}"

  # fd (локальный CLI): darwin/linux × amd64/arm64
  for os in darwin linux; do
    for arch in amd64 arm64; do
      out="${DIST_DIR}/fd_${os}_${arch}"
      mkdir -p "${out}"
      CGO_ENABLED=0 GOOS="${os}" GOARCH="${arch}" go build -trimpath -ldflags "${LDFLAGS}" -o "${out}/fd" "${ROOT_DIR}/cmd/fd"
      cp "${out}/fd" "${out}/fast-deploy"
      tar -czf "${DIST_DIR}/fd_${VERSION}_${os}_${arch}.tar.gz" -C "${out}" fd fast-deploy
      rm -r "${out}"
    done
  done

  # fastdeployd (серверный агент): linux × amd64/arm64
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" go build -trimpath -ldflags "${LDFLAGS}" -o "${DIST_DIR}/fastdeployd_${VERSION}_linux_${arch}" "${ROOT_DIR}/cmd/fastdeployd"
  done

  (cd "${DIST_DIR}" && shasum -a 256 -- * > checksums.txt)
  echo "release artifacts in ${DIST_DIR}:" && ls -1 "${DIST_DIR}"
  exit 0
fi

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
