package dns

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestMatchCore(t *testing.T) {
	var router Router[string]
	for _, pattern := range []string{
		"example.com",
		"www.example.com",
		"{tenant}.example.com",
		"api-{region}.example.com",
		"{{literal}}.example.com",
	} {
		if err := router.TryInsert(pattern, pattern); err != nil {
			t.Fatalf("insert %q: %v", pattern, err)
		}
	}

	tests := []matchCase{
		{"EXAMPLE.com.", "example.com", Params{}},
		{"WWW.Example.Com", "www.example.com", Params{}},
		{"admin.example.com", "{tenant}.example.com", ParamsOf(Param{Key: "tenant", Val: "admin"})},
		{"api-US.example.com", "api-{region}.example.com", ParamsOf(Param{Key: "region", Val: "US"})},
		{"{literal}.example.com", "{{literal}}.example.com", Params{}},
	}

	for _, tt := range tests {
		got, params, ok := router.Match(tt.host)
		if !ok {
			t.Fatalf("match %q: not found", tt.host)
		}
		if got != tt.pattern {
			t.Fatalf("match %q pattern = %q, want %q", tt.host, got, tt.pattern)
		}
		if !paramsEqual(params, tt.params) {
			t.Fatalf("match %q params = %#v, want %#v", tt.host, params.All(), tt.params.All())
		}
	}
}

func TestMatchStaticCaseInsensitiveIndexed(t *testing.T) {
	var router Router[string]
	for i := 0; i < 12; i++ {
		router.Insert(fmt.Sprintf("static-%02d.example.com", i), fmt.Sprintf("static-%02d", i))
	}

	if got, params, ok := router.Match("STATIC-11.EXAMPLE.COM"); !ok || got != "static-11" || params.Len() != 0 {
		t.Fatalf("Match uppercase indexed static = %q, %#v, %v; want static-11, no params, true", got, params.All(), ok)
	}

	params := ParamsOf(Param{Key: "stale", Val: "value"})
	if got, ok := router.MatchInto("STATIC-11.EXAMPLE.COM", &params); !ok || got != "static-11" || params.Len() != 0 {
		t.Fatalf("MatchInto uppercase indexed static = %q, %#v, %v; want static-11, no params, true", got, params.All(), ok)
	}
	if _, _, ok := router.Match("MISSING.EXAMPLE.COM"); ok {
		t.Fatal("uppercase static miss matched unexpectedly")
	}
}

func TestMatchMissesMalformedHostnames(t *testing.T) {
	var router Router[string]
	router.Insert("example.com", "apex")
	router.Insert("{tenant}.example.com", "tenant")

	for _, host := range []string{"", ".", "example..com", ".example.com", strings.Repeat("a", 64) + ".com", hostnameWithLabelLengths(63, 63, 63, 62)} {
		if got, _, ok := router.Match(host); ok {
			t.Fatalf("match %q = %q, want miss", host, got)
		}
	}
}

func TestHostnameLengthBoundaries(t *testing.T) {
	maxHost := hostnameWithLabelLengths(63, 63, 63, 61)
	tooLongHost := hostnameWithLabelLengths(63, 63, 63, 62)

	var router Router[string]
	if err := router.TryInsert(maxHost, "max"); err != nil {
		t.Fatalf("insert max length hostname: %v", err)
	}
	if got, _, ok := router.Match(maxHost + "."); !ok || got != "max" {
		t.Fatalf("match max length hostname = %q, %v; want max true", got, ok)
	}
	if err := router.TryInsert(tooLongHost, "too-long"); !errors.Is(err, ErrInvalidHostname) {
		t.Fatalf("insert too-long hostname error = %v, want %v", err, ErrInvalidHostname)
	}

	maxDynamicSuffix := hostnameWithLabelLengths(63, 63, 63, 59)
	tooLongDynamicSuffix := hostnameWithLabelLengths(63, 63, 63, 60)

	var dynamic Router[string]
	if err := dynamic.TryInsert("{tenant}."+maxDynamicSuffix, "max-dynamic"); err != nil {
		t.Fatalf("insert max dynamic hostname: %v", err)
	}
	if got, params, ok := dynamic.Match("x." + maxDynamicSuffix); !ok || got != "max-dynamic" || !paramsEqual(params, ParamsOf(Param{Key: "tenant", Val: "x"})) {
		t.Fatalf("match max dynamic hostname = %q %#v %v; want max-dynamic tenant=x true", got, params.All(), ok)
	}
	if err := dynamic.TryInsert("{tenant}."+tooLongDynamicSuffix, "too-long"); !errors.Is(err, ErrInvalidHostname) {
		t.Fatalf("insert too-long dynamic hostname error = %v, want %v", err, ErrInvalidHostname)
	}
}

