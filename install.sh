#!/bin/sh
# Installs hitokoma for macOS and Linux:
#
#   curl -fsSL https://github.com/hitokoma-dev/Hitokoma/releases/latest/download/install.sh | sh
#
# It downloads the release's build for this machine, checks it against the release's
# checksums, and puts the one program in ~/.local/bin. Nothing else is touched.
#
#   HITOKOMA_VERSION      a release to install, such as v0.1.0; the latest when unset
#   HITOKOMA_INSTALL_DIR  where to put it; ~/.local/bin when unset
#   HITOKOMA_REPO_URL     where the releases are, for testing the installer
set -eu

repo="${HITOKOMA_REPO_URL:-https://github.com/hitokoma-dev/Hitokoma}"
repo="${repo%/}"
dir="${HITOKOMA_INSTALL_DIR:-$HOME/.local/bin}"

say() { printf '%s\n' "$*"; }
fail() { say "install.sh: $*" >&2; exit 1; }

command -v curl >/dev/null 2>&1 || fail "curl is needed to download hitokoma"
command -v tar >/dev/null 2>&1 || fail "tar is needed to unpack hitokoma"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "there's no build for $(uname -s). On Windows, use install.ps1; elsewhere: go install github.com/hitokoma-dev/hitokoma/cmd/hitokoma@latest" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "there's no build for $(uname -m): go install github.com/hitokoma-dev/hitokoma/cmd/hitokoma@latest" ;;
esac

# One release, named once: the archive and the checksums must come from the same one,
# so "latest" is settled to a version before anything is downloaded.
version="${HITOKOMA_VERSION:-}"
if [ -z "$version" ]; then
  latest="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$repo/releases/latest")" ||
    fail "couldn't reach $repo/releases/latest"
  version="${latest##*/}"
  case "$version" in
    v[0-9]*) ;;
    *) fail "couldn't tell the latest release from $latest" ;;
  esac
fi
base="$repo/releases/download/$version"

archive="hitokoma_${os}_${arch}.tar.gz"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading $archive from $base"
curl -fsSL -o "$tmp/$archive" "$base/$archive" || fail "couldn't download $base/$archive"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || fail "couldn't download $base/checksums.txt"

# Checked before anything is unpacked or replaced.
want="$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "checksums.txt doesn't list $archive"
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp/$archive" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
  got="$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')"
else
  fail "sha256sum or shasum is needed to check the download"
fi
[ "$got" = "$want" ] || fail "the download doesn't match its checksum (got $got, want $want): nothing was installed"

tar -xzf "$tmp/$archive" -C "$tmp" hitokoma || fail "couldn't unpack $archive"
mkdir -p "$dir"
# Moved into place in one step, so a hitokoma that's running is replaced whole.
install -m 0755 "$tmp/hitokoma" "$dir/.hitokoma.new" && mv -f "$dir/.hitokoma.new" "$dir/hitokoma" ||
  fail "couldn't write $dir/hitokoma"

say ""
say "Installed $("$dir/hitokoma" version) in $dir"
case ":$PATH:" in
  *":$dir:"*) run=hitokoma ;;
  *)
    run="$dir/hitokoma"
    say ""
    say "$dir isn't on your PATH. Add it for new terminals (in ~/.profile, ~/.zshrc or the like):"
    say "  export PATH=\"$dir:\$PATH\""
    ;;
esac
say ""
say "Start it and connect your assistant:  $run setup"
