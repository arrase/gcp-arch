package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arrase/gcp-arch/internal/manifest"
)

func TestSortContainersForLayoutMixedFolderProjectTransitivity(t *testing.T) {
	containers := []manifest.Container{
		{ID: "f_no_vpc", Title: "Ops Folder", Kind: manifest.ContainerFolder, OrderHint: 10},
		{ID: "p_app", Title: "App Project", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "f_with_vpc", Title: "Net Folder", Kind: manifest.ContainerFolder, OrderHint: 10},
		{ID: "vpc_child", Title: "Prod VPC", Kind: manifest.ContainerVPC, ParentContainerID: "f_with_vpc", OrderHint: 10},
		{ID: "reg_other", Title: "Region", Kind: manifest.ContainerRegion, OrderHint: 10},
	}
	children := make(map[string][]manifest.Container)
	for _, c := range containers {
		if c.ParentContainerID != "" {
			children[c.ParentContainerID] = append(children[c.ParentContainerID], c)
		}
	}

	siblings := []manifest.Container{containers[0], containers[1], containers[2], containers[4]}
	want := []string{"f_with_vpc", "p_app", "reg_other", "f_no_vpc"}

	var permute func(int)
	permsChecked := 0
	permute = func(k int) {
		if k == len(siblings) {
			cp := slices.Clone(siblings)
			sortContainersForLayout(cp, children, make(map[string]bool))
			got := make([]string, len(cp))
			for i, c := range cp {
				got[i] = c.ID
			}
			if !slices.Equal(got, want) {
				t.Fatalf("permutation produced %v, want %v", got, want)
			}
			permsChecked++
			return
		}
		for i := k; i < len(siblings); i++ {
			siblings[k], siblings[i] = siblings[i], siblings[k]
			permute(k + 1)
			siblings[k], siblings[i] = siblings[i], siblings[k]
		}
	}
	permute(0)
	if permsChecked != 24 {
		t.Fatalf("expected 24 permutations checked, got %d", permsChecked)
	}
}

func TestPrepareAndBuildHTMLCycleSafety(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Containers: []manifest.Container{
			{ID: "self", Title: "Self Cycle", Kind: manifest.ContainerFolder, ParentContainerID: "self"},
			{ID: "cyc_a", Title: "Cycle A", Kind: manifest.ContainerFolder, ParentContainerID: "cyc_b"},
			{ID: "cyc_b", Title: "Cycle B", Kind: manifest.ContainerProject, ParentContainerID: "cyc_a"},
			{ID: "cyc_1", Title: "Cycle 1", Kind: manifest.ContainerFolder, ParentContainerID: "cyc_3"},
			{ID: "cyc_2", Title: "Cycle 2", Kind: manifest.ContainerProject, ParentContainerID: "cyc_1"},
			{ID: "cyc_3", Title: "Cycle 3", Kind: manifest.ContainerVPC, ParentContainerID: "cyc_2"},
		},
		Components: []manifest.Component{
			{ID: "s1", Title: "Self Svc", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload},
			{ID: "s2", Title: "Two Cycle Svc", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload},
			{ID: "s3", Title: "Three Cycle Svc", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload},
		},
		Views: []manifest.View{{
			ID:           manifest.SystemIndexViewID,
			Title:        "Cycle View",
			ContainerIDs: []string{"self", "cyc_a", "cyc_b", "cyc_1", "cyc_2", "cyc_3"},
			Placements: []manifest.Placement{
				{ComponentID: "s1", ContainerID: "self", Column: 0},
				{ComponentID: "s2", ContainerID: "cyc_a", Column: 1},
				{ComponentID: "s3", ContainerID: "cyc_3", Column: 2},
			},
		}},
	}

	children := make(map[string][]manifest.Container)
	for _, c := range m.Containers {
		children[c.ParentContainerID] = append(children[c.ParentContainerID], c)
	}
	if !hasVPCDescendant("cyc_1", children, make(map[string]bool)) {
		t.Fatalf("expected hasVPCDescendant to terminate and detect VPC inside 3-cycle")
	}
	if hasVPCDescendant("self", children, make(map[string]bool)) {
		t.Fatalf("expected hasVPCDescendant on non-VPC self-cycle to return false")
	}

	doc, err := PrepareDocument(m, reg)
	if err != nil {
		t.Fatalf("PrepareDocument on cyclic containers failed: %v", err)
	}
	if len(doc.Views) != 1 {
		t.Fatalf("expected 1 prepared view, got %d", len(doc.Views))
	}
	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML on cyclic containers failed: %v", err)
	}
	for _, id := range []string{"s1", "s2", "s3"} {
		if !bytes.Contains(raw, []byte(`data-component-id="`+id+`"`)) {
			t.Fatalf("expected component %q to be rendered despite container cycles", id)
		}
	}
}

func TestPrepareCardSubRankZeroAndPlacementOrderTieBreak(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{ID: "z_sub1", Title: "Z SubRank 1", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, SubRank: 1},
			{ID: "m_sub0_first", Title: "M SubRank 0 First", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, SubRank: 0},
			{ID: "a_sub0_second", Title: "A SubRank 0 Second", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, SubRank: 0},
		},
		Views: []manifest.View{{
			ID:    manifest.SystemIndexViewID,
			Title: "Order",
			Placements: []manifest.Placement{
				{ComponentID: "z_sub1", Column: 0},
				{ComponentID: "m_sub0_first", Column: 0},
				{ComponentID: "a_sub0_second", Column: 0},
			},
		}},
	}
	doc := mustPrepare(t, m, reg)
	if len(doc.Views[0].LeftUncontainedLanes) != 1 {
		t.Fatalf("expected 1 left uncontained lane, got %d", len(doc.Views[0].LeftUncontainedLanes))
	}
	cards := doc.Views[0].LeftUncontainedLanes[0].Cards
	got := []string{cards[0].ComponentID, cards[1].ComponentID, cards[2].ComponentID}
	want := []string{"m_sub0_first", "a_sub0_second", "z_sub1"}
	if !slices.Equal(got, want) {
		t.Fatalf("card order = %v, want %v (SubRank 0 first, placement order tie-break)", got, want)
	}
}

