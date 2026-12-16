#!/usr/bin/env bash
#
# prepare.sh - set up a PyMouse checkout.
#
# What it does:
#   1. Downloads the card fonts that are missing:
#        - SF Pro Rounded (only the weights the bot actually uses)
#        - Apple Color Emoji (Linux build, ~116 MB, optional)
#      If a download fails, it falls back to a system font / system emoji so
#      the bot still builds and renders.
#   2. Checks everything needed to run the bot (Go, MongoDB, .env and the
#      optional media helpers) and offers to download/install whatever is
#      missing. It never re-downloads something that is already present.
#
# Usage:
#   bash prepare.sh
#   ./prepare.sh          # after: chmod +x prepare.sh
#
set -u

# ---------------------------------------------------------------------------
# Output helpers
# ---------------------------------------------------------------------------
if [ -t 1 ] && [ "${NO_COLOR:-}" = "" ]; then
	C_RESET=$'\033[0m'
	C_GREEN=$'\033[32m'
	C_YELLOW=$'\033[33m'
	C_RED=$'\033[31m'
	C_CYAN=$'\033[36m'
else
	C_RESET=""
	C_GREEN=""
	C_YELLOW=""
	C_RED=""
	C_CYAN=""
fi

say() { printf '%s\n' "$*"; }
info() { printf '%s\n' "${C_CYAN}$*${C_RESET}"; }
ok() { printf '%s\n' "${C_GREEN}[ok]${C_RESET} $*"; }
warn() { printf '%s\n' "${C_YELLOW}[!]${C_RESET} $*"; }
fail() { printf '%s\n' "${C_RED}[x]${C_RESET} $*" >&2; }

have() { command -v "$1" >/dev/null 2>&1; }

ask() {
	# ask "question" [y|n] -> returns 0 for yes
	local question="$1" default="${2:-y}" answer
	if [ "$default" = "n" ]; then
		printf '%s [y/N] ' "$question"
	else
		printf '%s [Y/n] ' "$question"
	fi
	read -r answer || answer=""
	[ -z "$answer" ] && answer="$default"
	case "$answer" in
		y | Y | yes | YES | s | S | sim | SIM) return 0 ;;
		*) return 1 ;;
	esac
}

# ---------------------------------------------------------------------------
# Paths and constants
# ---------------------------------------------------------------------------
REPO_ROOT="$(cd -- "$(dirname -- "$0")" && pwd -P)" || {
	fail "Could not locate the repository directory."
	exit 1
}
cd "$REPO_ROOT" || {
	fail "Could not enter $REPO_ROOT"
	exit 1
}

FONT_DIR="pymouse/assets/fonts"
EMOJI_DIR="$FONT_DIR/emoji"
EMOJI_FILE="$EMOJI_DIR/AppleColorEmoji-Linux.ttf"

SF_REPO_ZIP="https://github.com/sahibjotsaggu/San-Francisco-Pro-Fonts/archive/refs/heads/master.zip"
EMOJI_STATIC_URL="https://github.com/samuelngs/apple-emoji-ttf/releases/latest/download/AppleColorEmoji-Linux.ttf"

SF_FONTS="SF-Pro-Rounded-Black.otf
SF-Pro-Rounded-Bold.otf
SF-Pro-Rounded-Heavy.otf
SF-Pro-Rounded-Regular.otf
SF-Pro-Rounded-Semibold.otf"

# ---------------------------------------------------------------------------
# Download / archive helpers
# ---------------------------------------------------------------------------
download() {
	# download URL DEST
	local url="$1" dest="$2"
	mkdir -p "$(dirname -- "$dest")" || return 1
	if have curl; then
		curl -fL --retry 3 --retry-delay 2 --connect-timeout 20 --progress-bar -o "$dest" "$url"
	elif have wget; then
		wget -O "$dest" "$url"
	else
		return 1
	fi
}

extract_zip() {
	# extract_zip ZIP DEST_DIR
	local zip="$1" dest="$2"
	mkdir -p "$dest" || return 1
	if have unzip; then
		unzip -q -o "$zip" -d "$dest"
	elif have bsdtar; then
		bsdtar -xf "$zip" -C "$dest"
	elif have python3; then
		python3 -m zipfile -e "$zip" "$dest"
	elif have 7z; then
		7z x -y -o"$dest" "$zip" >/dev/null
	else
		return 1
	fi
}

