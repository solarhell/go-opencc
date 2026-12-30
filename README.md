# go-opencc

Zero-dependency pure-Go implementation of [OpenCC (Open Chinese Convert / 開放中文轉換)](https://github.com/BYVoid/OpenCC), verified against all **556 official `BYVoid/OpenCC ver.1.4.2` test assertions** across all 16 standard conversion configurations.

## Features

- **Zero External Dependencies**: Pure Go standard library (`CGO_ENABLED=0`), no global `flag` pollution.
- **Full Upstream `ver.1.4.2` Fidelity**: Supports `normalization` (`CJK_Compatibility_Ideographs`), `mmseg` max-match segmentation, `conversion_chain`, `short_circuit` & `union` group match policies, `may_output_tofu` filtering (`WithTofuRiskDictionaries`), inline dictionaries, and Unicode Ideographic Description Sequences (IDS `U+2FF0..U+2FFF`).
- **All 16 Standard Configurations Embedded** (`//go:embed`, ~1.4 MB):
  `s2t`, `t2s`, `s2tw`, `tw2s`, `s2hk`, `hk2s`, `s2twp`, `tw2sp`, `s2hkp`, `hk2sp`, `t2tw`, `tw2t`, `t2hk`, `hk2t`, `t2jp`, `jp2t`.
- **Fast & Allocation-Free Fast Path**: Compact flat trie with O(1) first-rune rejection; unchanged text returns with **0 allocations** (`0 B/op`), and converted text allocates only once per stage.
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
	conv, err := opencc.New(opencc.TW2SP)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(conv.Convert("滑鼠與記憶體在軟體開發中的應用")) // 鼠标与内存在软件开发中的应用
}
```

## Benchmarks (Apple M4, Go 1.24+)

```text
BenchmarkConvert_T2S_AlreadySimplified-10    93961     12751 ns/op        0 B/op    0 allocs/op
BenchmarkConvert_T2S_Headline-10             93272     12916 ns/op      112 B/op    1 allocs/op
BenchmarkConvert_T2S_LongArticle-10            394   3000891 ns/op    24576 B/op    1 allocs/op
BenchmarkConvert_TW2SP_LongArticle-10          234   5136321 ns/op    64000 B/op    3 allocs/op
```

## Syncing Upstream Dictionaries

Dictionaries, configurations, and official regression test cases are synced reproducibly from `BYVoid/OpenCC` releases:

```bash
git clone --depth 1 --branch ver.1.4.2 https://github.com/BYVoid/OpenCC.git /tmp/opencc-upstream
python3 scripts/sync-dicts.py /tmp/opencc-upstream
go test -race ./...
```

## License

Apache-2.0 — see [LICENSE](LICENSE) and [NOTICE](NOTICE).
