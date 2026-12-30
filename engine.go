package opencc

import "strings"

type dictMatcher interface {
	matchPrefix(s string) (keyLen int, val string, ok bool)
	canStart(r rune) bool
}

type groupMatchPolicy int

const (
	matchPolicyShortCircuit groupMatchPolicy = iota
	matchPolicyUnion
)

// dictGroup matches prefixes across an ordered list of dictionaries according
// to OpenCC's short_circuit or union policy.
type dictGroup struct {
	policy groupMatchPolicy
	dicts  []dictMatcher
}

func (g *dictGroup) matchPrefix(s string) (int, string, bool) {
	if g.policy == matchPolicyUnion {
		bestLen := 0
		bestVal := ""
		matched := false
		for _, d := range g.dicts {
			kLen, val, ok := d.matchPrefix(s)
			if ok && (!matched || kLen > bestLen) {
				bestLen = kLen
				bestVal = val
				matched = true
			}
		}
		return bestLen, bestVal, matched
	}

	for _, d := range g.dicts {
		if kLen, val, ok := d.matchPrefix(s); ok {
			return kLen, val, true
		}
	}
	return 0, "", false
}

func (g *dictGroup) canStart(r rune) bool {
	for _, d := range g.dicts {
		if d.canStart(r) {
			return true
		}
	}
	return false
}

// conversion applies one dictionary or dictionary group across a string using
// greedy left-to-right longest-prefix replacement.
type conversion struct {
	dict dictMatcher
}

// convert converts s in a single pass. If nothing changes, it returns s with
// zero heap allocations.
func (c *conversion) convert(s string) string {
	if s == "" || c == nil || c.dict == nil {
		return s
	}

	var b strings.Builder
	lastCopied := 0

	pos := 0
	for pos < len(s) {
		kLen, val, ok := c.dict.matchPrefix(s[pos:])
		if !ok {
			pos += nextUnmatchedStep(c.dict, s[pos:])
			continue
		}
		if val == s[pos:pos+kLen] {
			pos += kLen
			continue
		}
		if b.Cap() == 0 {
			b.Grow(len(s) + len(s)/8)
		}
		b.WriteString(s[lastCopied:pos])
		b.WriteString(val)
		pos += kLen
		lastCopied = pos
	}

	if lastCopied == 0 {
		return s
	}
	b.WriteString(s[lastCopied:])
	return b.String()
}

// conversionChain applies an ordered sequence of conversions.
type conversionChain struct {
	stages []*conversion
}

func (cc *conversionChain) convertWhole(s string) string {
	out := s
	for _, st := range cc.stages {
		out = st.convert(out)
	}
	return out
}

// maxMatchSegmenter mirrors upstream OpenCC MaxMatchSegmentation:
// dictionary matches become standalone segments, while consecutive unmatched
// spans between matches are coalesced into a single segment.
type maxMatchSegmenter struct {
	dict dictMatcher
}

func (m *maxMatchSegmenter) forEachSegment(s string, fn func(start, end int)) {
	if s == "" {
		return
	}
	segStart := 0
	segLen := 0
	pos := 0
	for pos < len(s) {
		kLen, _, ok := m.dict.matchPrefix(s[pos:])
		if !ok {
			step := nextUnmatchedStep(m.dict, s[pos:])
			segLen += step
			pos += step
			continue
		}
		if segLen > 0 {
			fn(segStart, segStart+segLen)
			segLen = 0
		}
		fn(pos, pos+kLen)
		pos += kLen
		segStart = pos
	}
	if segLen > 0 {
		fn(segStart, segStart+segLen)
	}
}
