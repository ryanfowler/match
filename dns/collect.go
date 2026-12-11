package dns

type suffixRouteMatch[T any] struct {
	entry     *routeEntry[T]
	prefixEnd int
	consumed  int
}

func (m suffixRouteMatch[T]) suffix(host string, params Params) SuffixMatch[T] {
	return SuffixMatch[T]{
		Value:  m.entry.value,
		Params: params,
		Prefix: hostnamePrefix(host, m.prefixEnd),
	}
}

func (n *labelNode[T]) matchSuffixHost(host string, end, consumed int) (suffixRouteMatch[T], bool) {
	var best suffixRouteMatch[T]
	for {
		if n.value != nil {
			best = betterSuffixMatch(best, suffixRouteMatch[T]{
				entry:     n.value,
				prefixEnd: end,
				consumed:  consumed,
			})
		}

		if end >= 0 {
			label, next, ok := prevHostLabel(host, end)
			if !ok {
				return best, best.entry != nil
			}

			if child := n.staticChild(label); child != nil {
				if n.plainParam == nil && len(n.affixedParams) == 0 && len(n.catchAll) == 0 {
					n, end, consumed = child, next, consumed+1
					continue
				}
				if candidate, ok := child.matchSuffixHost(host, next, consumed+1); ok {
					best = betterSuffixMatch(best, candidate)
				}
			}

			for i := range n.affixedParams {
				pattern := n.affixedParams[i].pattern
				if !matchAffixedParamPattern(pattern, label) {
					continue
				}
				if candidate, ok := n.affixedParams[i].child.matchSuffixHost(host, next, consumed+1); ok {
					best = betterSuffixMatch(best, candidate)
				}
			}

			if n.plainParam != nil {
				if len(n.affixedParams) == 0 && len(n.catchAll) == 0 {
					n, end, consumed = n.plainParam.child, next, consumed+1
					continue
				}
				if candidate, ok := n.plainParam.child.matchSuffixHost(host, next, consumed+1); ok {
					best = betterSuffixMatch(best, candidate)
				}
			}

			if len(n.catchAll) != 0 {
				remaining := host[:end]
				if validHostnameLabels(remaining) {
					for i := range n.catchAll {
						if matchCatchAllPattern(n.catchAll[i].pattern, remaining) {
							candidate := suffixRouteMatch[T]{
								entry:     n.catchAll[i].route,
								prefixEnd: -1,
								consumed:  consumed + countHostnameLabels(remaining),
							}
							best = betterSuffixMatch(best, candidate)
						}
					}
				}
			}
		}

		return best, best.entry != nil
	}
}

func (n *node[T]) matchStaticSuffix(host string) (suffixRouteMatch[T], bool) {
	if n.maxExactStaticHostLen == 0 {
		return suffixRouteMatch[T]{}, false
	}
	if l := len(host); l <= n.maxExactStaticHostLen && (l >= 64 || n.exactStaticLenMask&(uint64(1)<<l) != 0) {
		if entry, ok := n.matchExactStatic(host); ok {
			return suffixRouteMatch[T]{
				entry:     entry,
				prefixEnd: -1,
			}, true
		}
	}
	start := len(host) - n.maxExactStaticHostLen - 1
	if start < 0 {
		start = 0
	}
	for i := start; i < len(host)-1; i++ {
		if host[i] != '.' {
			continue
		}
		l := len(host) - (i + 1)
		if l < 64 && n.exactStaticLenMask&(uint64(1)<<l) == 0 {
			continue
		}
		if entry, ok := n.matchExactStatic(host[i+1:]); ok {
			return suffixRouteMatch[T]{
				entry:     entry,
				prefixEnd: i,
			}, true
		}
	}
	return suffixRouteMatch[T]{}, false
}

func betterSuffixMatch[T any](best, candidate suffixRouteMatch[T]) suffixRouteMatch[T] {
	if best.entry == nil || candidate.consumed > best.consumed {
		return candidate
	}
	if candidate.consumed == best.consumed {
		return betterEqualSuffixMatch(best, candidate)
	}
	return best
}

// Keep the uncommon specificity tie-break out of betterSuffixMatch's hot path.
//
//go:noinline
func betterEqualSuffixMatch[T any](best, candidate suffixRouteMatch[T]) suffixRouteMatch[T] {
	if moreSpecificRoute(candidate.entry, best.entry) {
		return candidate
	}
	return best
}

func collectParams[T any](entry *routeEntry[T], host string, start int, params *Params) {
	captures := entry.captures
	if len(captures) == 0 {
		return
	}

	if total := params.Len() + len(captures); total > inlineParamCapacity {
		params.Grow(total)
	}

	if len(captures) == 1 {
		capture := captures[0]
		labelIndex := int(capture.index)
		pattern := entry.labels[labelIndex]
		valueStart := start + int(capture.prefix) + len(pattern.prefix)
		valueEnd := len(host) - entry.singleCaptureSuffix - len(pattern.suffix)
		params.Append(capture.name, host[valueStart:valueEnd])
		return
	}

	labelStart := start
	labelIndex := 0
	for _, capture := range captures {
		captureLabel := int(capture.index)
		pattern := entry.labels[captureLabel]
		if pattern.catchAll {
			catchEnd := indexBeforeRightLabels(host, len(entry.labels)-1)
			if catchEnd < start {
				return
			}
			params.Append(capture.name, host[start+len(pattern.prefix):catchEnd])
			labelStart = catchEnd + 1
			labelIndex = captureLabel + 1
			continue
		}

		for labelIndex < captureLabel {
			_, next, ok := nextHostLabel(host, labelStart)
			if !ok || next < 0 {
				return
			}
			labelStart = next
			labelIndex++
		}

		label, next, ok := nextHostLabel(host, labelStart)
		if !ok {
			return
		}
		params.Append(capture.name, label[len(pattern.prefix):len(label)-len(pattern.suffix)])
		labelStart = next
		labelIndex = captureLabel + 1
	}
}

func moreSpecificRoute[T any](a, b *routeEntry[T]) bool {
	for ai, bi := len(a.labels)-1, len(b.labels)-1; ai >= 0 && bi >= 0; ai, bi = ai-1, bi-1 {
		ap := a.labels[ai]
		bp := b.labels[bi]
		if ap.literal != bp.literal {
			return ap.literal
		}
		if ap.catchAll != bp.catchAll {
			return bp.catchAll
		}
		if ap.literal || ap.catchAll {
			continue
		}
		aStatic := len(ap.prefix) + len(ap.suffix)
		bStatic := len(bp.prefix) + len(bp.suffix)
		if aStatic != bStatic {
			return aStatic > bStatic
		}
		if len(ap.prefix) != len(bp.prefix) {
			return len(ap.prefix) > len(bp.prefix)
		}
	}
	return len(a.labels) > len(b.labels)
}
