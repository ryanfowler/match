package match

import "strings"

const radixEdgeTableThreshold = 5

type simpleRadixNode[T any] struct {
	value    *routeEntry[T]
	static   []simpleRadixEdge[T]
	indices  string // First bytes of static edges when len == len(static); otherwise [0]=minByte and [1+b-minByte]=edgeIndex+1.
	param    *simpleRadixNode[T]
	catchAll *routeEntry[T]
}

type simpleRadixEdge[T any] struct {
	label string
	child *simpleRadixNode[T]
}

func (n *simpleRadixNode[T]) clone(entries map[*routeEntry[T]]*routeEntry[T]) simpleRadixNode[T] {
	var cloned simpleRadixNode[T]
	cloned.indices = n.indices
	if n.value != nil {
		cloned.value = entries[n.value]
	}
	if len(n.static) != 0 {
		cloned.static = make([]simpleRadixEdge[T], len(n.static))
		for i := range n.static {
			child := n.static[i].child.clone(entries)
			cloned.static[i] = simpleRadixEdge[T]{
				label: n.static[i].label,
				child: &child,
			}
		}
	}
	if n.param != nil {
		child := n.param.clone(entries)
		cloned.param = &child
	}
	if n.catchAll != nil {
		cloned.catchAll = entries[n.catchAll]
	}
	return cloned
}

func (n *simpleRadixNode[T]) insert(entry *routeEntry[T]) {
	current := n
	var static strings.Builder

	flushStatic := func() {
		if static.Len() == 0 {
			return
		}
		current = current.insertStatic(static.String())
		static.Reset()
	}

	for i, pattern := range entry.patterns {
		if i > 0 {
			static.WriteByte('/')
		}

		switch {
		case pattern.literal:
			static.WriteString(pattern.raw)
		case pattern.param:
			flushStatic()
			if current.param == nil {
				current.param = &simpleRadixNode[T]{}
			}
			current = current.param
		case pattern.catchAll:
			flushStatic()
			current.catchAll = entry
			return
		}
	}

	flushStatic()
	current.value = entry
}

func (n *simpleRadixNode[T]) insertStatic(path string) *simpleRadixNode[T] {
	current := n
	for path != "" {
		next, rest := current.insertStaticEdge(path)
		current = next
		path = rest
	}
	return current
}

func (n *simpleRadixNode[T]) insertStaticEdge(path string) (*simpleRadixNode[T], string) {
	for i := range n.static {
		edge := &n.static[i]
		common := commonPrefixLen(path, edge.label)
		if common == 0 {
			continue
		}

		if common == len(edge.label) {
			return edge.child, path[common:]
		}

		split := &simpleRadixNode[T]{}
		oldLabel := edge.label
		oldChild := edge.child
		edge.label = oldLabel[:common]
		edge.child = split
		split.addStaticEdge(oldLabel[common:], oldChild)

		if common == len(path) {
			return split, ""
		}
		child := &simpleRadixNode[T]{}
		split.addStaticEdge(path[common:], child)
		return child, ""
	}

	child := &simpleRadixNode[T]{}
	n.addStaticEdge(path, child)
	return child, ""
}

func (n *simpleRadixNode[T]) addStaticEdge(label string, child *simpleRadixNode[T]) {
	n.static = append(n.static, simpleRadixEdge[T]{label: label, child: child})
	k := len(n.static)
	if k < radixEdgeTableThreshold {
		n.indices += label[:1]
		return
	}
	if k > 255 {
		var buf [256]byte
		for i := range n.static {
			buf[i] = n.static[i].label[0]
		}
		n.indices = string(buf[:k])
		return
	}
	minB := n.static[0].label[0]
	maxB := minB
	for i := 1; i < k; i++ {
		c := n.static[i].label[0]
		if c < minB {
			minB = c
		}
		if c > maxB {
			maxB = c
		}
	}
	var buf [257]byte
	buf[0] = minB
	span := int(maxB) - int(minB) + 1
	for i := range n.static {
		buf[1+int(n.static[i].label[0]-minB)] = byte(i + 1)
	}
	n.indices = string(buf[:1+span])
}

