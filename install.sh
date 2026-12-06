#!/bin/sh
# Tachyon Installer One-Line Bootstrap for Linux & macOS
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/Dushnilin/tachyon-installer/main/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/Dushnilin/tachyon-installer/main/install.sh | bash -s -- -light
#   curl -fsSL https://raw.githubusercontent.com/Dushnilin/tachyon-installer/main/install.sh | TACHYON_EDITION=light bash
#   curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/Dushnilin/tachyon-installer/main/install.sh | bash -s -- -light -version beta -yes
# Env overrides:
#   TACHYON_EDITION=light|full      Select full or lightweight client edition (or pass -light / -edition light)
#   TACHYON_VERSION=latest|beta|TAG Select Tachyon release channel/tag (or pass -version / --beta)
#   TACHYON_MIRROR=auto|direct|URL  Select download mirror for router packages
#   TACHYON_INSTALLER_MIRROR=URL    Custom GitHub mirror prefix for downloading tachyon-installer itself

set -e

printf "\033[1;36m==> Initializing Tachyon Express Installer...\033[0m\n"

# 1. Detect OS
OS_RAW=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$OS_RAW" in
    darwin*)
        OS="darwin"
        ;;
    linux*)
        OS="linux"
        ;;
    *)
        printf "\033[1;31m[ERROR] Unsupported operating system: %s\033[0m\n" "$OS_RAW"
        exit 1
        ;;
esac

# 2. Detect Architecture
ARCH_RAW=$(uname -m)
case "$ARCH_RAW" in
    x86_64|amd64)
        ARCH="amd64"
        ;;
    arm64|aarch64)
        ARCH="arm64"
        ;;
    *)
        printf "\033[1;31m[ERROR] Unsupported CPU architecture: %s\033[0m\n" "$ARCH_RAW"
        exit 1
        ;;
esac

BINARY_NAME="tachyon-installer-${OS}-${ARCH}"
printf "\033[0;37m    Platform detected: %s (%s)\033[0m\n" "$OS" "$ARCH"

# 3. Normalize Bootstrap Env & Convenience Flags
HAS_EDITION=0
HAS_VERSION=0
HAS_MIRROR=0
HAS_BETA_SHORTHAND=0
for _arg in "$@"; do
    case "$_arg" in
        -light|--light|-edition|--edition|-edition=*|--edition=*)
            HAS_EDITION=1
            ;;
        -version|--version|-version=*|--version=*)
            HAS_VERSION=1
            ;;
        -beta|--beta)
            HAS_BETA_SHORTHAND=1
            HAS_VERSION=1
            ;;
        -mirror|--mirror|-mirror=*|--mirror=*)
            HAS_MIRROR=1
            ;;
    esac
done

if [ "$HAS_BETA_SHORTHAND" -eq 1 ]; then
    _n=$#
    _i=1
    while [ "$_i" -le "$_n" ]; do
        _a="$1"
        shift
        case "$_a" in
            -beta|--beta) set -- "$@" -version beta ;;
            *) set -- "$@" "$_a" ;;
        esac
        _i=$((_i + 1))
    done
fi

if [ "$HAS_EDITION" -eq 0 ] && [ -n "${TACHYON_EDITION:-}" ]; then
    _ed_norm=$(printf '%s' "$TACHYON_EDITION" | tr '[:upper:]' '[:lower:]' | tr -d ' \t\r\n')
    case "$_ed_norm" in
        light|lite|_light|client)
            set -- -light "$@"
            ;;
        full)
            set -- -edition full "$@"
            ;;
    esac
fi

if [ "$HAS_VERSION" -eq 0 ] && [ -n "${TACHYON_VERSION:-}" ]; then
    set -- -version "$TACHYON_VERSION" "$@"
fi

if [ "$HAS_MIRROR" -eq 0 ] && [ -n "${TACHYON_MIRROR:-}" ]; then
    set -- -mirror "$TACHYON_MIRROR" "$@"
fi

# 4. Target Path
TEMP_DIR="/tmp/tachyon-installer"
mkdir -p "$TEMP_DIR"
TARGET_PATH="$TEMP_DIR/tachyon-installer"
TARGET_TMP="$TEMP_DIR/${BINARY_NAME}.tmp"
SUMS_PATH="$TEMP_DIR/sha256sums.txt"

