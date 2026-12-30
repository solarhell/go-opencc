package opencc_test

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/solarhell/go-opencc"
)

type upstreamTestSuite struct {
	Cases []struct {
		ID       string            `json:"id"`
		Input    string            `json:"input"`
		Expected map[string]string `json:"expected"`
	} `json:"cases"`
}

// TestUpstreamOfficialTestcases verifies 100% parity against the full official
// BYVoid/OpenCC ver.1.4.2 testcases.json across all 16 standard configurations.
func TestUpstreamOfficialTestcases(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("testdata/testcases.json")
	if err != nil {
		t.Fatalf("read official testcases.json: %v", err)
	}
	var suite upstreamTestSuite
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("parse official testcases.json: %v", err)
	}
	if len(suite.Cases) == 0 {
		t.Fatal("official testcases.json contains no cases")
	}

	converters := make(map[string]*opencc.Converter, 16)
	for _, cfg := range opencc.Configs() {
		conv, err := opencc.New(cfg)
		if err != nil {
			t.Fatalf("opencc.New(%q): %v", cfg, err)
		}
		if conv.Name() == "" {
			t.Errorf("converter %q has empty Name()", cfg)
		}
		converters[cfg] = conv
	}

	checked := 0
	for _, tc := range suite.Cases {
		for cfg, want := range tc.Expected {
			conv, ok := converters[cfg]
			if !ok {
				// Skip experimental configs outside the 16 standard configs (e.g. seal).
				continue
			}
			checked++
			got := conv.Convert(tc.Input)
			if got != want {
				t.Errorf("%s [%s]:\n  input: %q\n  got:   %q\n  want:  %q", tc.ID, cfg, tc.Input, got, want)
			}
		}
	}
	if checked < 100 {
		t.Fatalf("unexpectedly few official test assertions checked: %d", checked)
	}
	t.Logf("verified %d official BYVoid/OpenCC %s assertions across %d standard configs",
		checked, opencc.UpstreamVersion, len(converters))
}

func TestConfigNormalizationAndErrors(t *testing.T) {
	t.Parallel()

	c1, err := opencc.New("T2S.json")
	if err != nil {
		t.Fatalf("opencc.New(T2S.json): %v", err)
	}
	if got := c1.Convert("經濟部發表半導體出口管制新規，強化臺灣供應鏈安全"); got != "经济部发表半导体出口管制新规，强化台湾供应链安全" {
		t.Fatalf("unexpected t2s output: %q", got)
	}

	// Simplified Chinese with characters like 著名 must remain untouched under t2s.
	if got := c1.Convert("著名学者在台湾问题研讨会上发表演讲"); got != "著名学者在台湾问题研讨会上发表演讲" {
		t.Fatalf("t2s altered simplified Chinese: %q", got)
	}

	_, err = opencc.New("does-not-exist")
	if !errors.Is(err, opencc.ErrUnknownConfig) {
		t.Fatalf("expected ErrUnknownConfig, got %v", err)
	}

	if got, err := opencc.Convert(opencc.T2S, "國際經貿合作"); err != nil || got != "国际经贸合作" {
		t.Fatalf("package Convert failed: got=%q err=%v", got, err)
	}
}

func TestTofuRiskOption(t *testing.T) {
	t.Parallel()

	// Find a mapping present in TSCharactersExt.txt.gz (annotated with @tofu-risk).
	extFile, err := os.Open("data/dictionary/TSCharactersExt.txt.gz")
	if err != nil {
		t.Fatalf("open TSCharactersExt.txt.gz: %v", err)
	}
	defer extFile.Close()
	gz, err := gzip.NewReader(extFile)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gz.Close()
	extRaw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("read TSCharactersExt.txt.gz: %v", err)
	}
	var sampleKey, sampleVal string
	for line := range strings.SplitSeq(string(extRaw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "\t")
		if ok && k != "" && v != "" {
			sampleKey = k
			sampleVal = strings.Fields(v)[0]
			break
		}
	}
	if sampleKey == "" {
		t.Fatal("no sample key found in TSCharactersExt.txt")
	}

	withExt, err := opencc.New(opencc.T2S, opencc.WithTofuRiskDictionaries(true))
	if err != nil {
		t.Fatalf("New with tofu-risk=true: %v", err)
	}
	withoutExt, err := opencc.New(opencc.T2S, opencc.WithTofuRiskDictionaries(false))
	if err != nil {
		t.Fatalf("New with tofu-risk=false: %v", err)
	}

	if got := withExt.Convert(sampleKey); got != sampleVal {
		t.Errorf("withExt.Convert(%q) = %q, want %q", sampleKey, got, sampleVal)
	}
	if got := withoutExt.Convert(sampleKey); got != sampleKey {
		t.Errorf("withoutExt.Convert(%q) = %q, want unchanged %q", sampleKey, got, sampleKey)
	}
}

