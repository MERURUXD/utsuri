#!/bin/bash
# Build the relocatable macOS player and its matching source distribution.
# An extracted source distribution can run this same script offline.
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
export COPYFILE_DISABLE=1 PYTHONNOUSERSITE=1 MACOSX_DEPLOYMENT_TARGET=14.0 LC_ALL=C
unset CFLAGS CPPFLAGS CXXFLAGS LDFLAGS PKG_CONFIG_PATH PYTHONPATH CPATH LIBRARY_PATH
unset GH_TOKEN GITHUB_TOKEN MYGO_UPDATER_PRIVATE_KEY
[[ $(uname -sm) == 'Darwin arm64' ]] || { echo "Requires an Apple silicon Mac" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?Usage: runtime.sh NEW_OUTPUT_DIRECTORY}
mkdir "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d /private/tmp/utsuri-runtime.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
cd "$work"
prefix=$work/prefix
jobs=$(getconf _NPROCESSORS_ONLN)
mkdir -p src sources "$prefix/bin" "$out/playback" "$out/licenses"
cp "$here"/{runtime.sh,runtime.lock} sources/
while read -r hash name url; do
	file="sources/$name.tar"
	if [[ -f "$here/$name.tar" ]]; then
		cp "$here/$name.tar" "$file"
	else
		echo "Fetching $name"
		curl -q --proto '=https' -fsSL --retry 3 -o "$file" "$url"
	fi
	echo "$hash  $file" | shasum -a 256 -c -
	mkdir "src/$name"
	tar -xf "$file" -C "src/$name" --strip-components 1
done < "$here/runtime.lock"
tar -cf "$out/playback-sources.tar" sources

# Bootstrap build tools in the scratch directory. Nothing installed on the host
# (in particular no Homebrew library) should enter the dependency graph.
export PATH="$prefix/bin:$PATH" PKG_CONFIG_LIBDIR="$prefix/lib/pkgconfig"
SDKROOT=$(xcrun --sdk macosx --show-sdk-path)
export CC=clang CXX=clang++ SDKROOT
(cd src/ninja && python3 configure.py --bootstrap && cp ninja "$prefix/bin/")
# pkgconf would otherwise omit -I and -L flags under its own prefix.
(cd src/pkgconf && ./configure --prefix="$prefix" --disable-shared \
	--with-system-libdir=/usr/lib --with-system-includedir=/usr/include && make -j"$jobs" && make install)
ln -sf pkgconf "$prefix/bin/pkg-config"
export PKG_CONFIG="$prefix/bin/pkg-config"
export LDFLAGS=-Wl,-headerpad_max_install_names
meson_build() {
	local name=$1
	shift
	python3 src/meson/meson.py setup "build/$name" "src/$name" --prefix="$prefix" \
		--libdir=lib --buildtype=release --default-library=shared --wrap-mode=nodownload \
		-Dauto_features=disabled "$@"
	ninja -j"$jobs" -C "build/$name" install
}

meson_build dav1d -Denable_tools=false -Denable_tests=false
# Keep local file playback, hardware decoding and metadata probing. Exclude
# network protocols, encoders and the CLI player from the bundled build.
(cd src/ffmpeg && ./configure --prefix="$prefix" --cc=clang --pkg-config="$PKG_CONFIG" --disable-autodetect \
	--disable-gpl --disable-nonfree --enable-shared --disable-static \
	--disable-debug --disable-doc --disable-ffplay --disable-ffmpeg --disable-avdevice \
	--disable-network --disable-encoders --disable-muxers --enable-libdav1d \
	--enable-videotoolbox --enable-audiotoolbox --enable-zlib --enable-bzlib --enable-iconv \
	--extra-cflags="-I$prefix/include" --extra-ldflags="-L$prefix/lib" --extra-libs=-liconv \
	&& make -j"$jobs" && make install)
grep -q '^#define CONFIG_GPL 0$' src/ffmpeg/config.h
grep -q '^#define CONFIG_NONFREE 0$' src/ffmpeg/config.h
grep -q '^#define CONFIG_NETWORK 0$' src/ffmpeg/config.h
grep -q '^#define CONFIG_LIBDAV1D_DECODER 1$' src/ffmpeg/config_components.h

meson_build freetype -Dzlib=system
meson_build fribidi -Ddocs=false -Dbin=false -Dtests=false
meson_build harfbuzz -Dfreetype=enabled -Dsubset=disabled -Dtests=disabled -Dutilities=disabled \
	-Draster=disabled -Dvector=disabled -Dgpu=disabled
