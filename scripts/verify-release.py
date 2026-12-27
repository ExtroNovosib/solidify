#!/usr/bin/env python3
"""Verify a freshly built, trusted local GoReleaser snapshot before publication."""
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import zipfile


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def binary_from(path, name):
    """Read named bytes only. Never unpack arbitrary paths from the archive."""
    documents = ("LICENSE", "README.md", "CHANGELOG.md")
    expected = sorted((*documents, name))
    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            require(sorted(archive.namelist()) == expected, f"unexpected files in {path}")
            files = {f: archive.read(f) for f in expected}
    else:
        with tarfile.open(path, "r:gz") as archive:
            require(sorted(archive.getnames()) == expected and
                    all(m.isfile() for m in archive.getmembers()) and
                    archive.getmember(name).mode & 0o111, f"incorrect files or modes in {path}")
            files = {f: archive.extractfile(f).read() for f in expected}
    for doc in documents:
        require(files[doc] == Path(doc).read_bytes(), f"stale {doc} in {path}")
    return files[name]


def check_sbom(sbom, archive, digest, name, binary):
    require(sbom["spdxVersion"].startswith("SPDX-2.") and sbom["name"] == archive
            and any(p["name"] == archive and p.get("versionInfo") == "sha256:" + digest
                    for p in sbom["packages"]), f"SBOM does not describe {archive}")
    matches = [f for f in sbom["files"] if f["fileName"] == name]
    require(len(matches) == 1 and
            any(c["algorithm"] == "SHA256" and c["checksumValue"] == sha(binary)
                for c in matches[0]["checksums"]), f"SBOM binary mismatch in {archive}")


def verify(dist, work):
    meta = json.loads((dist / "metadata.json").read_text())
    version = meta["version"]
    commit = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    require(meta["project_name"] == "solidlint" and meta["commit"] == commit
            and re.fullmatch(r"[0-9][a-zA-Z0-9.+_-]*", version), "incorrect build metadata")
    checksums = {}
    for line in (dist / "checksums.txt").read_text().splitlines():
        digest, filename = line.split()
        require(filename not in checksums, f"duplicate checksum for {filename}")
        checksums[filename] = digest

    native = subprocess.check_output(["go", "env", "GOHOSTOS", "GOHOSTARCH"],
                                     text=True).splitlines()
    candidate = None
    for system in ("darwin", "linux", "windows"):
        name, ext = ("solidlint.exe", "zip") if system == "windows" else ("solidlint", "tar.gz")
        for arch in ("amd64", "arm64"):
            archive = f"solidlint_{version}_{system}_{arch}.{ext}"
            path = dist / archive
            sbom = archive + ".sbom.json"
            digest = sha(path.read_bytes())
            require(checksums.pop(archive, None) == digest, f"checksum mismatch for {archive}")
            data = (dist / sbom).read_bytes()
            require(checksums.pop(sbom, None) == sha(data), f"checksum mismatch for {sbom}")
            binary = binary_from(path, name)
            check_sbom(json.loads(data), archive, digest, name, binary)
            target = work / f"{system}-{arch}-{name}"
            target.write_bytes(binary)
            info = subprocess.check_output(["go", "version", "-m", target], text=True)
            lines = {line.strip() for line in info.splitlines()}
            required = {"path\tgithub.com/ExtroNovosib/solidify/cmd/solidlint",
                        "build\tGOOS=" + system, "build\tGOARCH=" + arch, "build\tCGO_ENABLED=0",
                        "build\tvcs.revision=" + commit}
            require(required <= lines, f"{archive} missing build metadata {required - lines}")
            print(f"Verified {archive} and SPDX inventory", flush=True)
            if [system, arch] == native:
                candidate = target
    require(not checksums, f"unexpected checksums {list(checksums)}")
    require(candidate, f"no native binary for {native}")
    candidate.chmod(0o700)
    reported = subprocess.check_output([candidate, "-version"], text=True).strip()
    require(reported == version, f"archive reports {reported}, expected {version}")
    return candidate


if __name__ == "__main__":
    require(len(sys.argv) == 2, "usage: verify-release.py REFERENCE")
    with tempfile.TemporaryDirectory() as work:
        native = verify(Path("dist"), Path(work))
        subprocess.run([sys.executable, "scripts/check-upgrade.py", sys.argv[1], native],
                       check=True)
