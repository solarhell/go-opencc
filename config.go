package opencc

import (
	"compress/gzip"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
)

//go:embed data/config/*.json data/dictionary/*.txt.gz
var embeddedData embed.FS

type rawConfig struct {
	Name            string           `json:"name"`
	Normalization   []rawConversion  `json:"normalization"`
	Segmentation    *rawSegmentation `json:"segmentation"`
	ConversionChain []rawConversion  `json:"conversion_chain"`
}

type rawSegmentation struct {
	Type string   `json:"type"`
	Dict *rawDict `json:"dict"`
}

type rawConversion struct {
	Dict *rawDict `json:"dict"`
}

type rawDict struct {
	Type          string            `json:"type"`
	File          string            `json:"file"`
	MatchPolicy   string            `json:"match_policy"`
	MayOutputTofu bool              `json:"may_output_tofu"`
	Dicts         []rawDict         `json:"dicts"`
	Entries       map[string]string `json:"entries"`
}

type dictCacheEntry struct {
	once sync.Once
	trie *dictTrie
	err  error
}

var dictCache sync.Map // map[string]*dictCacheEntry

func loadEmbeddedDict(fileName string) (*dictTrie, error) {
	base := normalizeDictFileName(fileName)

	rawEntry, _ := dictCache.LoadOrStore(base, &dictCacheEntry{})
	entry := rawEntry.(*dictCacheEntry)
	entry.once.Do(func() {
		f, err := embeddedData.Open("data/dictionary/" + base)
		if err != nil {
			entry.err = fmt.Errorf("opencc: load dictionary %q: %w", base, err)
			return
		}
		defer f.Close()

		gz, err := gzip.NewReader(f)
		if err != nil {
			entry.err = fmt.Errorf("opencc: decompress dictionary %q: %w", base, err)
			return
		}
		defer gz.Close()

		raw, err := io.ReadAll(gz)
		if err != nil {
			entry.err = fmt.Errorf("opencc: read dictionary %q: %w", base, err)
			return
		}
		entry.trie = buildTrie(raw)
	})
	return entry.trie, entry.err
}

func normalizeDictFileName(fileName string) string {
	base := path.Base(strings.ReplaceAll(fileName, "\\", "/"))
	base = strings.TrimSuffix(base, ".gz")
	switch {
	case strings.HasSuffix(base, ".ocd2"):
		base = strings.TrimSuffix(base, ".ocd2") + ".txt"
	case strings.HasSuffix(base, ".ocd"):
		base = strings.TrimSuffix(base, ".ocd") + ".txt"
	case strings.HasSuffix(base, ".txt"):
	default:
		base += ".txt"
	}
	return base + ".gz"
}

func parseConfigJSON(raw []byte, opts loadOptions) (*Converter, error) {
	var cfg rawConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("opencc: parse config JSON: %w", err)
	}
	if len(cfg.ConversionChain) == 0 {
		return nil, fmt.Errorf("opencc: config missing conversion_chain")
	}

	var norm *conversionChain
	if len(cfg.Normalization) > 0 {
		var err error
		norm, err = buildChain(cfg.Normalization, opts)
		if err != nil {
			return nil, fmt.Errorf("opencc: normalization: %w", err)
		}
	}

	var seg *maxMatchSegmenter
	if cfg.Segmentation != nil {
		if cfg.Segmentation.Type != "mmseg" {
			return nil, fmt.Errorf("opencc: unsupported segmentation type %q", cfg.Segmentation.Type)
		}
		if cfg.Segmentation.Dict == nil {
			return nil, fmt.Errorf("opencc: segmentation missing dict")
		}
		// Upstream OpenCC always passes includeTofuRiskDictionaries=true for segmentation dicts.
		segOpts := opts
		segOpts.includeTofuRiskDictionaries = true
		m, err := buildDictMatcher(cfg.Segmentation.Dict, segOpts)
		if err != nil {
			return nil, fmt.Errorf("opencc: segmentation dict: %w", err)
		}
		if m != nil {
			seg = &maxMatchSegmenter{dict: m}
		}
	}

	chain, err := buildChain(cfg.ConversionChain, opts)
	if err != nil {
		return nil, fmt.Errorf("opencc: conversion_chain: %w", err)
	}

	return &Converter{
		name:          cfg.Name,
		normalization: norm,
		segmentation:  seg,
		chain:         chain,
	}, nil
}

func buildChain(items []rawConversion, opts loadOptions) (*conversionChain, error) {
	stages := make([]*conversion, 0, len(items))
	for _, item := range items {
		if item.Dict == nil {
			return nil, fmt.Errorf("conversion stage missing dict")
		}
		m, err := buildDictMatcher(item.Dict, opts)
		if err != nil {
			return nil, err
		}
		if m != nil {
			stages = append(stages, &conversion{dict: m})
		}
	}
	return &conversionChain{stages: stages}, nil
}

func buildDictMatcher(d *rawDict, opts loadOptions) (dictMatcher, error) {
	switch d.Type {
	case "inline":
		if d.MayOutputTofu {
			return nil, fmt.Errorf("inline dictionary does not support may_output_tofu")
		}
		if len(d.Entries) == 0 {
			return nil, nil
		}
		for k, v := range d.Entries {
			if k == "" || v == "" {
				return nil, fmt.Errorf("inline dictionary key and value must be non-empty")
			}
		}
		return buildInlineTrie(d.Entries), nil

	case "group":
		if d.MayOutputTofu && !opts.includeTofuRiskDictionaries {
			return nil, nil
		}
		var policy groupMatchPolicy
		switch d.MatchPolicy {
		case "", "short_circuit":
			policy = matchPolicyShortCircuit
		case "union":
			policy = matchPolicyUnion
		default:
			return nil, fmt.Errorf("unknown match_policy %q", d.MatchPolicy)
		}
		dicts := make([]dictMatcher, 0, len(d.Dicts))
		for i := range d.Dicts {
			m, err := buildDictMatcher(&d.Dicts[i], opts)
			if err != nil {
				return nil, err
			}
			if m != nil {
				dicts = append(dicts, m)
			}
		}
		if len(dicts) == 0 {
			return nil, nil
		}
		if len(dicts) == 1 {
			return dicts[0], nil
		}
		return &dictGroup{policy: policy, dicts: dicts}, nil

	case "text", "ocd", "ocd2":
		if d.MayOutputTofu && !opts.includeTofuRiskDictionaries {
			return nil, nil
		}
		if d.File == "" {
			return nil, fmt.Errorf("dictionary type %q missing file", d.Type)
		}
		return loadEmbeddedDict(d.File)

	default:
		return nil, fmt.Errorf("unknown dictionary type %q", d.Type)
	}
}