func TestCatchAllMatchesLeadingLabels(t *testing.T) {
	var router Router[string]
	router.Insert("example.com", "apex")
	router.Insert("www.example.com", "www")
	router.Insert("{*subdomain}.example.com", "subdomain")

	tests := []matchCase{
		{"example.com", "apex", Params{}},
		{"www.example.com", "www", Params{}},
		{"api.example.com", "subdomain", ParamsOf(Param{Key: "subdomain", Val: "api"})},
		{"A.B.Example.COM.", "subdomain", ParamsOf(Param{Key: "subdomain", Val: "A.B"})},
	}

	for _, tt := range tests {
		got, params, ok := router.Match(tt.host)
		if !ok {
			t.Fatalf("match %q: not found", tt.host)
		}
		if got != tt.pattern {
			t.Fatalf("match %q pattern = %q, want %q", tt.host, got, tt.pattern)
		}
		if !paramsEqual(params, tt.params) {
			t.Fatalf("match %q params = %#v, want %#v", tt.host, params.All(), tt.params.All())
		}
	}
}

func TestCatchAllMissesMalformedLeadingLabels(t *testing.T) {
	var router Router[string]
	router.Insert("{*subdomain}.example.com", "subdomain")

	for _, host := range []string{
		"api..example.com",
		strings.Repeat("a", 64) + ".example.com",
	} {
		if got, _, ok := router.Match(host); ok {
			t.Fatalf("match %q = %q, want miss", host, got)
		}
	}
}

func TestPrefixedCatchAll(t *testing.T) {
	var router Router[string]
	router.Insert("svc-{*subdomain}.example.com", "svc")

	got, params, ok := router.Match("svc-api.us.example.com")
	if !ok {
		t.Fatal("match prefixed catch-all: not found")
	}
	if got != "svc" {
		t.Fatalf("value = %q, want svc", got)
	}
	if !paramsEqual(params, ParamsOf(Param{Key: "subdomain", Val: "api.us"})) {
		t.Fatalf("params = %#v, want subdomain=api.us", params.All())
	}

	if got, _, ok := router.Match("api.us.example.com"); ok {
		t.Fatalf("match without prefix = %q, want miss", got)
	}

	if got, _, ok := router.Match("svc-.us.example.com"); ok {
		t.Fatalf("match empty first catch-all label = %q, want miss", got)
	}
}

func TestPrefixedCatchAllAllowsRoutesWithEmptyFirstCapture(t *testing.T) {
	var router Router[string]
	router.Insert("svc-{*subdomain}.example.com", "svc")
	if err := router.TryInsert("svc-.{region}.example.com", "region"); err != nil {
		t.Fatalf("insert route outside prefixed catch-all language: %v", err)
	}

	got, params, ok := router.Match("svc-api.us.example.com")
	if !ok {
		t.Fatal("match prefixed catch-all: not found")
	}
	if got != "svc" || !paramsEqual(params, ParamsOf(Param{Key: "subdomain", Val: "api.us"})) {
		t.Fatalf("prefixed catch-all = %q %#v, want svc subdomain=api.us", got, params.All())
	}

	got, params, ok = router.Match("svc-.us.example.com")
	if !ok {
		t.Fatal("match route with empty first catch-all capture: not found")
	}
	if got != "region" || !paramsEqual(params, ParamsOf(Param{Key: "region", Val: "us"})) {
		t.Fatalf("empty first capture route = %q %#v, want region region=us", got, params.All())
	}
}