emoji_url() {
	# Prefer the asset URL from the GitHub API, fall back to the stable
	# "latest/download" shortcut. The asset name has been stable for years.
	local api url
	if have curl; then
		api="$(curl -fsSL https://api.github.com/repos/samuelngs/apple-emoji-ttf/releases/latest 2>/dev/null)"
		url="$(printf '%s' "$api" | tr ',' '\n' | grep -o 'https://[^"]*AppleColorEmoji-Linux\.ttf' | head -n1)"
		if [ -n "$url" ]; then
			printf '%s\n' "$url"
			return 0
		fi
	fi
	printf '%s\n' "$EMOJI_STATIC_URL"
}

# ---------------------------------------------------------------------------
# Font detection / fallbacks
# ---------------------------------------------------------------------------
print_missing_sf() {
	local f
	for f in $SF_FONTS; do
		[ -s "$FONT_DIR/$f" ] || printf '%s\n' "$f"
	done
}

system_font_file() {
	local candidate
	if have fc-match; then
		candidate="$(fc-match -f '%{file}\n' sans 2>/dev/null | head -n1)"
		if [ -n "$candidate" ] && [ -f "$candidate" ]; then
			printf '%s\n' "$candidate"
			return 0
		fi
	fi
	for candidate in \
		"$FONT_DIR/arial.ttf" \
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf" \
		"/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf" \
		"/usr/share/fonts/TTF/DejaVuSans.ttf" \
		"/System/Library/Fonts/Supplemental/Arial.ttf" \
		"/System/Library/Fonts/Supplemental/Verdana.ttf" \
		"/c/Windows/Fonts/arial.ttf" \
		"C:/Windows/Fonts/arial.ttf"; do
		if [ -f "$candidate" ]; then
			printf '%s\n' "$candidate"
			return 0
		fi
	done
	return 1
}

system_emoji_file() {
	# Only some of these are CBDT/CBLC fonts (which this project can parse);
	# the others are still copied because the renderer degrades gracefully.
	local candidate
	for candidate in \
		"/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf" \
		"/usr/share/fonts/noto/NotoColorEmoji.ttf" \
		"/usr/share/fonts/truetype/noto-emoji/NotoColorEmoji.ttf" \
		"/System/Library/Fonts/Apple Color Emoji.ttc" \
		"/c/Windows/Fonts/seguiemj.ttf" \
		"C:/Windows/Fonts/seguiemj.ttf"; do
		if [ -f "$candidate" ]; then
			printf '%s\n' "$candidate"
			return 0
		fi
	done
	return 1
}

apply_font_fallbacks() {
	local f sysfont src
	mkdir -p "$FONT_DIR" || return 1

	sysfont="$(system_font_file)" || sysfont=""
	for f in $SF_FONTS; do
		[ -s "$FONT_DIR/$f" ] && continue
		if [ -n "$sysfont" ]; then
			cp -f "$sysfont" "$FONT_DIR/$f"
			warn "SF Pro Rounded unavailable; using $(basename "$sysfont") for $f."
		else
			fail "No system font found to substitute for $f."
		fi
	done

	[ -s "$EMOJI_FILE" ] && return 0
	if src="$(system_emoji_file)"; then
		mkdir -p "$EMOJI_DIR"
		cp -f "$src" "$EMOJI_FILE"
		warn "Apple Color Emoji unavailable; using the system emoji font $(basename "$src")."
	else
		warn "No system emoji font found. Emoji will use the regular text font."
	fi
}

