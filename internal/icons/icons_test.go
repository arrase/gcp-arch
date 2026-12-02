package icons

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestValidateSVGRejections(t *testing.T) {
	badSVGs := []struct {
		name string
		svg  string
	}{
		{name: "empty", svg: "   "},
		{name: "malformed xml", svg: `<svg viewBox="0 0 24 24"><rect></svg>`},
		{name: "xml doctype directive", svg: `<!DOCTYPE svg [<!ENTITY xxe "boom">]><svg viewBox="0 0 24 24"><rect/></svg>`},
		{name: "xml processing instruction", svg: `<?xml-stylesheet type="text/xsl" href="evil.xsl"?><svg viewBox="0 0 24 24"><rect/></svg>`},
		{name: "non svg root", svg: `<div/>`},
		{name: "multiple roots", svg: `<svg viewBox="0 0 24 24"><rect/></svg><svg/>`},
		{name: "trailing text outside root", svg: `<svg viewBox="0 0 24 24"><rect/></svg>trailing`},
		{name: "script element", svg: `<svg viewBox="0 0 24 24"><script>alert(1)</script></svg>`},
		{name: "foreignObject element", svg: `<svg viewBox="0 0 24 24"><foreignObject><div/></foreignObject></svg>`},
		{name: "iframe element", svg: `<svg viewBox="0 0 24 24"><iframe/></svg>`},
		{name: "embed element", svg: `<svg viewBox="0 0 24 24"><embed/></svg>`},
		{name: "object element", svg: `<svg viewBox="0 0 24 24"><object/></svg>`},
		{name: "onclick handler", svg: `<svg viewBox="0 0 24 24"><rect onclick="alert(1)"/></svg>`},
		{name: "onload handler", svg: `<svg viewBox="0 0 24 24" onload="alert(1)"><rect/></svg>`},
		{name: "unsupported xmlns", svg: `<svg xmlns="http://evil.example/ns" viewBox="0 0 24 24"><rect/></svg>`},
		{name: "unsupported prefixed xmlns", svg: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:foo="http://evil.example/foo"><rect/></svg>`},
		{name: "javascript scheme", svg: `<svg viewBox="0 0 24 24"><a href="javascript:alert(1)"><rect/></a></svg>`},
		{name: "whitespace obfuscated javascript scheme", svg: `<svg viewBox="0 0 24 24"><a href="java script:alert(1)"><rect/></a></svg>`},
		{name: "entity encoded data scheme", svg: `<svg viewBox="0 0 24 24"><image href="data&#58;image/svg+xml,foo"/></svg>`},
		{name: "external http url", svg: `<svg viewBox="0 0 24 24"><image href="https://evil.example/a.png"/></svg>`},
		{name: "protocol relative href", svg: `<svg viewBox="0 0 24 24"><image href="//evil.example/a.png"/></svg>`},
		{name: "entity encoded protocol relative href", svg: `<svg viewBox="0 0 24 24"><image href="&#x2f;&#x2f;evil.example/a.png"/></svg>`},
		{name: "root-relative image href", svg: `<svg viewBox="0 0 24 24"><image href="/evil.png"/></svg>`},
		{name: "relative file use href", svg: `<svg viewBox="0 0 24 24"><use href="foo.svg"/></svg>`},
		{name: "relative file fragment href", svg: `<svg viewBox="0 0 24 24"><use href="foo.svg#bar"/></svg>`},
		{name: "relative xlink href", svg: `<svg viewBox="0 0 24 24"><use xlink:href="/evil.svg"/></svg>`},
		{name: "empty href", svg: `<svg viewBox="0 0 24 24"><use href=""/></svg>`},
		{name: "bare hash href", svg: `<svg viewBox="0 0 24 24"><use href="#"/></svg>`},
		{name: "whitespace in fragment href", svg: `<svg viewBox="0 0 24 24"><use href="#a b"/></svg>`},
		{name: "css @import in style element", svg: `<svg viewBox="0 0 24 24"><style>@import "//evil.example/a.css";</style><rect/></svg>`},
		{name: "css expression in style attr", svg: `<svg viewBox="0 0 24 24"><rect style="width:expression(alert(1))"/></svg>`},
		{name: "css backslash escape", svg: `<svg viewBox="0 0 24 24"><rect style="fill:\75 rl(//evil.example/x)"/></svg>`},
		{name: "css url external", svg: `<svg viewBox="0 0 24 24"><rect style="fill:url(//evil.example/x.svg#a)"/></svg>`},
		{name: "css url malformed", svg: `<svg viewBox="0 0 24 24"><rect fill="url(#broken"/></svg>`},
		{name: "css url empty hash", svg: `<svg viewBox="0 0 24 24"><rect fill="url('#')"/></svg>`},
		{name: "css url trailing token in quotes", svg: `<svg viewBox="0 0 24 24"><rect fill='url("#a" "b")'/></svg>`},
		{name: "css url whitespace inside id", svg: `<svg viewBox="0 0 24 24"><rect fill="url(#a b)"/></svg>`},
	}

	for _, tc := range badSVGs {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateSVG(tc.svg); err == nil {
				t.Fatalf("ValidateSVG(%q) succeeded, expected error", tc.svg)
			}
		})
	}
}

func TestValidateSVGAcceptsSafeInlineSVG(t *testing.T) {
	valid := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><defs><filter id="A"><feFlood flood-color="#fff"/></filter></defs><style>.cls{fill:url(#A);}</style><rect style="fill:#4285F4;stroke:#1A73E8;" filter="url('#A')" width="20" height="20"/></svg>`
	if err := ValidateSVG(valid); err != nil {
		t.Fatalf("ValidateSVG failed on valid SVG: %v", err)
	}
}

type parsedSprite struct {
	ids       map[string]int
	defsIDs   map[string]bool
	symbolIDs map[string]string
	hrefRefs  []string
	urlRefs   []string
}

type spriteParser struct {
	res      parsedSprite
	urlRefRe *regexp.Regexp
	depth    int
	inDefs   bool
	inSymbol bool
}

func (p *spriteParser) handleStart(tk xml.StartElement) {
	local := strings.ToLower(tk.Name.Local)
	p.depth++
	if p.depth == 2 && local == "defs" {
		p.inDefs = true
	}
	if local == "symbol" {
		p.inSymbol = true
	}
	recordSpriteStartAttrs(&p.res, local, tk.Attr, p.inDefs && !p.inSymbol, p.urlRefRe)
}

func (p *spriteParser) handleEnd(tk xml.EndElement) {
	local := strings.ToLower(tk.Name.Local)
	if local == "symbol" {
		p.inSymbol = false
	}
	if p.depth == 2 && local == "defs" {
		p.inDefs = false
	}
	p.depth--
}

func parseSpriteForTest(t *testing.T, sprite string) parsedSprite {
	t.Helper()
	p := spriteParser{
		res: parsedSprite{
			ids:       make(map[string]int),
			defsIDs:   make(map[string]bool),
			symbolIDs: make(map[string]string),
		},
		urlRefRe: regexp.MustCompile(`(?i)url\(\s*['"]?#([^)'"\s]+)['"]?\s*\)`),
	}
	dec := xml.NewDecoder(strings.NewReader(sprite))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("sprite XML decode error: %v", err)
		}
		switch tk := tok.(type) {
		case xml.StartElement:
			p.handleStart(tk)
		case xml.EndElement:
			p.handleEnd(tk)
		}
	}
	return p.res
}

