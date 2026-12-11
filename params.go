package match

import "iter"

// Param is one captured route parameter.
type Param struct {
	// Key is the parameter name from the matched route.
	Key string

	// Val is the substring captured from the matched path.
	Val string
}

const (
	// inlineParamCapacity is the number of captures stored directly inside
	// Params before it switches to heap-backed storage.
	inlineParamCapacity = 4
)

// Params stores captured route parameters in route order.
//
// Params is an opaque value type. Use Len and At to inspect captures without
// allocation, Get or TryGet to look up a named capture, and AppendTo or All
// when a []Param snapshot is needed. Use Truncate and SetVal to edit captures
// in place. Up to four captures are stored inline.
type Params struct {
	len    int
	inline [inlineParamCapacity]Param
	heap   []Param
}

// NewParams returns an empty Params value with room for capacity parameters.
//
// It is most useful with Router.MatchInto and Router.MatchAppend when callers
// want to reuse storage across matches. Capacity values of four or less use
// the inline storage built into Params.
func NewParams(capacity int) Params {
	if capacity <= inlineParamCapacity {
		return Params{}
	}
	return Params{heap: make([]Param, 0, capacity)}
}

// ParamsOf returns a Params value containing params in the same order.
func ParamsOf(params ...Param) Params {
	p := NewParams(len(params))
	for i := range params {
		p.Append(params[i].Key, params[i].Val)
	}
	return p
}

// Reset clears p while preserving reusable heap storage.
func (p *Params) Reset() {
	p.len = 0
	if p.heap != nil {
		p.heap = p.heap[:0]
	}
}

// Grow ensures p has enough reusable storage for capacity parameters.
//
// Capacity values of four or less use the inline storage built into Params.
func (p *Params) Grow(capacity int) {
	if capacity <= len(p.inline) || cap(p.heap) >= capacity {
		return
	}

	heap := make([]Param, p.len, capacity)
	if p.heap != nil {
		copy(heap, p.heap[:p.len])
	} else {
		copy(heap, p.inline[:p.len])
	}
	p.heap = heap
}

// Append appends a captured parameter to p.
func (p *Params) Append(key, val string) {
	if p.heap != nil {
		p.heap = append(p.heap, Param{Key: key, Val: val})
		p.len++
		return
	}

	if p.len < len(p.inline) {
		p.inline[p.len] = Param{Key: key, Val: val}
		p.len++
		return
	}

	heap := make([]Param, p.len, p.len*2)
	copy(heap, p.inline[:p.len])
	heap = append(heap, Param{Key: key, Val: val})
	p.heap = heap
	p.len++
}

// Truncate discards all parameters after the first n.
//
// It panics if n is outside the range [0, Len()].
func (p *Params) Truncate(n int) {
	if n < 0 || n > p.len {
		panic("match: parameter length out of range")
	}
	p.truncateFast(n)
}

func (p *Params) truncateFast(n int) {
	p.len = n
	if p.heap != nil {
		p.heap = p.heap[:n]
	}
}

func (p *Params) appendVal(val string) {
	if p.heap == nil && p.len < len(p.inline) {
		p.inline[p.len].Val = val
		p.len++
		return
	}
	p.appendValSlow(val)
}

//go:noinline
func (p *Params) appendValSlow(val string) {
	if p.heap != nil {
		p.heap = append(p.heap, Param{Val: val})
		p.len++
		return
	}
	heap := make([]Param, p.len, p.len*2)
	copy(heap, p.inline[:p.len])
	heap = append(heap, Param{Val: val})
	p.heap = heap
	p.len++
}

// SetVal replaces the value of the parameter at index i.
//
// It panics if i is outside the range [0, Len()).
func (p *Params) SetVal(i int, val string) {
	if i < 0 || i >= p.len {
		panic("match: parameter index out of range")
	}
	if p.heap != nil {
		p.heap[i].Val = val
		return
	}
	p.inline[i].Val = val
}

func (p *Params) setKey(i int, key string) {
	if p.heap != nil {
		p.heap[i].Key = key
		return
	}
	p.inline[i].Key = key
}

// Merge returns a Params value containing a followed by b.
//
// Parameter keys are not deduplicated; when the same key appears in both
// inputs, the returned Params contains both captures in order.
func Merge(a, b Params) Params {
	if b.len == 0 {
		return a
	}
	if a.len == 0 {
		return b
	}

	total := a.len + b.len
	if a.heap != nil {
		if cap(a.heap) < total {
			heap := make([]Param, total)
			copy(heap, a.heap[:a.len])
			a.heap = heap
		} else {
			a.heap = a.heap[:total]
		}
		copyParams(a.heap[a.len:total], b)
		a.len = total
		return a
	}

	if total <= len(a.inline) {
		copyParams(a.inline[a.len:total], b)
		a.len = total
		return a
	}

	heap := make([]Param, total)
	copy(heap, a.inline[:a.len])
	copyParams(heap[a.len:], b)
	a.heap = heap
	a.len = total
	return a
}

func copyParams(dst []Param, src Params) {
	if src.heap != nil {
		copy(dst, src.heap[:src.len])
		return
	}
	copy(dst, src.inline[:src.len])
}

// Len returns the number of captured parameters.
func (p Params) Len() int {
	return p.len
}

// At returns the parameter at index i.
//
// It panics if i is outside the range [0, Len()).
func (p Params) At(i int) Param {
	if i < 0 || i >= p.len {
		panic("match: parameter index out of range")
	}
	return p.at(i)
}

func (p Params) at(i int) Param {
	if p.heap != nil {
		return p.heap[i]
	}
	return p.inline[i]
}

// AppendTo appends the captured parameters to dst and returns the extended slice.
func (p Params) AppendTo(dst []Param) []Param {
	if p.heap != nil {
		return append(dst, p.heap[:p.len]...)
	}
	return append(dst, p.inline[:p.len]...)
}

// All returns a new slice containing the captured parameters.
func (p Params) All() []Param {
	return p.AppendTo(make([]Param, 0, p.len))
}

// Seq returns an iterator over captured parameter keys and values in route order.
func (p Params) Seq() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for i := 0; i < p.len; i++ {
			param := p.at(i)
			if !yield(param.Key, param.Val) {
				return
			}
		}
	}
}

// Get returns the value for key, or an empty string when key was not captured.
func (p Params) Get(key string) string {
	val, _ := p.TryGet(key)
	return val
}

// TryGet returns the value for key and whether key was captured.
func (p Params) TryGet(key string) (string, bool) {
	for i := 0; i < p.len; i++ {
		param := p.at(i)
		if param.Key == key {
			return param.Val, true
		}
	}
	return "", false
}
