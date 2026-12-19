"""Check that the downloads, offline archive and published hashes agree."""
import hashlib
import json
import runpy
import tarfile
import tempfile
import unittest
import zipfile
from pathlib import Path


site = runpy.run_path(str(Path(__file__).with_name("prepare-site.py")))


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.source = Path(temp.name)
        self.dest = self.source / "downloads"
        self.version = "2.0.0"
        for _, _, name in site["packages"](self.version):
            (self.source / name).write_text(name)

    def test_downloads_match_archive_and_manifest(self):
        site["assemble"](self.version, self.source, self.dest, False)
        script = (self.dest / "manifest.js").read_text()
        data = json.loads(script.removeprefix("window.auricleRelease = ").removesuffix(";\n"))
        self.assertEqual(set(data["files"]), {"x86_64", "aarch64"})
        for folder in ("assets", "assets/omarchy"):
            for lang in ("ru", "en"):
                name = f"{folder}/demo-{lang}.vtt"
                self.assertEqual(data["captions"][name], (site["ROOT"] / "site" / name).read_text())
        with zipfile.ZipFile(self.dest / "Auricle-all.zip") as archive:
            self.assertEqual(len(archive.namelist()), 9)
            checksums = archive.read("SHA256SUMS").decode().splitlines()
            for formats in data["files"].values():
                self.assertEqual(set(formats), {"deb", "rpm", "arch", "appimage"})
                for item in formats.values():
                    name = item["name"]
                    content = (self.dest / name).read_bytes()
                    self.assertEqual(archive.read(name), content)
                    self.assertEqual(len(content), item["bytes"])
                    self.assertEqual(hashlib.sha256(content).hexdigest(), item["sha256"])
                    self.assertIn(f"{item['sha256']}  {name}", checksums)

    def test_reject_missing_or_changed_package_before_copy(self):
        site["assemble"](self.version, self.source, self.dest, False)
        sums = (self.dest / "SHA256SUMS").read_bytes()
        (self.source / "SHA256SUMS").write_bytes(sums)
        site["assemble"](self.version, self.source, self.dest, True)
        pkg = next(self.source.glob("*_arm64.deb"))
        for contents in [b"changed", b""]:
            pkg.write_bytes(contents)
            with self.assertRaises(ValueError):
                site["assemble"](self.version, self.source, self.dest, True)
            self.assertEqual((self.dest / pkg.name).read_text(), pkg.name)
        pkg.unlink()
        with self.assertRaises(ValueError):
            site["assemble"](self.version, self.source, self.dest, False)

    def test_omarchy_downloads(self):
        site["assemble"](self.version, self.source, self.dest, False)
        for kind in ("plugin", "x86_64", "aarch64"):
            root = "auricle-omarchy-" + kind
            plugin = root + "/io.github.alexali29.auricle/"
            with tarfile.open(self.dest / (root + ".tar.gz")) as archive:
                self.assertTrue(archive.getmember(root + "/install.sh").mode & 0o111)
                self.assertIn(plugin + "art/pro3/bud-left.png", archive.getnames())
                self.assertIn(plugin + "manifest.json", archive.getnames())
                packages = [p for p in archive.getnames() if p.endswith(".pkg.tar.zst")]
                if kind == "plugin":
                    self.assertFalse(packages)
                else:
                    self.assertEqual(len(packages), 1)
                    self.assertTrue(packages[0].endswith(kind + ".pkg.tar.zst"))
                    digest = hashlib.sha256(archive.extractfile(packages[0]).read()).hexdigest()
                    self.assertIn(digest, archive.extractfile(root + "/SHA256SUMS").read().decode())


if __name__ == "__main__":
    unittest.main()
