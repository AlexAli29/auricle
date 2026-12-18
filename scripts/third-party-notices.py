#!/usr/bin/env python3
"""Collect upstream notices from the resolved packages, without vendoring code."""

from collections import defaultdict
import json
import os
from pathlib import Path
import subprocess

root = Path(__file__).resolve().parent.parent
notices = defaultdict(list)


def output(*args):
    return subprocess.check_output(args, cwd=root, text=True).strip()


def include(name, path):
    if path.is_file():
        text = path.read_text(errors="replace").strip()
        if text:
            notices[text].append(name)


go = os.environ.get("GO", "go")
cargo = os.environ.get("CARGO", "cargo")
target = os.environ.get("RUST_TARGET") or next(line.split()[1] for line in output("rustc", "-vV").splitlines()
              if line.startswith("host:"))
data = json.loads(output(cargo, "metadata", "--locked", "--format-version=1",
                         "--manifest-path", "desktop/Cargo.toml", "--filter-platform", target))
graph = {n["id"]: n["deps"] for n in data["resolve"]["nodes"]}
todo = [data["resolve"]["root"]]
used = set()
while todo:
    parent = todo.pop()
    if parent in used:
        continue
    used.add(parent)
    todo.extend(d["pkg"] for d in graph[parent]
                if any(dep["kind"] is None for dep in d["dep_kinds"]))

print("Rust packages · normal dependency graph")
for package in data["packages"]:
    if package["id"] not in used or package["id"] == data["resolve"]["root"]:
        continue
    name = f"{package['name']} {package['version']}"
    print(name, package.get("license"), package.get("repository") or "")
    directory = Path(package["manifest_path"]).parent
    for file in sorted(directory.iterdir()):
        if file.name.lower().startswith(("licen", "copying", "notice", "copyright")):
            include(name, file)

print("\nGo modules")
go_license = Path(output(go, "env", "GOROOT")) / "LICENSE"
include("Go standard library", go_license if go_license.exists()
        else Path("/usr/share/licenses/go/LICENSE"))
for row in output(go, "list", "-m", "-f", "{{.Path}} {{.Version}} {{.Dir}}", "all").splitlines()[1:]:
    module, version, path = row.split(" ", 2)
    print(module, version)
    include(f"{module} {version}", Path(path) / "LICENSE")

print("\nLicense and notice files supplied at package roots")
for text, packages in notices.items():
    print("\n", "="*72, "\n", ", ".join(packages), "\n\n", text, sep="")
