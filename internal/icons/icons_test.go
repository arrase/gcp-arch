package icons

import (
	"encoding/base64"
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

func TestLoadRegistrySVGAndDataURI(t *testing.T) {
	reg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	keys := reg.ValidKeys()
	const wantCount = 85
	if len(keys) != wantCount {
		t.Fatalf("len(ValidKeys()) = %d, want %d", len(keys), wantCount)
	}
	if !slices.IsSorted(keys) {
		t.Fatal("ValidKeys() is not sorted")
	}

	origFirst := keys[0]
	keys[0] = "mutated"
	if reg.ValidKeys()[0] != origFirst {
		t.Fatal("ValidKeys() returned uncloned backing slice")
	}

	const prefix = "data:image/svg+xml;base64,"
	for _, k := range reg.ValidKeys() {
		if !reg.Has(k) {
			t.Errorf("Has(%q) = false, want true", k)
		}
		rawSVG, ok := reg.SVG(k)
		if !ok || !strings.HasPrefix(rawSVG, "<svg") || !strings.HasSuffix(rawSVG, "</svg>") {
			t.Errorf("SVG(%q) invalid: ok=%v svg=%.40q", k, ok, rawSVG)
		}
		uri := reg.DataURI(k)
		if !strings.HasPrefix(uri, prefix) {
			t.Errorf("DataURI(%q) missing prefix %q", k, prefix)
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, prefix))
		if err != nil {
			t.Errorf("DataURI(%q) invalid base64: %v", k, err)
			continue
		}
		if string(decoded) != rawSVG {
			t.Errorf("DataURI(%q) decoded SVG does not match SVG(%q)", k, k)
		}
	}

	if reg.Has("nonexistent_icon") {
		t.Error("Has(nonexistent_icon) = true, want false")
	}
	if _, ok := reg.SVG("nonexistent_icon"); ok {
		t.Error("SVG(nonexistent_icon) returned ok=true, want false")
	}
	if got, want := reg.DataURI("nonexistent_icon"), reg.DataURI(DefaultIconKey); got != want || got == "" {
		t.Fatalf("DataURI fallback = %q, want %q", got, want)
	}
}

func TestRegistryConcurrentReads(t *testing.T) {
	reg, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = reg.Has("github")
			_ = reg.ValidKeys()
			_, _ = reg.SVG("pubsub")
			_ = reg.DataURI("cloud_run")
			_ = reg.DataURI("unknown_key")
		}()
	}
	wg.Wait()
}

func TestLoadFromYAMLErrors(t *testing.T) {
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
}