func recordSpriteStartAttrs(res *parsedSprite, local string, attrs []xml.Attr, inRootDefs bool, urlRefRe *regexp.Regexp) {
	var elemID, elemVB string
	for _, a := range attrs {
		switch a.Name.Local {
		case "id":
			elemID = a.Value
			res.ids[a.Value]++
			if inRootDefs {
				res.defsIDs[a.Value] = true
			}
		case "viewBox":
			elemVB = a.Value
		case "href":
			if strings.HasPrefix(a.Value, "#") {
				res.hrefRefs = append(res.hrefRefs, strings.TrimPrefix(a.Value, "#"))
			}
		}
		for _, m := range urlRefRe.FindAllStringSubmatch(a.Value, -1) {
			res.urlRefs = append(res.urlRefs, m[1])
		}
	}
	if local == "symbol" {
		res.symbolIDs[elemID] = elemVB
	}
}

func TestLoadRegistryKeysAndFullSprite(t *testing.T) {
	reg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	keys := reg.ValidKeys()
	// 80 salvaged legacy icons + 5 newly appended 24x24 pipeline icons.
	const wantCount = 85
	if len(keys) != wantCount {
		t.Fatalf("len(ValidKeys()) = %d, want %d", len(keys), wantCount)
	}
	if !slices.IsSorted(keys) {
		t.Fatal("ValidKeys() is not sorted")
	}

	// Mutating returned slice must not affect Registry internals.
	origFirst := keys[0]
	keys[0] = "mutated"
	if reg.ValidKeys()[0] != origFirst {
		t.Fatal("ValidKeys() returned uncloned backing slice")
	}

	requiredNew := []string{
		"github", "external_client", "private_services_access",
		"k8s_workload", "k8s_ingress", "pubsub",
		"cloud_build", "cloud_sql", "google_kubernetes_engine",
	}
	for _, k := range requiredNew {
		if !reg.Has(k) {
			t.Errorf("Has(%q) = false, want true", k)
		}
	}
	if reg.Has("nonexistent_icon") {
		t.Error("Has(nonexistent_icon) = true, want false")
	}

	// Compile ALL 85 icons into one sprite and verify XML validity, ID uniqueness,
	// symbol IDs, and <defs> hoisting for <filter>/<mask>.
	allKeys := reg.ValidKeys()
	sprite := reg.SymbolSprite(allKeys)
	if !strings.HasPrefix(sprite, `<svg style="display:none"><defs>`) {
		t.Fatalf("unexpected sprite prefix: %.80s", sprite)
	}

	parsed := parseSpriteForTest(t, sprite)
	assertSpriteValid(t, parsed, allKeys)
}