func TestPrepareLeafContainerNotStackedVertically(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Containers: []manifest.Container{
			{ID: "leaf_vpc", Title: "Leaf VPC", Kind: manifest.ContainerVPC},
		},
		Components: []manifest.Component{
			{ID: "a", Title: "Svc A", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload},
			{ID: "b", Title: "Svc B", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload},
		},
		Views: []manifest.View{{
			ID:           manifest.SystemIndexViewID,
			Title:        "Leaf",
			ContainerIDs: []string{"leaf_vpc"},
			Placements: []manifest.Placement{
				{ComponentID: "a", ContainerID: "leaf_vpc", Column: 0},
				{ComponentID: "b", ContainerID: "leaf_vpc", Column: 1},
			},
		}},
	}
	doc := mustPrepare(t, m, reg)
	vpc := findPreparedContainer(doc.Views[0].RootContainers, "leaf_vpc")
	if vpc == nil {
		t.Fatalf("leaf_vpc not found")
	}
	if vpc.LayoutMode != LayoutHorizontal {
		t.Fatalf("leaf VPC LayoutMode = %v, want LayoutHorizontal", vpc.LayoutMode)
	}
	if vpc.BodyClass() != "" || vpc.SecondaryWrapperClass() != "" {
		t.Fatalf("unexpected classes for LayoutHorizontal: body=%q secondary=%q", vpc.BodyClass(), vpc.SecondaryWrapperClass())
	}

	cases := []struct {
		mode      ContainerLayoutMode
		body      string
		secondary string
	}{
		{LayoutHorizontal, "", ""},
		{LayoutStackVertical, "stack-vertical", ""},
		{LayoutSplitTwoColumn, "", "vpc-regions-stack"},
		{LayoutSplitTopBottom, "stack-vertical", "projects-row"},
		{LayoutSplitSideStack, "", "projects-stack"},
	}
	for _, tc := range cases {
		node := PreparedContainerNode{LayoutMode: tc.mode}
		if node.BodyClass() != tc.body || node.SecondaryWrapperClass() != tc.secondary {
			t.Fatalf("mode %q => (%q, %q), want (%q, %q)", tc.mode, node.BodyClass(), node.SecondaryWrapperClass(), tc.body, tc.secondary)
		}
	}
}

func TestPrepareStageBannersDeduplicationAndUnrecognizedSemanticTag(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{ID: "sched", Title: "Cron Job", IconKey: "cloud_scheduler", ComponentKind: manifest.KindWorkload},
			{ID: "df", Title: "Transform", IconKey: "dataform", ComponentKind: manifest.KindWorkload},
			{ID: "vs", Title: "Vector Index", IconKey: "vertex_vector_search", ComponentKind: manifest.KindWorkload},
		},
		Views: []manifest.View{{
			ID:        manifest.SystemIndexViewID,
			Title:     "Overview",
			Archetype: manifest.ArchetypeStagePipeline,
			Placements: []manifest.Placement{
				{ComponentID: "missing_comp", Column: 0},
				{ComponentID: "sched", Column: 0},
				{ComponentID: "df", Column: 1},
				{ComponentID: "vs", Column: 2},
			},
			Edges: []manifest.Edge{{
				From:        "sched",
				To:          "df",
				Verb:        "triggers",
				SemanticTag: "custom_unrecognized_tag",
				FlowKind:    manifest.FlowRuntime,
			}},
		}},
	}
	doc := mustPrepare(t, m, reg)
	v := doc.Views[0]
	if len(v.StageBanners) != 3 {
		t.Fatalf("expected 3 deduplicated stage banners, got %+v", v.StageBanners)
	}
	if v.StageBanners[0].Label != "Stage 1 · Messaging" || v.StageBanners[1].Label != "Stage 2 · Pipelines & ETL" || v.StageBanners[2].Label != "Stage 3 · AI & ML" {
		t.Fatalf("unexpected banner labels: %+v", v.StageBanners)
	}
	if len(v.Edges) != 1 || v.Edges[0].SemanticTag != manifest.SemanticTagTraffic {
		t.Fatalf("expected unrecognized semantic tag normalized to %q, got %+v", manifest.SemanticTagTraffic, v.Edges)
	}
	if !slices.ContainsFunc(v.LegendItems, func(it PreparedLegendItem) bool { return it.CSSClass == manifest.SemanticTagTraffic }) {
		t.Fatalf("expected normalized traffic tag in view legend, got %+v", v.LegendItems)
	}

	for _, icon := range []string{"vertexai", "vertex_vector_search", "foundation_model", "vertex_search"} {
		if !isPassiveDatastoreIcon(icon) {
			t.Fatalf("expected %q to be classified as passive datastore icon", icon)
		}
	}
	roleChecks := map[string]string{
		"cloud_scheduler":   "async",
		"dataform":          "data",
		"dialogflow":        "ai",
		"document_ai":       "ai",
		"looker":            "data",
		"cloud_data_fusion": "data",
		"cloud_router":      "hybrid",
		"cloud_deploy":      "cicd",
		"managed_kafka":     "async",
	}
	for icon, wantRole := range roleChecks {
		if got := deriveRoleTag(manifest.Component{IconKey: icon}); got != wantRole {
			t.Fatalf("deriveRoleTag(%q) = %q, want %q", icon, got, wantRole)
		}
	}
}

