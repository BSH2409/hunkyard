from io import BytesIO
from pathlib import Path
import sys
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
CODEX = ROOT / "integrations/codex"
PLUGIN = CODEX / "plugin/hunkyard"
SKILL_FILES = tuple(
    path.relative_to(PLUGIN).as_posix()
    for path in sorted((PLUGIN / "skills").rglob("*"))
    if path.is_file()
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