download_url() {
    _url="$1"
    _out="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fSL --connect-timeout 8 --max-time 120 -o "$_out" "$_url" 2>/dev/null
        return $?
    elif command -v wget >/dev/null 2>&1; then
        wget -q --timeout=10 -O "$_out" "$_url" 2>/dev/null
        return $?
    fi
    return 1
}

if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
    printf "\033[1;31m[ERROR] Neither curl nor wget is installed.\033[0m\n"
    exit 1
fi

# 5. Download with Mirror Fallbacks
BASE_RELEASE_URL="https://github.com/Dushnilin/tachyon-installer/releases/latest/download"
MIRRORS=""
if [ -n "${TACHYON_INSTALLER_MIRROR:-}" ]; then
    _cm="${TACHYON_INSTALLER_MIRROR%/}"
    MIRRORS="${_cm}/${BASE_RELEASE_URL}
"
fi
MIRRORS="${MIRRORS}${BASE_RELEASE_URL}
https://gh-proxy.com/${BASE_RELEASE_URL}
https://ghfast.top/${BASE_RELEASE_URL}
https://gh.ddlc.top/${BASE_RELEASE_URL}
https://gh-proxy.org/${BASE_RELEASE_URL}
https://ghproxy.net/${BASE_RELEASE_URL}
"

DOWNLOADED=0
WINNING_BASE=""
rm -f "$TARGET_TMP" "$SUMS_PATH" 2>/dev/null || true

for base in $MIRRORS; do
    [ -z "$base" ] && continue
    url="${base}/${BINARY_NAME}"
    printf "\033[0;36m    Downloading from: %s ...\033[0m\n" "$url"
    if download_url "$url" "$TARGET_TMP"; then
        _size=$(wc -c < "$TARGET_TMP" 2>/dev/null || stat -c%s "$TARGET_TMP" 2>/dev/null || echo 0)
        if [ "$_size" -ge 1048576 ]; then
            DOWNLOADED=1
            WINNING_BASE="$base"
            break
        fi
    fi
    rm -f "$TARGET_TMP" 2>/dev/null || true
    printf "\033[0;33m    [Warning] Mirror failed, trying next...\033[0m\n"
done

if [ "$DOWNLOADED" -ne 1 ] || [ ! -f "$TARGET_TMP" ]; then
    printf "\033[1;31m[ERROR] Could not download installer binary from any mirror.\033[0m\n"
    printf "\033[1;31m        Please download manually from: https://github.com/Dushnilin/tachyon-installer/releases\033[0m\n"
    exit 1
fi

# 6. Verify SHA-256 checksum (when sha256sums.txt and sha256 tool are available)
if download_url "${WINNING_BASE}/sha256sums.txt" "$SUMS_PATH"; then
    _expected=$(awk -v f="$BINARY_NAME" '$2 == f || $2 == ("*" f) || $2 == ("./" f) { print tolower($1); exit }' "$SUMS_PATH" 2>/dev/null || true)
    if [ -n "$_expected" ]; then
        _actual=""
        if command -v sha256sum >/dev/null 2>&1; then
            _actual=$(sha256sum "$TARGET_TMP" 2>/dev/null | awk '{print tolower($1)}')
        elif command -v shasum >/dev/null 2>&1; then
            _actual=$(shasum -a 256 "$TARGET_TMP" 2>/dev/null | awk '{print tolower($1)}')
        fi
        if [ -n "$_actual" ]; then
            if [ "$_actual" != "$_expected" ]; then
                printf "\033[1;31m[ERROR] SHA-256 checksum mismatch for %s\033[0m\n" "$BINARY_NAME"
                printf "\033[1;31m        Expected: %s\n        Actual:   %s\033[0m\n" "$_expected" "$_actual"
                rm -f "$TARGET_TMP" "$SUMS_PATH" 2>/dev/null || true
                exit 1
            fi
            printf "\033[1;32m    [OK] SHA-256 checksum verified.\033[0m\n"
        fi
    fi
    rm -f "$SUMS_PATH" 2>/dev/null || true
fi

mv -f "$TARGET_TMP" "$TARGET_PATH"
chmod +x "$TARGET_PATH"
printf "\033[1;32m    [OK] Download completed successfully!\033[0m\n"
printf "\033[1;36m==> Launching Tachyon Installer...\033[0m\n"

# 7. Execute in place (restore /dev/tty on stdin when piped via curl | bash)
if [ ! -t 0 ] && [ -r /dev/tty ]; then
    exec "$TARGET_PATH" "$@" </dev/tty
fi
exec "$TARGET_PATH" "$@"
