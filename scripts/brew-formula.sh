#!/bin/sh
# Prints the Homebrew formula for release VERSION (without the leading v),
# taking the archive hashes from the release checksums.txt.
# usage: scripts/brew-formula.sh VERSION CHECKSUMS
set -eu
[ $# = 2 ] || { echo "usage: $0 VERSION CHECKSUMS" >&2; exit 2; }
version=$1
sums=$2
url="https://github.com/malkafen/sx/releases/download/v$version"

sha() {
  s=$(awk -v f="sx_$1.tar.gz" '$2 == f { print $1 }' "$sums")
  [ -n "$s" ] || { echo "$0: sx_$1.tar.gz missing in $sums" >&2; exit 1; }
  echo "$s"
}

darwin_arm64=$(sha darwin_arm64)
darwin_amd64=$(sha darwin_amd64)
linux_arm64=$(sha linux_arm64)
linux_amd64=$(sha linux_amd64)

cat <<EOF
class Sx < Formula
  desc "SSH connection manager and terminal UI for humans and AI agents"
  homepage "https://github.com/malkafen/sx"
  version "$version"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "$url/sx_darwin_arm64.tar.gz"
      sha256 "$darwin_arm64"
    end
    on_intel do
      url "$url/sx_darwin_amd64.tar.gz"
      sha256 "$darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "$url/sx_linux_arm64.tar.gz"
      sha256 "$linux_arm64"
    end
    on_intel do
      url "$url/sx_linux_amd64.tar.gz"
      sha256 "$linux_amd64"
    end
  end

  def install
    bin.install "sx"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/sx --version")
  end
end
EOF