func TestCatchAllCollectsSuffixParams(t *testing.T) {
	var router Router[string]
	router.Insert("{*subdomain}.{zone}.com", "zone")

	got, params, ok := router.Match("api.us.example.com")
	if !ok {
		t.Fatal("match catch-all with suffix param: not found")
	}
	if got != "zone" {
		t.Fatalf("value = %q, want zone", got)
	}
	if !paramsEqual(params, ParamsOf(Param{Key: "subdomain", Val: "api.us"}, Param{Key: "zone", Val: "example"})) {
		t.Fatalf("params = %#v, want subdomain and zone", params.All())
	}
}

func TestMatchChoosesRightmostLiteralSpecificity(t *testing.T) {
	for _, patterns := range [][]string{
		{"{host}.api.example.com", "foo.{env}.example.com"},
		{"foo.{env}.example.com", "{host}.api.example.com"},
	} {
		var router Router[string]
		for _, pattern := range patterns {
			router.Insert(pattern, pattern)
		}

		got, params, ok := router.Match("foo.api.example.com")
		if !ok {
			t.Fatal("match overlapping deterministic patterns: not found")
		}
		if got != "{host}.api.example.com" {
			t.Fatalf("pattern = %q, want {host}.api.example.com", got)
		}
		if !paramsEqual(params, ParamsOf(Param{Key: "host", Val: "foo"})) {
			t.Fatalf("params = %#v, want host=foo", params.All())
		}
	}
}

func TestInsertErrors(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		err     error
	}{
		{"empty", "", ErrInvalidHostname},
		{"root", ".", ErrInvalidHostname},
		{"empty middle label", "example..com", ErrInvalidHostname},
		{"leading dot", ".example.com", ErrInvalidHostname},
		{"long literal label", strings.Repeat("a", 64) + ".com", ErrInvalidHostname},
		{"long hostname", hostnameWithLabelLengths(63, 63, 63, 62), ErrInvalidHostname},
		{"long dynamic minimum hostname", "{tenant}." + hostnameWithLabelLengths(63, 63, 63, 60), ErrInvalidHostname},
		{"unnamed param", "{}.example.com", ErrInvalidParam},
		{"unnamed catchall", "{*}.example.com", ErrInvalidParam},
		{"double params", "{foo}{bar}.example.com", ErrInvalidParamLabel},
		{"catchall not leftmost", "api.{*sub}.example.com", ErrInvalidCatchAll},
		{"catchall suffix", "svc-{*sub}x.example.com", ErrInvalidCatchAll},
		{"unmatched open", "{tenant.example.com", ErrInvalidParam},
		{"unmatched close", "tenant}.example.com", ErrInvalidParam},
		{"dot in param", "{tenant.name}.example.com", ErrInvalidParam},
		{"star in param name", "{tenant*name}.example.com", ErrInvalidParam},
		{"unescaped open brace in param", "{a{b}.example.com", ErrInvalidParam},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var router Router[string]
			err := router.TryInsert(tt.pattern, tt.pattern)
			if !errors.Is(err, tt.err) {
				t.Fatalf("insert error = %v, want %v", err, tt.err)
			}
		})
	}
}

