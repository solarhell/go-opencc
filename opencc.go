// Package opencc provides a zero-dependency pure-Go implementation of
// OpenCC (Open Chinese Convert, 開放中文轉換), compatible with upstream
// BYVoid/OpenCC ver.1.4.2 configurations, dictionaries, normalization,
// max-match segmentation, and group match policies.
package opencc

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// UpstreamVersion records the BYVoid/OpenCC dictionary & configuration revision
// embedded in this package.
const UpstreamVersion = "27a9615"

// Standard OpenCC conversion configurations.
const (
	S2T    = "s2t"    // Simplified Chinese to Traditional Chinese
	T2S    = "t2s"    // Traditional Chinese to Simplified Chinese
	S2TW   = "s2tw"   // Simplified Chinese to Traditional Chinese (Taiwan Standard)
	TW2S   = "tw2s"   // Traditional Chinese (Taiwan Standard) to Simplified Chinese
	S2HK   = "s2hk"   // Simplified Chinese to Traditional Chinese (Hong Kong variant)
	HK2S   = "hk2s"   // Traditional Chinese (Hong Kong variant) to Simplified Chinese
	S2TWP  = "s2twp"  // Simplified Chinese to Traditional Chinese (Taiwan Standard, with phrases)
	TW2SP  = "tw2sp"  // Traditional Chinese (Taiwan Standard) to Simplified Chinese (Mainland phrases)
	S2HKP  = "s2hkp"  // Simplified Chinese to Traditional Chinese (Hong Kong variant, with phrases)
	HK2SP  = "hk2sp"  // Traditional Chinese (Hong Kong variant) to Simplified Chinese (Mainland phrases)
	T2TW   = "t2tw"   // Traditional Chinese (OpenCC Standard) to Taiwan Standard
	TW2T   = "tw2t"   // Traditional Chinese (Taiwan Standard) to OpenCC Standard
	T2HK   = "t2hk"   // Traditional Chinese (OpenCC Standard) to Hong Kong variant
	HK2T   = "hk2t"   // Traditional Chinese (Hong Kong variant) to OpenCC Standard
	T2JP   = "t2jp"   // Traditional Chinese Characters (Kyūjitai) to New Japanese Kanji (Shinjitai)
	JP2T   = "jp2t"   // New Japanese Kanji (Shinjitai) to Traditional Chinese Characters (Kyūjitai)
	S2Seal = "s2seal" // Simplified Chinese to Small Seal Script
	T2Seal = "t2seal" // Traditional Chinese (OpenCC Standard) to Small Seal Script
	Seal2T = "seal2t" // Small Seal Script to Traditional Chinese (OpenCC Standard)
)

var standardConfigs = []string{
	HK2S, HK2SP, HK2T,
	JP2T,
	S2HK, S2HKP, S2Seal, S2T, S2TW, S2TWP,
	Seal2T,
	T2HK, T2JP, T2S, T2Seal, T2TW,
	TW2S, TW2SP, TW2T,
}

// ErrUnknownConfig is returned when a requested configuration name is not recognized.
var ErrUnknownConfig = errors.New("opencc: unknown config")

// Option configures a Converter constructed by New or NewFromJSON.
type Option func(*loadOptions)

type loadOptions struct {
	includeTofuRiskDictionaries bool
}

func defaultLoadOptions() loadOptions {
	return loadOptions{
		// Matches upstream OpenCC ConfigLoadOptions default (true).
		includeTofuRiskDictionaries: true,
	}
}

// WithTofuRiskDictionaries controls whether dictionaries annotated with
// "may_output_tofu": true (such as TSCharactersExt) are loaded.
// Upstream OpenCC enables them by default (true).
func WithTofuRiskDictionaries(include bool) Option {
	return func(o *loadOptions) {
		o.includeTofuRiskDictionaries = include
	}
}

