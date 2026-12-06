from io import BytesIO
from pathlib import Path
import sys
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
CODEX = ROOT / "integrations/codex"
PLUGIN = CODEX / "plugin/hunkyard"
SKILL_FILES = (
    "skills/hunkyard/SKILL.md",
    "skills/hunkyard/references/review-workflow.md",
    "skills/hunkyard-cli/SKILL.md",
    "skills/hunkyard-preferences/SKILL.md",
    "skills/hunkyard-preferences/references/local-maintenance.md",
    "skills/hunkyard-preferences/schemas/maintenance-proposal.json",
    "skills/hunkyard-preferences-polish/SKILL.md",
    "skills/hunkyard-preferences-polish/references/rule-writing.md",
)

if __name__ == "__main__":
    output = Path(sys.argv[1])
    package = {
        ".codex-plugin/plugin.json": CODEX / "directory/plugin.json",
        "LICENSE": ROOT / "LICENSE",
        "assets/logo.png": CODEX / "directory/assets/logo.png",
        "assets/composer-icon.svg": CODEX / "directory/assets/composer-icon.svg",
        **{name: PLUGIN / name for name in SKILL_FILES},
    }
    contents = BytesIO()
    with ZipFile(contents, "w") as archive:
        for name, source in sorted(package.items()):
            archive.writestr(ZipInfo(name), source.read_bytes(), compress_type=ZIP_DEFLATED)
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(contents.getbuffer())
    print(output)
