#!/usr/bin/env bash
#
# deploy.sh — build the bot from the local checkout and restart the service.
#
# This is the DEFAULT deploy path: compile from source with the Go toolchain
# already on the host. Works fully offline (after `git pull`), works even if
# CI is broken, and guarantees the running binary matches the checked-out
# commit.
#
# To deploy a pre-built binary from GitHub instead (latest release, a specific
# tag, or a PR artifact), see scripts/deploy-release.sh.
#
# Usage:
#   scripts/deploy.sh             # build + install + restart
#
# What it does:
#   1. go clean -cache            # drop the build cache (avoids stale-object
#                                  bugs; the Go toolchain will rebuild). We do
#                                  NOT pass -modcache, so downloaded modules
#                                  are reused and there is no re-download.
#   2. go build (CGO disabled, -trimpath, -ldflags="-s -w") -> bin/PyMouse
#   3. systemctl restart pymouse
#
set -euo pipefail

INSTALL_DIR="${PYMOUSE_INSTALL_DIR:-/root/PyMouse}"
BIN_PATH="${INSTALL_DIR}/bin/PyMouse"
GO_BIN_CONFIGURED="${GO_BIN+x}"
GO_BIN="${GO_BIN:-go}"

cd "$INSTALL_DIR"

if ! command -v "$GO_BIN" >/dev/null 2>&1; then
    if [[ -n "$GO_BIN_CONFIGURED" ]]; then
        echo "ERROR: Go executable '$GO_BIN' from GO_BIN was not found." >&2
        exit 1
    fi
    for candidate in "${GOROOT:-}/bin/go" /usr/local/go/bin/go /usr/bin/go /bin/go; do
        if [[ -n "$candidate" && -x "$candidate" ]]; then
            GO_BIN="$candidate"
            export PATH="$(dirname "$GO_BIN"):$PATH"
            break
        fi
    done
    if ! command -v "$GO_BIN" >/dev/null 2>&1; then
        echo "ERROR: 'go' not found on PATH or standard Go install locations (set GO_BIN to its full path)." >&2
        exit 1
    fi
fi

echo "==> Preparing YouTube dependencies..."
if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y curl unzip ffmpeg pipx
else
    echo "ERROR: apt-get is required to install ffmpeg and pipx." >&2
    exit 1
fi

pipx ensurepath >/dev/null 2>&1 || true
export PATH="$HOME/.local/bin:/root/.local/bin:$PATH"

if command -v pipx >/dev/null 2>&1; then
    pipx install --force 'yt-dlp[default]' >/dev/null
    pipx install --force gallery-dl >/dev/null
else
    echo "ERROR: pipx is not available after installation." >&2
    exit 1
fi

if [[ -x "$HOME/.local/bin/yt-dlp" ]]; then
    ln -sf "$HOME/.local/bin/yt-dlp" /usr/local/bin/yt-dlp
elif [[ -x "/root/.local/bin/yt-dlp" ]]; then
    ln -sf "/root/.local/bin/yt-dlp" /usr/local/bin/yt-dlp
fi

if [[ -x "$HOME/.local/bin/gallery-dl" ]]; then
    ln -sf "$HOME/.local/bin/gallery-dl" /usr/local/bin/gallery-dl
elif [[ -x "/root/.local/bin/gallery-dl" ]]; then
    ln -sf "/root/.local/bin/gallery-dl" /usr/local/bin/gallery-dl
fi

for command_name in yt-dlp gallery-dl ffmpeg ffprobe; do
    if ! command -v "$command_name" >/dev/null 2>&1; then
        echo "ERROR: '$command_name' is required by the media downloaders." >&2
        exit 1
    fi
done

if command -v deno >/dev/null 2>&1; then
    DENO_BIN="$(command -v deno)"
elif [[ -x "$HOME/.deno/bin/deno" ]]; then
    DENO_BIN="$HOME/.deno/bin/deno"
    ln -sf "$DENO_BIN" /usr/local/bin/deno
else
    curl -fsSL https://deno.land/install.sh | sh
    DENO_BIN="$HOME/.deno/bin/deno"
    ln -sf "$DENO_BIN" /usr/local/bin/deno
fi

export PATH="$(dirname "$DENO_BIN"):/usr/local/bin:$PATH"
echo "==> deno: $(deno --version | head -n 1); ffmpeg: $(ffmpeg -version | head -n 1); yt-dlp: $(yt-dlp --version)"

echo "==> HEAD: $(git -C "$INSTALL_DIR" rev-parse --short HEAD) $(git -C "$INSTALL_DIR" log -1 --format=%s)"

echo "==> Verifying Go module versions..."
"$GO_BIN" mod download
REQ_VERSION=$("$GO_BIN" list -m -f '{{.Version}}' github.com/imroc/req/v3)
QUIC_VERSION=$("$GO_BIN" list -m -f '{{.Version}}' github.com/quic-go/quic-go)
REQUIRED_QUIC_VERSION=$("$GO_BIN" mod graph | awk -v req="github.com/imroc/req/v3@$REQ_VERSION" '$1 == req && $2 ~ /^github.com\/quic-go\/quic-go@/ { sub(/^.*@/, "", $2); print $2; exit }')

echo "==> req/v3: $REQ_VERSION; quic-go selected: $QUIC_VERSION; required: ${REQUIRED_QUIC_VERSION:-unknown}"

if [[ -n "$REQUIRED_QUIC_VERSION" && "$QUIC_VERSION" != "$REQUIRED_QUIC_VERSION" ]]; then
    echo "==> Aligning quic-go with req/v3 requirement..."
    "$GO_BIN" get "github.com/quic-go/quic-go@$REQUIRED_QUIC_VERSION"
    "$GO_BIN" mod tidy
fi

REQ_VERSION=$("$GO_BIN" list -m -f '{{.Version}}' github.com/imroc/req/v3)
QUIC_VERSION=$("$GO_BIN" list -m -f '{{.Version}}' github.com/quic-go/quic-go)
REQUIRED_QUIC_VERSION=$("$GO_BIN" mod graph | awk -v req="github.com/imroc/req/v3@$REQ_VERSION" '$1 == req && $2 ~ /^github.com\/quic-go\/quic-go@/ { sub(/^.*@/, "", $2); print $2; exit }')
echo "==> req/v3: $REQ_VERSION; quic-go selected: $QUIC_VERSION; required: ${REQUIRED_QUIC_VERSION:-unknown}"

if [[ -z "$REQUIRED_QUIC_VERSION" || "$QUIC_VERSION" != "$REQUIRED_QUIC_VERSION" ]]; then
    echo "ERROR: quic-go is incompatible with req/v3 $REQ_VERSION." >&2
    exit 1
fi

echo "==> Cleaning build cache (keeping module cache)..."
"$GO_BIN" clean -cache

echo "==> Building PyMouse (linux/amd64, CGO disabled)..."
mkdir -p "$(dirname "$BIN_PATH")"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    "$GO_BIN" build -trimpath -ldflags="-s -w" -o "$BIN_PATH" .

echo "==> Verifying binary..."
file "$BIN_PATH"
test -x "$BIN_PATH"

echo "==> Restarting pymouse.service"
systemctl restart pymouse

echo "==> Done. Recent logs:"
journalctl -u pymouse -n 20 --no-pager