# ---------------------------------------------------------------------------
# Step 1: fonts
# ---------------------------------------------------------------------------
install_fonts() {
	local -a missing=()
	local f tmp src need_emoji=0

	while IFS= read -r f; do
		[ -n "$f" ] && missing+=("$f")
	done <<EOF
$(print_missing_sf)
EOF
	[ -s "$EMOJI_FILE" ] || need_emoji=1

	if [ ${#missing[@]} -eq 0 ] && [ "$need_emoji" -eq 0 ]; then
		ok "Card fonts are already in place."
		return 0
	fi

	info "Card fonts"
	if [ ${#missing[@]} -gt 0 ]; then
		say "  Missing SF Pro Rounded: ${missing[*]}"
	fi
	[ "$need_emoji" -eq 1 ] && say "  Missing Apple Color Emoji (optional, ~116 MB)"
	say ""

	if ! ask "Download the missing fonts now?" y; then
		warn "Skipping font downloads; system fallbacks will be used."
		apply_font_fallbacks
		return 0
	fi

	tmp="$(mktemp -d 2>/dev/null || mktemp -d -t pymouse-fonts)" || tmp=""
	if [ -z "$tmp" ]; then
		warn "Could not create a temporary directory."
		apply_font_fallbacks
		return 0
	fi
	# shellcheck disable=SC2064
	trap "rm -rf -- '$tmp'" EXIT INT TERM

	if [ ${#missing[@]} -gt 0 ]; then
		if download "$SF_REPO_ZIP" "$tmp/sf.zip"; then
			if extract_zip "$tmp/sf.zip" "$tmp/sf"; then
				src="$(find "$tmp/sf" -maxdepth 2 -type d -name 'San-Francisco-Pro-Fonts-*' 2>/dev/null | head -n1)"
				[ -z "$src" ] && src="$tmp/sf"
				for f in "${missing[@]}"; do
					if [ -f "$src/$f" ]; then
						cp -f "$src/$f" "$FONT_DIR/$f"
						ok "Installed $f"
					else
						warn "Could not find $f in the downloaded archive."
					fi
				done
			else
				warn "Could not extract the SF Pro archive."
			fi
		else
			warn "Could not download the SF Pro archive."
		fi
	fi

	if [ "$need_emoji" -eq 1 ]; then
		if download "$(emoji_url)" "$tmp/AppleColorEmoji-Linux.ttf"; then
			mkdir -p "$EMOJI_DIR"
			mv -f "$tmp/AppleColorEmoji-Linux.ttf" "$EMOJI_FILE"
			ok "Installed Apple Color Emoji."
		else
			warn "Could not download Apple Color Emoji (emoji will fall back to text)."
		fi
	fi

	apply_font_fallbacks
}

# ---------------------------------------------------------------------------
# Step 2: runtime requirements
# ---------------------------------------------------------------------------
env_value() {
	# env_value KEY -> prints the unquoted value from .env (or nothing)
	local key="$1" raw
	[ -f .env ] || return 0
	raw="$(grep -E "^[[:space:]]*$key=" .env 2>/dev/null | head -n1 | cut -d= -f2-)"
	# Trim first: .env.example writes KEY="value" with a trailing space, so the
	# closing quote is not the last character until the space is gone.
	raw="$(printf '%s' "$raw" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
	case "$raw" in
		\"*\")
			raw="${raw#\"}"
			raw="${raw%\"}"
			;;
		\'*\')
			raw="${raw#\'}"
			raw="${raw%\'}"
			;;
	esac
	printf '%s' "$raw"
}

set_env_value() {
	# set_env_value KEY VALUE -> replace or append a key in .env
	local key="$1" value="$2"
	[ -f .env ] || return 0
	awk -v k="$key" -v v="$value" '
		BEGIN { done = 0 }
		$0 ~ "^[[:space:]]*" k "=" { print k "=\"" v "\""; done = 1; next }
		{ print }
		END { if (!done) print k "=\"" v "\"" }
	' .env >.env.tmp && mv -f .env.tmp .env
}

detect_go() {
	local v major minor rest
	have go || return 1
	v="$(go version 2>/dev/null | grep -o 'go[0-9][0-9.]*' | head -n1)"
	v="${v#go}"
	major="${v%%.*}"
	rest="${v#*.}"
	minor="${rest%%.*}"
	major="${major%%[!0-9]*}"
	minor="${minor%%[!0-9]*}"
	[ -n "$major" ] && [ -n "$minor" ] || return 1
	if [ "$major" -gt 1 ] || { [ "$major" -eq 1 ] && [ "$minor" -ge 27 ]; }; then
		return 0
	fi
	return 1
}

detect_mongo() {
	local uri candidate
	if have mongod || have mongosh || have mongo; then
		return 0
	fi
	# Git Bash on Windows: the MongoDB MSI does not add its bin/ to PATH.
	for candidate in "/c/Program Files/MongoDB/Server/"*/bin/mongod.exe; do
		if [ -x "$candidate" ]; then
			return 0
		fi
	done
	uri="$(env_value DATABASE_URI)"
	case "$uri" in
		mongodb://* | mongodb+srv://*) return 0 ;;
	esac
	return 1
}

env_is_configured() {
	local key value
	[ -f .env ] || return 1
	for key in BOT_TOKEN DATABASE_URI OWNER_ID LOG_CHANNEL_ID; do
		value="$(env_value "$key")"
		[ -n "$value" ] || return 1
		case "$value" in
			YOUR_* | your_* | 1234567890 | -1001234567890) return 1 ;;
		esac
	done
	return 0
}

install_go() {
	local os arch version url dest
	os="$(uname -s | tr '[:upper:]' '[:lower:]')"
	case "$os" in
		linux | darwin) ;;
		*)
			warn "Automatic Go install is not supported on $os. Download it from https://go.dev/dl/"
			return 1
			;;
	esac

	arch="$(uname -m)"
	case "$arch" in
		x86_64 | amd64) arch="amd64" ;;
		arm64 | aarch64) arch="arm64" ;;
		*)
			warn "Unsupported architecture: $arch. Download Go from https://go.dev/dl/"
			return 1
			;;
	esac

	if have brew; then
		info "Installing Go with Homebrew..."
		brew install go && return 0
	fi

	version="$(curl -fsSL 'https://go.dev/VERSION?m=text' 2>/dev/null | head -n1)"
	case "$version" in
		go*) ;;
		*) version="go1.27.4" ;;
	esac
	url="https://go.dev/dl/${version}.${os}-${arch}.tar.gz"

	if [ "$(id -u 2>/dev/null || echo 1)" -eq 0 ] && [ -w /usr/local ]; then
		dest="/usr/local"
	else
		dest="$HOME/.local"
	fi
	mkdir -p "$dest" || return 1

	info "Downloading $version for ${os}/${arch}..."
	if ! download "$url" "$dest/go.tar.gz"; then
		warn "Could not download Go. Install it from https://go.dev/dl/"
		return 1
	fi

	rm -rf "$dest/go"
	if ! tar -C "$dest" -xzf "$dest/go.tar.gz"; then
		warn "Could not extract Go."
		rm -f "$dest/go.tar.gz"
		return 1
	fi
	rm -f "$dest/go.tar.gz"

	if [ "$dest" = "$HOME/.local" ]; then
		export PATH="$HOME/.local/go/bin:$PATH"
		warn "Go was installed to $HOME/.local/go."
		say '  Add this to your shell profile: export PATH="$HOME/.local/go/bin:$PATH"'
	fi
	ok "Go installed."
	return 0
}