func TestShortTailTokenUnificationClosesDeadZoneAndWidensRawName(t *testing.T) {
	// Tokens whose nbChunk <= maxNarrowNBChunkRunes (16) get wrapped in <span class="nb">.
	shortRendered := string(formatBreakableText("prefix_stem_v1"))
	if !strings.Contains(shortRendered, `<span class="nb">stem_v1</span>`) {
		t.Fatalf("expected short-tail token <=16 runes to wrap in nb span, got %q", shortRendered)
	}

	// Tokens of length 19, 20, 21 runes with short tail must trigger widening (closing the [19..21] dead zone)
	// and must not emit an overflowing narrow .nb span.
	tokens := []string{
		"abcdefghijklmnop_ab",   // 19 runes (16 + 1 + 2)
		"abcdefghijklmnopq_ab",  // 20 runes (17 + 1 + 2)
		"abcdefghijklmnopqr_ab", // 21 runes (18 + 1 + 2)
	}
	for _, tok := range tokens {
		prefix, nb, ok := splitShortTailToken(tok)
		if !ok {
			t.Fatalf("expected splitShortTailToken(%q) to match short-tail token", tok)
		}
		if utf8.RuneCountInString(nb) <= maxNarrowNBChunkRunes {
			t.Fatalf("expected %q nb chunk %q (>%d runes) to require card widening", tok, nb, maxNarrowNBChunkRunes)
		}
		if prefix+nb != tok {
			t.Fatalf("prefix %q + nb %q != %q", prefix, nb, tok)
		}
		if !isCardWide(tok, "", nil, nil) {
			t.Fatalf("expected isCardWide(%q) == true (closing [19..21] rune dead zone)", tok)
		}
		rendered := string(formatBreakableText(tok))
		if strings.Contains(rendered, `class="nb"`) {
			t.Fatalf("formatBreakableText(%q) = %q should not wrap >%d-rune chunk in .nb", tok, rendered, maxNarrowNBChunkRunes)
		}
	}

	if !isCardWide("Short Title", "abcdefghijklmnopq_ab", nil, nil) {
		t.Fatalf("expected isCardWide to inspect rawName and return true")
	}
	if _, _, ok := splitShortTailToken("datos_públicos_v1"); !ok {
		t.Fatalf("expected Unicode short-tail token to match splitShortTailToken")
	}
}

func TestHTMLSanitizeBadgeKindAndInlineCSSVars(t *testing.T) {
	if got := sanitizeCSSClassToken("  IAM "); got != "iam" {
		t.Fatalf("sanitizeCSSClassToken(IAM) = %q, want iam", got)
	}
	if got := sanitizeCSSClassToken(`sa" onclick="alert(1)`); got != "" {
		t.Fatalf("expected unsafe badge kind to sanitize to empty string, got %q", got)
	}

	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Containers: []manifest.Container{
			{ID: "box", Title: "Box", Kind: manifest.ContainerExposureZone},
		},
		Components: make([]manifest.Component, 0, 12),
		Views: []manifest.View{{
			ID:           manifest.SystemIndexViewID,
			Title:        "Vars",
			ContainerIDs: []string{"box"},
		}},
	}
	for i := range 12 {
		id := fmt.Sprintf("c%02d", i)
		badges := []manifest.ComponentBadge{{Kind: "iam", Label: "iam: editor"}}
		if i == 0 {
			badges = append(badges, manifest.ComponentBadge{Kind: "bad class\" injected", Label: "safe"})
		}
		m.Components = append(m.Components, manifest.Component{
			ID:            id,
			Title:         fmt.Sprintf("Svc %02d", i),
			IconKey:       "cloud_run",
			ComponentKind: manifest.KindWorkload,
			Badges:        badges,
		})
		m.Views[0].Placements = append(m.Views[0].Placements, manifest.Placement{
			ComponentID: id,
			ContainerID: "box",
			Column:      i,
		})
	}
	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	htmlStr := string(raw)
	if strings.Contains(htmlStr, `data-depth=`) {
		t.Fatalf("unexpected removed data-depth attribute in HTML")
	}
	if strings.Contains(htmlStr, `class="arch-box-header" data-container-id=`) {
		t.Fatalf("unexpected removed header data-container-id attribute in HTML")
	}
	if strings.Contains(htmlStr, `injected`) {
		t.Fatalf("unsafe Badge.Kind token leaked into HTML class attribute")
	}
	if !strings.Contains(htmlStr, `class="chip iam"`) {
		t.Fatalf("expected sanitized chip iam class in HTML")
	}
	if !strings.Contains(htmlStr, `style="--lane-cols:`) {
		t.Fatalf("expected inline --lane-cols CSS custom property on wrapped container")
	}
}

