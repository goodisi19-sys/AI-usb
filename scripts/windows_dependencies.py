"""Stage the pinned open-source browser and ADB Windows components."""
import argparse
import hashlib
import shutil
import tempfile
import urllib.request
import zipfile
from pathlib import Path

CHROMIUM_VERSION = "158.0.8127.88-1.1"
CHROMIUM_PREFIX = f"ungoogled-chromium_{CHROMIUM_VERSION}_windows_x64"
CHROMIUM_URL = f"https://github.com/ungoogled-software/ungoogled-chromium-windows/releases/download/{CHROMIUM_VERSION}/{CHROMIUM_PREFIX}.zip"
CHROMIUM_HASH = "655e039901f3efe9e8b6308397ab9f528ae86617bce844125626d24b82494633"
ADB_URL = "https://dl.google.com/android/repository/platform-tools-latest-windows.zip"
ADB_HASH = "89d108360a3bf2924d3bea837239edaccc22fd6ff5befd3787c4348a9fe4f09d"
ADB_FILES = ("adb.exe", "AdbWinApi.dll", "AdbWinUsbApi.dll", "NOTICE.txt", "source.properties")


def verify(path, expected):
    with open(path, "rb") as file:
        actual = hashlib.file_digest(file, "sha256").hexdigest()
    if actual != expected:
        raise ValueError(f"Unexpected SHA256 for {path.name}. Update the pin only after checking the upstream release.")


def copy_zip_member(archive, source, target):
    target.parent.mkdir(parents=True, exist_ok=True)
    with archive.open(source) as contents, target.open("wb") as file:
        shutil.copyfileobj(contents, file)


def stage(target, chrome_zip, adb_zip):
    verify(chrome_zip, CHROMIUM_HASH)
    verify(adb_zip, ADB_HASH)
    with zipfile.ZipFile(chrome_zip) as archive:
        for member in archive.infolist():
            if member.is_dir():
                continue
            relative = Path(member.filename).relative_to(CHROMIUM_PREFIX)
            if relative.is_absolute() or ".." in relative.parts:
                raise ValueError("Unexpected Chromium archive path")
            copy_zip_member(archive, member, target / "browser" / relative)
    with zipfile.ZipFile(adb_zip) as archive:
        for name in ADB_FILES:
            copy_zip_member(archive, f"platform-tools/{name}", target / "adb" / name)
    if not (target / "browser" / "chrome.exe").is_file():
        raise ValueError("Chromium executable missing from the package")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("destination", type=Path)
    parser.add_argument("--chrome-zip", type=Path)
    parser.add_argument("--adb-zip", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="usbai-deps-") as work:
        cache = Path(work)
        chromium = args.chrome_zip or cache / "chromium.zip"
        adb = args.adb_zip or cache / "platform-tools.zip"
        for url, destination, supplied in ((CHROMIUM_URL, chromium, args.chrome_zip),
                                           (ADB_URL, adb, args.adb_zip)):
            if not supplied:
                with urllib.request.urlopen(url, timeout=60) as response, destination.open("wb") as file:
                    shutil.copyfileobj(response, file)
        stage(args.destination, chromium, adb)


if __name__ == "__main__":
    main()