// Converter converts text according to an OpenCC configuration.
// A Converter is immutable after construction and safe for concurrent use by
// multiple goroutines without external synchronization.
type Converter struct {
	name          string
	normalization *conversionChain
	segmentation  *maxMatchSegmenter
	chain         *conversionChain
}

// New constructs a Converter for one of the built-in OpenCC configurations
// (for example, opencc.T2S, opencc.S2T, opencc.TW2SP). A trailing ".json"
// suffix is accepted and stripped automatically.
func New(config string, opts ...Option) (*Converter, error) {
	key := normalizeConfigName(config)
	if !slices.Contains(standardConfigs, key) {
		return nil, fmt.Errorf("%w: %q", ErrUnknownConfig, config)
	}
	raw, err := embeddedData.ReadFile("data/config/" + key + ".json")
	if err != nil {
		return nil, fmt.Errorf("opencc: read embedded config %q: %w", key, err)
	}
	return NewFromJSON(raw, opts...)
}

// MustNew is like New but panics if config is invalid.
func MustNew(config string, opts ...Option) *Converter {
	conv, err := New(config, opts...)
	if err != nil {
		panic(err)
	}
	return conv
}

// NewFromJSON constructs a Converter from an OpenCC JSON configuration
// document. Dictionary references in the JSON resolve against the embedded
// OpenCC dictionaries (with .ocd2/.ocd/.txt extensions normalized automatically),
// and inline dictionaries are supported directly.
func NewFromJSON(configJSON []byte, opts ...Option) (*Converter, error) {
	lo := defaultLoadOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&lo)
		}
	}
	return parseConfigJSON(configJSON, lo)
}

// Name returns the human-readable description from the OpenCC configuration.
func (c *Converter) Name() string {
	if c == nil {
		return ""
	}
	return c.name
}

// Convert converts text according to the converter's configuration.
// If no characters or phrases match any rule, the original string is returned
// without copying.
func (c *Converter) Convert(text string) string {
	if c == nil || text == "" {
		return text
	}
	s := text
	if c.normalization != nil {
		s = c.normalization.convertWhole(s)
	}
	if c.chain == nil || len(c.chain.stages) == 0 {
		return s
	}
	if c.segmentation == nil {
		return c.chain.convertWhole(s)
	}
	return c.convertSegmented(s)
}

// ConvertBytes converts a UTF-8 byte slice according to the converter's configuration.
func (c *Converter) ConvertBytes(text []byte) []byte {
	if len(text) == 0 {
		return nil
	}
	return []byte(c.Convert(string(text)))
}

func (c *Converter) convertSegmented(s string) string {
	var b strings.Builder
	var changed bool
	writtenUpTo := 0

	c.segmentation.forEachSegment(s, func(start, end int) {
		seg := s[start:end]
		out := c.chain.convertWhole(seg)
		if !changed {
			if out == seg {
				writtenUpTo = end
				return
			}
			changed = true
			b.Grow(len(s) + len(s)/8)
			if writtenUpTo > 0 {
				b.WriteString(s[:writtenUpTo])
			}
		}
		b.WriteString(out)
	})

	if !changed {
		return s
	}
	return b.String()
}

// Configs returns a sorted slice of all built-in OpenCC configuration names.
func Configs() []string {
	out := make([]string, len(standardConfigs))
	copy(out, standardConfigs)
	return out
}

var defaultConverters sync.Map // map[string]*Converter

// Convert converts text using a lazily-cached Converter for a built-in OpenCC
// configuration with default options.
func Convert(config, text string) (string, error) {
	key := normalizeConfigName(config)
	if v, ok := defaultConverters.Load(key); ok {
		return v.(*Converter).Convert(text), nil
	}
	conv, err := New(key)
	if err != nil {
		return "", err
	}
	actual, _ := defaultConverters.LoadOrStore(key, conv)
	return actual.(*Converter).Convert(text), nil
}

func normalizeConfigName(name string) string {
	n := strings.TrimSpace(strings.ToLower(name))
	return strings.TrimSuffix(n, ".json")
}
