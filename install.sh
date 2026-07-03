#!/bin/sh
# FastDeploy installer: downloads the fd CLI from GitHub Releases.
#   curl -fsSL https://raw.githubusercontent.com/ex2mple/FastDeploy/main/install.sh | sh
# Options via env: FD_VERSION=v0.1.0 (default: latest), FD_INSTALL_DIR=/usr/local/bin
set -eu

REPO="ex2mple/FastDeploy"

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  BOLD="$(printf '\033[1m')"; GREEN="$(printf '\033[32m')"; RED="$(printf '\033[31m')"; RESET="$(printf '\033[0m')"
else
  BOLD=""; GREEN=""; RED=""; RESET=""
fi
say() { printf '%s\n' "$1"; }
ok() { say "${GREEN}✓${RESET} $1"; }
die() { say "${RED}✗${RESET} $1" >&2; exit 1; }

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$os" in
  darwin|linux) ;;
  *) die "unsupported OS: $os (fd supports macOS and Linux)" ;;
esac
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) die "unsupported architecture: $arch" ;;
esac

version="${FD_VERSION:-}"
if [ -z "$version" ]; then
  version="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)"
  [ -n "$version" ] || die "could not determine the latest release; pass FD_VERSION=vX.Y.Z"
fi

say "${BOLD}Installing FastDeploy ${version} (${os}/${arch})${RESET}"

url="https://github.com/${REPO}/releases/download/${version}/fd_${version}_${os}_${arch}.tar.gz"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL "$url" -o "$tmp/fd.tar.gz" || die "download failed: $url"
tar -xzf "$tmp/fd.tar.gz" -C "$tmp"

install_dir="${FD_INSTALL_DIR:-}"
if [ -z "$install_dir" ]; then
  if [ -w /usr/local/bin ]; then install_dir=/usr/local/bin; else install_dir="$HOME/.local/bin"; fi
fi
mkdir -p "$install_dir"
install -m 0755 "$tmp/fd" "$install_dir/fd"
install -m 0755 "$tmp/fast-deploy" "$install_dir/fast-deploy"

ok "installed $install_dir/fd and $install_dir/fast-deploy"
case ":$PATH:" in
  *":$install_dir:"*) ;;
  *) say "  add it to PATH:  export PATH=\"$install_dir:\$PATH\"" ;;
esac
say ""
say "${BOLD}Get started:${RESET}"
say "  cd your-project && fd init"
say "  fd server init root@your-server-ip"
say "  fd deploy production"
