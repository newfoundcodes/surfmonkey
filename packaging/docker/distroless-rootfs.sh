#!/bin/sh
# Collects, from a Debian stage that has Chromium's dependencies installed,
# exactly the files the distroless image needs: the shared libraries the
# embedded browser links against (resolved transitively with ldd), the
# modules NSS loads at run time, fontconfig's configuration and caches, the
# fonts and a static tini. glibc and the GCC runtime are skipped because the
# distroless base ships the same Debian build of them.
#
# Usage: distroless-rootfs.sh <browser dir> <output root>
set -eu
browser="$1"
out="$2"
mkdir -p "$out"

# The names are anchored at ".so": a library whose name only starts like one of glibc's (libmount, libcap) is
# not part of it and has to be copied.
skip='^(ld-linux.*|libnss_.*|lib(c|m|dl|pthread|rt|resolv|util|gcc_s|stdc\+\+|anl|BrokenLocale|mvec|thread_db))\.so'

copy_lib() {
	# $1: path as the loader sees it. Copies the real file and recreates
	# the symlink chain so the soname resolves exactly as in the stage.
	f="$1"
	while [ -L "$f" ]; do
		target="$(readlink "$f")"
		case "$target" in /*) next="$target" ;; *) next="$(dirname "$f")/$target" ;; esac
		mkdir -p "$out$(dirname "$f")"
		ln -sfn "$target" "$out$f"
		f="$next"
	done
	install -D -m 0644 "$f" "$out$f"
}

# NSS opens these with dlopen, so ldd of the browser does not list them.
modules=""
for f in /usr/lib/*/libsoftokn3.so /usr/lib/*/libfreeblpriv3.so /usr/lib/*/libfreebl3.so /usr/lib/*/libnssckbi.so /usr/lib/*/libnssdbm3.so /usr/lib/*/nss/*.so; do
	[ -e "$f" ] && modules="$modules $f"
done

# Every executable and shared object of the browser bundle, and those modules: what they link against is not the
# browser's to list either (softoken needs SQLite, and without it the browser dies at its first https page).
{
	find "$browser" -type f \( -perm -u+x -o -name '*.so*' \) -print0
	for f in $modules; do printf '%s\0' "$f"; done
} \
	| xargs -0 ldd 2>/dev/null \
	| awk '/=> \//{print $3}' \
	| sort -u \
	| while read -r lib; do
		base="$(basename "$lib")"
		if printf '%s' "$base" | grep -Eq "$skip"; then continue; fi
		copy_lib "$lib"
	done

for f in $modules; do
	copy_lib "$f"
done
# libgbm and Mesa load drivers with dlopen; headless Chromium renders in
# software (SwiftShader ships inside the bundle), so only the loader stubs
# matter and they are already linked. Fontconfig, fonts and their caches:
for d in /etc/fonts /usr/share/fonts /var/cache/fontconfig /usr/share/fontconfig; do
	[ -d "$d" ] || continue
	mkdir -p "$out$(dirname "$d")"
	cp -a "$d" "$out$d"
done
# Shared-memory and D-Bus client libraries need no configuration; the
# machine id makes dbus-less code paths quiet.
[ -f /etc/machine-id ] && install -D -m 0444 /etc/machine-id "$out/etc/machine-id" || true

install -D -m 0755 /usr/bin/tini-static "$out/usr/bin/tini"

# Report what went in, for the build log.
find "$out" -type f | wc -l | xargs printf '%s files collected into the distroless root\n'