func TestConflicts(t *testing.T) {
	tests := []struct {
		first  string
		second string
	}{
		{"Example.COM.", "example.com"},
		{"{tenant}.example.com", "{name}.example.com"},
		{"api-{region}.example.com", "{service}-prod.example.com"},
		{"{*subdomain}.example.com", "{tenant}.example.com"},
		{"{*subdomain}.example.com", "{*subdomain}.api.example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.first+" then "+tt.second, func(t *testing.T) {
			var router Router[string]
			if err := router.TryInsert(tt.first, tt.first); err != nil {
				t.Fatalf("insert %q: %v", tt.first, err)
			}
			var conflict *ConflictError
			if err := router.TryInsert(tt.second, tt.second); !errors.As(err, &conflict) {
				t.Fatalf("insert %q error = %v, want conflict", tt.second, err)
			}
			if conflict.With != trimRootDot(tt.first) {
				t.Fatalf("conflict with = %q, want %q", conflict.With, trimRootDot(tt.first))
			}
			if conflict.Pattern != trimRootDot(tt.second) {
				t.Fatalf("conflict pattern = %q, want %q", conflict.Pattern, trimRootDot(tt.second))
			}
		})
	}
}

func TestAllowsDisjointDynamicPatterns(t *testing.T) {
	tests := []struct {
		name    string
		first   string
		second  string
		matches []matchCase
	}{
		{
			name:   "affixed params with disjoint prefixes",
			first:  "api-{region}.example.com",
			second: "web-{region}.example.com",
			matches: []matchCase{
				{"api-us.example.com", "api-{region}.example.com", ParamsOf(Param{Key: "region", Val: "us"})},
				{"web-eu.example.com", "web-{region}.example.com", ParamsOf(Param{Key: "region", Val: "eu"})},
			},
		},
		{
			name:   "catchalls with disjoint prefixes",
			first:  "api-{*subdomain}.example.com",
			second: "web-{*subdomain}.example.com",
			matches: []matchCase{
				{"api-us.foo.example.com", "api-{*subdomain}.example.com", ParamsOf(Param{Key: "subdomain", Val: "us.foo"})},
				{"web-eu.foo.example.com", "web-{*subdomain}.example.com", ParamsOf(Param{Key: "subdomain", Val: "eu.foo"})},
			},
		},
		{
			name:   "static under catchall",
			first:  "{*subdomain}.example.com",
			second: "www.example.com",
			matches: []matchCase{
				{"www.example.com", "www.example.com", Params{}},
				{"api.example.com", "{*subdomain}.example.com", ParamsOf(Param{Key: "subdomain", Val: "api"})},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var router Router[string]
			if err := router.TryInsert(tt.first, tt.first); err != nil {
				t.Fatalf("insert %q: %v", tt.first, err)
			}
			if err := router.TryInsert(tt.second, tt.second); err != nil {
				t.Fatalf("insert %q: %v", tt.second, err)
			}
			for _, m := range tt.matches {
				got, params, ok := router.Match(m.host)
				if !ok {
					t.Fatalf("match %q: not found", m.host)
				}
				if got != m.pattern {
					t.Fatalf("match %q pattern = %q, want %q", m.host, got, m.pattern)
				}
				if !paramsEqual(params, m.params) {
					t.Fatalf("match %q params = %#v, want %#v", m.host, params.All(), m.params.All())
				}
			}
		})
	}
}

func TestMatchSuffixChoosesLongestSuffix(t *testing.T) {
	var router Router[string]
	router.Insert("example.com", "zone")
	router.Insert("{tenant}.example.com", "tenant")
	router.Insert("v1.example.com", "v1")

	tests := []struct {
		host   string
		value  string
		prefix string
		params Params
	}{
		{"api.example.com", "tenant", "", ParamsOf(Param{Key: "tenant", Val: "api"})},
		{"foo.api.example.com", "tenant", "foo", ParamsOf(Param{Key: "tenant", Val: "api"})},
		{"foo.v1.example.com", "v1", "foo", Params{}},
		{"Foo.V1.Example.Com.", "v1", "Foo", Params{}},
		{"foo.bar.example.com", "tenant", "foo", ParamsOf(Param{Key: "tenant", Val: "bar"})},
	}

	for _, tt := range tests {
		got, ok := router.MatchSuffix(tt.host)
		if !ok {
			t.Fatalf("MatchSuffix(%q): not found", tt.host)
		}
		if got.Value != tt.value || got.Prefix != tt.prefix {
			t.Fatalf("MatchSuffix(%q) = value %q prefix %q, want %q %q", tt.host, got.Value, got.Prefix, tt.value, tt.prefix)
		}
		if !paramsEqual(got.Params, tt.params) {
			t.Fatalf("MatchSuffix(%q) params = %#v, want %#v", tt.host, got.Params.All(), tt.params.All())
		}
	}
}

