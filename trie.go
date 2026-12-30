package opencc

import (
	"bufio"
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"
)

// trieEdge represents a single rune transition from a trie node.
type trieEdge struct {
	r    rune
	next uint32
}

// trieNode is a compact node stored in a flat slice for cache locality and
// zero GC pointer overhead inside the transition table.
type trieNode struct {
	edgeStart uint32
	edgeCount uint32
	hasVal    bool
	val       string
}

// dictTrie is an immutable, zero-allocation-on-lookup prefix dictionary.
// First runes are indexed in a map for O(1) rejection of non-matching runes
// (ASCII, punctuation, already-converted characters).
type dictTrie struct {
	first map[rune]uint32
	nodes []trieNode
	edges []trieEdge
}

// buildTrie parses an OpenCC text dictionary (key\tval1 val2...) into an
// immutable flat trie. Comment lines starting with '#' and blank lines are
// skipped; when multiple values are listed, the first value is used (matching
// upstream OpenCC default behavior).
func buildTrie(raw []byte) *dictTrie {
	type buildNode struct {
		hasVal   bool
		val      string
		children map[rune]uint32
	}

	bNodes := make([]buildNode, 1, 1024) // index 0 = unused sentinel
	first := make(map[rune]uint32, 4096)

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	// Allow long lines defensively.
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, vals, ok := strings.Cut(line, "\t")
		if !ok || key == "" {
			continue
		}
		val := firstField(vals)
		if val == "" {
			continue
		}

		r0, size := utf8.DecodeRuneInString(key)
		if r0 == utf8.RuneError && size <= 1 {
			continue
		}
		cur, exists := first[r0]
		if !exists {
			cur = uint32(len(bNodes))
			bNodes = append(bNodes, buildNode{})
			first[r0] = cur
		}

		for _, r := range key[size:] {
			childMap := bNodes[cur].children
			if childMap == nil {
				childMap = make(map[rune]uint32, 2)
				bNodes[cur].children = childMap
			}
			nxt, ok := childMap[r]
			if !ok {
				nxt = uint32(len(bNodes))
				bNodes = append(bNodes, buildNode{})
				childMap[r] = nxt
			}
			cur = nxt
		}

		// Preserve first definition on duplicate keys, matching upstream OpenCC.
		if !bNodes[cur].hasVal {
			bNodes[cur].hasVal = true
			bNodes[cur].val = val
		}
	}

	totalEdges := 0
	for i := 1; i < len(bNodes); i++ {
		totalEdges += len(bNodes[i].children)
	}

	nodes := make([]trieNode, len(bNodes))
	edges := make([]trieEdge, 0, totalEdges)

	for i := 1; i < len(bNodes); i++ {
		bn := &bNodes[i]
		start := uint32(len(edges))
		if len(bn.children) > 0 {
			for r, nxt := range bn.children {
				edges = append(edges, trieEdge{r: r, next: nxt})
			}
			sub := edges[start:]
			slices.SortFunc(sub, func(a, b trieEdge) int {
				if a.r < b.r {
					return -1
				}
				if a.r > b.r {
					return 1
				}
				return 0
			})
		}
		nodes[i] = trieNode{
			edgeStart: start,
			edgeCount: uint32(len(bn.children)),
			hasVal:    bn.hasVal,
			val:       bn.val,
		}
	}

	return &dictTrie{
		first: first,
		nodes: nodes,
		edges: edges,
	}
}

// buildInlineTrie builds a dictTrie from an in-memory key-value map.
func buildInlineTrie(entries map[string]string) *dictTrie {
	var b bytes.Buffer
	for k, v := range entries {
		b.WriteString(k)
		b.WriteByte('\t')
		b.WriteString(v)
		b.WriteByte('\n')
	}
	return buildTrie(b.Bytes())
}

func firstField(s string) string {
	s = strings.TrimLeft(s, " \t")
	if idx := strings.IndexAny(s, " \t"); idx >= 0 {
		return s[:idx]
	}
	return s
}

