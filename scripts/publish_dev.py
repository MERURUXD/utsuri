"""Publish a verified macOS build to the single, mutable dev prerelease."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys


REPO = "MERURUXD/utsuri"
URL = f"https://github.com/{REPO}"
FEED = f"{URL}/releases/download/dev"
MANIFEST = "update-darwin-arm64.json"
INSTALLER = "utsuri-dev-arm64.dmg"
KEY = "update-key.sha256"
SUMS = "SHA256SUMS"
MUTABLE = (INSTALLER, SUMS, MANIFEST)  # The manifest switches clients last.
MARKER = "<!-- utsuri-dev -->"
VERSION = r"[0-9]+\.[0-9]+\.[0-9]+-dev\.[0-9]+"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def api(path, method="GET", *, upload=None, download=False, **fields):
    endpoint = f"repos/{REPO}/{path}"
    command = ["gh", "api", "--method", method]
    if upload:
        endpoint = f"https://uploads.github.com/{endpoint}"
        command += ["--header", "Content-Type: application/octet-stream", "--input", str(upload)]
    elif download:
        command += ["--header", "Accept: application/octet-stream"]
    elif fields:
        command += ["--input", "-"]
    if path == "releases" and method == "GET":
        command += ["--paginate", "--slurp"]
    result = subprocess.check_output(command + [endpoint], input=json.dumps(fields).encode() if fields else None)
    return json.loads(result) if result else None


def digest(path):
    return "sha256:" + hashlib.sha256(path.read_bytes()).hexdigest()


def parts(version):
    return tuple(map(int, re.findall(r"\d+", version)))


def build_files(directory, version, commit):
    """Never publish files outside the expected set, even if listed in SHA256SUMS."""
    require(re.fullmatch(VERSION, version), "Invalid dev version")
    manifest = json.loads((directory / MANIFEST).read_text())
    archive = f"utsuri-dev-{version}-darwin-arm64.tar.gz"
    files = [archive, f"utsuri-{version}-playback-sources.tar", KEY]
    require(manifest["version"] == version and manifest["url"] == f"{FEED}/{archive}"
            and manifest["size"] == (directory / archive).stat().st_size
            and manifest["signature2"] and f"{URL}/commit/{commit}" in manifest["notes"],
            "Dev manifest does not match this commit and archive")
    for delta in manifest.get("deltas", []):
        require(re.fullmatch(VERSION, delta["from"]), "Invalid delta base")
        name = f"utsuri-dev-{delta['from']}-to-{version}-darwin-arm64.delta"
        require(delta["url"] == f"{FEED}/{name}" and delta["signature2"]
                and delta["size"] == (directory / name).stat().st_size, "Invalid delta")
        files.append(name)
    files.extend(MUTABLE)
    paths = {name: directory / name for name in files}
    for path in paths.values():
        require(path.is_file() and not path.is_symlink() and path.stat().st_size, f"Invalid asset {path.name}")
    expected = {f"{digest(p)[7:]}  {n}" for n, p in paths.items() if n != SUMS}
    require(set(paths[SUMS].read_text().splitlines()) == expected, "Release checksums do not match")
    return paths


def release_info(commit, version):
    body = f"""{MARKER}
**[下载 Utsuri Dev（Apple 芯片，macOS 14 或更新版本）]({FEED}/{INSTALLER})**

这是 [main 分支]({URL}/commit/{commit}) 的滚动预发布版。将 Utsuri Dev 拖入「应用程序」，打开后可在「设置 → 通用 → 软件更新」检查新版。开发版单独保存媒体库和设置，只接收 dev 更新。

内置 LGPL 版 libmpv 和 FFmpeg，无需安装 Homebrew。使用 ad hoc 签名，未经 Apple 公证，macOS 可能阻止首次打开。请核对下载来源和[校验值]({FEED}/{SUMS})。

