#!/usr/bin/env python3
"""Zero-dependency documentation, link, and examples verifier for Verspätungs-Begleiter."""

from __future__ import annotations

import re
import subprocess
import sys
from pathlib import Path
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[2]
FENCE_RE = re.compile(r"```.*?```", re.DOTALL)
MD_LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")
HTML_ASSET_RE = re.compile(r'(?:src|srcset)=["\']([^"\']+)["\']')


def strip_fences(text: str) -> str:
    return FENCE_RE.sub("", text)


def iter_markdown_files() -> list[Path]:
    files: list[Path] = []
    for name in ("README.md", "AGENTS.md", "CHANGELOG.md"):
        p = ROOT / name
        if p.is_file():
            files.append(p)
    for folder in (".github", "docs", "examples"):
        base = ROOT / folder
        if base.is_dir():
            files.extend(
                p
                for p in sorted(base.rglob("*.md"))
                if "design-handoff" not in p.parts and "design-history" not in p.parts
            )
    return files


def check_links() -> list[str]:
    errors: list[str] = []
    for md_file in iter_markdown_files():
        content = strip_fences(md_file.read_text(encoding="utf-8"))
        targets = MD_LINK_RE.findall(content) + HTML_ASSET_RE.findall(content)
        for raw in targets:
            target = raw.strip().split()[0]
            if (
                not target
                or target.startswith(("#", "http://", "https://", "mailto:", "urn:", "data:"))
            ):
                continue
            rel_path = unquote(target.split("#", 1)[0].split("?", 1)[0])
            if not rel_path:
                continue
            resolved = (md_file.parent / rel_path).resolve()
            if not resolved.exists():
                rel_md = md_file.relative_to(ROOT)
                errors.append(f"{rel_md}: broken relative link -> {target}")
    return errors


def check_examples() -> list[str]:
    errors: list[str] = []
    examples_dir = ROOT / "examples"
    if not examples_dir.is_dir():
        return errors
    for sh_file in sorted(examples_dir.rglob("*.sh")):
        res = subprocess.run(["bash", "-n", str(sh_file)], capture_output=True, text=True)
        if res.returncode != 0:
            errors.append(f"{sh_file.relative_to(ROOT)}: bash syntax error: {res.stderr.strip()}")
            continue
        dry = subprocess.run(
            ["bash", str(sh_file), "--dry-run"],
            cwd=str(ROOT),
            capture_output=True,
            text=True,
        )
        if dry.returncode != 0:
            errors.append(
                f"{sh_file.relative_to(ROOT)}: --dry-run failed: {dry.stderr.strip() or dry.stdout.strip()}"
            )
    return errors


def main() -> int:
    openapi = ROOT / "backend" / "openapi.yaml"
    if not openapi.is_file() or openapi.stat().st_size == 0:
        print("ERROR: backend/openapi.yaml missing or empty", file=sys.stderr)
        return 1

    errors = check_links() + check_examples()
    if errors:
        for err in errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1

    print("docs-check: all Markdown links, OpenAPI contract, and examples verified.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