func TestPrepareChromeWorkDirIgnoresRelativeXDGCacheHome(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", ".cache")
	workDir, htmlPath, userDataDir, err := prepareChromeWorkDir([]byte("<html></html>"))
	if err != nil {
		t.Fatalf("prepareChromeWorkDir: %v", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	if !filepath.IsAbs(workDir) || !filepath.IsAbs(htmlPath) || !filepath.IsAbs(userDataDir) {
		t.Fatalf("expected absolute Chrome paths, got workDir=%q htmlPath=%q userDataDir=%q", workDir, htmlPath, userDataDir)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	relCachePrefix := filepath.Join(cwd, ".cache") + string(os.PathSeparator)
	if strings.HasPrefix(workDir, relCachePrefix) {
		t.Fatalf("relative XDG_CACHE_HOME should not be used, got workDir=%q", workDir)
	}
}

func makeRawPNGWithChunk(t *testing.T, img image.Image, extraChunkType string, extraChunkData []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	raw := buf.Bytes()
	if extraChunkType == "" {
		return raw
	}
	const afterIHDR = 33
	var out bytes.Buffer
	out.Write(raw[:afterIHDR])
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(extraChunkData)))
	out.Write(lenBuf[:])
	out.WriteString(extraChunkType)
	out.Write(extraChunkData)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(extraChunkType))
	_, _ = crc.Write(extraChunkData)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	out.Write(crcBuf[:])
	out.Write(raw[afterIHDR:])
	return out.Bytes()
}

func hasDecodeErrorIssue(issues []string) bool {
	return slices.ContainsFunc(issues, func(s string) bool {
		return strings.HasPrefix(s, "png_decode_error:")
	})
}

func TestPNGCheckIntegrityAndRoundedAspectRatioConsistency(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 640, 420))
	for y := range 420 {
		for x := range 640 {
			img.SetNRGBA(x, y, color.NRGBA{R: 248, G: 250, B: 252, A: 255})
		}
	}
	for y := 40; y < 380; y++ {
		for x := 40; x < 600; x++ {
			if (x+y)%5 == 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8((x * 3) % 220), G: uint8((y * 5) % 200), B: 210, A: 255})
			}
		}
	}
	validPNG := makeRawPNGWithChunk(t, img, "", nil)

	// 1. Truncated PNG missing IEND must fail.
	iendPos := bytes.LastIndex(validPNG, []byte("IEND"))
	if iendPos < 4 {
		t.Fatalf("IEND chunk not found in encoded PNG")
	}
	truncated := validPNG[:iendPos-4]
	if _, _, issues := InspectPNGBytes(truncated, nil); !hasDecodeErrorIssue(issues) {
		t.Fatalf("expected truncated PNG missing IEND to fail with png_decode_error, got %v", issues)
	}

	// 2. Corrupted IEND CRC must fail.
	badCRC := slices.Clone(validPNG)
	badCRC[len(badCRC)-1] ^= 0xff
	if _, _, issues := InspectPNGBytes(badCRC, nil); !hasDecodeErrorIssue(issues) {
		t.Fatalf("expected PNG with corrupted IEND CRC to fail with png_decode_error, got %v", issues)
	}

	// 3. 8-bit grayscale PNG with 16-bit tRNS sample > 255 must fail.
	grayImg := image.NewGray(image.Rect(0, 0, 32, 32))
	badTRNS := makeRawPNGWithChunk(t, grayImg, "tRNS", []byte{0x01, 0x00})
	if _, _, issues := InspectPNGBytes(badTRNS, nil); !hasDecodeErrorIssue(issues) {
		t.Fatalf("expected 8-bit grayscale PNG with tRNS > 255 to fail with png_decode_error, got %v", issues)
	}

	// 4. Rounded aspect ratio boundary consistency between pngcheck.go and geometry.go:
	// 7801/3000 = 2.60033... -> rounds to 2.600 (PASS in both)
	// 7802/3000 = 2.60066... -> rounds to 2.601 (FAIL in both)
	if issues := validatePNGDimensionsAndAR(7801, 3000, 0); len(issues) != 0 {
		t.Fatalf("expected 7801x3000 (rounded 2.600) to pass validatePNGDimensionsAndAR, got %v", issues)
	}
	anPass := newPNGRowAnalyzer(7801, 3000, nil, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, true)
	for _, iss := range anPass.buildIssues() {
		if strings.HasPrefix(iss, "aspect_ratio") {
			t.Fatalf("expected 7801x3000 to pass aspect_ratio in pngRowAnalyzer, got %q", iss)
		}
	}

	geoFail := validatePNGDimensionsAndAR(7802, 3000, 0)
	if len(geoFail) != 1 || !strings.Contains(geoFail[0], "aspect_ratio 2.601") {
		t.Fatalf("expected 7802x3000 to fail with aspect_ratio 2.601, got %v", geoFail)
	}
	anFail := newPNGRowAnalyzer(7802, 3000, nil, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, true)
	if !slices.Contains(anFail.buildIssues(), geoFail[0]) {
		t.Fatalf("pngRowAnalyzer AR issue mismatch: got %v, want %q", anFail.buildIssues(), geoFail[0])
	}
}

func TestGeometryFailuresApplyChecksAndScaleBoxesClamping(t *testing.T) {
	vr := normalizeViewReport(ViewReport{
		ID:            "v0",
		Status:        "PASS",
		ClippedTexts:  []string{"title_clipped"},
		OverflowTexts: []string{"badge_overflow"},
	})
	applyViewDimensionChecks(&vr)
	if vr.Status != "FAIL" {
		t.Fatalf("expected applyViewDimensionChecks to set Status=FAIL on 0x0 view with clipped/overflow text, got %q", vr.Status)
	}
	summary := summarizeGeometryFailures(&GeometryReport{Views: []ViewReport{vr}})
	if !strings.Contains(summary, "clipped=[title_clipped]") || !strings.Contains(summary, "overflow=[badge_overflow]") {
		t.Fatalf("summarizeGeometryFailures missing clipped/overflow details: %s", summary)
	}

	scaled := scaleBoxesToPNG([]Box{{ID: "b1", X: -10, Y: -5, Width: 50, Height: 25}}, 2.0, 2.0, 1000, 1000)
	if len(scaled) != 1 {
		t.Fatalf("expected 1 scaled box, got %d", len(scaled))
	}
	if scaled[0].X != 0 || scaled[0].Y != 0 || scaled[0].Width != 80 || scaled[0].Height != 40 {
		t.Fatalf("scaleBoxesToPNG negative clamp = %+v, want X=0 Y=0 Width=80 Height=40", scaled[0])
	}
}

