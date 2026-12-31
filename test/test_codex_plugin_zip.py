import json
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory
import unittest
from xml.etree import ElementTree
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]


def icon_size(data):
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return int.from_bytes(data[16:20], "big"), int.from_bytes(data[20:24], "big")
    svg = ElementTree.fromstring(data)
    return int(svg.attrib["width"]), int(svg.attrib["height"])


class CodexPluginZipTest(unittest.TestCase):
    def test_builds_reproducible_skills_only_archive(self):
        with TemporaryDirectory() as tmp:
            output = Path(tmp) / "hunkyard.zip"
            command = [sys.executable, "scripts/build-codex-plugin-zip.py", str(output)]
            subprocess.run(command, cwd=ROOT, check=True)
            original = output.read_bytes()
            subprocess.run(command, cwd=ROOT, check=True)
            self.assertEqual(output.read_bytes(), original)

            with ZipFile(output) as archive:
                self.assertIsNone(archive.testzip())
                names = set(archive.namelist())
                manifest_path = ".codex-plugin/plugin.json"
                manifest = json.loads(archive.read(manifest_path))
                self.assertTrue(manifest["requires_local_executor"])
                self.assertNotIn("hooks", manifest)
                self.assertRegex(manifest["version"], r"^\d+\.\d+\.\d+$")
                interface = manifest["interface"]
                self.assertLessEqual(len(interface["shortDescription"]), 30)
                icons = {interface[key].removeprefix("./") for key in ("logo", "composerIcon")}
                for path in icons:
                    width, height = icon_size(archive.read(path))
                    self.assertEqual(width, height)
                    self.assertGreaterEqual(width, 48)

                self.assertEqual(names, {manifest_path, "LICENSE"} | icons | {
                    "skills/hunkyard/SKILL.md",
                    "skills/hunkyard/references/maintenance-proposal.json",
                    "skills/hunkyard/references/maintenance.md",
                    "skills/hunkyard/references/polish.md",
                    "skills/hunkyard/references/review-workflow.md",
                    "skills/hunkyard/references/rule-writing.md",
                    "skills/hunkyard/references/reviewing.md",
                    "skills/hunkyard/references/rules.md",
                })
                self.assertNotIn("--author Claude", archive.read("skills/hunkyard/references/review-workflow.md").decode())
                body = archive.read("skills/hunkyard/SKILL.md").decode()
                self.assertIn("command -v hunkyard", body.split("\n\n", 2)[2].split("\n\n", 1)[0])