install_mongo() {
	if have docker; then
		if ask "MongoDB is not installed. Start a local MongoDB container with Docker?" y; then
			docker volume create pymouse-mongo-data >/dev/null 2>&1 || true
			if docker run -d --name pymouse-mongo --restart unless-stopped \
				-p 127.0.0.1:27017:27017 \
				-v pymouse-mongo-data:/data/db \
				mongo:7 >/dev/null 2>&1; then
				ok "MongoDB container started on mongodb://127.0.0.1:27017"
				if [ -f .env ] && [ -z "$(env_value DATABASE_URI)" ]; then
					if ask "Write DATABASE_URI=mongodb://127.0.0.1:27017 to .env?" y; then
						set_env_value DATABASE_URI "mongodb://127.0.0.1:27017"
						ok "Updated .env."
					fi
				fi
				return 0
			fi
			warn "Could not start the MongoDB container (maybe the name/port is already in use)."
		fi
	fi

	if have brew; then
		if ask "Install MongoDB Community with Homebrew?" y; then
			brew tap mongodb/brew && brew install mongodb-community && return 0
		fi
	fi

	warn "Install MongoDB from https://www.mongodb.com/try/download/community"
	say "  then set DATABASE_URI in .env."
	return 1
}

create_env() {
	if [ -f .env ]; then
		return 0
	fi
	if [ ! -f .env.example ]; then
		fail ".env.example was not found; create .env manually."
		return 1
	fi
	cp -f .env.example .env
	ok "Created .env from .env.example."
	warn "Edit .env and fill in BOT_TOKEN, DATABASE_URI, OWNER_ID and LOG_CHANNEL_ID."
	return 0
}

