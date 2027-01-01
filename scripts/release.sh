#!/bin/bash
# Only "draft" writes to GitHub. The dev workflow publishes its verified
# build separately, without giving this script a GitHub write token.
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }
usage() {
	echo "usage: scripts/release.sh preview [X.Y.Z] | keygen | verify | dev | {build|draft} X.Y.Z NOTES_FILE" >&2
	exit 2
}

repo=MERURUXD/utsuri
root=$(cd "$(dirname "$0")/.." && pwd -P)
keys=${UTSURI_UPDATE_KEYS:-"$HOME/.config/utsuri/update-keys"}
mode=${1:-}
# Keep the signing secret out of child environments, including build tools.
dev_key=${UTSURI_DEV_UPDATE_KEY:-}
unset UTSURI_DEV_UPDATE_KEY
case "$mode" in
	preview) [[ $# -le 2 ]] || usage ;;
	keygen|verify|dev) [[ $# == 1 ]] || usage ;;
	build|draft) [[ $# == 3 && -s "$3" ]] || usage ;;
	*) usage ;;
esac
[[ $(uname -sm) == "Darwin arm64" ]] || fail "Requires an Apple silicon Mac"
export GOWORK=off GOFLAGS= COPYFILE_DISABLE=1
unset MYGO_UPDATER_PRIVATE_KEY MYGO_LDFLAGS MYGO_INSPECTOR
mygo() {
	CGO_ENABLED=0 go run "github.com/egoist/mygo/cmd/mygo@$(go list -m -f '{{.Version}}' github.com/egoist/mygo)" "$@"
}

work=$(mktemp -d /private/tmp/utsuri-package.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
if [[ $mode == build || $mode == draft ]]; then
	cp "$3" "$work/notes"
	grep -q '[^[:space:]]' "$work/notes" || fail "Empty release notes"
fi
cd "$root"
if [[ $mode == dev ]]; then
	keys=${UTSURI_DEV_UPDATE_KEYS:-"$HOME/.config/utsuri/dev-update-keys"}
	if [[ -n $dev_key ]]; then
		keys=$work/dev-keys
		mkdir -m 700 "$keys"
		printf '%s\n' "${UTSURI_DEV_UPDATE_PUBLIC_KEY:?Missing dev public key}" > "$keys/mygo-update.pub"
	fi
fi
if [[ $mode != preview && $mode != verify ]]; then
	[[ "$keys" == /* ]] || fail "Choose an absolute key directory outside the repository"
	keys=$(python3 -c 'import os, sys; print(os.path.realpath(sys.argv[1]))' "$keys")
	[[ "$keys/" != "$root/"* ]] || fail "Keep update keys outside the repository"
fi
if [[ $mode == keygen ]]; then
	umask 077
	mygo keygen -o "$keys"
	exit
fi
version=${2:-$(jq -r .version cmd/utsuri-desktop/mygo.json)}
[[ "$version" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || usage
tag=v$version
commit=$(git rev-parse HEAD)
name=Utsuri
slug=utsuri
identity=-
profile=
mkdir "$work/repo"
if [[ $mode == dev ]]; then
	[[ $(git rev-parse --is-shallow-repository) == false ]] || fail "Dev versions require the full main history"
	version=$version-dev.$(git rev-list --count "$commit")
	tag=dev
	name='Utsuri Dev'
	slug=utsuri-dev
	export MYGO_LDFLAGS='-X main.releaseChannel=dev'
	printf '[查看本次更新](https://github.com/%s/commit/%s)\n' "$repo" "$commit" > "$work/notes"
fi
if [[ $mode == preview ]]; then
	# Use the current contents of tracked files, never local configuration.
	git ls-files -z | tar -cf - --null -T - | tar -xf - -C "$work/repo"
	keys=$work/preview-keys
	mygo keygen -o "$keys" >/dev/null
	echo "本地打包测试" > "$work/notes"
	export MYGO_LDFLAGS='-X main.releaseChannel=preview'
else
	status=$(git status --porcelain)
	[[ -z $status ]] || fail "Commit the changes before a release build"
	if [[ $mode == build || $mode == draft ]]; then
		identity=${UTSURI_SIGN_IDENTITY:--}
		profile=${UTSURI_NOTARY_PROFILE:-}
	fi
	if [[ $identity != - || -n $profile ]]; then
		[[ $identity == 'Developer ID Application: '* && -n $profile ]] ||
			fail "Supply both a Developer ID Application identity and a notary keychain profile"
	fi
	git archive "$commit" | tar -xf - -C "$work/repo"
fi
if [[ $mode != verify ]]; then
	[[ -s "$keys/mygo-update.pub" && ( -s "$keys/mygo-update.key" || ( $mode == dev && -n $dev_key ) ) ]] ||
		fail "Missing update keys. Restore the original pair or run keygen for the first release only."
	public=$(cat "$keys/mygo-update.pub")
	fingerprint=$(printf '%s' "$public" | shasum -a 256 | cut -d' ' -f1)
fi
if [[ $mode == draft ]]; then
	check_target() {
		local existing
		[[ $(gh api "repos/$repo/commits/main" --jq .sha) == "$commit" ]] || fail "Build the published main commit"
		existing=$(git ls-remote --tags "https://github.com/$repo.git" "refs/tags/$tag")
		[[ -z $existing ]] || fail "$tag already exists"
	}
	check_target
	gh api --paginate --slurp "repos/$repo/releases" > "$work/releases.json"
	# A fresh key pair would sign valid packages that no installed copy trusts.
	previous=$(jq -r --arg tag "$tag" '
		def version: ltrimstr("v") | split(".") | map(tonumber);
		[.[][]] | if any(.tag_name == $tag) then error("Release already exists") else . end |
		map(select(.draft == false and .prerelease == false) | .tag_name) | max_by(version) // empty |
		if version >= ($tag | version) then error("Version must increase") else . end
	' "$work/releases.json")
	if [[ -n $previous ]]; then
		gh release download "$previous" --repo "$repo" --pattern update-key.sha256 --dir "$work"
		[[ $(cat "$work/update-key.sha256") == "$fingerprint" ]] || fail "Restore the original update keys"
	fi
fi

cd "$work/repo"
export CGO_ENABLED=0
go mod verify
command -v ffmpeg >/dev/null || fail "Install ffmpeg to generate the local playback test clip"
app=cmd/utsuri-desktop
resources=$app/resources
# The source archive is part of the cache and ships beside every installer.
stamp=$({ cat scripts/runtime.{sh,lock}; xcodebuild -version; } | shasum -a 256 | cut -d' ' -f1)
runtime=$root/dist/runtime/$stamp
if [[ ! -d $runtime ]]; then
	mkdir -p "$root/dist/runtime"
	scripts/runtime.sh "$work/runtime"
	(cd "$work/runtime" && shasum -a 256 playback/* licenses/* playback-sources.tar > SHA256SUMS)
	mv "$work/runtime" "$runtime"
fi
(cd "$runtime" && shasum -a 256 playback/* licenses/* playback-sources.tar | cmp SHA256SUMS -) ||
	fail "Damaged playback runtime cache: $runtime"
for recipe in runtime.sh runtime.lock; do
	tar -xOf "$runtime/playback-sources.tar" "sources/$recipe" | cmp "scripts/$recipe" - ||
		fail "Mismatched playback sources: $runtime"
done
if [[ $mode == draft || $mode == verify ]]; then
	# Hosted Mac runners have three cores. Keep the full race suite enabled.
	GOFLAGS=-timeout=30m UTSURI_LIBMPV="$runtime/playback/libmpv.2.dylib" PATH="$runtime/playback:$PATH" scripts/check.sh
	[[ $mode != verify ]] || exit 0
fi
licenses=$resources/licenses
mkdir -p "$resources/playback" "$licenses/playback"
cp "$runtime/playback/"* "$resources/playback/"
cp "$runtime/licenses/"* "$licenses/playback/"
cp LICENSE NOTICE "$licenses/"
cp -R internal/playback/mpv/shaders "$licenses/"
for base in internal/desktop{,/glass,/lineicon}; do
	mkdir -p "$licenses/$base"
	find "$base" -maxdepth 1 -type f \( -name 'LICENSE*' -o -name '*NOTICE*' \) -exec cp {} "$licenses/$base/" \;
done
goroot=$(go env GOROOT)
# Homebrew puts the license beside libexec.
if [[ ! -f $goroot/LICENSE && ${goroot##*/} == libexec ]]; then
	goroot=$goroot/..
fi
cp "$goroot/LICENSE" "$licenses/Go-LICENSE"
go list -deps -tags mygo_updates -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' "./$app" |
	sort -u | while read -r module ver dir; do
		[[ -n $module ]] || continue
		dest=$licenses/go/$module@$ver
		mkdir -p "$dest"
		find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'UNLICENSE*' \) -exec cp {} "$dest/" \;
		echo "$module $ver  https://pkg.go.dev/$module@$ver"
	done > "$licenses/modules.txt"

cd "$app"
{ printf '## %s\n\n' "$version"; cat "$work/notes"; } > CHANGELOG.md
jq --arg repo "$repo" --arg public "$public" --arg key "$keys/mygo-update.key" \
	--arg profile "$profile" --arg mode "$mode" '
	.updates = {github:$repo, publicKey:$public, privateKey:$key} |
	if $mode == "preview" then .identifier += ".preview" | .updates.deltas = 0 | del(.urlSchemes) else . end |
	if $mode == "dev" then
		.name = "Utsuri Dev" | .identifier += ".dev" | del(.urlSchemes, .updates.github) |
		.updates.url = ("https://github.com/" + $repo + "/releases/download/dev") | .updates.deltas = 1
	else . end |
	if $profile != "" then .macos.notarize = {keychainProfile:$profile} else . end
' mygo.json > "$work/config"
mv "$work/config" mygo.json
if [[ $mode == dev && -n $dev_key ]]; then
	(umask 077; printf '%s\n' "$dev_key" > "$work/dev-keys/mygo-update.key")
	unset dev_key
fi
mygo build -platform darwin/arm64 -version "$version" -sign "$identity" -o "$work/out"
rm -f "$work/dev-keys/mygo-update.key"
if [[ $mode == preview ]]; then
	# The older app trusts the same throwaway key and reads the new archive
	# beside it. This exercises the regular update window without a release.
	jq 'del(.updates.privateKey)' mygo.json > "$work/config"
	mv "$work/config" mygo.json
	mygo build -platform darwin/arm64 -version "$version-preview" -sign - -skip-dmg -o "$work/older"
fi

cd "$work/out/darwin-arm64"
dmg=$slug-$version-arm64.dmg
archive=$slug-$version-darwin-arm64.tar.gz
manifest=update-darwin-arm64.json
sources=utsuri-$version-playback-sources.tar
bundle="$name.app"
codesign --verify --deep --strict "$bundle"
hdiutil verify "$dmg"
"$bundle/Contents/Resources/playback/ffprobe" -version >/dev/null
# Use the actual bundled libraries, including the desktop's lookup order.
# A passing probe against a fallback Homebrew library would hide a broken DMG.
check=$work/check.app/Contents
mkdir -p "$check/MacOS"
ln -s "$PWD/$bundle/Contents/Resources" "$check/Resources"
(cd "$work/repo" && go build -o "$check/MacOS/utsuri" ./cmd/utsuri)
player=$check/Resources/playback
UTSURI_LIBMPV= PATH="$player:$PATH" "$check/MacOS/utsuri" --lang en --db "$work/check.db" --json doctor |
	jq -e --arg dir "$player" '
	.libmpv == ($dir + "/libmpv.2.dylib") and .ffprobe == ($dir + "/ffprobe") and .test == "Passed"
' >/dev/null || fail "Bundled playback test failed"
if [[ -n $profile ]]; then
	xcrun stapler validate "$bundle"
	xcrun stapler validate "$dmg"
fi
[[ $(plutil -extract CFBundleShortVersionString raw "$bundle/Contents/Info.plist") == "$version" ]] || fail "Wrong bundle version"
if [[ $mode == dev ]]; then
	[[ $(plutil -extract CFBundleIdentifier raw "$bundle/Contents/Info.plist") == app.utsuri.desktop.dev ]] || fail "Wrong dev identity"
	# Keep the installer link stable. The updater needs immutable archive URLs.
	mv "$dmg" utsuri-dev-arm64.dmg
	dmg=utsuri-dev-arm64.dmg
fi
jq -e --arg v "$version" --arg url "https://github.com/$repo/releases/download/$tag/$archive" \
	--argjson size "$(stat -f %z "$archive")" '
	.version == $v and .url == $url and .size == $size and
	(.signature2 | length > 0) and (.notes | length > 0)
' "$manifest" >/dev/null || fail "Invalid update manifest"
mkdir "$work/extracted"
tar -xzf "$archive" -C "$work/extracted"
diff -qr "$bundle" "$work/extracted/$bundle"
[[ -x "$work/extracted/$bundle/Contents/Resources/playback/ffprobe" ]] || fail "Update lost the ffprobe executable bit"
cp "$runtime/playback-sources.tar" "$sources"
echo "$fingerprint" > update-key.sha256
shopt -s nullglob
assets=("$dmg" "$archive" "$sources" *.delta "$manifest" update-key.sha256)
shasum -a 256 "${assets[@]}" > SHA256SUMS
shasum -a 256 -c SHA256SUMS

result=$(mktemp -d "$root/dist/$mode-v$version.XXXXXXXX")
cp "${assets[@]}" SHA256SUMS "$result/"
ditto "$bundle" "$result/$bundle"
if [[ $mode == preview ]]; then
	ditto "$work/older/darwin-arm64/Utsuri.app" "$result/Rehearsal.app"
	codesign --verify --deep --strict "$result/Rehearsal.app"
fi
echo "Verified $result"
if [[ $mode == dev && -n ${GITHUB_OUTPUT:-} ]]; then
	echo "directory=$result" >> "$GITHUB_OUTPUT"
fi
if [[ $mode == draft ]]; then
	# Never clobber existing assets. A failed upload leaves a private draft.
	check_target
	gh release create "$tag" --repo "$repo" --draft --target "$commit" \
		--title "Utsuri $version" --notes-file "$work/notes" "${assets[@]}" SHA256SUMS
fi