// matchPrefix finds the longest key in the trie that is a prefix of s.
// It performs zero heap allocations.
func (t *dictTrie) matchPrefix(s string) (keyLen int, val string, ok bool) {
	if s == "" {
		return 0, "", false
	}
	r0, size := utf8.DecodeRuneInString(s)
	cur, exists := t.first[r0]
	if !exists {
		return 0, "", false
	}

	node := &t.nodes[cur]
	if node.hasVal {
		keyLen = size
		val = node.val
		ok = true
	}
	if node.edgeCount == 0 {
		return keyLen, val, ok
	}

	pos := size
	for pos < len(s) {
		r, rSize := utf8.DecodeRuneInString(s[pos:])
		nxt, found := t.findEdge(node, r)
		if !found {
			break
		}
		pos += rSize
		node = &t.nodes[nxt]
		if node.hasVal {
			keyLen = pos
			val = node.val
			ok = true
		}
		if node.edgeCount == 0 {
			break
		}
	}
	return keyLen, val, ok
}

func (t *dictTrie) canStart(r rune) bool {
	_, ok := t.first[r]
	return ok
}

func (t *dictTrie) findEdge(node *trieNode, r rune) (uint32, bool) {
	start := node.edgeStart
	count := node.edgeCount
	if count == 0 {
		return 0, false
	}
	sub := t.edges[start : start+count]
	// Linear scan is faster than binary search on tiny slices.
	if count <= 8 {
		for i := range sub {
			if sub[i].r == r {
				return sub[i].next, true
			}
			if sub[i].r > r {
				return 0, false
			}
		}
		return 0, false
	}
	lo, hi := 0, int(count)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		mr := sub[mid].r
		if mr == r {
			return sub[mid].next, true
		}
		if mr < r {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return 0, false
}

// nextUnmatchedStep advances past one unmatched UTF-8 unit (preserving complete
// Unicode Ideographic Description Sequences U+2FF0..U+2FFF intact) and bulk-skips
// any following runes that cannot begin a dictionary key.
func nextUnmatchedStep(m dictMatcher, s string) int {
	step := nextIDSLength(s)
	if step == 0 {
		_, step = utf8.DecodeRuneInString(s)
		if step <= 0 {
			step = 1
		}
	}
	for step < len(s) {
		r, size := utf8.DecodeRuneInString(s[step:])
		if (r >= 0x2FF0 && r <= 0x2FFF) || m.canStart(r) {
			break
		}
		if size <= 0 {
			size = 1
		}
		step += size
	}
	return step
}

func idsOperatorArity(r rune) int {
	switch r {
	case 0x2FF2, 0x2FF3:
		return 3
	case 0x2FFE, 0x2FFF:
		return 1
	case 0x2FF0, 0x2FF1, 0x2FF4, 0x2FF5, 0x2FF6, 0x2FF7,
		0x2FF8, 0x2FF9, 0x2FFA, 0x2FFB, 0x2FFC, 0x2FFD:
		return 2
	default:
		return 0
	}
}

func nextIDSLength(s string) int {
	const (
		maxIDSDepth      = 16
		maxIDSCodePoints = 64
	)
	if s == "" {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(s)
	if idsOperatorArity(r) == 0 {
		return 0
	}
	codePoints := 0
	consumed, ok := consumeIDS(s, maxIDSDepth, maxIDSCodePoints, &codePoints)
	if !ok {
		return 0
	}
	return consumed
}

func consumeIDS(s string, depthLeft, maxCodePoints int, codePoints *int) (int, bool) {
	if s == "" || depthLeft == 0 || *codePoints >= maxCodePoints {
		return 0, false
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 1 {
		return 0, false
	}
	*codePoints++
	arity := idsOperatorArity(r)
	if arity == 0 {
		return size, true
	}
	offset := size
	for range arity {
		if offset >= len(s) {
			return 0, false
		}
		n, ok := consumeIDS(s[offset:], depthLeft-1, maxCodePoints, codePoints)
		if !ok {
			return 0, false
		}
		offset += n
	}
	return offset, true
}
