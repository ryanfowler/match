package match

type prefixMatch[T any] struct {
	entry     *routeEntry[T]
	restIndex int
	consumed  int
}

func (m prefixMatch[T]) prefix(path string, params Params) PrefixMatch[T] {
	return PrefixMatch[T]{
		Value:  m.entry.value,
		Params: params,
		Rest:   remainingPrefixPath(path, m.restIndex),
	}
}

func (n *segmentNode[T]) matchPrefixPath(path string, index int, ignoreValue bool) (prefixMatch[T], bool) {
	var best prefixMatch[T]
	for {
		if !ignoreValue && n.value != nil {
			best = betterPrefixMatch(best, prefixMatch[T]{
				entry:     n.value,
				restIndex: index,
				consumed:  consumedPrefixPath(path, index),
			})
		}

		if index >= 0 {
			segment, next := nextPathSegment(path, index)
			if child := n.staticChild(segment); child != nil {
				ignoreChildValue := index == 0 && len(path) > 0 && path[0] == '/' && segment == ""
				if n.plainParam == nil && len(n.affixedParams) == 0 && len(n.catchAll) == 0 {
					n, index, ignoreValue = child, next, ignoreChildValue
					continue
				}
				if candidate, ok := child.matchPrefixPath(path, next, ignoreChildValue); ok {
					best = betterPrefixMatch(best, candidate)
				}
			}

			if len(n.affixedParams) == 0 {
				if n.plainParam != nil && segment != "" {
					if len(n.catchAll) == 0 {
						n, index, ignoreValue = n.plainParam.child, next, false
						continue
					}
					if candidate, ok := n.plainParam.child.matchPrefixPath(path, next, false); ok {
						best = betterPrefixMatch(best, candidate)
					}
				}
			} else {
				for i := range n.affixedParams {
					pattern := n.affixedParams[i].pattern
					if !matchAffixedParamPattern(pattern, segment) {
						continue
					}
					if candidate, ok := n.affixedParams[i].child.matchPrefixPath(path, next, false); ok {
						best = betterPrefixMatch(best, candidate)
					}
				}

				if n.plainParam != nil && segment != "" {
					if candidate, ok := n.plainParam.child.matchPrefixPath(path, next, false); ok {
						best = betterPrefixMatch(best, candidate)
					}
				}
			}

			for i := range n.catchAll {
				if matchCatchAllPattern(n.catchAll[i].pattern, path[index:]) {
					candidate := prefixMatch[T]{
						entry:     n.catchAll[i].route,
						restIndex: -1,
						consumed:  len(path) + 1,
					}
					best = betterPrefixMatch(best, candidate)
				}
			}
		}

		return best, best.entry != nil
	}
}

func collectParams[T any](entry *routeEntry[T], path string, params *Params) {
	captures := entry.captures
	if len(captures) == 0 {
		return
	}

	base := params.len
	total := base + len(captures)
	if total > inlineParamCapacity {
		params.Grow(total)
	}

	if len(captures) == 1 {
		capture := captures[0]
		index := entry.firstCaptureOffset
		captureSegment := int(capture.index)
		pattern := entry.patterns[captureSegment]
		var val string
		if pattern.catchAll {
			val = path[index+len(pattern.prefix):]
		} else {
			pathSegment, _ := nextPathSegment(path, index)
			val = pathSegment[len(pattern.prefix) : len(pathSegment)-len(pattern.suffix)]
		}
		if params.heap == nil {
			params.inline[base] = Param{Key: capture.name, Val: val}
			params.len = total
		} else {
			params.heap = params.heap[:total]
			params.heap[base] = Param{Key: capture.name, Val: val}
			params.len = total
		}
		return
	}

	var dst []Param
	if params.heap == nil {
		dst = params.inline[base:total]
	} else {
		dst = params.heap[base:total]
	}

	written := 0
	index := entry.firstCaptureOffset
	segmentIndex := int(captures[0].index)
	for _, capture := range captures {
		captureSegment := int(capture.index)
		for segmentIndex < captureSegment {
			index = skipPathSegment(path, index)
			if index < 0 {
				params.len = base + written
				if params.heap != nil {
					params.heap = params.heap[:params.len]
				}
				return
			}
			segmentIndex++
		}

		pattern := entry.patterns[captureSegment]
		if pattern.catchAll {
			dst[written] = Param{Key: capture.name, Val: path[index+len(pattern.prefix):]}
			written++
			params.len = base + written
			if params.heap != nil {
				params.heap = params.heap[:params.len]
			}
			return
		}

		pathSegment, next := nextPathSegment(path, index)
		dst[written] = Param{Key: capture.name, Val: pathSegment[len(pattern.prefix) : len(pathSegment)-len(pattern.suffix)]}
		written++
		index = next
		if index < 0 {
			params.len = base + written
			if params.heap != nil {
				params.heap = params.heap[:params.len]
			}
			return
		}
		segmentIndex = captureSegment + 1
	}
	params.len = base + written
	if params.heap != nil {
		params.heap = params.heap[:params.len]
	}
}

func betterPrefixMatch[T any](best, candidate prefixMatch[T]) prefixMatch[T] {
	if best.entry == nil || candidate.consumed > best.consumed {
		return candidate
	}
	if candidate.consumed == best.consumed {
		return betterEqualPrefixMatch(best, candidate)
	}
	return best
}

// Keep the uncommon specificity tie-break out of betterPrefixMatch's hot path.
//
//go:noinline
func betterEqualPrefixMatch[T any](best, candidate prefixMatch[T]) prefixMatch[T] {
	if moreSpecificRoute(candidate.entry, best.entry) {
		return candidate
	}
	return best
}

func consumedPrefixPath(path string, index int) int {
	if index < 0 {
		return len(path) + 1
	}
	return index
}

func remainingPrefixPath(path string, index int) string {
	if index < 0 || index > len(path) || index == len(path) {
		return "/"
	}
	if path[index] == '/' {
		if index == 1 && len(path) > 1 && path[0] == '/' {
			return "/" + path[index+1:]
		}
		return path[index:]
	}
	if index == 0 {
		return path
	}
	return path[index-1:]
}

func moreSpecificRoute[T any](a, b *routeEntry[T]) bool {
	for i := 0; i < len(a.patterns) && i < len(b.patterns); i++ {
		ap := a.patterns[i]
		bp := b.patterns[i]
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
	return len(a.patterns) > len(b.patterns)
}
