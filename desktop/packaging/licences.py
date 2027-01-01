"""Prints the app's own licence and those of everything built into it, which
have to come with it: licences.py <target> [<target> …]"""
import json
import pathlib
import subprocess
import sys

command = ["cargo", "metadata", "--format-version", "1", "--locked"]
for target in sys.argv[1:]:
    command += ["--filter-platform", target]
data = json.loads(subprocess.run(command, check=True, stdout=subprocess.PIPE).stdout)
packages = {p["id"]: p for p in data["packages"]}
nodes = {n["id"]: n for n in data["resolve"]["nodes"]}

# What the app is made of. Things only used for its tests stay out.
root = data["resolve"]["root"]
found, left = set(), [root]
while left:
    package = left.pop()
    if package not in found:
        found.add(package)
        for dep in nodes[package]["deps"]:
            if any(kind["kind"] != "dev" for kind in dep["dep_kinds"]):
                left.append(dep["pkg"])
found.remove(root)

STARTS = ("LICENSE", "LICENCE", "COPYING", "NOTICE", "UNLICENSE")
texts = {}  # each text once, with everything it covers
bare = []
for p in sorted((packages[i] for i in found), key=lambda p: (p["name"], p["version"])):
    name = f"{p['name']} {p['version']} ({p['license'] or 'see its text'})"
    folder = pathlib.Path(p["manifest_path"]).parent
    files = [f for f in sorted(folder.iterdir()) if f.is_file() and f.name.upper().startswith(STARTS)]
    for f in files:
        texts.setdefault(f.read_text("utf-8", "replace").strip(), []).append(name)
    if not files:
        bare.append(f"{name} {p['repository'] or 'https://crates.io/crates/' + p['name']}")

sys.stdout.reconfigure(encoding="utf-8", newline="\n")
line = "=" * 78
print(f"""Crewhatch for desktop
Copyright (C) 2026 Koustav Mondal

Crewhatch is free software: you can redistribute it and/or modify it under the
terms of the GNU Affero General Public License, version 3, as published by the
Free Software Foundation. It comes without any warranty. Its source code is at
{packages[root]['repository']}

The licence follows, and after it those of the many other works Crewhatch is
built with.

{line}
{(pathlib.Path(__file__).parents[2] / "LICENSE").read_text("utf-8").strip()}""")
for text, names in texts.items():
    print(f"\n{line}\n" + "\n".join(names) + f"\n{'-' * 78}\n{text}")
if bare:
    print(f"\n{line}\nThese name their licence but come without its text:\n" + "\n".join(bare))