func (n *simpleRadixNode[T]) match(path string, index int, params *Params) (*routeEntry[T], bool) {
	startLen := params.len
	for {
		if index == len(path) {
			if n.value != nil {
				return n.value, true
			}
			if params.len != startLen {
				params.truncateFast(startLen)
			}
			return nil, false
		}

		var child *simpleRadixNode[T]
		next := index
		if numStatic := len(n.static); numStatic == 1 {
			edge := &n.static[0]
			if path[index] == edge.label[0] {
				if len(edge.label) == 1 {
					child, next = edge.child, index+1
				} else if end := index + len(edge.label); end <= len(path) && path[index+1:end] == edge.label[1:] {
					child, next = edge.child, end
				}
			}
		} else if numStatic > 1 {
			b := path[index]
			edgeIndex := -1
			if len(n.indices) > numStatic {
				if off := int(b) - int(n.indices[0]); uint(off) < uint(len(n.indices)-1) {
					if idx := n.indices[off+1]; idx != 0 {
						edgeIndex = int(idx) - 1
					}
				}
			} else if len(n.indices) <= 4 {
				for i := 0; i < len(n.indices); i++ {
					if n.indices[i] == b {
						edgeIndex = i
						break
					}
				}
			} else {
				edgeIndex = strings.IndexByte(n.indices, b)
			}
			if edgeIndex >= 0 {
				edge := &n.static[edgeIndex]
				if len(edge.label) == 1 {
					child, next = edge.child, index+1
				} else if end := index + len(edge.label); end <= len(path) && path[index+1:end] == edge.label[1:] {
					child, next = edge.child, end
				}
			}
		}
		if child != nil {
			// Only branching nodes need a stack frame for backtracking.
			if n.param == nil && n.catchAll == nil {
				n, index = child, next
				continue
			}
			if entry, ok := child.match(path, next, params); ok {
				return entry, true
			}
		}

		if n.param != nil {
			end := scanSlash(path, index)
			if end < 0 {
				end = nextParamEndSlow(path, index+16)
			}
			if end > index {
				paramLen := params.len
				if params.heap == nil && paramLen < inlineParamCapacity {
					params.inline[paramLen].Val = path[index:end]
					params.len = paramLen + 1
				} else {
					params.appendValSlow(path[index:end])
				}
				if n.catchAll == nil {
					n, index = n.param, end
					continue
				}
				if entry, ok := n.param.match(path, end, params); ok {
					return entry, true
				}
				if params.len != paramLen {
					params.truncateFast(paramLen)
				}
			}
		}

		if n.catchAll != nil {
			if params.heap == nil && params.len < inlineParamCapacity {
				params.inline[params.len].Val = path[index:]
				params.len++
			} else {
				params.appendValSlow(path[index:])
			}
			return n.catchAll, true
		}

		if params.len != startLen {
			params.truncateFast(startLen)
		}
		return nil, false
	}
}

// scanSlash returns the index of the next '/' in path[index:] within 16 bytes,
// len(path) if the end of path is reached within 16 bytes, or -1 if 16 bytes
// were scanned without finding '/'.
func scanSlash(path string, index int) int {
	end := index + 16
	if end > len(path) {
		end = len(path)
	}
	for i := index; i < end; i++ {
		if path[i] == '/' {
			return i
		}
	}
	if end == len(path) {
		return len(path)
	}
	return -1
}

//go:noinline
func nextParamEndSlow(path string, start int) int {
	if slash := strings.IndexByte(path[start:], '/'); slash >= 0 {
		return start + slash
	}
	return len(path)
}

func commonPrefixLen(a, b string) int {
	max := len(a)
	if len(b) < max {
		max = len(b)
	}
	for i := 0; i < max; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return max
}

// applySimpleParamNames names the captures that a simple radix match appended
// to params. The radix tree appends one unnamed value per capture, so the
// captures of entry are the last len(entry.captures) parameters.
func applySimpleParamNames[T any](entry *routeEntry[T], params *Params) {
	captures := entry.captures
	base := params.len - len(captures)
	if params.heap == nil {
		for i, capture := range captures {
			params.inline[base+i].Key = capture.name
		}
		return
	}
	for i, capture := range captures {
		params.heap[base+i].Key = capture.name
	}
}

func simpleRoute[T any](entry *routeEntry[T]) bool {
	for i, pattern := range entry.patterns {
		if pattern.param && (pattern.prefix != "" || pattern.suffix != "") {
			return false
		}
		if pattern.catchAll {
			return pattern.prefix == "" && i == len(entry.patterns)-1
		}
	}
	return true
}
