package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arrase/gcp-arch/internal/manifest"
	"github.com/arrase/gcp-arch/internal/render"
	"github.com/arrase/gcp-arch/internal/synth"
)

type failingWriter struct {
	err error
}

func (f failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestUnsetHomeAndXDGSucceedsOnValidateAndRender(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")

	cfg, err := loadDefaultConfig()
	if err != nil {
		t.Fatalf("loadDefaultConfig with unset HOME+XDG returned error: %v", err)
	}
	if cfg.Model != "" || len(cfg.Projects) != 0 {
		t.Fatalf("expected zero config with unset HOME+XDG, got %+v", cfg)
	}

	_, manifestPath := acmeFixturePaths(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"validate", manifestPath}, &stdout, &stderr, defaultDeps()); code != exitOK {
		t.Fatalf("validate with unset HOME+XDG exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}

	outDir := filepath.Join(t.TempDir(), "render-out")
	renderDeps := appDeps{
		loadConfig: loadDefaultConfig,
		newBrowserRunner: func(_, _ string) (render.BrowserRunner, error) {
			return &stubBrowserRunner{
				handler: func(_ context.Context, req render.BrowserRenderRequest) (*render.BrowserOutput, error) {
					return &render.BrowserOutput{
						Result: render.BrowserRenderResult{OK: true, HTML: string(req.HTML)},
					}, nil
				},
			}, nil
		},
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"render", manifestPath, "--format", "html", "-o", outDir}, &stdout, &stderr, renderDeps); code != exitOK {
		t.Fatalf("render with unset HOME+XDG exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(outDir, "architecture.html")); err != nil {
		t.Fatalf("expected architecture.html to be written: %v", err)
	}
}

func TestMalformedConfigDoesNotBreakValidate(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "gcp-arch")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.yaml"), []byte("{{invalid: [yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", tmp)

	factsPath, manifestPath := acmeFixturePaths(t)
	deps := defaultDeps()

	var stdout, stderr bytes.Buffer
	if code := run([]string{"validate", manifestPath}, &stdout, &stderr, deps); code != exitOK {
		t.Fatalf("validate offline with malformed config.yaml exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"validate", manifestPath, "--facts", factsPath, "--json"}, &stdout, &stderr, deps); code != exitOK {
		t.Fatalf("validate --facts --json with malformed config.yaml exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}
	var rep manifest.ValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil || !rep.Valid {
		t.Fatalf("unexpected validation report: err=%v rep=%+v", err, rep)
	}

	// Config-aware commands still surface malformed config.yaml as exit 2.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"render", manifestPath, "--format", "html", "-o", filepath.Join(tmp, "out")}, &stdout, &stderr, deps); code != exitUsage {
		t.Fatalf("render with malformed config.yaml exit=%d, want 2 (stderr=%s)", code, stderr.String())
	}
}

func TestCleanConfigProjectAliasesDeterministicErrors(t *testing.T) {
	invalidAliases := map[string]string{
		"zzz": "proj-z",
		"mmm": "proj-m",
		"aaa": "proj-a",
	}
	var firstInvalid string
	for i := range 50 {
		_, err := cleanConfigProjectAliases(invalidAliases)
		if err == nil {
			t.Fatal("expected error for invalid alias keys")
		}
		if i == 0 {
			firstInvalid = err.Error()
			if !strings.Contains(firstInvalid, `"aaa"`) {
				t.Fatalf("expected lexicographically first invalid key \"aaa\", got %q", firstInvalid)
			}
			continue
		}
		if err.Error() != firstInvalid {
			t.Fatalf("iteration %d: non-deterministic error %q != %q", i, err.Error(), firstInvalid)
		}
	}

	conflictingAliases := map[string]string{
		"123":   "proj-a",
		" 123 ": "proj-b",
		"456":   "proj-c",
		" 456 ": "proj-d",
	}
	var firstConflict string
	for i := range 50 {
		_, err := cleanConfigProjectAliases(conflictingAliases)
		if err == nil {
			t.Fatal("expected error for conflicting trimmed alias keys")
		}
		if i == 0 {
			firstConflict = err.Error()
			if !strings.Contains(firstConflict, "project number 123") {
				t.Fatalf("expected deterministic conflict on 123, got %q", firstConflict)
			}
			continue
		}
		if err.Error() != firstConflict {
			t.Fatalf("iteration %d: non-deterministic conflict error %q != %q", i, err.Error(), firstConflict)
		}
	}
}

func TestRenderUntrimmedChromePathSucceeds(t *testing.T) {
	tmp := t.TempDir()
	_, manifestPath := acmeFixturePaths(t)

	fakeChrome := filepath.Join(tmp, "fake-chrome")
	if err := os.WriteFile(fakeChrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var gotFindExplicit, gotReqChromePath string
	deps := appDeps{
		newBrowserRunner: func(explicit, fallback string) (render.BrowserRunner, error) {
			gotFindExplicit = explicit
			found, err := render.FindChrome(explicit, fallback)
			if err != nil {
				return nil, err
			}
			return &stubBrowserRunner{
				handler: func(_ context.Context, req render.BrowserRenderRequest) (*render.BrowserOutput, error) {
					gotReqChromePath = req.ChromePath
					if found != fakeChrome {
						return nil, errors.New("unexpected chrome binary")
					}
					return &render.BrowserOutput{
						Result: render.BrowserRenderResult{OK: true, HTML: string(req.HTML)},
					}, nil
				},
			}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	padded := "  " + fakeChrome + " \t "
	outDir := filepath.Join(tmp, "trimmed-chrome-out")
	if code := run([]string{"render", manifestPath, "--format", "html", "--chrome-path", padded, "-o", outDir}, &stdout, &stderr, deps); code != exitOK {
		t.Fatalf("render with padded --chrome-path exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}
	if gotFindExplicit != fakeChrome {
		t.Fatalf("FindRunner received untrimmed explicit path %q, want %q", gotFindExplicit, fakeChrome)
	}
	if gotReqChromePath != fakeChrome {
		t.Fatalf("BrowserRenderRequest.ChromePath = %q, want trimmed %q", gotReqChromePath, fakeChrome)
	}
}

func TestRenderFactsLegacyManifestMatchesValidateFacts(t *testing.T) {
	tmp := t.TempDir()
	factsPath, manifestPath := acmeFixturePaths(t)

	legacyManifest, err := manifest.Load(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if legacyManifest.IsLayeredFlow() {
		t.Fatalf("expected fixture %s to be a legacy non-layered_flow manifest", manifestPath)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"validate", manifestPath, "--facts", factsPath}, &stdout, &stderr, appDeps{}); code != exitOK {
		t.Fatalf("validate --facts on legacy manifest exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}

	validPNG := makeValidMockPNG(t)
	mockRenderDeps := appDeps{
		newBrowserRunner: func(_, _ string) (render.BrowserRunner, error) {
			return &stubBrowserRunner{
				handler: func(_ context.Context, req render.BrowserRenderRequest) (*render.BrowserOutput, error) {
					return &render.BrowserOutput{
						Result: render.BrowserRenderResult{OK: true, HTML: string(req.HTML)},
						PDF:    []byte("%PDF-1.4\n"),
						PNGs:   map[string][]byte{"00-overview.png": validPNG},
					}, nil
				},
			}, nil
		},
	}

	outLegacy := filepath.Join(tmp, "legacy-out")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"render", manifestPath, "--facts", factsPath, "--format", "pdf,png,html", "--geometry-report", "-o", outLegacy}, &stdout, &stderr, mockRenderDeps); code != exitOK {
		t.Fatalf("render --facts on legacy manifest exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}
	rawGeo, err := os.ReadFile(filepath.Join(outLegacy, "geometry_report.json"))
	if err != nil {
		t.Fatalf("read geometry_report.json: %v", err)
	}
	var geo render.GeometryReport
	if err := json.Unmarshal(rawGeo, &geo); err != nil {
		t.Fatalf("unmarshal geometry_report.json: %v", err)
	}
	if geo.Conservation != nil {
		t.Fatalf("expected nil conservation on legacy manifest render, got %+v", geo.Conservation)
	}

	// Verify --facts file errors are still enforced on legacy manifests.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"render", manifestPath, "--facts", filepath.Join(tmp, "missing.json"), "--format", "html", "-o", filepath.Join(tmp, "miss")}, &stdout, &stderr, mockRenderDeps); code != exitRuntime {
		t.Fatalf("render --facts missing file exit=%d, want 1", code)
	}

	// Verify layered_flow manifests still enforce conservation in render --facts.
	assertRenderFactsEnforcesLayeredFlowConservation(t, tmp, mockRenderDeps)
}

func assertRenderFactsEnforcesLayeredFlowConservation(t *testing.T, tmp string, renderDeps appDeps) {
	t.Helper()
	minFactsPath := filepath.Join(tmp, "min.facts.json")
	facts := writeMinimalFactsFile(t, minFactsPath, false)
	layeredPath := filepath.Join(tmp, "layered.yaml")
	synthDeps := appDeps{
		newModelClient: func(_ context.Context, _ synth.VertexClientOptions) (synth.ModelClient, error) {
			return minimalModelStub(facts), nil
		},
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"synthesize", minFactsPath, "--vertex-project", "ai-sandbox", "-q", "-o", layeredPath}, &stdout, &stderr, synthDeps); code != exitOK {
		t.Fatalf("synthesize layered manifest exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}

	// Extra bucket in facts creates a conservation failure on the layered_flow manifest.
	extraFactsPath := filepath.Join(tmp, "extra.facts.json")
	writeMinimalFactsFile(t, extraFactsPath, true)

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"render", layeredPath, "--facts", extraFactsPath, "--format", "html", "-o", filepath.Join(tmp, "layered-fail")}, &stdout, &stderr, renderDeps); code != exitUsage {
		t.Fatalf("render --facts conservation failure on layered_flow manifest exit=%d, want 2 (stderr=%s)", code, stderr.String())
	}
}

func TestValidateFactsJSONCorruptAndExcludedCount(t *testing.T) {
	tmp := t.TempDir()
	_, manifestPath := acmeFixturePaths(t)

	// 1. Corrupt facts JSON emits structured FACTS_DECODE_ERROR report with exit 2.
	corruptPath := filepath.Join(tmp, "corrupt.facts.json")
	if err := os.WriteFile(corruptPath, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"validate", manifestPath, "--facts", corruptPath, "--json"}, &stdout, &stderr, appDeps{}); code != exitUsage {
		t.Fatalf("validate corrupt facts --json exit=%d, want 2 (stderr=%s)", code, stderr.String())
	}
	var corruptRep manifest.ValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &corruptRep); err != nil {
		t.Fatalf("corrupt facts stdout was not valid JSON (%v): %q", err, stdout.String())
	}
	if corruptRep.Valid || len(corruptRep.Errors) != 1 || corruptRep.Errors[0].Code != "FACTS_DECODE_ERROR" || corruptRep.Errors[0].Subject != corruptPath {
		t.Fatalf("unexpected FACTS_DECODE_ERROR report: %+v", corruptRep)
	}

	// 2. Unsupported facts schema_version also emits FACTS_DECODE_ERROR JSON with exit 2.
	v2Path := filepath.Join(tmp, "v2.facts.json")
	if err := os.WriteFile(v2Path, []byte(`{"schema_version":"v2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"validate", manifestPath, "--facts", v2Path, "--json"}, &stdout, &stderr, appDeps{}); code != exitUsage {
		t.Fatalf("validate v2 facts --json exit=%d, want 2 (stderr=%s)", code, stderr.String())
	}
	var v2Rep manifest.ValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &v2Rep); err != nil || v2Rep.Valid || len(v2Rep.Errors) != 1 || v2Rep.Errors[0].Code != "FACTS_DECODE_ERROR" {
		t.Fatalf("unexpected v2 facts report: err=%v rep=%+v", err, v2Rep)
	}

	// 3. Missing facts file remains runtime error (exit 1) with no JSON decode report.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"validate", manifestPath, "--facts", filepath.Join(tmp, "missing.facts.json"), "--json"}, &stdout, &stderr, appDeps{}); code != exitRuntime {
		t.Fatalf("validate missing facts --json exit=%d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout for missing facts file, got %q", stdout.String())
	}

	// 4. Failure JSON report populates ExcludedCount from manifest.ExcludedResources.
	m, err := manifest.Load(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	m.ExcludedResources = []manifest.ExcludedResource{
		{URI: "//storage.googleapis.com/excluded-a", AssetType: "storage.googleapis.com/Bucket", Reason: "archived"},
		{URI: "//storage.googleapis.com/excluded-b", AssetType: "storage.googleapis.com/Bucket", Reason: "ephemeral"},
	}
	m.Components[0].IconKey = "nonexistent_icon_xyz"
	badWithExcluded := filepath.Join(tmp, "bad_excluded.yaml")
	if err := manifest.Write(badWithExcluded, m); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"validate", badWithExcluded, "--json"}, &stdout, &stderr, appDeps{}); code != exitUsage {
		t.Fatalf("validate structural failure with excluded exit=%d, want 2 (stderr=%s)", code, stderr.String())
	}
	var failRep manifest.ValidationReport
	if err := json.Unmarshal(stdout.Bytes(), &failRep); err != nil {
		t.Fatalf("unmarshal failure report: %v (out=%q)", err, stdout.String())
	}
	if failRep.Valid || failRep.ExcludedCount != 2 {
		t.Fatalf("expected Valid=false and ExcludedCount=2, got %+v", failRep)
	}

	// 5. handleValidateLoadError propagates writeJSON errors instead of discarding them.
	writeErr := errors.New("broken pipe")
	err = handleValidateLoadError(failingWriter{err: writeErr}, "YAML_DECODE_ERROR", "bad.yaml", true, errors.New("bad yaml"))
	if !errors.Is(err, writeErr) || classifyExitCode(err) != exitRuntime {
		t.Fatalf("handleValidateLoadError write failure = (%v, exit=%d), want wrapped writeErr with exit 1", err, classifyExitCode(err))
	}
}
