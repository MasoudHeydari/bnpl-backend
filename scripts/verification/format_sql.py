"""Format BNPL SQL with SQLFluff, preserving tokens and reviewed schema digests."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile

SCHEMA = Path("pkg/adapter/db/postgres/migrationsrp/000_schema.sql")
SCHEMA_DIGESTS = {
    SCHEMA.with_name("settler.go"): ("baselineSchemaSHA256",),
    Path("pkg/adapter/db/postgres/invariants/registry.go"): ("MigrationSHA256",),
    Path("pkg/adapter/db/postgres/invariants/privilege_registry.go"): (
        "PrivilegeMigrationSHA256",
        "PermissionHistoryMigrationSHA256",
    ),
}


def sql_paths(root, explicit=None):
    if explicit:
        names = [explicit]
    else:
        tracked = subprocess.check_output(
            ["git", "ls-files", "-z", "--", "*.sql"], cwd=root
        )
        names = [os.fsdecode(name) for name in tracked.split(b"\0") if name]

    paths = set()
    for name in names:
        path = (root / name).resolve(strict=True)
        if not path.is_relative_to(root) or path.suffix != ".sql" or not path.is_file():
            raise ValueError(f"Not a regular SQL source within the project: {name}")
        # assets/db/init reference symlinks resolve to the canonical embedded SQL.
        paths.add(path)
    return sorted(paths)


def sqlfluff_run(root, executable, action, original, path):
    options = [
        "--ignore-local-config",
        "--config",
        str(root / ".sqlfluff"),
        "--disable-noqa",
    ]
    if action == "parse":
        options += ["--format", "json"]
    else:
        options += ["--disable-progress-bar"]
    result = subprocess.run(
        [executable, action, *options, "-"],
        input=original,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        cwd=root,
        check=False,
    )
    if action == "fix" and result.returncode == 1:
        # Long indivisible SQL literals can exceed the target even after fixes.
        # Confirm machine-readable lint results before accepting partial fixes;
        # the caller still compares the complete parsed token signature.
        remaining = subprocess.run(
            [executable, "lint", *options, "--format", "json", "-"],
            input=result.stdout, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            cwd=root, check=False,
        )
        if remaining.returncode == 1:
            violations = [v for file in json.loads(remaining.stdout) for v in file["violations"]]
            if violations and all(v["code"] == "LT05" and v["fixes"] == [] for v in violations):
                print(f"{path.relative_to(root)}: {len(violations)} unbreakable long lines preserved")
                return result.stdout
    if result.returncode:
        diagnostic = result.stderr.decode(errors="replace").strip()
        raise RuntimeError(
            f"{path.relative_to(root)}: SQLFluff {action} failed "
            f"(exit {result.returncode}):\n{diagnostic}"
        )
    return result.stdout


def parsed_tokens(node):
    """Preserve ordered parse leaves, ignoring layout and keyword case only."""
    if isinstance(node, list):
        for item in node:
            yield from parsed_tokens(item)
    elif isinstance(node, dict):
        for kind, value in node.items():
            if isinstance(value, str):
                if kind not in {"whitespace", "newline", "indent", "dedent", "end_of_file"}:
                    yield kind, value.upper() if kind == "keyword" else value
            else:
                yield from parsed_tokens(value)


def signature(root, executable, data, path):
    parsed = json.loads(sqlfluff_run(root, executable, "parse", data, path))
    if len(parsed) != 1 or not isinstance(parsed[0].get("segments"), dict):
        raise RuntimeError(f"{path.relative_to(root)}: SQLFluff did not parse the source")
    return list(parsed_tokens(parsed[0]["segments"]))


def format_candidate(root, executable, original, path):
    before = signature(root, executable, original, path)
    formatted = sqlfluff_run(root, executable, "fix", original, path)
    if signature(root, executable, formatted, path) != before:
        raise RuntimeError(
            f"{path.relative_to(root)}: formatting changed SQL tokens; no files written"
        )
    return formatted


def schema_digest_changes(root, prior, formatted):
    """Only carry reviewed pre-release digests across a formatting-only change."""
    old = hashlib.sha256(prior).hexdigest()
    new = hashlib.sha256(formatted).hexdigest()
    for relative, constants in SCHEMA_DIGESTS.items():
        path = root / relative
        original = path.read_bytes()
        revised = original.decode()
        for constant in constants:
            pattern = rf'(?m)^const {constant} = "(sha256:)?([0-9a-f]{{64}})"$'
            match = re.search(pattern, revised)
            if not match or match[2] != old:
                raise RuntimeError(
                    f"{relative}: {constant} does not match the reviewed input schema; "
                    "review and synchronize digests before formatting"
                )
            revised = re.sub(
                pattern, lambda m: f'const {constant} = "{m[1] or ""}{new}"',
                revised, count=1,
            )
        yield path, original, revised.encode()


def write_replacement(path, data):
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as output:
            temporary = Path(output.name)
            output.write(data)
        temporary.chmod(stat.S_IMODE(path.stat().st_mode))
        temporary.replace(path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def format_files(root, executable, files, check):
    changes = {}
    for path in files:
        print(f"Checking {path.relative_to(root)}", flush=True)
        original = path.read_bytes()
        formatted = format_candidate(root, executable, original, path)
        if formatted != original:
            changes[path] = (original, formatted)

    if check:
        for path in changes:
            print(f"Needs SQL formatting: {path.relative_to(root)}")
        return 1 if changes else 0

    schema = root / SCHEMA
    if schema in changes:
        prior, formatted = changes[schema]
        for path, original, revised in schema_digest_changes(root, prior, formatted):
            changes[path] = (original, revised)
        print(
            f"Reviewed pre-release schema SHA-256: "
            f"{hashlib.sha256(prior).hexdigest()} -> {hashlib.sha256(formatted).hexdigest()}"
        )

    # Validate every candidate and all digests before replacing any source.
    for path, (original, _) in changes.items():
        if path.read_bytes() != original:
            raise RuntimeError(f"{path.relative_to(root)} changed while formatting")
    for path, (_, revised) in changes.items():
        write_replacement(path, revised)
        print(f"Updated {path.relative_to(root)}")
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sqlfluff", default="sqlfluff")
    parser.add_argument("--expected-version", required=True)
    parser.add_argument("--file")
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    try:
        version = subprocess.check_output(
            [args.sqlfluff, "--version"], text=True
        ).strip()
        if version != f"sqlfluff, version {args.expected_version}":
            raise RuntimeError(f"Expected SQLFluff {args.expected_version}; run make install-sqlfluff")
        return format_files(root, args.sqlfluff, sql_paths(root, args.file), args.check)
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        print(f"SQL formatting: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
