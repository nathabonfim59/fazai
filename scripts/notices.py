#!/usr/bin/env python3
"""Writes the licences of everything compiled into fazai-voice, to voice/THIRD-PARTY-NOTICES.txt,
and into fazai's own SVG renderer, to internal/ui/svg/THIRD-PARTY-NOTICES.txt.

    python3 scripts/notices.py           # write them, after a change of a Cargo.lock or of wazero
    python3 scripts/notices.py --check   # fail when one is out of date

It reads the crates of the platforms each is built for; cargo and go fetch those they don't have yet.
"""
import json
import pathlib
import subprocess
import sys

TARGETS = [
    "x86_64-unknown-linux-gnu",
    "aarch64-unknown-linux-gnu",
    "x86_64-pc-windows-msvc",
    "aarch64-pc-windows-msvc",
    "x86_64-apple-darwin",
    "aarch64-apple-darwin",
]
# What may be linked into a program that ships with MIT software. A crate with none of these stops
# the script, so that somebody looks at it.
ACCEPTED = {
    "MIT", "Apache-2.0", "Apache-2.0 WITH LLVM-exception", "BSD-2-Clause", "BSD-3-Clause", "ISC",
    "Zlib", "Unicode-3.0", "Unlicense", "CC0-1.0", "0BSD", "BSL-1.0",
}
ROOT = pathlib.Path(__file__).resolve().parent.parent
VOICE = [
    "fazai-voice contains the software listed here. The licence texts follow the list; a crate",
    "that ships without one is under the standard text of the licence it names.",
    "The voice model isn't part of fazai: it is downloaded on request, from",
    "https://huggingface.co/gradium/phonon-31m-en, under the Apache License 2.0.",
    "",
]
SVG = [
    "fazai for Windows and macOS draws SVG pictures with the software listed here: resvg and what it",
    "needs, compiled to WebAssembly, and wazero, which runs it. The licence texts follow the list; a",
    "crate that ships without one is under the standard text of the licence it names.",
    "",
]


def acceptable(expression):
    """Whether every part of an AND offers a licence we accept; crates use flat expressions."""
    flat = expression.replace("/", " OR ").replace("(", "").replace(")", "")
    return all(any(o.strip() in ACCEPTED for o in part.split(" OR ")) for part in flat.split(" AND "))


def linked(folder, targets):
    """The crates in the program itself: not those that only run while compiling."""
    found = {}
    for target in targets:
        meta = json.loads(subprocess.run(
            ["cargo", "metadata", "--format-version", "1", "--locked", "--filter-platform", target],
            cwd=folder, check=True, stdout=subprocess.PIPE).stdout)
        packages = {p["id"]: p for p in meta["packages"]}
        nodes = {n["id"]: n for n in meta["resolve"]["nodes"]}
        todo, seen = [meta["resolve"]["root"]], set()
        while todo:
            at = todo.pop()
            if at in seen:
                continue
            seen.add(at)
            if any("proc-macro" in t["kind"] for t in packages[at]["targets"]):
                continue
            if packages[at]["source"]:
                found[at] = packages[at]
            todo += [d["pkg"] for d in nodes[at]["deps"] if any(k["kind"] is None for k in d["dep_kinds"])]
    return sorted(found.values(), key=lambda p: (p["name"], p["version"]))


def go_module(path, licence):
    """A Go module, described as cargo describes a crate."""
    m = json.loads(subprocess.run(["go", "mod", "download", "-json", path + "@" + version(path)],
                                  cwd=ROOT, check=True, stdout=subprocess.PIPE).stdout)
    return {"name": path.rsplit("/", 1)[-1], "version": m["Version"].lstrip("v"), "license": licence,
            "repository": "https://" + path, "homepage": None, "manifest_path": m["GoMod"], "folder": m["Dir"]}


def version(path):
    return subprocess.run(["go", "list", "-m", "-f", "{{.Version}}", path],
                          cwd=ROOT, check=True, stdout=subprocess.PIPE, text=True).stdout.strip()


def texts(package):
    folder = pathlib.Path(package.get("folder") or pathlib.Path(package["manifest_path"]).parent)
    names = ("licen", "copying", "notice", "unlicense")
    for path in sorted(folder.iterdir()):
        if path.is_file() and path.name.lower().startswith(names) and path.suffix != ".rs":
            lines = path.read_text(encoding="utf-8", errors="replace").strip().splitlines()
            yield "\n".join(line.rstrip() for line in lines)


def write(out, lines, packages):
    lines, by_text = list(lines), {}
    for p in packages:
        name = f"{p['name']} {p['version']}"
        if not p["license"] or not acceptable(p["license"]):
            sys.exit(f"notices: look at the licence of {name}: {p['license']}")
        found = list(texts(p))
        note = "" if found else " (no text in the crate)"
        lines.append(f"{name}: {p['license']}{note}, {p['repository'] or p['homepage'] or 'crates.io'}")
        for text in found:
            by_text.setdefault(text, []).append(name)
    for text, names in sorted(by_text.items(), key=lambda item: item[1]):
        lines += ["", "=" * 80, ", ".join(names), "=" * 80, "", text]
    want = "\n".join(lines) + "\n"
    if "--check" not in sys.argv[1:]:
        out.write_text(want, encoding="utf-8")
    elif not out.exists() or out.read_text(encoding="utf-8") != want:
        sys.exit(f"notices: {out.relative_to(ROOT)} is out of date: run scripts/notices.py")


def main():
    write(ROOT / "voice" / "THIRD-PARTY-NOTICES.txt", VOICE, linked(ROOT / "voice", TARGETS))
    svg = ROOT / "internal" / "ui" / "svg"
    rust = {"name": "the Rust standard library", "version": toolchain(svg / "resvg"), "license": "MIT OR Apache-2.0",
            "repository": "https://github.com/rust-lang/rust", "homepage": None, "folder": svg / "resvg"}
    write(svg / "THIRD-PARTY-NOTICES.txt", SVG,
          [go_module("github.com/tetratelabs/wazero", "Apache-2.0"), rust] + linked(svg / "resvg", ["wasm32-unknown-unknown"]))


def toolchain(folder):
    lines = (folder / "rust-toolchain.toml").read_text(encoding="utf-8").splitlines()
    return next(line.split('"')[1] for line in lines if line.startswith("channel"))


main()
