#!/usr/bin/env sh
set -eu

REPO="${WUWEI_REPO:-Zhaoyikaiii/wuwei}"
VERSION="${WUWEI_VERSION:-latest}"
NO_LAUNCH="${WUWEI_NO_LAUNCH:-0}"

say() {
  printf '%s\n' "Wuwei: $*"
}

fail() {
  printf '%s\n' "Wuwei: error: $*" >&2
  exit 1
}

need_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    fail "required command '$1' was not found in PATH"
  fi
}

verify_sha256() {
  file_path="$1"
  sums_path="$2"
  asset_name="$3"

  expected="$(awk -v name="$asset_name" '$2 == name || $2 == "*" name { print $1; exit }' "$sums_path")"
  if [ -z "$expected" ]; then
    fail "checksum entry for $asset_name not found in SHA256SUMS.txt"
  fi

  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file_path" | awk '{ print $1 }')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file_path" | awk '{ print $1 }')"
  else
    fail "neither sha256sum nor shasum is available to verify download integrity"
  fi

  if [ "$actual" != "$expected" ]; then
    fail "SHA-256 mismatch for $asset_name (expected $expected, got $actual)"
  fi
}

main() {
  need_cmd curl
  need_cmd tar
  need_cmd awk

  os="$(uname -s)"
  arch="$(uname -m)"

  case "$os:$arch" in
    Darwin:arm64|Darwin:aarch64)
      platform="darwin-arm64"
      asset="wuwei-desktop-darwin-arm64.tar.gz"
      ;;
    Linux:x86_64|Linux:amd64)
      platform="linux-x86_64"
      asset="wuwei-desktop-linux-x86_64.tar.gz"
      ;;
    *)
      fail "prebuilt desktop binaries are currently available for macOS (Apple Silicon), Linux (x86_64), and Windows (x86_64). Detected: $os ($arch). See https://github.com/$REPO#build-from-source--development to build from source."
      ;;
  esac

  if [ -n "${WUWEI_BASE_URL:-}" ]; then
    base_url="${WUWEI_BASE_URL%/}"
  elif [ "$VERSION" = "latest" ]; then
    base_url="https://github.com/$REPO/releases/latest/download"
  else
    case "$VERSION" in
      v*) tag="$VERSION" ;;
      *) tag="v$VERSION" ;;
    esac
    base_url="https://github.com/$REPO/releases/download/$tag"
  fi

  tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/wuwei-install.XXXXXX")"
  trap 'rm -rf "$tmp_dir"' EXIT HUP INT TERM

  archive_path="$tmp_dir/$asset"
  sums_path="$tmp_dir/SHA256SUMS.txt"

  say "Downloading $asset ($VERSION)..."
  curl -fL --retry 3 --retry-delay 2 -o "$archive_path" "$base_url/$asset"
  curl -fL --retry 3 --retry-delay 2 -o "$sums_path" "$base_url/SHA256SUMS.txt"

  say "Verifying SHA-256 checksum..."
  verify_sha256 "$archive_path" "$sums_path" "$asset"

  extract_dir="$tmp_dir/extract"
  mkdir -p "$extract_dir"
  tar -xzf "$archive_path" -C "$extract_dir"

  if [ "$platform" = "darwin-arm64" ]; then
    install_root="${WUWEI_INSTALL_DIR:-$HOME/Applications}"
    app_dst="$install_root/Wuwei.app"
    [ -d "$extract_dir/Wuwei.app" ] || fail "Wuwei.app was not found in $asset"

    mkdir -p "$install_root"
    rm -rf "$app_dst"
    mv "$extract_dir/Wuwei.app" "$app_dst"

    bin_dir="$HOME/.local/bin"
    mkdir -p "$bin_dir"
    ln -sf "$app_dst/Contents/MacOS/Wuwei" "$bin_dir/wuwei"

    say "Installed to $app_dst"
    if [ "$NO_LAUNCH" != "1" ]; then
      say "Launching Wuwei..."
      open "$app_dst"
    fi
  else
    install_dir="${WUWEI_INSTALL_DIR:-$HOME/.local/share/wuwei}"
    [ -x "$extract_dir/linux-amd64/wuwei" ] || fail "linux-amd64/wuwei was not found in $asset"

    rm -rf "$install_dir"
    mkdir -p "$(dirname "$install_dir")"
    mv "$extract_dir/linux-amd64" "$install_dir"
    chmod 755 "$install_dir/wuwei" "$install_dir/wuwei-hostd"

    bin_dir="$HOME/.local/bin"
    mkdir -p "$bin_dir"
    ln -sf "$install_dir/wuwei" "$bin_dir/wuwei"

    if [ -f "$install_dir/wuwei.desktop" ]; then
      desktop_dir="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
      mkdir -p "$desktop_dir"
      sed \
        -e "s|^Exec=.*|Exec=$install_dir/wuwei %U|" \
        -e "s|^Icon=.*|Icon=$install_dir/wuwei.png|" \
        "$install_dir/wuwei.desktop" > "$desktop_dir/wuwei.desktop"
    fi

    say "Installed to $install_dir (command: $bin_dir/wuwei)"
    if [ "$NO_LAUNCH" != "1" ]; then
      if [ -n "${DISPLAY:-}" ] || [ -n "${WAYLAND_DISPLAY:-}" ]; then
        say "Launching Wuwei..."
        nohup "$install_dir/wuwei" >/dev/null 2>&1 &
      else
        say "No GUI display detected. Run '$bin_dir/wuwei' from your desktop session to start Wuwei."
      fi
    fi
  fi
}

main "$@"
