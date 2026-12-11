package match

import (
	"strconv"
	"testing"
)

// The segment trie independently matches the same simple routes, making it a
// reference for radix splits, backtracking, capture order, and cloned indexes.
func FuzzRadixMatch(f *testing.F) {
	routes := []string{"", "/", "/users/new", "/users/{id}/posts/{post}", "/users/{name}/settings", "/assets/{*path}", "/many/{a}/{b}/{c}/{d}/{e}"}
	for i := 0; i < 32; i++ {
		routes = append(routes, "/route-"+strconv.Itoa(i)+"/{id}")
	}
	var routers [3]Router[string]
	for _, route := range routes {
		routers[0].Insert(route, route)
	}
	for i := len(routes) - 1; i >= 0; i-- {
		// Reverse insertion order also exercises splits at existing edges.
		routers[1].Insert(routes[i], routes[i])
	}
	routers[2] = routers[1].Clone()
	for _, path := range []string{"", "/", "/users/new", "/users/new/posts/42", "/users/new/settings", "/users/new/posts/42/missing", "/assets/a/b", "/assets/", "/many/a/b/c/d/e", "/many/a/b/c/d/e/missing", "/many/a/b/c//e"} {
		f.Add(path)
	}
	for i := 0; i < 32; i++ {
		f.Add("/route-" + strconv.Itoa(i) + "/value")
	}
	f.Fuzz(func(t *testing.T, path string) {
		for i := range routers {
			router := &routers[i]
			entry, wantOK := router.root.root.matchPath(path, 0)
			var want string
			var wantParams Params
			if wantOK {
				want = entry.value
				collectParams(entry, path, &wantParams)
			}
			got, params, ok := router.Match(path)
			if got != want || ok != wantOK || !paramsEqual(params, wantParams) {
				t.Fatalf("Match(%q) = %q %v %v; want %q %v %v", path, got, params.All(), ok, want, wantParams.All(), wantOK)
			}
			for _, capacity := range []int{0, 8} {
				params = NewParams(capacity)
				params.Append("stale", "value")
				got, ok = router.MatchInto(path, &params)
				if got != want || ok != wantOK || !paramsEqual(params, wantParams) {
					t.Fatalf("MatchInto(%q, capacity=%d) = %q %v %v; want %q %v %v", path, capacity, got, params.All(), ok, want, wantParams.All(), wantOK)
				}
			}
		}
	})
}

func TestSimpleRadixEdgeTable(t *testing.T) {
	// Exercise linear scan (1..4), compact byte lookup table (5..255), and 256-edge fallback.
	for _, count := range []int{1, 4, 5, 16, 255, 256} {
		var root simpleRadixNode[int]
		entries := make(map[*routeEntry[int]]*routeEntry[int], count)
		for i := 0; i < count; i++ {
			// Insert in non-ascending byte order so edge indices differ from byte offsets.
			b := byte((i*131 + 17) % 256)
			if count <= 16 {
				// Leave below-min, interior gap, and above-max bytes while spanning byte 255.
				b = byte(255 - i*2)
			}
			label := string([]byte{b, 'x'})
			if i%3 == 0 {
				label = string([]byte{b})
			}
			entry := &routeEntry[int]{value: i + 1}
			entries[entry] = entry
			root.addStaticEdge(label, &simpleRadixNode[int]{value: entry})
		}

		cloned := root.clone(entries)
		for _, n := range []*simpleRadixNode[int]{&root, &cloned} {
			for i := 0; i < count; i++ {
				edge := n.static[i]
				var p Params
				got, ok := n.match(edge.label, 0, &p)
				if !ok || got.value != i+1 {
					t.Fatalf("count=%d: match(%q) = %v, %v; want %d, true", count, edge.label, got, ok, i+1)
				}
			}
			if count < 256 {
				var p Params
				absent := byte((count*131 + 17) % 256)
				if count <= 16 {
					absent = 0
				}
				if _, ok := n.match(string([]byte{absent}), 0, &p); ok {
					t.Fatalf("count=%d: unexpected match for absent byte %d", count, absent)
				}
			}
			if count <= 16 {
				for _, absent := range []byte{0, 1, 254, 252} {
					var p Params
					if _, ok := n.match(string([]byte{absent}), 0, &p); ok {
						t.Fatalf("count=%d: unexpected match for absent byte %d", count, absent)
					}
				}
			}
		}
	}
}
