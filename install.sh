#!/bin/sh
# Installs diskwise on macOS and Linux. Options:
#   --admin      also install the admin scanner (asks for your password)
#   --dialog     like --admin, with the macOS password window
#   --build      build from this checkout instead of downloading a release
#   --uninstall  remove diskwise and the admin scanner
set -eu

repo=cristiansteib/diskwise
bin=$HOME/.local/bin
rule=/etc/sudoers.d/diskwise
admin='' dialog='' build='' uninstall=''
for a in "$@"; do
	case "$a" in
	--admin) admin=1 ;;
	--dialog) admin=1 dialog=1 ;;
	--build) build=1 ;;
	--uninstall) uninstall=1 ;;
	*) echo "Unknown option: $a" >&2; exit 1 ;;
	esac
done

fail() { echo "$*" >&2; exit 1; }

case "$(uname -s)" in
Darwin) os=darwin dir=/Library/PrivilegedHelperTools group=wheel ;;
Linux) os=linux dir=/usr/local/libexec group=root ;;
*) fail "Use install.ps1 on Windows." ;;
esac
case "$(uname -m)" in
arm64 | aarch64) arch=arm64 ;;
x86_64 | amd64) arch=amd64 ;;
*) fail "There is no build for $(uname -m)." ;;
esac
helper=$dir/diskwise-scan
user=$(id -un)
[ "$user" != root ] || fail "Run this as yourself, not as root."

# as_root runs a script given as text, so that no file can be swapped.
as_root() {
	if [ -n "$dialog" ]; then
		osascript -e 'on run argv' \
			-e 'do shell script "/bin/sh -c " & quoted form of (item 1 of argv) with prompt "diskwise wants to install its read-only disk scanner with admin rights." with administrator privileges' \
			-e 'end run' "$1"
	else
		sudo /bin/sh -c "$1"
	fi
}

sha() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

if [ -n "$uninstall" ]; then
	rm -f "$bin/diskwise"
	if [ -e "$helper" ] || [ -e "$rule" ]; then as_root "rm -f '$rule' '$helper'"; fi
	echo "Removed."
	exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [ -n "$build" ]; then
	cd "$(dirname "$0")"
	go build -trimpath -o "$tmp/diskwise" .
	go build -trimpath -o "$tmp/diskwise-scan" ./cmd/diskwise-scan
else
	file=diskwise_${os}_${arch}.tar.gz
	for f in "$file" checksums.txt; do
		curl -fsSL -o "$tmp/$f" "https://github.com/$repo/releases/latest/download/$f"
	done
	want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
	[ -n "$want" ] && [ "$want" = "$(sha "$tmp/$file")" ] || fail "The download is damaged (checksum)."
	tar -xzf "$tmp/$file" -C "$tmp"
fi

mkdir -p "$bin"
install -m 755 "$tmp/diskwise" "$bin/diskwise"
echo "Installed $("$bin/diskwise" version) in $bin"
case ":$PATH:" in
*":$bin:"*) ;;
*) echo "Add $bin to your PATH." ;;
esac

if [ -n "$admin" ]; then
	case "$user" in
	*[!A-Za-z0-9_-]*) fail "The user name '$user' does not fit in a sudo rule." ;;
	esac
	# The rule covers one root-owned program that only reads. Its content is
	# checked after root has copied it.
	as_root "set -eu
umask 022
[ -d '$dir' ] || install -d -o root -g $group -m 755 '$dir'
[ -d /etc/sudoers.d ] || install -d -o root -g $group -m 750 /etc/sudoers.d
# Whoever can write to these folders could replace the scanner.
d='$dir'
while [ \"\$d\" != / ]; do
	if [ -n \"\$(find \"\$d\" -prune \\( ! -user root -o -perm -0020 -o -perm -0002 \\) -print)\" ]; then
		echo \"\$d can be changed by others than root, so the scanner would not be safe there.\" >&2
		exit 1
	fi
	d=\$(dirname \"\$d\")
done
install -o root -g $group -m 755 '$tmp/diskwise-scan' '$helper.new'
got=\$(if command -v sha256sum >/dev/null; then sha256sum '$helper.new'; else shasum -a 256 '$helper.new'; fi | cut -d' ' -f1)
if [ \"\$got\" != '$(sha "$tmp/diskwise-scan")' ]; then rm -f '$helper.new'; echo 'The scanner changed during the install.' >&2; exit 1; fi
mv -f '$helper.new' '$helper'
printf '%s\n' '$user ALL=(root) NOPASSWD: $helper' >'$dir/diskwise.rule'
if ! visudo -cqf '$dir/diskwise.rule'; then rm -f '$dir/diskwise.rule'; exit 1; fi
install -o root -g $group -m 440 '$dir/diskwise.rule' '$rule'
rm -f '$dir/diskwise.rule'"
	echo "Installed the admin scanner. Check it with: diskwise status"
fi