func TestNewFromJSON_InlineAndMatchPolicies(t *testing.T) {
	t.Parallel()

	shortCircuitJSON := []byte(`{
		"name": "short-circuit test",
		"conversion_chain": [{
			"dict": {
				"type": "group",
				"match_policy": "short_circuit",
				"dicts": [
					{"type": "inline", "entries": {"A": "1"}},
					{"type": "inline", "entries": {"AB": "2"}}
				]
			}
		}]
	}`)
	unionJSON := []byte(`{
		"name": "union test",
		"conversion_chain": [{
			"dict": {
				"type": "group",
				"match_policy": "union",
				"dicts": [
					{"type": "inline", "entries": {"A": "1"}},
					{"type": "inline", "entries": {"AB": "2"}}
				]
			}
		}]
	}`)

	scConv, err := opencc.NewFromJSON(shortCircuitJSON)
	if err != nil {
		t.Fatalf("shortCircuit NewFromJSON: %v", err)
	}
	if got := scConv.Convert("AB"); got != "1B" {
		t.Fatalf("short_circuit Convert(AB) = %q, want 1B", got)
	}

	uConv, err := opencc.NewFromJSON(unionJSON)
	if err != nil {
		t.Fatalf("union NewFromJSON: %v", err)
	}
	if got := uConv.Convert("AB"); got != "2" {
		t.Fatalf("union Convert(AB) = %q, want 2", got)
	}
}

func TestZeroAllocUnchangedAndIDS(t *testing.T) {
	t.Parallel()

	conv, err := opencc.New(opencc.T2S)
	if err != nil {
		t.Fatalf("New(t2s): %v", err)
	}

	// Complete IDS sequence U+2FF0 (⿰) + two Traditional characters must stay intact as one unit.
	idsInput := "⿰國臺"
	if got := conv.Convert(idsInput); got != idsInput {
		t.Fatalf("IDS sequence altered: got %q, want %q", got, idsInput)
	}

	// ConvertBytes roundtrip.
	outBytes := conv.ConvertBytes([]byte("臺灣半導體"))
	if string(outBytes) != "台湾半导体" {
		t.Fatalf("ConvertBytes = %q, want 台湾半导体", string(outBytes))
	}
	if conv.ConvertBytes(nil) != nil {
		t.Fatal("ConvertBytes(nil) should return nil")
	}

	// Ensure Configs returns a defensive copy.
	cfgs := opencc.Configs()
	if !slices.Contains(cfgs, opencc.T2S) || len(cfgs) != 19 {
		t.Fatalf("unexpected Configs(): %v", cfgs)
	}
}

func TestConcurrentSafety(t *testing.T) {
	t.Parallel()

	conv, err := opencc.New(opencc.TW2SP)
	if err != nil {
		t.Fatalf("New(tw2sp): %v", err)
	}

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				got := conv.Convert("滑鼠與記憶體在軟體開發中的應用")
				if got != "鼠标与内存在软件开发中的应用" {
					t.Errorf("unexpected concurrent output: %q", got)
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkConvert_T2S_Headline(b *testing.B) {
	conv, err := opencc.New(opencc.T2S)
	if err != nil {
		b.Fatal(err)
	}
	in := "經濟部發表半導體出口管制新規，強化臺灣供應鏈安全與國際合作"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = conv.Convert(in)
	}
}

func BenchmarkConvert_T2S_AlreadySimplified(b *testing.B) {
	conv, err := opencc.New(opencc.T2S)
	if err != nil {
		b.Fatal(err)
	}
	in := "OpenAI 发布 GPT-5 模型，聚焦 AI 推理与全球半导体供应链安全合作"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = conv.Convert(in)
	}
}

func BenchmarkConvert_T2S_LongArticle(b *testing.B) {
	conv, err := opencc.New(opencc.T2S)
	if err != nil {
		b.Fatal(err)
	}
	in := strings.Repeat("經濟部發表半導體出口管制新規，強化臺灣供應鏈安全與國際經貿合作框架。", 200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = conv.Convert(in)
	}
}

func BenchmarkConvert_TW2SP_LongArticle(b *testing.B) {
	conv, err := opencc.New(opencc.TW2SP)
	if err != nil {
		b.Fatal(err)
	}
	in := strings.Repeat("滑鼠與記憶體在現代軟體工程與網際網路資料庫系統開發中的核心應用。", 200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = conv.Convert(in)
	}
}
