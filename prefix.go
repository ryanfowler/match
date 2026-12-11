package match

// prefixTrie contains only the state needed for static lookup and segment
// matching. Routers embed it; compiled matchers own an independent snapshot.
type prefixTrie[T any] struct {
	root                  segmentNode[T]
	absoluteRoot          *segmentNode[T]
	rootPrefix            *routeEntry[T]
	exactStatic           map[string]*routeEntry[T]
	exactStaticLenMask    uint64
	maxExactStaticPathLen int
	hasDynamic            bool
}

func (n *prefixTrie[T]) matchExactStatic(path string) (*routeEntry[T], bool) {
	l := len(path)
	if l > n.maxExactStaticPathLen || (l < 64 && n.exactStaticLenMask&(uint64(1)<<l) == 0) {
		return nil, false
	}
	entry := n.exactStatic[path]
	return entry, entry != nil
}

func (n *prefixTrie[T]) matchPrefix(path string) (PrefixMatch[T], bool) {
	if n.hasDynamic {
		match, ok := n.matchPrefixRoute(path)
		if !ok {
			return PrefixMatch[T]{}, false
		}
		var params Params
		collectParams(match.entry, path, &params)
		return match.prefix(path, params), true
	}

	if match, ok := n.matchStaticPrefixRoute(path); ok {
		return match.prefix(path, Params{}), true
	}
	return PrefixMatch[T]{}, false
}

func (n *prefixTrie[T]) matchPrefixInto(path string, params *Params) (PrefixMatch[T], bool) {
	params.Reset()
	value, rest, ok := n.matchPrefixAppend(path, params)
	return PrefixMatch[T]{Value: value, Params: *params, Rest: rest}, ok
}

func (n *prefixTrie[T]) matchPrefixAppend(path string, params *Params) (T, string, bool) {
	if !n.hasDynamic {
		match, ok := n.matchStaticPrefixRoute(path)
		if !ok {
			var zero T
			return zero, "", false
		}
		return match.entry.value, remainingPrefixPath(path, match.restIndex), true
	}
	match, ok := n.matchPrefixRoute(path)
	if !ok {
		var zero T
		return zero, "", false
	}
	collectParams(match.entry, path, params)
	return match.entry.value, remainingPrefixPath(path, match.restIndex), true
}

func (n *prefixTrie[T]) matchPrefixRoute(path string) (prefixMatch[T], bool) {
	root, index, skippedRoot := n.matchRoot(path)
	best, ok := root.matchPrefixPath(path, index, skippedRoot)
	if rootMatch, rootOK := n.rootPrefixMatch(path); rootOK {
		best = betterPrefixMatch(best, rootMatch)
		ok = true
	}
	return best, ok
}

func (n *prefixTrie[T]) matchStaticPrefixRoute(path string) (prefixMatch[T], bool) {
	if len(n.exactStatic) == 0 {
		return prefixMatch[T]{}, false
	}

	if entry, ok := n.matchExactStatic(path); ok {
		return prefixMatch[T]{
			entry:     entry,
			restIndex: -1,
			consumed:  len(path) + 1,
		}, true
	}

	start := len(path) - 1
	if start > n.maxExactStaticPathLen {
		start = n.maxExactStaticPathLen
	}
	for i := start; i >= 0; i-- {
		if path[i] != '/' {
			continue
		}
		if i == 0 {
			if n.rootPrefix != nil {
				return prefixMatch[T]{
					entry:     n.rootPrefix,
					restIndex: 1,
					consumed:  1,
				}, true
			}
			continue
		}
		if i < 64 && n.exactStaticLenMask&(uint64(1)<<i) == 0 {
			continue
		}
		if entry := n.exactStatic[path[:i]]; entry != nil {
			return prefixMatch[T]{
				entry:     entry,
				restIndex: i + 1,
				consumed:  i + 1,
			}, true
		}
	}

	return prefixMatch[T]{}, false
}

func (n *prefixTrie[T]) rootPrefixMatch(path string) (prefixMatch[T], bool) {
	if path == "" || path[0] != '/' || n.rootPrefix == nil {
		return prefixMatch[T]{}, false
	}
	return prefixMatch[T]{
		entry:     n.rootPrefix,
		restIndex: 1,
		consumed:  1,
	}, true
}

func (n *prefixTrie[T]) matchRoot(route string) (*segmentNode[T], int, bool) {
	if route == "" || route[0] != '/' || n.root.plainParam != nil || len(n.root.affixedParams) != 0 || len(n.root.catchAll) != 0 {
		return &n.root, 0, false
	}
	if n.absoluteRoot != nil {
		return n.absoluteRoot, 1, true
	}
	return &n.root, 0, false
}