(cd src/libunibreak && ./configure --prefix="$prefix" --disable-static && make -j"$jobs" && make install)
meson_build libass -Dcoretext=enabled -Dlibunibreak=enabled -Dasm=enabled
for name in glad jinja markupsafe fast_float Vulkan-Headers; do
	cp -R "src/$name/." "src/libplacebo/3rdparty/$name/"
done
meson_build libplacebo -Ddemos=false -Dopengl=enabled -Dgl-proc-addr=enabled
# mpv 0.42.0 references a Vulkan-only class even in an OpenGL-only build.
# https://github.com/mpv-player/mpv/commit/f32e7ef1e8cd31378a3fb171ed1fa887f8df501f
sed -i '' -e '/as? MetalLayer {/i\
        // Utsuri, 2027-01-01: support building without Vulkan.
' -e 's/as? MetalLayer/as? CAMetalLayer/' src/mpv/video/out/mac/view.swift
export CLANG_MODULE_CACHE_PATH="$work/modules"
meson_build mpv -Dgpl=false -Dcplayer=false -Dlibmpv=true -Dbuild-date=false \
	-Dlua=disabled -Dgl-cocoa=enabled -Dcocoa=enabled -Dvideotoolbox-gl=enabled \
	-Dswift-build=enabled -Dswift-flags="-target arm64-apple-macosx$MACOSX_DEPLOYMENT_TARGET -module-cache-path $work/modules" \
	-Dmacos-10-15-4-features=enabled -Dmacos-11-features=enabled -Dmacos-11-3-features=enabled -Dmacos-12-features=enabled \
	-Dcoreaudio=enabled -Diconv=enabled -Dzlib=enabled
grep -q '^#define HAVE_GPL 0$' build/mpv/config.h
for feature in COREAUDIO GL VIDEOTOOLBOX_GL; do
	grep -q "^#define HAVE_$feature 1$" build/mpv/config.h
done

# Copy only the libraries actually used. Use their install names instead of
# shipping a chain of symlinks. Every non-system dependency is a sibling.
player=$out/playback
cp "$prefix/bin/ffprobe" "$player/"
cp -L "$prefix/lib/libmpv.2.dylib" "$player/"
relocate() {
	local file=$1 dep name deps rpaths path skip=1
	local -a args=()
	chmod u+w "$file"
	if [[ $file == *.dylib ]]; then
		skip=2 # The first entry is the library's own install name.
		args+=(-id "@loader_path/${file##*/}")
	fi
	# mpv links its Swift helpers with a search path into the build Xcode.
	rpaths=$(otool -l "$file" | awk '/cmd LC_RPATH/{getline; getline; sub(/^ *path /,""); sub(/ \(offset .*$/,""); print}')
	while IFS= read -r path; do
		[[ -z $path || $path == /usr/lib/swift ]] || args+=(-delete_rpath "$path")
	done <<< "$rpaths"
	deps=$(otool -L "$file" | awk -v skip="$skip" 'NR>skip {print $1}')
	while read -r dep; do
		case "$dep" in
		""|/usr/lib/*|/System/Library/*) continue ;;
		"$prefix/lib/"*|@rpath/*|@loader_path/*) ;;
		*) echo "Unexpected library in $file: $dep" >&2; exit 1 ;;
		esac
		name=${dep##*/}
		if [[ ! -f "$player/$name" ]]; then
			cp -L "$prefix/lib/$name" "$player/$name"
			relocate "$player/$name"
		fi
		args+=(-change "$dep" "@loader_path/$name")
	done <<< "$deps"
	install_name_tool "${args[@]}" "$file"
	codesign --force --sign - "$file"
	codesign --verify --strict "$file"
}
relocate "$player/libmpv.2.dylib"
relocate "$player/ffprobe"
otool -L "$player"/* | awk '/^\t/ && $1 !~ /^(\/usr\/lib\/|\/System\/Library\/|@loader_path\/)/ {print; exit 1}'
otool -l "$player"/* | awk '$1=="minos" && $2+0>14 {print; exit 1}'
"$player/ffprobe" -version

for path in mpv/{Copyright,LICENSE.LGPL} ffmpeg/{LICENSE.md,COPYING.LGPLv2.1} \
	dav1d/COPYING freetype/docs/FTL.TXT fribidi/COPYING harfbuzz/COPYING \
	libunibreak/LICENCE libass/COPYING libplacebo/LICENSE glad/LICENSE fast_float/LICENSE-MIT \
	Vulkan-Headers/LICENSE.md Vulkan-Headers/LICENSES/Apache-2.0.txt Vulkan-Headers/LICENSES/MIT.txt; do
	cp "src/$path" "$out/licenses/${path%%/*}-${path##*/}"
done
