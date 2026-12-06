#!/usr/bin/env python3
"""Verify and stage a trusted offline component archive; never execute its contents."""
import argparse
import hashlib
import json
import os
import re
import shutil
import stat
import struct
import tarfile
import tempfile
from pathlib import Path

LIMIT = 1024 * 1024 * 1024
MAX_FILES = 128
BINARIES = {"1panel-core", "1panel-agent", "fleet-agent", "fleet-ca"}
CROSS_AGENT_BINARIES = {
    "fleet-agent-linux-amd64": "amd64",
    "fleet-agent-linux-arm64": "arm64",
    "1panel-agent-linux-amd64": "amd64",
    "1panel-agent-linux-arm64": "arm64",
}
UNIVERSAL_BINARIES = {f"{name}-linux-{arch}": arch for name in BINARIES | {"fleet-updater", "fleet-release"} for arch in ("amd64", "arm64")}
REQUIRED = BINARIES | {"BUILD-INFO", "README.md", "SHA256SUMS", "bootstrap.sh",
                      "install.sh", "activate.sh", "platform.sh", "fleet-agent.service"}
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,100}")
DIGEST = re.compile(r"[0-9a-f]{64}")


def file_hash(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def safe_name(raw):
    if raw.startswith("./"):
        raw = raw[2:]
    if not NAME.fullmatch(raw):
        raise ValueError("archive contains non-flat or unsafe entry")
    if raw not in REQUIRED and raw != "BETA3_INSTALL.md" and raw not in UNIVERSAL_BINARIES and raw not in CROSS_AGENT_BINARIES and not raw.endswith((".sh", ".service", ".conf", ".timer", ".py")):
        raise ValueError("unexpected component archive entry")
    return raw


def verify_elf(path, arch):
    with path.open("rb") as f:
        header = f.read(20)
    if len(header) != 20 or header[:6] != b"\x7fELF\x02\x01":
        raise ValueError("component is not a 64-bit little-endian ELF")
    if struct.unpack_from("<H", header, 18)[0] != {"amd64": 62, "arm64": 183}[arch]:
        raise ValueError("component ELF architecture mismatch")


def verify_and_stage(archive, expected, dest, arch):
    if not DIGEST.fullmatch(expected):
        raise ValueError("provide independently verified lowercase archive SHA-256")
    if arch not in ("amd64", "arm64"):
        raise ValueError("unsupported architecture")
    if dest.exists() or dest.is_symlink():
        raise ValueError("stage destination must not exist")
    parent = dest.parent.resolve(strict=True)
    # A private temporary directory prevents archive replacement between
    # checksum validation and extraction. No tar extraction API is used.
    with tempfile.TemporaryDirectory(prefix=".fleet-verify-", dir=parent) as tmp:
        temp = Path(tmp)
        local = temp / "archive.tar.gz"
        flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
        with os.fdopen(os.open(archive, flags), "rb") as source:
            info = os.fstat(source.fileno())
            if not stat.S_ISREG(info.st_mode) or info.st_size > LIMIT:
                raise ValueError("archive must be a bounded regular file")
            h = hashlib.sha256()
            total = 0
            with local.open("xb") as output:
                for block in iter(lambda: source.read(1024 * 1024), b""):
                    total += len(block)
                    if total > LIMIT:
                        raise ValueError("archive too large")
                    h.update(block)
                    output.write(block)
        if h.hexdigest() != expected:
            raise ValueError("archive checksum mismatch")
        payload = temp / "payload"
        payload.mkdir(mode=0o700)
        seen = set()
        count = size = 0
        with tarfile.open(local, "r:gz") as tar:
            for entry in tar:
                count += 1
                if count > MAX_FILES:
                    raise ValueError("too many archive entries")
                if entry.isdir() and entry.name in (".", "./"):
                    continue
                name = safe_name(entry.name)
                if not entry.isreg() or entry.issparse() or name in seen:
                    raise ValueError("non-regular, sparse or duplicate archive entry")
                seen.add(name)
                size += entry.size
                if entry.size < 0 or size > LIMIT:
                    raise ValueError("expanded archive too large")
                if name not in BINARIES and name not in UNIVERSAL_BINARIES and name not in CROSS_AGENT_BINARIES and entry.size > 4 * 1024 * 1024:
                    raise ValueError("metadata or script too large")
                stream = tar.extractfile(entry)
                if stream is None:
                    raise ValueError("missing archive entry data")
                with stream, (payload / name).open("xb") as output:
                    shutil.copyfileobj(stream, output, length=1024 * 1024)
                if (payload / name).stat().st_size != entry.size:
                    raise ValueError("truncated archive entry")
                os.chmod(payload / name, 0o600)
        universal = not BINARIES <= seen
        required = (REQUIRED - BINARIES) | {f"{name}-linux-{a}" for name in BINARIES for a in ("amd64", "arm64")} if universal else REQUIRED
        if not required <= seen:
            raise ValueError("required offline components are missing")
        manifest = {}
        for line in (payload / "SHA256SUMS").read_text(encoding="ascii").splitlines():
            digest, separator, name = line.partition("  ")
            if not separator or not DIGEST.fullmatch(digest) or not NAME.fullmatch(name):
                raise ValueError("invalid SHA256SUMS entry")
            if name in manifest or name == "SHA256SUMS":
                raise ValueError("duplicate or recursive manifest entry")
            manifest[name] = digest
        if set(manifest) != seen - {"SHA256SUMS"}:
            raise ValueError("manifest does not exactly cover archive contents")
        for name, digest in manifest.items():
            if file_hash(payload / name) != digest:
                raise ValueError("component checksum mismatch")
        info = {}
        for line in (payload / "BUILD-INFO").read_text(encoding="ascii").splitlines():
            key, separator, value = line.partition("=")
            if not separator or key in info:
                raise ValueError("invalid build metadata")
            info[key] = value
        expected_keys = {"revision", "platform", "kvm_amd64_sha256", "kvm_arm64_sha256"} if universal else {"revision", "platform", "kvm_sha256"}
        expected_platform = "linux/all (amd64+arm64)" if universal else "linux/" + arch
        if set(info) != expected_keys or info["platform"] != expected_platform:
            raise ValueError("bundle platform metadata mismatch")
        if not re.fullmatch(r"[0-9a-f]{40,64}", info["revision"]) or any(not DIGEST.fullmatch(info[k]) for k in expected_keys if k.startswith("kvm_")):
            raise ValueError("invalid build metadata identity")
        if not universal:
            for name in BINARIES:
                verify_elf(payload / name, arch)
        for name, expected_arch in UNIVERSAL_BINARIES.items():
            if name in seen:
                verify_elf(payload / name, expected_arch)
        for name, expected_arch in CROSS_AGENT_BINARIES.items():
            if name in seen:
                verify_elf(payload / name, expected_arch)
        # Never overwrite an existing path, even after successful verification.
        # Destination is created exclusively; no archive-supplied file mode is used.
        destination = parent / dest.name
        destination.mkdir(mode=0o700)
        try:
            for name in seen:
                shutil.copyfile(payload / name, destination / name)
                os.chmod(destination / name, 0o700 if (name in BINARIES or name in UNIVERSAL_BINARIES or name in CROSS_AGENT_BINARIES) else 0o600)
        except Exception:
            shutil.rmtree(destination)
            raise
        return {"state": "verified_staged", "platform": info["platform"], "revision": info["revision"],
                "archiveSHA256": expected, "components": sorted(seen), "installed": False}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--sha256", required=True, help="independently trusted archive hash")
    parser.add_argument("--arch", required=True, choices=("amd64", "arm64"))
    parser.add_argument("--stage", required=True, type=Path, help="new private directory on trusted local filesystem")
    args = parser.parse_args()
    try:
        report = verify_and_stage(args.archive, args.sha256, args.stage, args.arch)
    except (OSError, ValueError, tarfile.TarError) as exc:
        parser.exit(1, "Offline verification failed: " + str(exc) + "\n")
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
