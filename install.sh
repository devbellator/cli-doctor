#!/bin/sh
set -eu

version=v0.1.0
base="https://github.com/devbellator/cli-doctor/releases/download/$version"
fail() { echo "cli-doctor: $*" >&2; exit 1; }

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "This release supports macOS and Linux." ;;
esac
case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) fail "This release supports arm64 and amd64." ;;
esac

on_path() {
  case ":${PATH:-}:" in *:"$1":*) return 0 ;; *) return 1 ;; esac
}

dir=${CLI_DOCTOR_INSTALL_DIR:-}
if [ -z "$dir" ]; then
  for candidate in "$HOME/.local/bin" "$HOME/bin" "$HOME/go/bin" /opt/homebrew/bin /usr/local/bin; do
    on_path "$candidate" || continue
    if [ -d "$candidate" ] && [ -w "$candidate" ]; then dir=$candidate; break; fi
    if [ "$candidate" = "$HOME/.local/bin" ] && mkdir -p "$candidate" 2>/dev/null; then dir=$candidate; break; fi
  done
fi
dir=${dir:-"$HOME/.local/bin"}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
target=".cli-doctor/cli-doctor"
commands="cli-doctor java-doctor typescript-doctor rust-doctor"
for name in $commands; do
  if [ -e "$dir/$name" ] || [ -L "$dir/$name" ]; then
    [ -L "$dir/$name" ] && [ "$(readlink "$dir/$name")" = "$target" ] || fail "$dir/$name is already used by another installation."
  fi
done

tmp=$(mktemp -d)
stage=''
trap 'rm -rf "$tmp"; if [ -n "$stage" ]; then rm -f "$stage"; fi' EXIT
trap 'exit 1' HUP INT TERM
asset="cli-doctor-$os-$arch"
curl -fsSL --retry 3 "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"
curl -fsSL --retry 3 "$base/$asset" -o "$tmp/$asset"
expected=$(awk -v file="$asset" '$2 == file { print $1 }' "$tmp/SHA256SUMS")
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(cd "$tmp" && sha256sum "$asset")
elif command -v shasum >/dev/null 2>&1; then
  actual=$(cd "$tmp" && shasum -a 256 "$asset")
else
  fail "Install sha256sum or shasum to verify the download."
fi
[ "$expected" = "${actual%% *}" ] || fail "Checksum verification failed for $asset."

mkdir -p "$dir/.cli-doctor"
stage=$(mktemp "$dir/.cli-doctor/.install.XXXXXX")
cp "$tmp/$asset" "$stage"
chmod 755 "$stage"
mv -f "$stage" "$dir/$target"
stage=''
for name in $commands; do
  if [ ! -L "$dir/$name" ]; then ln -s "$target" "$dir/$name"; fi
done
echo "Installed CLI Doctor ${version#v} in $dir."
if ! on_path "$dir"; then
  echo "Add this directory to your shell PATH:"
  echo "  export PATH=\"$dir:\$PATH\""
fi
echo "Run cli-doctor inside your project."