type funcBrowserRunner func(ctx context.Context, req BrowserRenderRequest) (*BrowserOutput, error)

func (f funcBrowserRunner) Render(ctx context.Context, req BrowserRenderRequest) (*BrowserOutput, error) {
	return f(ctx, req)
}

func minimalValidManifestForRenderTest() *manifest.Manifest {
	return &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Metadata:      manifest.Metadata{GeneratedAt: "2026-01-01T00:00:00Z", Scopes: []string{"projects/p1"}},
		Components: []manifest.Component{
			{
				ID:            "app",
				Title:         "App Service",
				IconKey:       "cloud_run",
				ComponentKind: manifest.KindWorkload,
				ProjectID:     "p1",
				BackedBy:      []manifest.BackedResource{{URI: "//run/p1/app", AssetType: "run.googleapis.com/Service", ProjectID: "p1"}},
			},
		},
		Views: []manifest.View{{
			ID:         manifest.SystemIndexViewID,
			Title:      "Overview",
			Archetype:  manifest.ArchetypeLayeredFlow,
			AccentMode: manifest.AccentRuntime,
			Placements: []manifest.Placement{{ComponentID: "app", Column: 0}},
		}},
	}
}

func TestRenderFilenameSanitizationAndParseFormats(t *testing.T) {
	if got := safeViewPNGFilename(0, "../../etc/passwd"); got != "00-etc_passwd.png" {
		t.Fatalf("safeViewPNGFilename traversal = %q", got)
	}
	if got := safeViewPNGFilename(1, "..."); got != "01-view.png" {
		t.Fatalf("safeViewPNGFilename dots = %q", got)
	}
	if got := safeViewPNGFilename(2, "data-plane_v2"); got != "02-data-plane_v2.png" {
		t.Fatalf("safeViewPNGFilename normal = %q", got)
	}

	fmts, err := ParseFormats(" PDF, html , pdf , PNG ")
	if err != nil || !slices.Equal(fmts, []Format{FormatPDF, FormatHTML, FormatPNG}) {
		t.Fatalf("ParseFormats = (%v, %v), want [pdf html png]", fmts, err)
	}
	if _, err := ParseFormats("   "); err == nil {
		t.Fatalf("expected ParseFormats on empty string to fail")
	}
	if _, err := ParseFormats("svg"); err == nil {
		t.Fatalf("expected ParseFormats on unsupported format to fail")
	}
}

func TestRenderRejectsTraversalAndUsesFindRunner(t *testing.T) {
	reg := loadTestIcons(t)
	m := minimalValidManifestForRenderTest()

	t.Run("RejectsTraversalPNGFilenames", func(t *testing.T) {
		outDir := t.TempDir()
		_, err := Render(context.Background(), m, reg, RenderOptions{
			Formats:   []Format{FormatPNG},
			OutputDir: outDir,
			Runner: funcBrowserRunner(func(_ context.Context, req BrowserRenderRequest) (*BrowserOutput, error) {
				if err := req.OnPNG("../../evil.png", []byte("x"), nil); err != nil {
					return nil, err
				}
				return &BrowserOutput{Result: BrowserRenderResult{OK: true}}, nil
			}),
		})
		if err == nil || !strings.Contains(err.Error(), "invalid view PNG filename") {
			t.Fatalf("expected traversal filename error in OnPNG, got %v", err)
		}

		_, err = Render(context.Background(), m, reg, RenderOptions{
			Formats:   []Format{FormatPNG},
			OutputDir: outDir,
			Runner: funcBrowserRunner(func(_ context.Context, _ BrowserRenderRequest) (*BrowserOutput, error) {
				return &BrowserOutput{
					Result: BrowserRenderResult{OK: true},
					PNGs:   map[string][]byte{"../evil.png": []byte("x")},
				}, nil
			}),
		})
		if err == nil || !strings.Contains(err.Error(), "invalid view PNG filename") {
			t.Fatalf("expected traversal filename error in buffered PNGs, got %v", err)
		}
	})

	t.Run("FindRunnerHookAndFallbacks", func(t *testing.T) {
		outDir := t.TempDir()
		called := 0
		findErr := errors.New("chrome missing in test")
		findFn := func(_, _ string) (BrowserRunner, error) {
			called++
			return nil, findErr
		}
		if _, err := Render(context.Background(), m, reg, RenderOptions{
			Formats:    []Format{FormatPDF},
			OutputDir:  outDir,
			FindRunner: findFn,
		}); !errors.Is(err, findErr) {
			t.Fatalf("expected FindRunner error for PDF, got %v", err)
		}
		var warn bytes.Buffer
		summary, err := Render(context.Background(), m, reg, RenderOptions{
			Formats:       []Format{FormatHTML},
			OutputDir:     outDir,
			FindRunner:    findFn,
			WarningWriter: &warn,
		})
		if err != nil || summary.UsedChrome || summary.HTMLPath == "" {
			t.Fatalf("expected HTML-only fallback via FindRunner, got summary=%+v err=%v", summary, err)
		}
		if called != 2 {
			t.Fatalf("expected FindRunner invoked twice, got %d", called)
		}
	})
}