func TestMatchSuffixStaticOnly(t *testing.T) {
	var router Router[string]
	router.Insert("com", "tld")
	router.Insert("example.com", "zone")
	router.Insert("v1.example.com", "v1")

	got, ok := router.MatchSuffix("api.V1.Example.COM.")
	if !ok {
		t.Fatal("MatchSuffix static-only: not found")
	}
	if got.Value != "v1" || got.Prefix != "api" {
		t.Fatalf("MatchSuffix static-only = value %q prefix %q, want v1 api", got.Value, got.Prefix)
	}

	if got, ok := router.MatchSuffix("bad..v1.example.com"); ok {
		t.Fatalf("MatchSuffix malformed hostname = value %q prefix %q, want miss", got.Value, got.Prefix)
	}
}

func TestMatchSuffixCatchAllConsumesPrefix(t *testing.T) {
	var router Router[string]
	router.Insert("example.com", "zone")
	router.Insert("{*subdomain}.example.com", "subdomain")

	got, ok := router.MatchSuffix("api.us.example.com")
	if !ok {
		t.Fatal("MatchSuffix catch-all: not found")
	}
	if got.Value != "subdomain" || got.Prefix != "" {
		t.Fatalf("MatchSuffix = value %q prefix %q, want subdomain empty", got.Value, got.Prefix)
	}
	if !paramsEqual(got.Params, ParamsOf(Param{Key: "subdomain", Val: "api.us"})) {
		t.Fatalf("params = %#v, want subdomain=api.us", got.Params.All())
	}
}

func TestMatchSuffixMiss(t *testing.T) {
	var router Router[string]
	router.Insert("example.com", "zone")

	for _, host := range []string{"other.test", "example..com"} {
		if got, ok := router.MatchSuffix(host); ok {
			t.Fatalf("MatchSuffix(%q) = value %q prefix %q, want miss", host, got.Value, got.Prefix)
		}
	}
}

func TestRouterCloneCopiesState(t *testing.T) {
	var router Router[string]
	router.Insert("example.com", "zone")
	router.Insert("{tenant}.example.com", "tenant")
	router.Insert("api-{region}.example.com", "region")
	for i := 0; i < 12; i++ {
		router.Insert(fmt.Sprintf("static-%02d.test", i), fmt.Sprintf("static-%02d", i))
	}

	clone := router.Clone()
	clone.Insert("clone-only.test", "clone")
	router.Insert("original-only.test", "original")

	got, params, ok := clone.Match("api.example.com")
	if !ok {
		t.Fatal("clone match tenant: not found")
	}
	if got != "tenant" || !paramsEqual(params, ParamsOf(Param{Key: "tenant", Val: "api"})) {
		t.Fatalf("clone tenant = %q %#v", got, params.All())
	}

	if got, _, ok := clone.Match("static-11.test"); !ok || got != "static-11" {
		t.Fatalf("clone indexed static = %q, %v; want static-11 true", got, ok)
	}
	if got, _, ok := clone.Match("STATIC-11.TEST"); !ok || got != "static-11" {
		t.Fatalf("clone uppercase indexed static = %q, %v; want static-11 true", got, ok)
	}
	if got, _, ok := clone.Match("clone-only.test"); !ok || got != "clone" {
		t.Fatalf("clone-only = %q, %v; want clone true", got, ok)
	}
	if got, _, ok := router.Match("original-only.test"); !ok || got != "original" {
		t.Fatalf("original-only = %q, %v; want original true", got, ok)
	}
	if got, _, ok := router.Match("clone-only.test"); ok {
		t.Fatalf("original matched clone-only with value %q", got)
	}
	if got, _, ok := clone.Match("original-only.test"); ok {
		t.Fatalf("clone matched original-only with value %q", got)
	}

	var conflict *ConflictError
	if err := clone.TryInsert("{service}-prod.example.com", "conflict"); !errors.As(err, &conflict) {
		t.Fatalf("clone insert ambiguous dynamic route error = %v, want conflict", err)
	}
}

