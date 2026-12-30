#!/usr/bin/env python3
"""Sync OpenCC ver.1.4.2+ configs, dictionaries, derived dicts, and official
testcases from an upstream BYVoid/OpenCC checkout into data/ and testdata/.

Usage:
    python3 scripts/sync-dicts.py /path/to/BYVoid/OpenCC
"""

from __future__ import annotations

import pathlib
import shutil
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
DATA_CFG = ROOT / "data" / "config"
DATA_DICT = ROOT / "data" / "dictionary"
TESTDATA = ROOT / "testdata"

CONFIGS = [
    "hk2s.json",
    "hk2sp.json",
    "hk2t.json",
    "jp2t.json",
    "s2hk.json",
    "s2hkp.json",
    "s2t.json",
    "s2tw.json",
    "s2twp.json",
    "t2hk.json",
    "t2jp.json",
    "t2s.json",
    "t2tw.json",
    "tw2s.json",
    "tw2sp.json",
    "tw2t.json",
]

RAW_DICTS = [
    "CJK_Compatibility_Ideographs.txt",
    "STCharacters.txt",
    "STPhrases.txt",
    "TSCharacters.txt",
    "TSPhrases.txt",
    "TWPhrases.txt",
    "TWPhrasesRev.txt",
    "TWVariantsPhrases.txt",
    "TWVariants.txt",
    "TWVariantsRevPhrases.txt",
    "HKVariantsPhrases.txt",
    "HKVariants.txt",
    "HKVariantsRevPhrases.txt",
    "HKPhrases.txt",
    "HKPhrasesRev.txt",
    "JPShinjitaiCharacters.txt",
    "JPShinjitaiPhrases.txt",
]


def run(cmd: list[str], cwd: pathlib.Path | None = None) -> None:
    subprocess.run(cmd, cwd=cwd, check=True)


def main() -> int:
    if len(sys.argv) != 2:
        print(f"usage: {sys.argv[0]} /path/to/BYVoid/OpenCC", file=sys.stderr)
        return 2

    upstream = pathlib.Path(sys.argv[1]).resolve()
    scripts_dir = upstream / "data" / "scripts"
    up_cfg = upstream / "data" / "config"
    up_dict = upstream / "data" / "dictionary"

    DATA_CFG.mkdir(parents=True, exist_ok=True)
    DATA_DICT.mkdir(parents=True, exist_ok=True)
    TESTDATA.mkdir(parents=True, exist_ok=True)

    for cfg in CONFIGS:
        shutil.copyfile(up_cfg / cfg, DATA_CFG / cfg)

    for d in RAW_DICTS:
        shutil.copyfile(up_dict / d, DATA_DICT / d)

    # 1. Generate TSCharactersExt.txt via upstream extract_tofu_risk.py
    run([
        sys.executable,
        str(scripts_dir / "extract_tofu_risk.py"),
        str(up_dict / "TSCharacters.txt"),
        str(DATA_DICT / "TSCharactersExt.txt"),
    ])

    # 2. Generate reverse dictionaries via upstream reverse.py
    for src, dst in [
        ("TWVariants.txt", "TWVariantsRev.txt"),
        ("HKVariants.txt", "HKVariantsRev.txt"),
        ("JPShinjitaiCharacters.txt", "JPShinjitaiCharactersRev.txt"),
    ]:
        run([
            sys.executable,
            str(scripts_dir / "reverse.py"),
            str(up_dict / src),
            str(DATA_DICT / dst),
        ])

    # 3. Bootstrap placeholder STPhrases_GeneratedFromRegionalPhrases.txt so go:embed compiles,
    #    then generate the exact table using our own pure-Go t2s engine!
    gen_st_path = DATA_DICT / "STPhrases_GeneratedFromRegionalPhrases.txt"
    gen_st_path.write_text("", encoding="utf-8")

    # Run a tiny Go helper in-repo using t2s (with tofu-risk dicts enabled, matching upstream CMake)
    go_prog = r"""
package main

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	opencc "github.com/solarhell/go-opencc"
)

func main() {
	conv, err := opencc.New(opencc.T2S, opencc.WithTofuRiskDictionaries(true))
	if err != nil {
		panic(err)
	}
	collisions := map[string]string{}
	for _, path := range os.Args[1:] {
		f, err := os.Open(path)
		if err != nil {
			panic(err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r\n")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, _, ok := strings.Cut(line, "\t")
			if !ok || key == "" {
				continue
			}
			converted := conv.Convert(key)
			if utf8.RuneCountInString(converted) < 3 {
				continue
			}
			if prev, exists := collisions[converted]; exists && prev != key {
				fmt.Fprintf(os.Stderr, "conflict for %q: %q vs %q\n", converted, prev, key)
				os.Exit(1)
			}
			collisions[converted] = key
		}
		if err := sc.Err(); err != nil {
			panic(err)
		}
		_ = f.Close()
	}
	keys := make([]string, 0, len(collisions))
	for k := range collisions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Println("# Open Chinese Convert (OpenCC) Dictionary")
	fmt.Println("# File: STPhrases_GeneratedFromRegionalPhrases.txt")
	fmt.Println("# Format: key\tvalue(s) (values separated by spaces)")
	fmt.Println("# License: Apache-2.0 (see LICENSE)")
	fmt.Println("# Source: generated from HKPhrases.txt, TWPhrases.txt keys via t2s.json")
	fmt.Println()
	for _, k := range keys {
		fmt.Printf("%s\t%s\n", k, collisions[k])
	}
}
"""
    tmp_dir = ROOT / ".tmp_syncgen"
    tmp_dir.mkdir(exist_ok=True)
    try:
        (tmp_dir / "main.go").write_text(go_prog, encoding="utf-8")
        out = subprocess.check_output(
            [
                "go",
                "run",
                str(tmp_dir / "main.go"),
                str(up_dict / "HKPhrases.txt"),
                str(up_dict / "TWPhrases.txt"),
            ],
            cwd=ROOT,
            text=True,
        )
        gen_st_path.write_text(out, encoding="utf-8")
    finally:
        shutil.rmtree(tmp_dir, ignore_errors=True)

    # 4. Copy official upstream testcases (normalizing JSONC trailing commas to strict JSON)
    import json, re

    raw_tc = (upstream / "test" / "testcases" / "testcases.json").read_text(encoding="utf-8")
    strict_tc = re.sub(r",(\s*[}\]])", r"\1", raw_tc)
    parsed_tc = json.loads(strict_tc)
    (TESTDATA / "testcases.json").write_text(
        json.dumps(parsed_tc, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )

    print(
        f"Synced {len(CONFIGS)} configs, {len(RAW_DICTS)} raw dicts, "
        "5 derived dicts, and official testcases.json"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