func assertSpriteValid(t *testing.T, parsed parsedSprite, allKeys []string) {
	t.Helper()
	assertSpriteSymbols(t, parsed.symbolIDs, allKeys)
	assertSpriteIDsAndRefs(t, parsed)
	// Verify pubsub <filter id="A"> and <mask id="B"> were hoisted into <defs> with icon-pubsub- prefix.
	for _, hoisted := range []string{"icon-pubsub-A", "icon-pubsub-B"} {
		if !parsed.defsIDs[hoisted] {
			t.Errorf("expected %q to be hoisted into root <defs>", hoisted)
		}
	}
}

func assertSpriteSymbols(t *testing.T, symbolIDs map[string]string, allKeys []string) {
	t.Helper()
	if len(symbolIDs) != len(allKeys) {
		t.Fatalf("compiled symbol count = %d, want %d", len(symbolIDs), len(allKeys))
	}
	for _, k := range allKeys {
		symID := "gcp-icon-" + k
		vb, ok := symbolIDs[symID]
		if !ok {
			t.Errorf("missing symbol %q in sprite", symID)
		}
		if vb == "" {
			t.Errorf("symbol %q has empty viewBox", symID)
		}
	}
}

func assertSpriteIDsAndRefs(t *testing.T, parsed parsedSprite) {
	t.Helper()
	for id, count := range parsed.ids {
		if count > 1 {
			t.Errorf("duplicate ID %q appeared %d times in sprite", id, count)
		}
	}
	for _, ref := range parsed.hrefRefs {
		if parsed.ids[ref] == 0 {
			t.Errorf("dangling href=#%s in sprite", ref)
		}
	}
	for _, ref := range parsed.urlRefs {
		if parsed.ids[ref] == 0 {
			t.Errorf("dangling url(#%s) in sprite", ref)
		}
	}
}

func TestSymbolSpriteDedupOrderAndEdgeCases(t *testing.T) {
	reg, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	// Duplicate, unsorted, and unknown keys must produce identical deterministic output.
	s1 := reg.SymbolSprite([]string{"github", "unknown_key", "cloud_sql", "github"})
	s2 := reg.SymbolSprite([]string{"cloud_sql", "github"})
	if s1 != s2 {
		t.Fatalf("SymbolSprite not deterministic/deduplicated:\ns1=%s\ns2=%s", s1, s2)
	}
	if strings.Contains(s1, "<defs>") {
		t.Fatalf("expected no <defs> block when selected icons have no hoisted defs: %s", s1)
	}
	if strings.Index(s1, `id="gcp-icon-cloud_sql"`) > strings.Index(s1, `id="gcp-icon-github"`) {
		t.Fatalf("expected sorted symbol order in sprite: %s", s1)
	}

	// Empty / all-unknown keys produces minimal hidden <svg>.
	if got := reg.SymbolSprite([]string{"missing"}); got != `<svg style="display:none"></svg>` {
		t.Fatalf("empty sprite = %q, want minimal hidden svg", got)
	}

	// Concurrent safety under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = reg.Has("github")
			_ = reg.ValidKeys()
			_ = reg.SymbolSprite([]string{"pubsub", "github", "k8s_workload"})
		}()
	}
	wg.Wait()
}