func TestMatchIntoReusesParams(t *testing.T) {
	var router Router[string]
	router.Insert("{a}.{b}.{c}.{d}.{e}.example.com", "many")

	buf := NewParams(5)
	allocs := testing.AllocsPerRun(100, func() {
		got, ok := router.MatchInto("a.b.c.d.e.example.com", &buf)
		if !ok {
			t.Fatal("MatchInto did not match")
		}
		if got != "many" {
			t.Fatalf("value = %q, want many", got)
		}
		if buf.Len() != 5 {
			t.Fatalf("params length = %d, want 5", buf.Len())
		}
	})
	if allocs != 0 {
		t.Fatalf("allocs per MatchInto = %v, want 0", allocs)
	}
}

func TestMatchIntoMissPreservesHeapParams(t *testing.T) {
	var router Router[string]
	router.Insert("{a}.{b}.{c}.{d}.{e}.example.com", "many")

	buf := NewParams(5)
	_, ok := router.MatchInto("missing.example.com", &buf)
	if ok {
		t.Fatal("MatchInto matched unexpected hostname")
	}
	if buf.Len() != 0 {
		t.Fatalf("miss params length = %d, want 0", buf.Len())
	}

	allocs := testing.AllocsPerRun(100, func() {
		_, ok := router.MatchInto("a.b.c.d.e.example.com", &buf)
		if !ok {
			t.Fatal("MatchInto did not match")
		}
		if buf.Len() != 5 {
			t.Fatalf("params length = %d, want 5", buf.Len())
		}
	})
	if allocs != 0 {
		t.Fatalf("allocs per MatchInto after miss = %v, want 0", allocs)
	}
}

func TestMatchAppendKeepsExistingParams(t *testing.T) {
	var static, dynamic Router[string]
	static.Insert("example.com", "static")
	dynamic.Insert("example.com", "static")
	dynamic.Insert("{tenant}.example.com", "tenant")
	dynamic.Insert("{a}.{b}.{c}.{d}.{e}.example.org", "many")

	for _, tc := range []struct {
		router   *Router[string]
		hostname string
		value    string
		want     []Param
	}{
		{&static, "Example.com", "static", nil},
		{&static, "missing.example.com", "", nil},
		{&static, "bad..example.com", "", nil},
		{&dynamic, "example.com.", "static", nil},
		{&dynamic, "acme.example.com", "tenant", []Param{{Key: "tenant", Val: "acme"}}},
		{&dynamic, "1.2.3.4.5.example.org", "many", []Param{{Key: "a", Val: "1"}, {Key: "b", Val: "2"}, {Key: "c", Val: "3"}, {Key: "d", Val: "4"}, {Key: "e", Val: "5"}}},
		{&dynamic, "a.b.example.com", "", nil},
		{&dynamic, "bad..example.com", "", nil},
	} {
		for _, seedCount := range []int{0, 2, 4, 6} {
			var seeded, params Params
			for i := range seedCount {
				seeded.Append("seed", strconv.Itoa(i))
				params.Append("seed", strconv.Itoa(i))
			}
			want := Merge(seeded, ParamsOf(tc.want...))
			got, ok := tc.router.MatchAppend(tc.hostname, &params)
			if got != tc.value || ok != (tc.value != "") || !paramsEqual(params, want) {
				t.Fatalf("MatchAppend(%q) with %d seeded = %q, %#v, %v; want %q, %#v", tc.hostname, seedCount, got, params.All(), ok, tc.value, want.All())
			}
		}
	}
}