func TestRenderNonDestructiveStagingAndVerification(t *testing.T) {
	reg := loadTestIcons(t)
	m := minimalValidManifestForRenderTest()

	t.Run("NonDestructiveStreamingFailure", func(t *testing.T) {
		outDir := t.TempDir()
		viewsDir := filepath.Join(outDir, "views")
		if err := os.MkdirAll(viewsDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		existingPath := filepath.Join(viewsDir, "00-existing.png")
		if err := os.WriteFile(existingPath, []byte("keep-me"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		_, err := Render(context.Background(), m, reg, RenderOptions{
			Formats:   []Format{FormatPNG},
			OutputDir: outDir,
			Runner: funcBrowserRunner(func(_ context.Context, req BrowserRenderRequest) (*BrowserOutput, error) {
				if err := req.OnPNG("00-new.png", []byte("partial"), nil); err != nil {
					return nil, err
				}
				return nil, errors.New("simulated view 2 crash")
			}),
		})
		if err == nil {
			t.Fatalf("expected simulated crash error")
		}
		data, readErr := os.ReadFile(existingPath)
		if readErr != nil || string(data) != "keep-me" {
			t.Fatalf("expected existing PNG preserved after streaming failure, got data=%q err=%v", string(data), readErr)
		}
		if _, statErr := os.Stat(filepath.Join(viewsDir, "00-new.png")); !os.IsNotExist(statErr) {
			t.Fatalf("partial streamed PNG should not be committed to views/")
		}
		if matches, _ := filepath.Glob(filepath.Join(outDir, ".views-staging-*")); len(matches) != 0 {
			t.Fatalf("expected staging dir cleaned up, found %v", matches)
		}
	})

	t.Run("StreamedNilVRWithViewReportsStillVerifiesPNG", func(t *testing.T) {
		outDir := t.TempDir()
		_, err := Render(context.Background(), m, reg, RenderOptions{
			Formats:   []Format{FormatPNG},
			OutputDir: outDir,
			Runner: funcBrowserRunner(func(_ context.Context, req BrowserRenderRequest) (*BrowserOutput, error) {
				if err := req.OnPNG("00-system_index.png", []byte("not-a-valid-png"), nil); err != nil {
					return nil, err
				}
				return &BrowserOutput{
					Result: BrowserRenderResult{
						OK: true,
						ViewReports: []ViewReport{{
							ID:       manifest.SystemIndexViewID,
							Title:    "Overview",
							WidthPx:  1200,
							HeightPx: 800,
							Status:   "PASS",
						}},
					},
				}, nil
			}),
		})
		var gre *GeometryReportError
		if !errors.As(err, &gre) {
			t.Fatalf("expected GeometryReportError for corrupt streamed PNG with nil vr, got %v", err)
		}
	})

	t.Run("NonPNGGeometryReportAndConservationEnforcement", func(t *testing.T) {
		outDir := t.TempDir()
		failedCons := manifest.ConservationReport{Status: "FAIL", MissingPrimaryURIs: []string{"//missing/1"}}
		summary, err := Render(context.Background(), m, reg, RenderOptions{
			Formats:             []Format{FormatHTML},
			OutputDir:           outDir,
			WriteGeometryReport: true,
			Conservation:        &failedCons,
			Runner: funcBrowserRunner(func(_ context.Context, _ BrowserRenderRequest) (*BrowserOutput, error) {
				return &BrowserOutput{
					Result: BrowserRenderResult{
						OK:   true,
						HTML: "<html>ok</html>",
						ViewReports: []ViewReport{{
							ID:     manifest.SystemIndexViewID,
							Title:  "Overview",
							Status: "PASS",
						}},
					},
				}, nil
			}),
		})
		var gre *GeometryReportError
		if !errors.As(err, &gre) {
			t.Fatalf("expected GeometryReportError for failing conservation on HTML-only render, got %v", err)
		}
		if summary == nil || summary.GeometryPath == "" {
			t.Fatalf("expected geometry_report.json written on non-PNG render, got summary=%+v", summary)
		}
		if _, statErr := os.Stat(summary.GeometryPath); statErr != nil {
			t.Fatalf("expected geometry_report.json on disk: %v", statErr)
		}
	})
}

func TestRouterJSInvariantsWithNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available on PATH")
	}
	jsBytes, readErr := embeddedAssets.ReadFile("assets/router.js")
	if readErr != nil {
		t.Fatalf("read embedded router.js: %v", readErr)
	}
	routerJS := string(jsBytes)
	const hookTarget = "window.__GCP_ARCH_RENDER_PROMISE__ = runRouter();"
	if !strings.Contains(routerJS, hookTarget) {
		t.Fatalf("router.js missing expected bootstrap line %q", hookTarget)
	}
	harness := strings.Replace(routerJS, hookTarget, `globalThis.__T__ = {
		AUDIT_PADS,
		PILL_PASSES,
		computeHorizPortSortKey,
		computeVertPortSortKey,
		compareTupleKeys,
		segOutsideCommonProjects,
		tryReclaimGroup,
		buildHorizontalJumperPath,
		sideFacingPoint
	};`, 1)

	script := `
globalThis.window = globalThis;
globalThis.document = {
	readyState: 'complete',
	querySelectorAll: () => [],
	createElement: () => ({
		getContext: () => ({ font: '', measureText: s => ({ width: String(s).length * 6 }) })
	})
};
` + harness + `
const T = globalThis.__T__;
const assert = (cond, msg) => { if (!cond) { console.error('FAIL:', msg); process.exit(1); } };

// 1. PILL_PASSES[4].segPad must strictly exceed AUDIT_PADS.seg.
assert(T.AUDIT_PADS && T.AUDIT_PADS.seg === 3 && T.AUDIT_PADS.arrow === 1.5 && T.AUDIT_PADS.border === 4.5, 'AUDIT_PADS mismatch');
assert(T.PILL_PASSES[4].segPad > T.AUDIT_PADS.seg, 'PILL_PASSES[4].segPad must exceed AUDIT_PADS.seg');

// 2. Strict weak ordering for port sort keys across tricky coordinates.
const box = { left: 100, right: 300, top: 100, bottom: 220, cx: 200, cy: 160 };
const pts = [];
for (const cx of [20, 80, 99, 100, 150, 200, 300, 301, 350, 420]) {
	for (const cy of [40, 79, 80, 99, 100, 120, 127, 128, 160, 220, 221, 260, 267, 268, 340]) {
		pts.push({ entry: { idx: pts.length, isOut: pts.length % 2 === 0 }, o: { cx, cy } });
	}
}
for (const side of ['top', 'bottom']) {
	const keys = pts.map(p => T.computeHorizPortSortKey(p.entry, p.o, side, box));
	for (let i = 0; i < keys.length; i++) {
		assert(T.compareTupleKeys(keys[i], keys[i]) === 0, 'horiz reflexivity failed');
	}
	const sorted = keys.map((k, i) => ({ k, i })).sort((a, b) => T.compareTupleKeys(a.k, b.k));
	for (let i = 0; i + 1 < sorted.length; i++) {
		assert(T.compareTupleKeys(sorted[i].k, sorted[i + 1].k) < 0, 'horiz strict total order failed');
	}
}
for (const side of ['left', 'right']) {
	const keys = pts.map(p => T.computeVertPortSortKey(p.entry, p.o, side, box));
	const sorted = keys.map((k, i) => ({ k, i })).sort((a, b) => T.compareTupleKeys(a.k, b.k));
	for (let i = 0; i + 1 < sorted.length; i++) {
		assert(T.compareTupleKeys(sorted[i].k, sorted[i + 1].k) < 0, 'vert strict total order failed');
	}
}

// 3. segOutsideCommonProjects must reject a segment whose midpoint is inside pb but endpoint is outside.
const projBox = [{ left: 100, right: 300, top: 100, bottom: 300 }];
assert(T.segOutsideCommonProjects(projBox, 50, 200, 250, 200) === true, 'endpoint outside left must be rejected even when midpoint (150,200) is inside');
assert(T.segOutsideCommonProjects(projBox, 120, 200, 280, 200) === false, 'segment wholly inside project must pass');

// 4. tryReclaimGroup must NOT delete an already-placed multi-edge pill with extraneous edges outside groupSet.
const pillCtx = {
	placedPills: [{ edgeIndices: [0, 1, 2], x: 10, y: 10, w: 40, h: 16 }],
	activeEdges: [],
	routedPaths: []
};
const reclaimed = T.tryReclaimGroup(pillCtx, [0, 1], 'dst');
assert(reclaimed === false, 'tryReclaimGroup must refuse partial overlap with multi-edge pill');
assert(pillCtx.placedPills.length === 1 && pillCtx.placedPills[0].edgeIndices.length === 3, 'existing multi-edge pill must remain intact');

// 5. buildHorizontalJumperPath must render bridges for adjacent vertical wires spaced 8px apart (LANE_STEP).
const vSegs = [
	{ x1: 100, minY: 0, maxY: 200, routeIdx: 1, bundleId: null },
	{ x1: 108, minY: 0, maxY: 200, routeIdx: 2, bundleId: null }
];
const jumper = T.buildHorizontalJumperPath({ x: 50, y: 100 }, { x: 200, y: 100 }, vSegs, 0, null);
assert(jumper && (jumper.d.match(/ A /g) || []).length === 2, 'expected 2 bridge arcs for 8px-spaced vertical wires, got: ' + (jumper && jumper.d));

// 6. sideFacingPoint directly above/below card returns top/bottom.
assert(T.sideFacingPoint({ cx: 200, cy: 50 }, box) === 'top', 'directly above box should return top');
assert(T.sideFacingPoint({ cx: 200, cy: 280 }, box) === 'bottom', 'directly below box should return bottom');
`

	tmpScript := filepath.Join(t.TempDir(), "check_router.js")
	if err := os.WriteFile(tmpScript, []byte(script), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cmd := exec.Command(nodeBin, tmpScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node router.js invariant check failed: %v\n%s", err, string(out))
	}
}

func TestHeadlessChromeCSSWideLaneChipsAndSVGAlignment(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Containers: []manifest.Container{
			{ID: "zone", Title: "App Zone", Kind: manifest.ContainerExposureZone},
		},
		Components: []manifest.Component{
			{
				ID: "c_norm", Title: "Normal Card", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, SubRank: 0,
				Badges: []manifest.ComponentBadge{{Kind: "iam", Label: "iam: editor"}, {Kind: "custombadge", Label: "custom"}},
			},
			{
				ID: "c_wide1", Title: "abcdefghijklmnopq_ab", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, SubRank: 1,
			},
			{
				ID: "c_wide2", Title: "VeryLongUnbreakableServiceIdentifierNameThatTriggersExtraWideCard", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, SubRank: 2,
			},
			{
				ID: "db", Title: "Primary DB", IconKey: "cloud_sql", ComponentKind: manifest.KindWorkload,
			},
		},
		Views: []manifest.View{{
			ID:           manifest.SystemIndexViewID,
			Title:        "Mixed Wide Lane",
			ContainerIDs: []string{"zone"},
			Placements: []manifest.Placement{
				{ComponentID: "c_norm", ContainerID: "zone", Column: 0},
				{ComponentID: "c_wide1", ContainerID: "zone", Column: 0},
				{ComponentID: "c_wide2", ContainerID: "zone", Column: 0},
				{ComponentID: "db", ContainerID: "zone", Column: 1},
			},
			Edges: []manifest.Edge{
				{From: "c_norm", To: "db", Verb: "queries", FlowKind: manifest.FlowRuntime, SemanticTag: manifest.SemanticTagData},
				{From: "c_wide1", To: "db", Verb: "queries", FlowKind: manifest.FlowRuntime, SemanticTag: manifest.SemanticTagData},
				{From: "c_wide2", To: "db", Verb: "queries", FlowKind: manifest.FlowRuntime, SemanticTag: manifest.SemanticTagData},
			},
		}},
	}

	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type probe struct {
		OK          bool    `json:"ok"`
		NormW       float64 `json:"normW"`
		Wide1W      float64 `json:"wide1W"`
		Wide2W      float64 `json:"wide2W"`
		IAMBg       string  `json:"iamBg"`
		CustomBg    string  `json:"customBg"`
		SVGStyleW   string  `json:"svgStyleW"`
		SVGStyleH   string  `json:"svgStyleH"`
		StageDeltaX float64 `json:"stageDeltaX"`
		StageDeltaY float64 `json:"stageDeltaY"`
	}
	got := evalRoutedPage[probe](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const card = id => document.querySelector('.arch-card[data-component-id="' + id + '"]');
		const stage = document.querySelector('.diagram-stage');
		const svg = stage.querySelector('svg.connector-layer');
		const sr = stage.getBoundingClientRect();
		const svgr = svg.getBoundingClientRect();
		const iamChip = document.querySelector('.chip.iam');
		const customChip = document.querySelector('.chip.custombadge');
		return {
			ok: r.ok,
			normW: Math.round(card('c_norm').getBoundingClientRect().width),
			wide1W: Math.round(card('c_wide1').getBoundingClientRect().width),
			wide2W: Math.round(card('c_wide2').getBoundingClientRect().width),
			iamBg: iamChip ? getComputedStyle(iamChip).backgroundColor : '',
			customBg: customChip ? getComputedStyle(customChip).backgroundColor : '',
			svgStyleW: svg.style.width,
			svgStyleH: svg.style.height,
			stageDeltaX: Math.abs((sr.left + stage.clientLeft) - svgr.left),
			stageDeltaY: Math.abs((sr.top + stage.clientTop) - svgr.top)
		};
	})`)
	if !got.OK {
		t.Fatalf("expected clean layout on mixed wide lane, got %+v", got)
	}
	if got.NormW != 372 || got.Wide1W != 372 || got.Wide2W != 372 {
		t.Fatalf("expected mixed wide lane cards all 372px (no specificity inversion), got norm=%v wide1=%v wide2=%v", got.NormW, got.Wide1W, got.Wide2W)
	}
	if got.IAMBg != "rgb(254, 243, 199)" {
		t.Fatalf("expected .chip.iam background rgb(254, 243, 199), got %q", got.IAMBg)
	}
	if got.CustomBg != "rgb(241, 245, 249)" {
		t.Fatalf("expected default .chip background rgb(241, 245, 249), got %q", got.CustomBg)
	}
	if got.SVGStyleW == "" || got.SVGStyleH == "" {
		t.Fatalf("expected explicit svg.style.width/height, got %q x %q", got.SVGStyleW, got.SVGStyleH)
	}
	if got.StageDeltaX > 0.5 || got.StageDeltaY > 0.5 {
		t.Fatalf("expected 0px border drift between stage content box and SVG layer, got dx=%v dy=%v", got.StageDeltaX, got.StageDeltaY)
	}
}

func TestHeadlessChromeCrossTextNodeWbrOrphanAudit(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	m := minimalValidManifestForRenderTest()
	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	// Replace card title with a token split across two text nodes by <wbr> that forces an orphan 2-char wrap.
	const marker = `<div class="arch-card-title">App Service</div>`
	const forced = `<div class="arch-card-title" style="overflow-wrap:normal;max-width:130px;">very_long_prefix_name_<wbr>ab</div>`
	if !bytes.Contains(raw, []byte(marker)) {
		t.Fatalf("expected title marker %q in HTML", marker)
	}
	mutated := bytes.Replace(raw, []byte(marker), []byte(forced), 1)

	type auditRes struct {
		OK        bool     `json:"ok"`
		HasOrphan bool     `json:"hasOrphan"`
		Kinds     []string `json:"kinds"`
		Overflows []string `json:"overflows"`
	}
	got := evalRoutedPage[auditRes](t, chromePath, mutated, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => ({
		ok: r.ok,
		hasOrphan: (r.collisions || []).some(c => c.kind === 'text_orphan_wrap'),
		kinds: (r.collisions || []).map(c => c.kind),
		overflows: (r.view_reports && r.view_reports[0] && r.view_reports[0].overflow_texts) || []
	}))`)
	if got.OK || !got.HasOrphan {
		t.Fatalf("expected cross-text-node <wbr> orphan wrap to be flagged as text_orphan_wrap, got %+v", got)
	}
}