func TestLoadFromYAMLCustomRewritingAndErrors(t *testing.T) {
	customYAML := `schema_version: "v1"
icons:
  grad_icon:
    svg: '<svg xmlns="http://www.w3.org/2000/svg" width="32px" height="16px" fill="url(#g1)" preserveAspectRatio="none"><linearGradient id="g1"><stop offset="0%" stop-color="#4285f4"/></linearGradient><style>.c{fill:url(#g1);}</style><g id="shape" xml:space="preserve"><rect width="32" height="16"/></g><use href="#shape"/><use xlink:href="#shape"/></svg>'
  novb_icon:
    svg: '<svg xmlns="http://www.w3.org/2000/svg"><circle cx="12" cy="12" r="10"/></svg>'
`
	reg, err := loadFromYAML([]byte(customYAML))
	if err != nil {
		t.Fatalf("loadFromYAML valid error: %v", err)
	}

	sprite := reg.SymbolSprite([]string{"grad_icon", "novb_icon"})
	checks := []string{
		`<defs><linearGradient id="icon-grad_icon-g1"><stop offset="0%" stop-color="#4285f4"></stop></linearGradient></defs>`,
		`<symbol id="gcp-icon-grad_icon" viewBox="0 0 32 16" fill="url(#icon-grad_icon-g1)" preserveAspectRatio="none">`,
		`.c{fill:url(#icon-grad_icon-g1);}`,
		`id="icon-grad_icon-shape" xml:space="preserve"`,
		`<use href="#icon-grad_icon-shape"></use>`,
		`<symbol id="gcp-icon-novb_icon" viewBox="0 0 24 24" preserveAspectRatio="xMidYMid meet">`,
	}
	for _, want := range checks {
		if !strings.Contains(sprite, want) {
			t.Errorf("sprite missing %q\ngot: %s", want, sprite)
		}
	}

	badYAMLs := []struct {
		name string
		data string
	}{
		{name: "unknown yaml field", data: "schema_version: \"v1\"\nbogus: 1\n"},
		{name: "wrong schema version", data: "schema_version: \"v2\"\nicons:\n  a:\n    svg: '<svg/>'\n"},
		{name: "empty icons map", data: "schema_version: \"v1\"\nicons: {}\n"},
		{name: "empty icon key", data: "schema_version: \"v1\"\nicons:\n  \" \":\n    svg: '<svg/>'\n"},
		{name: "unsafe svg", data: "schema_version: \"v1\"\nicons:\n  bad:\n    svg: '<svg><script/></svg>'\n"},
		{name: "relative href svg", data: "schema_version: \"v1\"\nicons:\n  bad:\n    svg: '<svg><use href=\"ignored\"/></svg>'\n"},
	}
	for _, tc := range badYAMLs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := loadFromYAML([]byte(tc.data)); err == nil {
				t.Fatalf("loadFromYAML(%s) succeeded, want error", tc.name)
			}
		})
	}

	// validateAndCompileSVG must fail cleanly on malformed XML rather than spinning.
	if _, err := validateAndCompileSVG("bad", `<svg viewBox="0 0 24 24"><rect></svg>`); err == nil {
		t.Fatal("validateAndCompileSVG succeeded on malformed XML, want error")
	}
}

