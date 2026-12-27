#!/bin/sh
set -eu

fail() {
    printf 'envelane: %s\n' "$1" >&2
    exit 1
}

case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "unsupported operating system: $(uname -s)" ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) fail "unsupported architecture: $(uname -m)" ;;
esac
asset=envelane-$os-$arch
base="${ENVELANE_RELEASE_BASE_URL:-https://github.com/envelane/envelane/releases/latest/download}"
install_dir=${ENVELANE_INSTALL_DIR:-$HOME/.local/bin}

# Stage on the destination filesystem so the final rename is atomic.
mkdir -p "$install_dir"
install_dir=$(CDPATH= cd -- "$install_dir" && pwd)
target=$install_dir/envelane
[ ! -d "$target" ] || fail "$target is a directory"
tmp=$(mktemp -d "$install_dir/.envelane.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM

curl -fsSL "$base/$asset" -o "$tmp/$asset"
curl -fsSL "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"
expected=$(awk -v asset="$asset" 'NF == 2 && $2 == asset { print $1 }' "$tmp/SHA256SUMS")
[ -n "$expected" ] || fail "missing checksum for $asset"
if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum < "$tmp/$asset")
elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 < "$tmp/$asset")
else
    fail "install sha256sum or shasum to verify the download"
fi
[ "${actual%% *}" = "$expected" ] || fail "checksum mismatch for $asset"

chmod 0755 "$tmp/$asset"
mv -f "$tmp/$asset" "$target"
printf 'Installed %s\n' "$target"
"$target" --version
case ":$PATH:" in
    *":$install_dir:"*) ;;
    *)
        escaped=$(printf '%s' "$install_dir" | sed 's/["$`\\]/\\&/g')
        printf 'To use envelane, add its directory to PATH:\n  export PATH="%s:$PATH"\n' "$escaped"
        ;;
esac
