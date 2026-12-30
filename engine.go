package opencc

import "strings"

type dictMatcher interface {
	matchPrefix(s string) (keyLen int, val string, ok bool)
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
	var changed bool

	pos := 0
	for pos < len(s) {
		kLen, val, ok := c.dict.matchPrefix(s[pos:])
		if !ok {
			step := nextUnmatchedStep(s[pos:])
			if changed {
				b.WriteString(s[pos : pos+step])
			}
			pos += step
			continue
		}
		if !changed {
			if val == s[pos:pos+kLen] {
				pos += kLen
				continue
			}
			changed = true
			b.Grow(len(s) + len(s)/8)
			if pos > 0 {
				b.WriteString(s[:pos])
			}
		}
		b.WriteString(val)
		pos += kLen
	}

	if !changed {
		return s
	}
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
			step := nextUnmatchedStep(s[pos:])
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