func TestMatchSuffixIntoReusesParams(t *testing.T) {
	var router Router[string]
	router.Insert("{tenant}.example.com", "tenant")

	buf := NewParams(1)
	allocs := testing.AllocsPerRun(100, func() {
		got, ok := router.MatchSuffixInto("api.tenant.example.com", &buf)
		if !ok {
			t.Fatal("MatchSuffixInto did not match")
		}
		if got.Value != "tenant" || got.Prefix != "api" {
			t.Fatalf("MatchSuffixInto = value %q prefix %q, want tenant api", got.Value, got.Prefix)
		}
		if !paramsEqual(got.Params, ParamsOf(Param{Key: "tenant", Val: "tenant"})) {
			t.Fatalf("params = %#v, want tenant=tenant", got.Params.All())
		}
		if !paramsEqual(buf, ParamsOf(Param{Key: "tenant", Val: "tenant"})) {
			t.Fatalf("buffer params = %#v, want tenant=tenant", buf.All())
		}
	})
	if allocs != 0 {
		t.Fatalf("allocs per MatchSuffixInto = %v, want 0", allocs)
	}
}

type matchCase struct {
	host    string
	pattern string
	params  Params
}

func paramsEqual(a, b Params) bool {
	if a.Len() != b.Len() {
		return false
	}
	for i := 0; i < a.Len(); i++ {
		if a.At(i) != b.At(i) {
			return false
		}
	}
	return true
}

func hostnameWithLabelLengths(lengths ...int) string {
	var b strings.Builder
	for i, length := range lengths {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strings.Repeat("a", length))
	}
	return b.String()
}

func TestStaticSuffixBoundaries(t *testing.T) {
	host63 := strings.Repeat("a", 59) + ".com"                                 // len 63
	host64 := strings.Repeat("b", 60) + ".com"                                 // len 64
	host80 := strings.Repeat("c", 40) + "." + strings.Repeat("d", 35) + ".com" // len 80

	var router Router[string]
	for _, p := range []string{"com", "example.com", "v1.example.com", host63, host64, host80} {
		router.Insert(p, p)
	}
	cloned := router.Clone()

	overlongPrefix := strings.Repeat("x", 64) + ".v1.example.com"
	for _, tc := range []struct {
		host       string
		wantVal    string
		wantPrefix string
		wantOK     bool
	}{
		{"v1.example.com", "v1.example.com", "", true},
		{"V1.EXAMPLE.COM.", "v1.example.com", "", true},
		{"api.v1.example.com", "v1.example.com", "api", true},
		{"API.V1.EXAMPLE.COM", "v1.example.com", "API", true},
		{"sub." + host63, host63, "sub", true},
		{"sub." + host64, host64, "sub", true},
		{"SUB." + strings.ToUpper(host64), host64, "SUB", true},
		{"sub." + host80, host80, "sub", true},
		{host80, host80, "", true},
		{".example.com", "", "", false},
		{"a..example.com", "", "", false},
		{overlongPrefix, "", "", false},
		{"missing.org", "", "", false},
		{"", "", "", false},
	} {
		for _, r := range []*Router[string]{&router, &cloned} {
			got, ok := r.MatchSuffix(tc.host)
			if ok != tc.wantOK || got.Value != tc.wantVal || got.Prefix != tc.wantPrefix {
				t.Fatalf("MatchSuffix(%q) = (%q, %q, %v); want (%q, %q, %v)", tc.host, got.Value, got.Prefix, ok, tc.wantVal, tc.wantPrefix, tc.wantOK)
			}
			var params Params
			got, ok = r.MatchSuffixInto(tc.host, &params)
			if ok != tc.wantOK || got.Value != tc.wantVal || got.Prefix != tc.wantPrefix {
				t.Fatalf("MatchSuffixInto(%q) = (%q, %q, %v); want (%q, %q, %v)", tc.host, got.Value, got.Prefix, ok, tc.wantVal, tc.wantPrefix, tc.wantOK)
			}
		}
	}
}