func TestRewriteCSSURLCommentsAndWhitespace(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` +
		`<defs><linearGradient id="grad"><stop offset="0%" stop-color="#4285f4"/></linearGradient></defs>` +
		`<style>.a{fill:url(/*comment*/ #grad);}.b{stroke:url( " #grad " );}.c{mask:url (#grad);}.d{clip-path:url/*c*/(' #grad ');}</style>` +
		`<rect style="fill:url(/*inline*/ #grad);stroke:url( ' #grad ' );" fill="url( &quot; #grad &quot; )" mask="url (#grad)"/>` +
		`</svg>`

	sym, err := validateAndCompileSVG("css_test", svg)
	if err != nil {
		t.Fatalf("validateAndCompileSVG failed: %v", err)
	}
	reg := &Registry{
		symbols: map[string]compiledSymbol{"css_test": sym},
		keys:    []string{"css_test"},
	}
	sprite := reg.SymbolSprite([]string{"css_test"})

	wantSubstrings := []string{
		`id="icon-css_test-grad"`,
		`.a{fill:url(#icon-css_test-grad);}`,
		`.b{stroke:url(#icon-css_test-grad);}`,
		`.c{mask:url(#icon-css_test-grad);}`,
		`.d{clip-path:url(#icon-css_test-grad);}`,
		`style="fill:url(#icon-css_test-grad);stroke:url(#icon-css_test-grad);"`,
		`fill="url(#icon-css_test-grad)"`,
		`mask="url(#icon-css_test-grad)"`,
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(sprite, want) {
			t.Errorf("sprite missing %q\ngot: %s", want, sprite)
		}
	}
	if strings.Contains(sprite, "url(#grad)") || strings.Contains(sprite, "/*comment*/") || strings.Contains(sprite, "/*inline*/") {
		t.Errorf("sprite still contains unrewritten reference or CSS comment: %s", sprite)
	}

	parsed := parseSpriteForTest(t, sprite)
	assertSpriteSymbols(t, parsed.symbolIDs, []string{"css_test"})
	assertSpriteIDsAndRefs(t, parsed)
}

func TestRewriteURLRefsDollarInIconKey(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` +
		`<defs><linearGradient id="g1"><stop offset="0%" stop-color="#000"/></linearGradient></defs>` +
		`<style>.x{fill:url(#g1);}</style>` +
		`<rect fill="url(#g1)" stroke="url( ' #g1 ' )"/>` +
		`</svg>`

	key := "cost$1_${1}_$0"
	sym, err := validateAndCompileSVG(key, svg)
	if err != nil {
		t.Fatalf("validateAndCompileSVG failed: %v", err)
	}
	reg := &Registry{
		symbols: map[string]compiledSymbol{key: sym},
		keys:    []string{key},
	}
	sprite := reg.SymbolSprite([]string{key})

	wantID := "icon-" + key + "-g1"
	wantURL := "url(#" + wantID + ")"
	for _, want := range []string{
		`id="` + wantID + `"`,
		`.x{fill:` + wantURL + `;}`,
		`fill="` + wantURL + `"`,
		`stroke="` + wantURL + `"`,
	} {
		if !strings.Contains(sprite, want) {
			t.Errorf("sprite missing %q (dollar sign may have been expanded)\ngot: %s", want, sprite)
		}
	}

	parsed := parseSpriteForTest(t, sprite)
	assertSpriteSymbols(t, parsed.symbolIDs, []string{key})
	assertSpriteIDsAndRefs(t, parsed)
}

func TestFallbackViewBoxEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		w, h string
		want string
	}{
		{name: "valid integers", w: "32", h: "16", want: "0 0 32 16"},
		{name: "valid px suffix", w: "19.51px", h: "19.5px", want: "0 0 19.51 19.5"},
		{name: "threshold 0.005 rounds to 0.01", w: "0.005", h: "24", want: "0 0 0.01 24"},
		{name: "below threshold 0.001 width", w: "0.001", h: "24", want: "0 0 24 24"},
		{name: "below threshold 0.001 height", w: "24", h: "0.001", want: "0 0 24 24"},
		{name: "below threshold 0.0049", w: "0.0049", h: "24", want: "0 0 24 24"},
		{name: "positive Inf width", w: "+Inf", h: "24", want: "0 0 24 24"},
		{name: "positive Inf height", w: "24", h: "+Inf", want: "0 0 24 24"},
		{name: "Infinity string", w: "Infinity", h: "24", want: "0 0 24 24"},
		{name: "negative Inf", w: "-Inf", h: "24", want: "0 0 24 24"},
		{name: "NaN width", w: "NaN", h: "24", want: "0 0 24 24"},
		{name: "NaN height", w: "24", h: "NaN", want: "0 0 24 24"},
		{name: "overflowing finite float", w: "1e308", h: "24", want: "0 0 24 24"},
		{name: "zero", w: "0", h: "24", want: "0 0 24 24"},
		{name: "negative", w: "-10", h: "24", want: "0 0 24 24"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fallbackViewBox(tc.w, tc.h); got != tc.want {
				t.Errorf("fallbackViewBox(%q, %q) = %q, want %q", tc.w, tc.h, got, tc.want)
			}
		})
	}
}

func TestSymbolSpriteEscapesSymbolIDXML(t *testing.T) {
	key := `a"b<c>&d`
	sym, err := validateAndCompileSVG(key, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect id="r1" width="10" height="10"/><use href="#r1"/></svg>`)
	if err != nil {
		t.Fatalf("validateAndCompileSVG failed: %v", err)
	}
	reg := &Registry{
		symbols: map[string]compiledSymbol{key: sym},
		keys:    []string{key},
	}
	sprite := reg.SymbolSprite([]string{key})

	wantAttr := `id="gcp-icon-a&#34;b&lt;c&gt;&amp;d"`
	if !strings.Contains(sprite, wantAttr) {
		t.Fatalf("sprite missing escaped symbol id %q\ngot: %s", wantAttr, sprite)
	}

	// Must parse cleanly as well-formed XML with matching symbol ID and internal refs.
	parsed := parseSpriteForTest(t, sprite)
	assertSpriteSymbols(t, parsed.symbolIDs, []string{key})
	assertSpriteIDsAndRefs(t, parsed)
}
