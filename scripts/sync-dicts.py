#!/usr/bin/env python3
"""Sync official BYVoid/OpenCC configs, dictionaries (gzip-compressed), and testcases."""

from __future__ import annotations

import gzip
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

CONFIGS = [
    "hk2s",
    "hk2sp",
    "hk2t",
    "jp2t",
    "s2hk",
    "s2hkp",
    "s2seal",
    "s2t",
    "s2tw",
    "s2twp",
    "seal2t",
    "t2hk",
    "t2jp",
    "t2s",
    "t2seal",
    "t2tw",
    "tw2s",
    "tw2sp",
    "tw2t",
]

REVERSE_DICTS = [
    "TWVariants",
    "HKVariants",
    "JPShinjitaiCharacters",
    "SealCharacters",
    "SealVariants",
]


def write_gzip(src: Path, dst: Path) -> None:
    dst.parent.mkdir(parents=True, exist_ok=True)
    raw = src.read_bytes()
    with dst.open("wb") as fh:
        # mtime=0 for deterministic reproducible builds
        with gzip.GzipFile(filename="", mode="wb", fileobj=fh, compresslevel=9, mtime=0) as gz:
            gz.write(raw)


def main() -> int:
    if len(sys.argv) != 2:
        print(f"Usage: {sys.argv[0]} <path-to-BYVoid-OpenCC-checkout>", file=sys.stderr)
        return 1

    upstream = Path(sys.argv[1]).resolve()
    repo_root = Path(__file__).resolve().parent.parent
    cfg_dst = repo_root / "data" / "config"
    dict_dst = repo_root / "data" / "dictionary"
    testdata_dst = repo_root / "testdata"

    cfg_dst.mkdir(parents=True, exist_ok=True)
    dict_dst.mkdir(parents=True, exist_ok=True)
    testdata_dst.mkdir(parents=True, exist_ok=True)

    # 1. Copy configs
    for name in CONFIGS:
        src = upstream / "data" / "config" / f"{name}.json"
        shutil.copyfile(src, cfg_dst / f"{name}.json")

    # 2. Prepare all text dictionaries in a temp directory
    sys.path.insert(0, str(upstream / "data" / "scripts"))
    import common  # type: ignore

    def extract_tofu_risk(input_path: Path, output_path: Path) -> None:
        lines = input_path.read_text(encoding="utf-8").splitlines(keepends=True)
        extracted: list[str] = []
        for idx, line in enumerate(lines):
            if not line.startswith("# @tofu-risk:"):
                continue
            mapping = lines[idx + 1]
            key, values_text = mapping.rstrip("\n").split("\t", 1)
            values = values_text.split()
            if values and values[0] == key:
                values = values[1:]
            extracted.append(f"{key}\t{' '.join(values)}\n")
        output_path.write_text("".join(extracted), encoding="utf-8")

    with tempfile.TemporaryDirectory() as tmp:
        tmp_dir = Path(tmp)
        src_dict_dir = upstream / "data" / "dictionary"

        for txt in sorted(src_dict_dir.glob("*.txt")):
            shutil.copyfile(txt, tmp_dir / txt.name)

        for name in REVERSE_DICTS:
            common.reverse_items(str(tmp_dir / f"{name}.txt"), str(tmp_dir / f"{name}Rev.txt"))

        extract_tofu_risk(
            tmp_dir / "TSCharacters.txt",
            tmp_dir / "TSCharactersExt.txt",
        )

        # Write all base + derived dicts (except STPhrases_GeneratedFromRegionalPhrases) first
        # so Go can bootstrap T2S+tofu-risk to generate STPhrases_GeneratedFromRegionalPhrases.
        for txt in sorted(tmp_dir.glob("*.txt")):
            write_gzip(txt, dict_dst / f"{txt.name}.gz")

        # Generate STPhrases_GeneratedFromRegionalPhrases using Go's own T2S (+tofu-risk)
        gen_regional = tmp_dir / "STPhrases_GeneratedFromRegionalPhrases.txt"
        regional_keys: list[str] = []
        for reg_name in ("HKPhrases.txt", "TWPhrases.txt"):
            for entry in common.Dict().iter(str(tmp_dir / reg_name)):
                regional_keys.append(entry["key"])

        go_prog = r'''
package main

import (
	"bufio"
	"fmt"
	"os"

	"github.com/solarhell/go-opencc"
)

func main() {
	c := opencc.MustNew(opencc.T2S, opencc.WithTofuRiskDictionaries(true))
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		fmt.Println(c.Convert(sc.Text()))
	}
	if err := sc.Err(); err != nil {
		panic(err)
	}
}
'''
        go_helper = tmp_dir / "gen_t2s.go"
        go_helper.write_text(go_prog, encoding="utf-8")

        res = subprocess.run(
            ["go", "run", str(go_helper)],
            cwd=str(repo_root),
            input="\n".join(regional_keys) + "\n",
            text=True,
            capture_output=True,
            check=True,
        )
        converted_keys = res.stdout.splitlines()
        if len(converted_keys) != len(regional_keys):
            raise RuntimeError(f"key count mismatch: {len(converted_keys)} != {len(regional_keys)}")

        collisions: dict[str, list[str]] = {}
        for conv_key, orig_key in zip(converted_keys, regional_keys):
            if len(conv_key) < 3:
                continue
            collisions.setdefault(conv_key, []).append(orig_key)

        for key, vals in collisions.items():
            if len(set(vals)) > 1:
                raise RuntimeError(f"conflicting regional projection {key}: {vals}")

        generated = sorted(
            [{"key": k, "values": [v[0]]} for k, v in collisions.items()],
            key=lambda e: e["key"],
        )
        with gen_regional.open("w", encoding="utf-8", newline="\n") as fh:
            for entry in generated:
                fh.write(common.Dict.get_line(entry))

        write_gzip(gen_regional, dict_dst / f"{gen_regional.name}.gz")

    # 3. Copy official testcases.json (strip trailing commas for strict stdlib encoding/json)
    raw_tc = (upstream / "test" / "testcases" / "testcases.json").read_text(encoding="utf-8")
    clean_tc = re.sub(r",\s*([}\]])", r"\1", raw_tc)
    parsed_tc = json.loads(clean_tc)
    (testdata_dst / "testcases.json").write_text(
        json.dumps(parsed_tc, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )

    total_gz = sum(p.stat().st_size for p in dict_dst.glob("*.txt.gz"))
    print(
        f"Synced {len(CONFIGS)} configs, {len(list(dict_dst.glob('*.txt.gz')))} gzipped dicts "
        f"({total_gz / 1024:.1f} KiB), and {len(parsed_tc['cases'])} official test cases."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