[播放依赖源码]({FEED}/utsuri-{version}-playback-sources.tar) · [构建说明]({URL}/blob/{commit}/README.md)"""
    return dict(tag_name="dev", name=f"Utsuri Dev {version}", body=body, target_commitish=commit,
                prerelease=True, make_latest="false")


def publish(commit, version, paths):
    if api("commits/main")["sha"] != commit:
        print("A newer main build supersedes this run")
        return
    releases = [r for page in api("releases") for r in page if r["tag_name"] == "dev"]
    refs = [r for r in api("git/matching-refs/tags/dev") if r["ref"] == "refs/tags/dev"]
    info = release_info(commit, version)
    if not releases:
        require(not refs, "An unrelated dev tag already exists")
        # GitHub creates the tag only when the fully uploaded draft goes live.
        releases = [api("releases", "POST", draft=True, **info)]
    release, = releases
    require(release["prerelease"] and not release.get("immutable")
            and release["body"].startswith(MARKER), "Refusing to replace an unmanaged release")
    rid = release["id"]
    assets = {a["name"]: a for a in release["assets"]}
    previous = release["name"].removeprefix("Utsuri Dev ")
    require(re.fullmatch(VERSION, previous), "Invalid previous dev version")
    if KEY in assets:
        require(assets[KEY]["digest"] == digest(paths[KEY]), "Restore the original dev signing key")
    else:
        require(release["draft"], "Published release is missing its key fingerprint")

    def delete(name):
        if name in assets:
            api(f"releases/assets/{assets[name]['id']}", "DELETE")
            del assets[name]

    def finish_switch():
        # Editing a release does not move its tag. A retry can reach here
        # after either operation succeeded but its response was lost.
        require(all(name in assets for name in MUTABLE), "Incomplete published dev release")
        if refs and refs[0]["object"]["sha"] != commit:
            api("git/refs/tags/dev", "PATCH", sha=commit, force=False)
        for name in MUTABLE:
            delete(name + ".old")

    def publish_metadata():
        api(f"releases/{rid}", "PATCH", draft=False, **info)
        finish_switch()

    if not release["draft"]:
        ref, = refs
        require(ref["object"]["type"] == "commit", "Expected a lightweight dev tag")
        old = ref["object"]["sha"]
        subprocess.run(["git", "merge-base", "--is-ancestor", old, commit], check=True)
        if previous == version:
            require(f"{URL}/commit/{commit}" in release["body"], "Version already used by another commit")
            finish_switch()
            print("Dev already published")
            return
        require(parts(version) > parts(previous), "Refusing a dev downgrade")
        if MANIFEST + ".old" in assets and MANIFEST in assets:
            # The switch reached the public feed before the release title
            # changed. Clients might already have this archive's signature.
            live = api(f"releases/assets/{assets[MANIFEST]['id']}", download=True)
            require(re.fullmatch(VERSION, live["version"]), "Invalid live dev version")
            previous = live["version"]
            if previous == version:
                require(f"{URL}/commit/{commit}" in live["notes"], "Version used by another commit")
                publish_metadata()
                return
            require(parts(version) > parts(previous), "Refusing to downgrade the live feed")

    def rename(name, target):
        assets[target] = api(f"releases/assets/{assets[name]['id']}", "PATCH", name=target)
        del assets[name]

    # Repair an interrupted rename before staging a new build. Keep the
    # current feed and everything it references until all uploads verify.
    for name in MUTABLE:
        if name not in assets and name + ".old" in assets:
            rename(name + ".old", name)
    for name, path in paths.items():
        target = name + ".next" if name in MUTABLE else name
        checksum = digest(path)
        if target in assets and assets[target].get("digest") == checksum:
            continue
        if target in assets:
            # A failed run can leave files for this as-yet unpublished
            # version. Never replace an archive named by the live release.
            require(name in MUTABLE or release["draft"] or
                    (version in target and MANIFEST + ".old" not in assets), f"Refusing to overwrite {target}")
            delete(target)
        asset = api(f"releases/{rid}/assets?name={target}", "POST", upload=path)
        require(asset["state"] == "uploaded" and asset["name"] == target
                and asset["digest"] == checksum, f"Upload verification failed for {target}")
        assets[target] = asset

    require(api("commits/main")["sha"] == commit, "Main advanced during upload")
    try:
        for name in MUTABLE:
            delete(name + ".old")
            if name in assets:
                rename(name, name + ".old")
            rename(name + ".next", name)
    except Exception:
        # A failed request may already have renamed its asset on GitHub.
        assets = {a["name"]: a for a in api(f"releases/{rid}")["assets"]}
        if MANIFEST in assets and MANIFEST + ".old" in assets:
            raise  # The feed is live. Resume without replacing its files.
        for name in reversed(MUTABLE):
            if name + ".old" not in assets:
                continue
            if name in assets:
                delete(name + ".next")
                rename(name, name + ".next")
            rename(name + ".old", name)
        raise
    publish_metadata()
    # A client can still be holding the previous manifest.
    for name in list(assets):
        match = re.fullmatch(rf"utsuri-(?:dev-)?(?:{VERSION}-to-)?({VERSION})-"
                             r"(?:darwin-arm64\.(?:tar\.gz|delta)|playback-sources\.tar)", name)
        if match and match[1] not in {version, previous}:
            delete(name)
    print(f"{URL}/releases/tag/dev")


if __name__ == "__main__":
    require(os.environ.get("GITHUB_REPOSITORY") == REPO and os.environ.get("GITHUB_REF") == "refs/heads/main",
            "Only the main workflow publishes dev")
    head = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    require(head == os.environ["GITHUB_SHA"], "Wrong checkout")
    base = json.loads(Path("cmd/utsuri-desktop/mygo.json").read_text())["version"]
    count = subprocess.check_output(["git", "rev-list", "--count", head], text=True).strip()
    current = f"{base}-dev.{count}"
    publish(head, current, build_files(Path(sys.argv[1]), current, head))
