"""Install the official Rainfrog binary and connect with BNPL runtime credentials."""

import argparse
import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile
from urllib.parse import quote, urlencode


ROOT = Path(__file__).resolve().parents[2]
VERSION = "0.4.7"
BINARY = ROOT / "build/tools/rainfrog" / VERSION / "rainfrog"
# SHA-256 digests of the official v0.4.7 release archives:
# https://github.com/achristmascarl/rainfrog/releases/tag/v0.4.7
RELEASES = {
    ("Linux", "x86_64"): (
        "x86_64-unknown-linux-gnu",
        "c46d24bc075d640a3d09ca5f8b2939247df73f61081bfe04e998290d1f238c10",
    ),
    ("Linux", "aarch64"): (
        "aarch64-unknown-linux-gnu",
        "468f5195e4bea38e4e826020089f9dbd85aa5d4fd766fb3c71ed99a4a4104c80",
    ),
    ("Darwin", "x86_64"): (
        "x86_64-apple-darwin",
        "a1a49097f1627241c521dcbfcd98c5c15d7e8949cc0139dcc8eed058ea00b9c9",
    ),
    ("Darwin", "arm64"): (
        "aarch64-apple-darwin",
        "09ceaa811d99eafb449d7d4aac4d21a50403c275138add1a8259215f73be6352",
    ),
}
RELEASE_BASE = f"https://github.com/achristmascarl/rainfrog/releases/download/v{VERSION}"


def matching_version(binary):
    if not binary.is_file() or not os.access(binary, os.X_OK):
        return False
    try:
        result = subprocess.run(
            [str(binary), "--version"], capture_output=True, text=True, check=False
        )
    except OSError:
        return False
    first_line = result.stdout.splitlines()[0] if result.stdout else ""
    return result.returncode == 0 and first_line.startswith(f"rainfrog {VERSION}-2c7b5e6 ")


def unpack_binary(archive, destination):
    with tarfile.open(archive, "r:gz") as contents:
        members = [
            member for member in contents.getmembers()
            if member.isfile() and Path(member.name).name == "rainfrog"
        ]
        if len(members) != 1:
            raise ValueError("unexpected Rainfrog release archive layout")
        with contents.extractfile(members[0]) as source, destination.open("wb") as target:
            shutil.copyfileobj(source, target)
    destination.chmod(0o755)


def install(binary=BINARY):
    if matching_version(binary):
        print(f"Rainfrog {VERSION} is already installed.")
        return
    release = RELEASES.get((platform.system(), platform.machine()))
    if release is None:
        raise ValueError("Rainfrog installer supports Linux and macOS x86_64/ARM64")
    target, expected = release
    archive_name = f"rainfrog-v{VERSION}-{target}.tar.gz"
    binary.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=binary.parent) as temp:
        archive = Path(temp) / archive_name
        candidate = Path(temp) / "rainfrog"
        subprocess.run(
            ["curl", "--fail", "--silent", "--show-error", "--location", "--retry", "2",
             "--connect-timeout", "15", "--max-time", "180", "--output", str(archive),
             f"{RELEASE_BASE}/{archive_name}"], check=True,
        )
        with archive.open("rb") as downloaded:
            if hashlib.file_digest(downloaded, "sha256").hexdigest() != expected:
                raise ValueError("Rainfrog release checksum mismatch")
        unpack_binary(archive, candidate)
        if not matching_version(candidate):
            raise ValueError("downloaded Rainfrog executable has an unexpected version")
        os.replace(candidate, binary)
    print(f"Rainfrog {VERSION} installed: {binary}")


def connection_url(settings):
    required = ("POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_DB", "POSTGRES_SSL_MODE", "POSTGRES_NORMAL_PGPASS")
    for key in required:
        if not settings.get(key):
            raise ValueError(f"missing {key}; check .env and deploy/.env")
    host, port, database, ssl_mode, pgpass = (settings[key] for key in required)
    if not port.isdecimal() or not 1 <= int(port) <= 65535:
        raise ValueError("POSTGRES_PORT must be a valid TCP port")
    # Match config.Database.getRolePassword: exact host, port, database and
    # NormalRole, with the password being the entire remaining suffix.
    username = "bnpl"
    prefix = f"{host}:{int(port)}:{database}:{username}:"
    if not pgpass.startswith(prefix) or not pgpass[len(prefix):]:
        raise ValueError("POSTGRES_NORMAL_PGPASS does not match the configured normal-role database")
    if ssl_mode not in {"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}:
        raise ValueError("invalid POSTGRES_SSL_MODE")
    if any(char in host for char in "/?#@[]") or any(char.isspace() for char in host):
        raise ValueError("invalid POSTGRES_HOST")
    address = f"[{host}]" if ":" in host else host
    password = quote(pgpass[len(prefix):], safe="")
    query = urlencode({"sslmode": ssl_mode})
    return f"postgresql://{username}:{password}@{address}:{int(port)}/{quote(database, safe='')}?{query}"


def connect(binary=BINARY):
    if not matching_version(binary):
        raise ValueError("Rainfrog is not installed; run make install-rainfrog first")
    # Make exports the existing deploy/.env and .env settings. Override any
    # inherited DATABASE_URL, and keep the generated URL out of CLI arguments.
    environment = dict(os.environ)
    environment["DATABASE_URL"] = connection_url(environment)
    os.execve(binary, [str(binary)], environment)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("install", "connect"))
    args = parser.parse_args()
    try:
        if args.action == "install":
            install()
        else:
            connect()
    except (ValueError, OSError, subprocess.CalledProcessError, tarfile.TarError) as error:
        # Only validation messages are safe to echo. Never display connection
        # values or arbitrary exception details from the child process.
        message = str(error) if isinstance(error, ValueError) else "Rainfrog operation failed"
        print(message, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
