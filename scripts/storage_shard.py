"""Go -exec adapter. Only filter the actual internal/storage race binary."""

import hashlib
import os
from pathlib import Path
import re
import subprocess
import sys


PACKAGE = "github.com/vioira/viorka/internal/storage"
CONTRACTS = "TestPostgresRepositories"
SHARDS = ("general-shard", "storage-shard")


def partitions(names):
    if len(names) != len(set(names)) or CONTRACTS not in names:
        raise ValueError("duplicate storage test or missing PostgreSQL suite")
    groups = {key: [] for key in SHARDS}
    for name in sorted(names):
        if not re.fullmatch(r"(?:Test|Fuzz|Example)\w*", name):
            raise ValueError(f"unexpected storage test name: {name!r}")
        if name != CONTRACTS:
            index = (hashlib.sha256(name.encode()).digest()[0] >> 1) & 1
            groups[SHARDS[index]].append(name)
    if not all(groups.values()):
        raise ValueError("empty storage shard")
    return groups


def run(binary, *args):
    # go test starts each binary in its package directory. Never apply a
    # module-wide -skip: another package can have the same top-level names.
    if Path.cwd().resolve() == Path(__file__).resolve().parents[1] / "internal/storage":
        names = subprocess.check_output(
            [binary, "-test.list=^(Test|Fuzz|Example)"], text=True, timeout=30
        ).splitlines()
        selected = partitions(names)[os.environ["STORAGE_SHARD"]]
        Path(os.environ["STORAGE_LIST"]).write_text("".join(f"{name}\n" for name in sorted(names)))
        args = (*args, "-test.run=^(" + "|".join(map(re.escape, selected)) + ")$")
    os.execv(binary, [binary, *args])


if __name__ == "__main__":
    run(*sys.argv[1:])
