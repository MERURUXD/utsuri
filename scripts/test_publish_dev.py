"""Run the real dev rollout against a local model of GitHub's asset API."""

import copy
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import publish_dev as dev


class Rollout(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name)
        self.release = None
        self.tag = self.fail_rename = None
        self.serial = 0
        for mock in (patch.object(dev, "api", self.request),
                     patch.object(dev.subprocess, "run"), patch("builtins.print")):
            mock.start()
            self.addCleanup(mock.stop)

    def request(self, path, method="GET", *, upload=None, download=False, **fields):
        if path == "commits/main":
            return {"sha": self.head}
        if path == "git/matching-refs/tags/dev":
            return [{"ref": "refs/tags/dev", "object": {"type": "commit", "sha": self.tag}}] if self.tag else []
        if path == "git/refs/tags/dev":
            self.assertEqual(fields, {"sha": self.head, "force": False})
            self.tag = fields["sha"]
            return
        if path == "releases" and method == "GET":
            return [[copy.deepcopy(self.release)] if self.release else []]
        if path == "releases/1" and method == "GET":
            return copy.deepcopy(self.release)
        if path in ("releases", "releases/1"):
            self.assertTrue(fields["prerelease"])
            self.assertEqual(fields["make_latest"], "false")
            if method == "POST":
                self.assertIsNone(self.release)
                self.assertTrue(fields["draft"])
                self.release = dict(id=1, assets=[])
            elif not self.tag:
                self.tag = self.head
            self.release.update(fields)
            return copy.deepcopy(self.release)
        assets = self.release["assets"]
        if upload:
            self.serial += 1
            name = path.split("?name=")[1]
            self.assertNotIn(name, self.remote())
            asset = dict(id=self.serial, name=name, state="uploaded", digest=dev.digest(upload))
            if upload.name == dev.MANIFEST:
                asset["manifest"] = json.loads(upload.read_text())
            assets.append(asset)
            return dict(asset)
        item, = (a for a in assets if path == f"releases/assets/{a['id']}")
        if download:
            return item["manifest"]
        if method == "DELETE":
            assets.remove(item)
            return
        self.assertEqual(method, "PATCH")
        name = fields["name"]
        self.assertNotIn(name, self.remote())
        if self.fail_rename == name:
            self.fail_rename = None
            raise RuntimeError("Connection lost")
        item["name"] = name
        return dict(item)

    def remote(self):
        return {a["name"]: a["digest"] for a in self.release["assets"]}

    def build(self, n, key="dev", content="app"):
        self.head = f"{n:040x}"
        version = f"0.1.0-dev.{n}"
        archive = f"utsuri-dev-{version}-darwin-arm64.tar.gz"
        manifest = dict(version=version, signature2="signed", size=len(content),
                        url=f"{dev.FEED}/{archive}", notes=f"{dev.URL}/commit/{self.head}")
        data = {archive: content, f"utsuri-{version}-playback-sources.tar": "src",
                dev.INSTALLER: version, dev.KEY: key, dev.MANIFEST: json.dumps(manifest)}
        for name, value in data.items():
            (self.directory / name).write_text(value)
        (self.directory / dev.SUMS).write_text("".join(
            f"{dev.digest(self.directory / name)[7:]}  {name}\n" for name in data))
        return self.head, version, dev.build_files(self.directory, version, self.head)

    def test_rolling_release(self):
        for n in (9, 10, 11, 11):
            commit, version, files = self.build(n)
            dev.publish(commit, version, files)
            self.assertEqual(self.tag, commit)
            self.assertFalse(self.release["draft"])
            for name, path in files.items():
                self.assertEqual(self.remote()[name], dev.digest(path))
        self.assertIn("utsuri-dev-0.1.0-dev.10-darwin-arm64.tar.gz", self.remote())
        self.assertFalse(any("dev.9-" in name for name in self.remote()))

    def test_failed_switch_restores_live_files_and_can_retry(self):
        dev.publish(*self.build(1))
        old, tag = self.remote(), self.tag
        self.fail_rename = dev.MANIFEST
        with self.assertRaisesRegex(RuntimeError, "Connection lost"):
            dev.publish(*self.build(2))
        self.assertEqual(self.tag, tag)
        for name, value in old.items():
            self.assertEqual(self.remote()[name], value)
        dev.publish(*self.build(2, content="rebuilt"))
        self.assertEqual(self.tag, self.head)

    def test_retry_after_release_switched_but_tag_update_failed(self):
        dev.publish(*self.build(1))
        commit, version, files = self.build(2)

        def interrupted(path, *args, **kwargs):
            if path == "git/refs/tags/dev":
                raise TimeoutError
            return self.request(path, *args, **kwargs)

        with patch.object(dev, "api", interrupted), self.assertRaises(TimeoutError):
            dev.publish(commit, version, files)
        self.assertNotEqual(self.tag, commit)
        live = self.remote()
        dev.publish(*self.build(2, content="rebuilt"))
        self.assertEqual(self.tag, commit)
        self.assertEqual(self.remote(), {n: digest for n, digest in live.items() if not n.endswith(".old")})

    def test_retry_after_lost_manifest_response_preserves_published_bytes(self):
        dev.publish(*self.build(1))
        commit, version, files = self.build(2)

        def lost_response(path, *args, **kwargs):
            result = self.request(path, *args, **kwargs)
            if kwargs.get("name") == dev.MANIFEST:
                raise TimeoutError
            return result

        with patch.object(dev, "api", lost_response), self.assertRaises(TimeoutError):
            dev.publish(commit, version, files)
        self.assertNotEqual(self.tag, commit)
        live = self.remote()
        dev.publish(*self.build(2, content="rebuilt"))
        self.assertEqual(self.tag, commit)
        self.assertEqual(self.release["name"], "Utsuri Dev " + version)
        self.assertEqual(self.remote(), {n: digest for n, digest in live.items() if not n.endswith(".old")})

    def test_guards(self):
        dev.publish(*self.build(2))
        old = self.remote()
        with self.assertRaisesRegex(RuntimeError, "key"):
            dev.publish(*self.build(3, key="new"))
        with self.assertRaisesRegex(RuntimeError, "downgrade"):
            dev.publish(*self.build(1))
        stale = self.build(3)
        self.head = "newer"
        dev.publish(*stale)
        self.release["prerelease"] = False
        with self.assertRaisesRegex(RuntimeError, "unmanaged"):
            dev.publish(*self.build(3))
        self.assertEqual(old, self.remote())

    def test_rejects_corrupt_or_unexpected_assets(self):
        commit, version, files = self.build(1)
        files[dev.INSTALLER].write_text("damaged")
        with self.assertRaisesRegex(RuntimeError, "checksums"):
            dev.build_files(self.directory, version, commit)
        self.build(1)
        with files[dev.SUMS].open("a") as sums:
            sums.write("extra  keys.txt\n")
        with self.assertRaisesRegex(RuntimeError, "checksums"):
            dev.build_files(self.directory, version, commit)


if __name__ == "__main__":
    unittest.main()
