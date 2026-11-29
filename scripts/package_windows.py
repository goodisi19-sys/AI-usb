"""Create a checksummed USB AI Browser Windows test bundle."""
import argparse
import hashlib
import shutil
import tempfile
import zipfile
from pathlib import Path

from windows_dependencies import stage

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = "USB-AI-Browser-1.0-test"


def digest(path):
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("destination", type=Path)
    parser.add_argument("--exe", type=Path, required=True)
    parser.add_argument("--apk", type=Path, required=True)
    parser.add_argument("--go-root", type=Path, required=True)
    parser.add_argument("--chrome-zip", type=Path)
    parser.add_argument("--adb-zip", type=Path)
    args = parser.parse_args()
    output = args.destination.resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="usbai-package-", dir=output.parent) as work:
        work = Path(work)
        bundle = work / PACKAGE
        if args.chrome_zip and args.adb_zip:
            stage(bundle, args.chrome_zip, args.adb_zip)
        elif args.chrome_zip or args.adb_zip:
            parser.error("Supply both cached dependency archives or neither")
        else:
            import subprocess
            import sys

            subprocess.run([sys.executable, ROOT / "scripts/windows_dependencies.py", bundle], check=True)

        (bundle / "android").mkdir()
        shutil.copyfile(args.exe, bundle / "USB-AI-Browser.exe")
        shutil.copyfile(args.apk, bundle / "android" / args.apk.name)
        shutil.copytree(ROOT / "LICENSES", bundle / "LICENSES")
        for name in ("LICENSE", "PATENTS"):
            shutil.copyfile(args.go_root / name, bundle / "LICENSES" / f"Go-{name}.txt")
        for name in ("README-RU.txt", "TEST-REPORT.md"):
            shutil.copyfile(ROOT / name, bundle / name)

        paths = sorted(path for path in bundle.rglob("*") if path.is_file())
        checksum = bundle / "SHA256SUMS.txt"
        checksum.write_text(
            "".join(f"{digest(path)}  {path.relative_to(bundle).as_posix()}\n" for path in paths),
            encoding="utf-8",
        )
        archive = work / "bundle.zip"
        with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED, compresslevel=3) as package:
            for path in [*paths, checksum]:
                package.write(path, path.relative_to(work).as_posix())
        with zipfile.ZipFile(archive) as package:
            invalid = package.testzip()
            if invalid:
                raise ValueError(f"ZIP data validation failed: {invalid}")
        archive.replace(output)
    output.with_suffix(output.suffix + ".sha256").write_text(f"{digest(output)}  {output.name}\n", encoding="ascii")


if __name__ == "__main__":
    main()
