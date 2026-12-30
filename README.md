# go-opencc

Zero-dependency pure-Go implementation of [OpenCC (Open Chinese Convert / 開放中文轉換)](https://github.com/BYVoid/OpenCC), verified against all **723 official `BYVoid/OpenCC` test assertions** across all **19** built-in conversion configurations.

## Features

- **Zero External Dependencies**: Pure Go standard library (`CGO_ENABLED=0`), no global `flag` pollution, no `init()` side effects.
- **Full Upstream Fidelity**: Supports `normalization` (`CJK_Compatibility_Ideographs`), `mmseg` max-match segmentation, `conversion_chain`, `short_circuit` & `union` group match policies, `may_output_tofu` filtering (`WithTofuRiskDictionaries`), inline dictionaries (`NewFromJSON`), and Unicode Ideographic Description Sequences (IDS `U+2FF0..U+2FFF`).
- **Compact Embedded Footprint (~658 KiB)**: All 19 built-in configurations (`s2t`, `t2s`, `s2tw`, `tw2s`, `s2hk`, `hk2s`, `s2twp`, `tw2sp`, `s2hkp`, `hk2sp`, `t2tw`, `tw2t`, `t2hk`, `hk2t`, `t2jp`, `jp2t`, `s2seal`, `t2seal`, `seal2t`) and 26 official dictionaries are embedded gzip-compressed via `//go:embed` and lazily decoded once per dictionary.
- **Fast & Allocation-Free Fast Path**: Contiguous flat rune trie (`edgeStart`/`edgeCount`, zero GC pointer scan in transition table) with O(1) first-rune bulk skip; unchanged text returns with **0 allocations** (`0 B/op`), and converted text allocates once per stage.
- **Concurrency Safe**: Converters are immutable after construction and share cached read-only dictionaries safely across goroutines.

## Installation

```bash
go get github.com/solarhell/go-opencc
```

## Usage

```go
package main

import (
	"fmt"
	"log"

	"github.com/solarhell/go-opencc"
)

func main() {
	// One-shot convenience helper (lazily caches converters per config):
	out, err := opencc.Convert(opencc.T2S, "經濟部發表半導體出口管制新規，強化臺灣供應鏈安全")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(out) // 经济部发表半导体出口管制新规，强化台湾供应链安全

	// Reusable immutable Converter (safe for concurrent use):
	conv := opencc.MustNew(opencc.TW2SP)
	fmt.Println(conv.Convert("滑鼠與記憶體在軟體開發中的應用")) // 鼠标与内存在软件开发中的应用
}
```

## Benchmarks (Apple M4, `go test -bench=. -benchmem -run=^$ ./...`)

```text
BenchmarkConvert_T2S_Headline-10             1210488     988.8 ns/op     112 B/op   1 allocs/op
BenchmarkConvert_T2S_AlreadySimplified-10    1422165     841.4 ns/op       0 B/op   0 allocs/op
BenchmarkConvert_T2S_LongArticle-10             5283  233134 ns/op   24576 B/op   1 allocs/op
BenchmarkConvert_TW2SP_LongArticle-10           3156  383723 ns/op   64000 B/op   3 allocs/op
```

## License

Apache-2.0 — see [LICENSE](LICENSE) and [NOTICE](NOTICE).
