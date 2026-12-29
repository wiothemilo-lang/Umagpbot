# /// script
# requires-python = ">=3.12"
# dependencies = ["pillow==12.0.0"]
# ///
"""Measure existing helpers offline without importing or starting the Discord bot.

Run: uv run --no-project tools/benchmark_baseline.py --output docs/baseline.json
Only synthetic profiles and portraits are used. Database writes go to a temporary
directory; the repository's JSON databases are never passed to the bot helpers.
"""

from __future__ import annotations

import argparse
import ast
import hashlib
import io
import json
import math
import os
import platform
import random
import re
import statistics
import string
import tempfile
import time
from difflib import SequenceMatcher
from pathlib import Path
from typing import Callable

import PIL
from PIL import Image, ImageDraw, ImageFilter, ImageFont, ImageOps


ROOT = Path(__file__).resolve().parents[1]
HELPERS = {
    "load_users", "save_users", "get_user_profile", "normalize_for_compare",
    "is_duplicate_content", "_load_font", "_draw_star", "_make_rainbow_card",
    "_round_mask", "_circle_mask", "render_gacha_image_sync",
    "render_collection_card_sync", "render_guess_images_sync",
}


def load_helpers(tree: ast.Module, user_file: Path) -> dict:
    namespace = {
        "__name__": "umagp_offline_benchmark",
        "os": os, "io": io, "re": re, "json": json, "math": math,
        "SequenceMatcher": SequenceMatcher,
        "Image": Image, "ImageDraw": ImageDraw, "ImageFont": ImageFont,
        "ImageOps": ImageOps, "ImageFilter": ImageFilter,
        "USER_DB_FILE": str(user_file),
        "ALL_GACHA_POOL": [f"Synthetic Uma {i}" for i in range(125)],
    }
    nodes = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name in HELPERS]
    if {n.name for n in nodes} != HELPERS or any(n.decorator_list for n in nodes):
        raise RuntimeError("Bot helpers changed; review the benchmark allowlist.")
    module = ast.Module(
        body=[*ast.parse("from __future__ import annotations").body, *nodes],
        type_ignores=[],
    )
    exec(compile(ast.fix_missing_locations(module), str(ROOT / "bot.py"), "exec"), namespace)
    return namespace


def measure(label: str, operation: Callable, repeats: int) -> dict:
    operation()  # Warm fonts, file cache, and Pillow paths before collecting samples.
    samples = []
    for _ in range(repeats):
        start = time.perf_counter_ns()
        operation()
        samples.append((time.perf_counter_ns() - start) / 1_000_000)
    return {
        "case": label,
        "repeats": repeats,
        "median_ms": round(statistics.median(samples), 3),
        "min_ms": round(min(samples), 3),
        "max_ms": round(max(samples), 3),
    }