install_media_tools() {
	local pm=""
	if have brew; then
		pm="brew"
	elif have apt-get; then
		pm="apt"
	elif have dnf; then
		pm="dnf"
	elif have pacman; then
		pm="pacman"
	fi

	if [ -n "$pm" ]; then
		info "Installing ffmpeg with $pm..."
		case "$pm" in
			brew) brew install ffmpeg ;;
			apt)
				if [ "$(id -u)" -eq 0 ]; then
					DEBIAN_FRONTEND=noninteractive apt-get install -y ffmpeg
				else
					sudo DEBIAN_FRONTEND=noninteractive apt-get install -y ffmpeg
				fi
				;;
			dnf)
				if [ "$(id -u)" -eq 0 ]; then dnf install -y ffmpeg; else sudo dnf install -y ffmpeg; fi
				;;
			pacman)
				if [ "$(id -u)" -eq 0 ]; then pacman -S --noconfirm ffmpeg; else sudo pacman -S --noconfirm ffmpeg; fi
				;;
		esac
	else
		warn "No supported package manager found; install ffmpeg manually."
	fi

	if have pipx; then
		have gallery-dl || pipx install gallery-dl
	elif have python3; then
		have gallery-dl || python3 -m pip install --user gallery-dl
	else
		warn "Install gallery-dl with pipx or pip after installing Python."
	fi

	if ! have deno; then
		if have curl; then
			info "Installing Deno..."
			curl -fsSL https://deno.land/install.sh | sh
		else
			warn "Install Deno from https://deno.land/"
		fi
	fi
}

check_requirements() {
	local missing="" missing_count=0
	local go_ok=0 mongo_ok=0 env_ok=0
	local media_missing="" media_count=0

	info "Runtime requirements"
	if detect_go; then
		go_ok=1
		ok "Go $(go version 2>/dev/null | awk '{print $3}')"
	else
		missing="$missing Go 1.27+;"
		missing_count=$((missing_count + 1))
		warn "Go 1.27+ (not installed or too old)"
	fi

	if detect_mongo; then
		mongo_ok=1
		ok "MongoDB (local binary or DATABASE_URI)"
	else
		missing="$missing MongoDB;"
		missing_count=$((missing_count + 1))
		warn "MongoDB (no mongod/mongosh and no DATABASE_URI)"
	fi

	if env_is_configured; then
		env_ok=1
		ok ".env is configured"
	else
		missing="$missing .env (missing or placeholders);"
		missing_count=$((missing_count + 1))
		warn ".env (missing or still has placeholder values)"
	fi

	for tool in ffmpeg gallery-dl deno; do
		if have "$tool"; then
			ok "$tool (optional)"
		else
			media_missing="$media_missing $tool"
			media_count=$((media_count + 1))
			warn "$tool (optional)"
		fi
	done
	say ""

	if [ "$missing_count" -gt 0 ]; then
		say "Required resources missing:${missing}"
		if ask "Download/install them now?" n; then
			[ "$go_ok" -eq 0 ] && install_go
			[ "$mongo_ok" -eq 0 ] && install_mongo
			[ "$env_ok" -eq 0 ] && create_env
		else
			warn "Skipping required resources."
		fi
	fi

	if [ "$media_count" -gt 0 ]; then
		say "Optional media helpers missing:${media_missing}"
		if ask "Install the optional media helpers now?" n; then
			install_media_tools
		fi
	fi
}

# ---------------------------------------------------------------------------
# Step 3: verify the checkout builds (downloads Go modules on the way)
# ---------------------------------------------------------------------------
verify_build() {
	if ! have go; then
		warn "Skipping build check: Go is not available."
		return 0
	fi

	info "Downloading Go modules..."
	if ! go mod download; then
		warn "go mod download failed; skipping the build check."
		return 0
	fi

	info "Building the bot..."
	if go build ./...; then
		ok "Build succeeded. Run it with: go run ."
		return 0
	fi
	fail "Build failed. Review the errors above."
	return 1
}

# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------
say ""
info "PyMouse - prepare"
say "Repository: $REPO_ROOT"
say ""

install_fonts
say ""
check_requirements
say ""
verify_build

say ""
ok "Preparation finished."
say "Next steps:"
say "  1. Edit .env (BOT_TOKEN, DATABASE_URI, OWNER_ID, LOG_CHANNEL_ID)."
say "  2. Run the bot with: go run ."
say ""