def run(repeats: int, temp_root: Path) -> dict:
    source = (ROOT / "bot.py").read_bytes()
    tree = ast.parse(source.decode("utf-8-sig"))
    slash_commands = sum(
        isinstance(d, ast.Call) and isinstance(d.func, ast.Attribute) and d.func.attr == "command"
        for node in tree.body if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef))
        for d in node.decorator_list
    )
    results = []
    temp_root.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="umagp-baseline-", dir=temp_root) as temp:
        user_file = Path(temp) / "synthetic_users.json"
        helpers = load_helpers(tree, user_file)
        for count in (10, 1_000, 10_000):
            users = {}
            for uid in range(count):
                profile = helpers["get_user_profile"](users, uid)
                profile["owned_chars"] = ["Gold Ship", "Haru Urara", "Oguri Cap", "Special Week"]
            helpers["save_users"](users)
            row = measure(
                f"json_load_update_save_{count}_profiles",
                lambda: json_roundtrip(helpers), repeats,
            )
            row["file_bytes"] = user_file.stat().st_size
            results.append(row)

        rng = random.Random(0)
        for words in (20, 120):
            def synthetic_text() -> str:
                return " ".join("".join(rng.choices(string.ascii_lowercase, k=7)) for _ in range(words))

            recent = [synthetic_text() for _ in range(60)]
            candidate = synthetic_text()
            if helpers["is_duplicate_content"](candidate, recent):
                raise RuntimeError("Synthetic corpus unexpectedly matches a duplicate.")
            results.append(measure(
                f"deduplicate_60_texts_{len(candidate)}_characters",
                lambda: helpers["is_duplicate_content"](candidate, recent), repeats,
            ))

        portrait = io.BytesIO()
        Image.new("RGB", (512, 768), (130, 180, 220)).save(portrait, format="PNG")
        portrait_bytes = portrait.getvalue()
        results.append(measure(
            "rainbow_gradient_180x186",
            lambda: helpers["_make_rainbow_card"](180, 186), repeats,
        ))
        for label, stars in (
            ("gacha_single_1star", [1]),
            ("gacha_10_all_1star", [1] * 10),
            ("gacha_10_one_3star", [3] + [1] * 9),
            ("gacha_10_all_3star_stress", [3] * 10),
        ):
            pulls = [
                {"name": f"Synthetic Uma {i}", "stars": star, "is_new": True, "img_bytes": portrait_bytes}
                for i, star in enumerate(stars)
            ]
            results.append(measure(
                label, lambda: helpers["render_gacha_image_sync"](pulls), repeats,
            ))

        showcase = [(f"Synthetic Uma {i}", 3, portrait_bytes) for i in range(6)]
        profile = helpers["get_user_profile"]({}, 0)
        profile["owned_chars"] = [name for name, _, _ in showcase]
        results.append(measure(
            "collection_6_3star_synthetic_portraits",
            lambda: helpers["render_collection_card_sync"]("Synthetic Trainer", portrait_bytes, profile, showcase),
            repeats,
        ))
        results.append(measure(
            "guess_synthetic_portrait",
            lambda: helpers["render_guess_images_sync"](portrait_bytes, "Synthetic Uma"), repeats,
        ))

    return {
        "environment": {
            "python": platform.python_version(), "pillow": PIL.__version__,
            "os": platform.system(), "os_release": platform.release(),
            "architecture": platform.machine(), "logical_cpu_count": os.cpu_count(),
        },
        "source": {
            "file": "bot.py", "sha256": hashlib.sha256(source).hexdigest(),
            "physical_lines": len(source.decode("utf-8-sig").splitlines()),
            "slash_commands": slash_commands,
        },
        "limitations": [
            "Offline helper microbenchmarks, using synthetic profiles and a solid-color portrait.",
            "Includes one untimed warmup per case; OS file cache is warm.",
            "JSON writes use the original helper, which does not fsync; this is not a durability benchmark.",
            "Measurements are sequential; they do not measure concurrent throughput or event-loop lag.",
            "Excludes Discord, scraping, TLS, image downloads, Gemini and translation latency.",
            "No Go or Rust implementation was measured; these results do not establish a language speedup.",
        ],
        "results": results,
    }


def json_roundtrip(helpers: dict) -> None:
    users = helpers["load_users"]()
    users["0"]["carats"] += 1
    helpers["save_users"](users)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repeats", type=int, default=5)
    parser.add_argument("--output", type=Path)
    parser.add_argument(
        "--temp-dir", type=Path,
        default=Path(os.environ.get("LOCALAPPDATA", tempfile.gettempdir())) / "Temp" / "opencode"
        if os.name == "nt" else Path(tempfile.gettempdir()),
    )
    args = parser.parse_args()
    if args.repeats < 1:
        parser.error("--repeats must be at least 1")
    # Prevent accidental replacement of tracked bot code, databases, or other files.
    output = args.output.resolve() if args.output else None
    if output and (output.suffix.lower() != ".json" or output.exists()):
        parser.error("--output must be a new .json file")
    result = run(args.repeats, args.temp_dir)
    text = json.dumps(result, ensure_ascii=False, indent=2) + "\n"
    if output:
        output.parent.mkdir(parents=True, exist_ok=True)
        with output.open("x", encoding="utf-8") as file:
            file.write(text)
    print(text, end="")


if __name__ == "__main__":
    main()
