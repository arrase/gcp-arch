package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/arrase/gcp-arch/internal/manifest"
)

func layoutComp(id string) manifest.Component {
	return manifest.Component{
		ID: id, Title: id, IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "p",
		BackedBy: []manifest.BackedResource{{URI: "//u/" + id, AssetType: "t", ProjectID: "p"}},
	}
}

func layoutManifest(containers []manifest.Container, views ...manifest.View) *manifest.Manifest {
	m := &manifest.Manifest{SchemaVersion: manifest.SchemaVersion, Containers: containers, Views: views}
	seen := map[string]bool{}
	for _, v := range views {
		for _, p := range v.Placements {
			if !seen[p.ComponentID] {
				seen[p.ComponentID] = true
				m.Components = append(m.Components, layoutComp(p.ComponentID))
			}
		}
	}
	return m
}

func runtimeEdge(from, to string) manifest.Edge {
	return manifest.Edge{From: from, To: to, Verb: "call", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceInferred, InferenceRationale: "r"}
}

var nested7LevelContainers = []manifest.Container{
	{ID: "org", Title: "acme.example", Kind: manifest.ContainerOrg, OrderHint: 10},
	{ID: "fld", Title: "prod-folder", Kind: manifest.ContainerFolder, ParentContainerID: "org", OrderHint: 20},
	{ID: "proj", Title: "host-proj", Kind: manifest.ContainerProject, ParentContainerID: "fld", OrderHint: 30},
	{ID: "vpc", Title: "vpc-enterprise-hub", Kind: manifest.ContainerVPC, ParentContainerID: "proj", OrderHint: 40, Badges: []string{"Shared VPC (2 svc projects)"}},
	{ID: "reg", Title: "europe-west1", Kind: manifest.ContainerRegion, ParentContainerID: "vpc", OrderHint: 50},
	{ID: "sub_priv", Title: "sub-private", Kind: manifest.ContainerSubnet, Exposure: "PRIVATE", ParentContainerID: "reg", OrderHint: 65},
	{ID: "gke", Title: "gke-prod", Kind: manifest.ContainerGKECluster, Exposure: "PRIVATE", ParentContainerID: "sub_priv", OrderHint: 70},
	{ID: "psa", Title: "Private Service Access", Kind: manifest.ContainerPSAZone, Exposure: "PSA", ParentContainerID: "vpc", OrderHint: 75},
}

func TestPrepareSevenLevelHierarchyAndSkippedAncestors(t *testing.T) {
	reg := loadTestIcons(t)
	vFull := manifest.View{
		ID: manifest.SystemIndexViewID, Title: "Overview", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		ContainerIDs: []string{"org", "fld", "proj", "vpc", "reg", "sub_priv", "gke", "psa"},
		Placements: []manifest.Placement{
			{ComponentID: "app", ContainerID: "gke", Column: 2},
			{ComponentID: "db", ContainerID: "psa", Column: 4},
		},
		Edges: []manifest.Edge{runtimeEdge("app", "db")},
	}
	vSkip := manifest.View{
		ID: "skip_level", Title: "Skipped", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "gke"},
		Placements: []manifest.Placement{
			{ComponentID: "app", ContainerID: "gke", Column: 0},
			{ComponentID: "db", ContainerID: "proj", Column: 1},
		},
		Edges: []manifest.Edge{runtimeEdge("app", "db")},
	}
	m := layoutManifest(nested7LevelContainers, vFull, vSkip)
	m.ExcludedResources = []manifest.ExcludedResource{{
		URI: "//logging.googleapis.com/projects/p/sinks/_Default", AssetType: "logging.googleapis.com/LogSink",
		ProjectID: "p", Reason: "Default sink omitted",
	}}

	doc := mustPrepare(t, m, reg)

	// Verify 7-level depth reaches Depth == 7 for gke inside org > fld > proj > vpc > reg > sub_priv > gke.
	var findDepth func(nodes []PreparedContainerNode, target string) int
	findDepth = func(nodes []PreparedContainerNode, target string) int {
		for _, n := range nodes {
			if n.ID == target {
				return n.Depth
			}
			if d := findDepth(n.Children, target); d > 0 {
				return d
			}
			if d := findDepth(n.PrimaryChildren, target); d > 0 {
				return d
			}
			if d := findDepth(n.SecondaryChildren, target); d > 0 {
				return d
			}
		}
		return 0
	}
	if got := findDepth(doc.Views[0].RootContainers, "gke"); got != 7 {
		t.Fatalf("expected 7-level container depth for gke, got %d", got)
	}
	// Verify skipped intermediate containers still nest gke at Depth == 2 directly under proj.
	if got := findDepth(doc.Views[1].RootContainers, "gke"); got != 2 {
		t.Fatalf("expected skipped-level container depth 2 for gke under proj, got %d", got)
	}

	htmlBytes, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	s := string(htmlBytes)
	if !strings.Contains(s, "Excluded (1)") || !strings.Contains(s, "Default sink omitted") {
		t.Fatalf("expected excluded_resources footnote on views[0]")
	}
	if !strings.Contains(s, `data-exposure="private"`) || !strings.Contains(s, `data-exposure="psa"`) {
		t.Fatalf("expected lowercase-normalized data-exposure attributes in HTML")
	}
}

func TestPrepareFullMembersAndSemanticStageBanners(t *testing.T) {
	reg := loadTestIcons(t)
	var members []string
	for i := 1; i <= 20; i++ {
		members = append(members, fmt.Sprintf("build-trigger-%02d", i))
	}
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{
				ID: "cohort_triggers", Title: "Cloud Build Triggers", IconKey: "cloud_build",
				ComponentKind: manifest.KindCohort, ProjectID: "p", Members: members,
				ServiceProjectID: "svc-storefront",
				BackedBy:         []manifest.BackedResource{{URI: "//cb/t1", AssetType: "cloudbuild.googleapis.com/BuildTrigger", ProjectID: "p"}},
			},
			{
				ID: "df_etl", Title: "CDC Dataflow Job", IconKey: "dataflow",
				ComponentKind: manifest.KindPipeline, ProjectID: "p",
				BackedBy: []manifest.BackedResource{{URI: "//df/j1", AssetType: "dataflow.googleapis.com/Job", ProjectID: "p"}},
			},
			{
				ID: "vertex_llm", Title: "Vertex Endpoint", IconKey: "vertexai",
				ComponentKind: manifest.KindPipeline, ProjectID: "p",
				BackedBy: []manifest.BackedResource{{URI: "//aiplatform/ep1", AssetType: "aiplatform.googleapis.com/Endpoint", ProjectID: "p"}},
			},
		},
		Views: []manifest.View{
			{
				ID: manifest.SystemIndexViewID, Title: "Overview", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentMixed,
				Placements: []manifest.Placement{
					{ComponentID: "cohort_triggers", Column: 1},
					{ComponentID: "df_etl", Column: 3},
					{ComponentID: "vertex_llm", Column: 4},
				},
				Edges: []manifest.Edge{
					{From: "cohort_triggers", To: "df_etl", Verb: "deploys pipeline", FlowKind: manifest.FlowCICD, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
					{From: "df_etl", To: "vertex_llm", Verb: "streams features", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
				},
			},
			{
				ID: "data_ai_pipeline", Title: "Data & AI Pipeline", Archetype: manifest.ArchetypeStagePipeline, AccentMode: manifest.AccentRuntime,
				Placements: []manifest.Placement{
					{ComponentID: "df_etl", Column: 0},
					{ComponentID: "vertex_llm", Column: 1},
				},
				Edges: []manifest.Edge{
					{From: "df_etl", To: "vertex_llm", Verb: "streams features", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
				},
			},
		},
	}

	doc := mustPrepare(t, m, reg)
	if len(doc.Views[0].StageBanners) != 0 {
		t.Fatalf("expected zero stage banners on ArchetypeLayeredFlow, got %+v", doc.Views[0].StageBanners)
	}
	if got := doc.Views[1].StageBanners; len(got) != 2 || !strings.Contains(got[0].Label, "Pipelines & ETL") || !strings.Contains(got[1].Label, "AI & ML") {
		t.Fatalf("unexpected semantic stage banners: %+v", got)
	}

	htmlBytes, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	htmlStr := string(htmlBytes)
	for _, mem := range members {
		if !strings.Contains(htmlStr, mem) {
			t.Fatalf("cohort member %q was truncated/omitted from HTML", mem)
		}
	}
	if strings.Contains(htmlStr, "+17 more") || strings.Contains(htmlStr, "more)") {
		t.Fatalf("unexpected cohort truncation marker in HTML")
	}
	if !strings.Contains(htmlStr, "svc-storefront") {
		t.Fatalf("expected service_project_id chip in HTML")
	}
}

func TestPrepareTransversalPanelFilteringAndSuppressedSummary(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			layoutComp("svc_a"),
			layoutComp("svc_b"),
		},
		TransversalItems: []manifest.TransversalItem{
			{ID: "tr_sa_a", Category: "IAM_SA", AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa-a", ProjectID: "p", AttachedNodeIDs: []string{"svc_a"}},
			{ID: "tr_kms_b", Category: "KMS", AssetType: "cloudkms.googleapis.com/CryptoKey", DisplayName: "kms-b", ProjectID: "p", AttachedNodeIDs: []string{"svc_b"}},
		},
		SuppressedPlumbingCounts: map[string]int{
			"compute.googleapis.com/Route": 6,
		},
		Views: []manifest.View{
			{
				ID: manifest.SystemIndexViewID, Title: "Overview", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				IncludeTransversalPanel: true,
				Placements:              []manifest.Placement{{ComponentID: "svc_a", Column: 1}, {ComponentID: "svc_b", Column: 2}},
				Edges:                   []manifest.Edge{runtimeEdge("svc_a", "svc_b")},
			},
			{
				ID: "detail_a", Title: "Detail A", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				IncludeTransversalPanel: true,
				Placements:              []manifest.Placement{{ComponentID: "svc_a", Column: 1}},
			},
		},
	}

	doc := mustPrepare(t, m, reg)
	if doc.Views[0].TransversalCount != 2 || doc.Views[0].SuppressedTotal != 6 {
		t.Fatalf("view 0 transversal/suppressed mismatch: count=%d suppressed=%d", doc.Views[0].TransversalCount, doc.Views[0].SuppressedTotal)
	}
	if doc.Views[1].TransversalCount != 1 || doc.Views[1].TransversalGroups[0].Items[0].DisplayName != "sa-a" {
		t.Fatalf("detail view should filter transversal items to placed nodes: %+v", doc.Views[1].TransversalGroups)
	}
}

func evalRoutedPage[T any](t *testing.T, chromePath string, html []byte, expr string) T {
	t.Helper()
	htmlPath := filepath.Join(t.TempDir(), "page.html")
	if err := os.WriteFile(htmlPath, html, 0o600); err != nil {
		t.Fatalf("write page: %v", err)
	}
	opts := append(slices.Clone(chromedp.DefaultExecAllocatorOptions[:]),
		chromedp.ExecPath(chromePath),
		chromedp.UserDataDir(t.TempDir()),
		chromedp.Flag("headless", "new"),
		chromedp.DisableGPU,
	)
	if needsNoSandbox() {
		opts = append(opts, chromedp.NoSandbox)
	}
	runCtx, cancelTimeout := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancelTimeout()
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(runCtx, opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	if err := chromedp.Do(ctx, chromedp.Navigate((&url.URL{Scheme: "file", Path: htmlPath}).String())); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	out, err := chromedp.Run(ctx, chromedp.Evaluate[T](expr, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	return out
}

func TestHeadlessChromeNestedFlexboxContainerStyling(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	v := manifest.View{
		ID: "vpc_nested", Title: "Nested Flexbox Containers", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		ContainerIDs: []string{"org", "fld", "proj", "vpc", "reg", "sub_priv", "gke", "psa"},
		Placements: []manifest.Placement{
			{ComponentID: "app", ContainerID: "gke", Column: 2},
			{ComponentID: "db", ContainerID: "psa", Column: 4},
		},
		Edges: []manifest.Edge{runtimeEdge("app", "db")},
	}
	raw, err := BuildHTML(layoutManifest(nested7LevelContainers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type styles struct {
		OK        bool   `json:"ok"`
		VPCBorder string `json:"vpcBorder"`
		PSABorder string `json:"psaBorder"`
		GKEBg     string `json:"gkeBg"`
		Depth     int    `json:"depth"`
	}
	got := evalRoutedPage[styles](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const box = id => document.querySelector('.arch-box[data-container-id="' + id + '"]');
		const s = id => getComputedStyle(box(id));
		let depth = 0;
		for (let p = box('gke'); p; p = p.parentElement) {
			if (p.classList && p.classList.contains('arch-box')) depth++;
		}
		return {
			ok: r.ok,
			vpcBorder: s('vpc').borderTopStyle,
			psaBorder: s('psa').borderTopStyle,
			gkeBg: s('gke').backgroundColor,
			depth
		};
	})`)
	if !got.OK || got.VPCBorder != "solid" || got.PSABorder != "dashed" || got.Depth != 7 || got.GKEBg != "rgb(239, 246, 255)" {
		t.Fatalf("nested flexbox styling mismatch: %+v", got)
	}
}

func TestHeadlessChromeCollisionKeepsConnectorsInStandaloneHTML(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	raw, err := BuildHTML(buildBipartiteManifest(2, 2), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	blocker := `<article class="arch-card" data-component-id="blocker" style="position:absolute;left:20px;top:20px;width:240px;height:140px;z-index:9;">Blocker</article>`
	collided := bytes.Replace(raw, []byte(`<svg class="connector-layer"></svg>`), []byte(`<svg class="connector-layer"></svg>`+blocker), 1)

	type result struct {
		OK         bool   `json:"ok"`
		Collisions int    `json:"collisions"`
		Layers     int    `json:"layers"`
		Strokes    int    `json:"strokes"`
		Routed     string `json:"routed"`
	}
	got := evalRoutedPage[result](t, chromePath, collided, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => ({
		ok: r.ok, collisions: r.collisions.length,
		layers: document.querySelectorAll('svg.connector-layer').length,
		strokes: document.querySelectorAll('svg.connector-layer line, svg.connector-layer path').length,
		routed: document.documentElement.dataset.gcpArchRouted || ''}))`)
	if got.OK || got.Collisions == 0 || got.Layers != 1 || got.Strokes == 0 || got.Routed != "" {
		t.Fatalf("collided standalone page must keep routed connectors and still report ok:false: %+v", got)
	}
}

func TestHeadlessChromePrintScaleFitsWideContent(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	raw, err := BuildHTML(buildBipartiteManifest(2, 2), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	wide := bytes.Replace(raw, []byte("</head>"), []byte("<style>.diagram-stage{min-width:1500px}</style></head>"), 1)

	out, err := (&ChromeDPRunner{ChromePath: chromePath}).Render(context.Background(), BrowserRenderRequest{HTML: wide, WantHTML: true, WantPNG: true, WantPDF: true})
	if err != nil {
		t.Fatalf("render wide layout: %v", err)
	}
	rect := out.Result.ViewRects[0]
	if rect.Width < 1500 {
		t.Fatalf("view rect must cover the full content width, got %.1f", rect.Width)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out.PNGs["00-k_2_2.png"]))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if cfg.Width != int(math.Round(rect.Width*maxRasterScale)) {
		t.Fatalf("PNG width = %d, want %.1fx view rect width %.1f", cfg.Width, maxRasterScale, rect.Width)
	}
	match := regexp.MustCompile(`--print-scale:\s*([0-9.]+)`).FindStringSubmatch(out.Result.HTML)
	if match == nil {
		t.Fatalf("expected --print-scale on a sheet wider than 1060px")
	}
	scale, _ := strconv.ParseFloat(match[1], 64)
	if wantMax := 1060 / rect.Width; scale > wantMax+0.0001 || scale < wantMax-0.02 {
		t.Fatalf("--print-scale = %v, want ~1060/%.1f = %.4f", scale, rect.Width, wantMax)
	}
	if !strings.Contains(out.Result.HTML, "--print-frame-w:") || !strings.Contains(out.Result.HTML, "--print-frame-h:") {
		t.Fatalf("expected --print-frame-w and --print-frame-h on .print-page")
	}
	if pages := countPDFPages(out.PDF); pages != 1 {
		t.Fatalf("scaled wide view must print on exactly 1 page, got %d", pages)
	}
}

func TestHeadlessChromeTextSelectorCoverage(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Metadata:      manifest.Metadata{GeneratedAt: "2026-11-26T00:00:00Z", Scopes: []string{"projects/p"}},
		Containers: []manifest.Container{
			{ID: "proj_p", Title: "Project p", Kind: manifest.ContainerProject},
		},
		Components: []manifest.Component{
			{
				ID: "src", Title: "Source Service", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "p",
				InlineMeta: []manifest.InlineMeta{{Label: "Key", Value: "very-long-inline-meta-value-for-overflow-check"}},
				BackedBy:   []manifest.BackedResource{{URI: "//u/src", AssetType: "run.googleapis.com/Service", ProjectID: "p"}},
			},
			{
				ID: "dst", Title: "Destination DB", IconKey: "cloud_sql", ComponentKind: manifest.KindDatastore, ProjectID: "p",
				BackedBy: []manifest.BackedResource{{URI: "//u/dst", AssetType: "sqladmin.googleapis.com/Instance", ProjectID: "p"}},
			},
		},
		TransversalItems: []manifest.TransversalItem{
			{ID: "tr_sa", Category: "IAM_SA", AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa@p.iam", ProjectID: "p", AttachedNodeIDs: []string{"src"}},
		},
		SuppressedPlumbingCounts: map[string]int{"compute.googleapis.com/Route": 3},
		Views: []manifest.View{
			{
				ID: manifest.SystemIndexViewID, Title: "Overview", Archetype: manifest.ArchetypeStagePipeline, AccentMode: manifest.AccentRuntime,
				IncludeTransversalPanel: true,
				ContainerIDs:            []string{"proj_p"},
				Placements: []manifest.Placement{
					{ComponentID: "src", ContainerID: "proj_p", Column: 0, OffPageRefs: []manifest.OffPageRef{{TargetViewID: "detail_v", Label: "To detail_v", Direction: "OUT"}}},
					{ComponentID: "dst", ContainerID: "proj_p", Column: 1},
				},
				Edges: []manifest.Edge{runtimeEdge("src", "dst")},
			},
			{
				ID: "detail_v", Title: "Detail", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				ContainerIDs: []string{"proj_p"},
				Placements: []manifest.Placement{
					{ComponentID: "src", ContainerID: "proj_p", Column: 0},
					{ComponentID: "dst", ContainerID: "proj_p", Column: 1},
				},
				Edges: []manifest.Edge{runtimeEdge("src", "dst")},
			},
		},
	}

	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	runner := &ChromeDPRunner{ChromePath: chromePath}

	for _, sel := range []string{
		".stage-banner",
		".box-kind-pill",
		".arch-card-meta-value",
		".off-page-pill",
		".gov-footer",
		".view-footnote-item",
	} {
		t.Run(sel, func(t *testing.T) {
			css := fmt.Sprintf(`<style>%s{display:block;max-width:24px;overflow:hidden;white-space:nowrap;text-overflow:ellipsis;}</style></head>`, sel)
			injected := bytes.Replace(raw, []byte("</head>"), []byte(css), 1)
			_, err := runner.Render(context.Background(), BrowserRenderRequest{HTML: injected})
			var colErr *LayoutCollisionError
			if !errors.As(err, &colErr) {
				t.Fatalf("expected *LayoutCollisionError for %s truncation, got %v", sel, err)
			}
			if !strings.Contains(colErr.Error(), "text_ellipsis") && !strings.Contains(colErr.Error(), "text_overflow") {
				t.Fatalf("expected text_ellipsis/text_overflow for %s, got: %v", sel, colErr)
			}
		})
	}
}

func TestHeadlessChromeSourceFanOutZeroUnplacedPills(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	// 1 source node fanning out 10 identical-verb edges to 10 target nodes in a single lane.
	comps := []manifest.Component{layoutComp("hub")}
	placements := []manifest.Placement{{ComponentID: "hub", Column: 0}}
	var edges []manifest.Edge
	for i := range 10 {
		tid := fmt.Sprintf("target_%02d", i)
		comps = append(comps, layoutComp(tid))
		placements = append(placements, manifest.Placement{ComponentID: tid, Column: 1})
		edges = append(edges, manifest.Edge{
			From: "hub", To: tid, Verb: "Dispatches", FlowKind: manifest.FlowRuntime,
			SemanticTag: "async", Provenance: manifest.ProvenanceInferred, InferenceRationale: "fanout",
		})
	}
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components:    comps,
		Views: []manifest.View{{
			ID: manifest.SystemIndexViewID, Title: "Source Fan-Out", Archetype: manifest.ArchetypeLayeredFlow,
			AccentMode: manifest.AccentRuntime, Placements: placements, Edges: edges,
		}},
	}

	outDir := t.TempDir()
	summary, err := Render(context.Background(), m, reg, RenderOptions{
		Formats:    []Format{FormatPNG, FormatHTML},
		OutputDir:  outDir,
		ChromePath: chromePath,
	})
	if err != nil {
		t.Fatalf("Render source fan-out failed: %v", err)
	}
	if summary.GeometryReport == nil || !summary.GeometryReport.AllPass() {
		t.Fatalf("expected GeometryReport AllPass, got %+v", summary.GeometryReport)
	}
	vr := summary.GeometryReport.Views[0]
	if len(vr.UnplacedLabels) != 0 {
		t.Fatalf("expected 0 unplaced_labels, got %v", vr.UnplacedLabels)
	}
	if len(vr.LabelBoxes) == 0 {
		t.Fatalf("expected placed/bundled LabelBoxes, got 0")
	}
}

func TestHeadlessChromeARFailureReturnsGeometryReportError(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	m := buildBipartiteManifest(1, 1)

	runner := &ChromeDPRunner{ChromePath: chromePath}
	outDir := t.TempDir()

	// Inject extreme aspect ratio (> 2.60) via a custom wrapper around ChromeDPRunner.
	wrapper := &arInjectingRunner{inner: runner, widthPx: 3200, heightPx: 600}
	summary, err := Render(context.Background(), m, reg, RenderOptions{
		Formats:             []Format{FormatPNG},
		OutputDir:           outDir,
		Runner:              wrapper,
		WriteGeometryReport: true,
	})
	var gre *GeometryReportError
	if !errors.As(err, &gre) {
		t.Fatalf("expected *GeometryReportError on extreme aspect ratio, got %v", err)
	}
	if summary == nil || summary.GeometryPath == "" || summary.GeometryReport == nil {
		t.Fatalf("expected geometry_report.json to be written alongside GeometryReportError, got %+v", summary)
	}
	if summary.GeometryReport.AllPass() || summary.GeometryReport.Views[0].Status != "FAIL" {
		t.Fatalf("expected FAIL status in geometry_report.json, got %+v", summary.GeometryReport.Views[0])
	}
}

type arInjectingRunner struct {
	inner             BrowserRunner
	widthPx, heightPx int
}

func (a *arInjectingRunner) Render(ctx context.Context, req BrowserRenderRequest) (*BrowserOutput, error) {
	css := fmt.Sprintf(`<style>.view-sheet{min-width:%dpx !important;width:%dpx !important;min-height:%dpx !important;height:%dpx !important;}</style></head>`,
		a.widthPx, a.widthPx, a.heightPx, a.heightPx)
	req.HTML = bytes.Replace(req.HTML, []byte("</head>"), []byte(css), 1)
	return a.inner.Render(ctx, req)
}

func TestHeadlessChromeContainerPiercingAvoidance(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "box_left", Title: "Left Project", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "box_mid", Title: "Unrelated Cluster", Kind: manifest.ContainerGKECluster, OrderHint: 20},
		{ID: "box_right", Title: "Right Project", Kind: manifest.ContainerProject, OrderHint: 30},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Container Avoidance",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"box_left", "box_mid", "box_right"},
		Placements: []manifest.Placement{
			{ComponentID: "src", ContainerID: "box_left", Column: 0},
			{ComponentID: "mid_top", ContainerID: "box_mid", Column: 1},
			{ComponentID: "mid_bot", ContainerID: "box_mid", Column: 1},
			{ComponentID: "dst", ContainerID: "box_right", Column: 2},
		},
		Edges: []manifest.Edge{
			{From: "src", To: "dst", Verb: "Caches state", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "mid_top", To: "mid_bot", Verb: "Internal", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type checkRes struct {
		OK            bool `json:"ok"`
		MidBoxPierced bool `json:"midBoxPierced"`
		PillInMidBox  bool `json:"pillInMidBox"`
	}
	got := evalRoutedPage[checkRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage');
		const sr = stage.getBoundingClientRect();
		const mid = document.querySelector('.arch-box[data-container-id="box_mid"]').getBoundingClientRect();
		const mb = { left: mid.left - sr.left, top: mid.top - sr.top, right: mid.right - sr.left, bottom: mid.bottom - sr.top };
		let pierced = false;
		for (const ln of document.querySelectorAll('svg.connector-layer line')) {
			if (ln.getAttribute('stroke') === '#0d9488') {
				const x1 = parseFloat(ln.getAttribute('x1')), y1 = parseFloat(ln.getAttribute('y1'));
				const x2 = parseFloat(ln.getAttribute('x2')), y2 = parseFloat(ln.getAttribute('y2'));
				const minX = Math.min(x1, x2), maxX = Math.max(x1, x2);
				const minY = Math.min(y1, y2), maxY = Math.max(y1, y2);
				if (!(maxX <= mb.left + 1 || minX >= mb.right - 1 || maxY <= mb.top + 1 || minY >= mb.bottom - 1)) {
					pierced = true;
				}
			}
		}
		let pillIn = false;
		for (const g of document.querySelectorAll('svg.connector-layer g.verb-pill')) {
			if (g.textContent.includes('Caches state')) {
				const rc = g.querySelector('rect');
				const pl = parseFloat(rc.getAttribute('x')), pt = parseFloat(rc.getAttribute('y'));
				const pr = pl + parseFloat(rc.getAttribute('width')), pb = pt + parseFloat(rc.getAttribute('height'));
				if (!(pr <= mb.left || pl >= mb.right || pb <= mb.top || pt >= mb.bottom)) pillIn = true;
			}
		}
		return { ok: r.ok, midBoxPierced: pierced, pillInMidBox: pillIn };
	})`)
	if !got.OK || got.MidBoxPierced || got.PillInMidBox {
		t.Fatalf("expected src->dst wire and pill to route around unrelated mid_box, got %+v", got)
	}
}

func TestHeadlessChromeVerticalPortAndPillWireClearance(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "box_top", Title: "Payment Core", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", OrderHint: 10},
		{ID: "box_bot", Title: "Web Portal", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", OrderHint: 20},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "PSC Vertical Port & Pill Clearance",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"box_top", "box_bot"},
		Placements: []manifest.Placement{
			{ComponentID: "ilb", ContainerID: "box_top", Column: 0},
			{ComponentID: "psc_att", ContainerID: "box_top", Column: 1},
			{ComponentID: "mig", ContainerID: "box_top", Column: 2},
			{ComponentID: "web_ep", ContainerID: "box_bot", Column: 1},
		},
		Edges: []manifest.Edge{
			{From: "ilb", To: "psc_att", Verb: "Routes TCP", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "psc_att", To: "mig", Verb: "Balances", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
			{From: "web_ep", To: "psc_att", Verb: "PSC tunnel", FlowKind: manifest.FlowRuntime, SemanticTag: "peering", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e3"}},
		},
	}
	// Stack box_top above box_bot inside a parent project so web_ep sits below psc_att.
	proj := manifest.Container{ID: "proj", Title: "Org", Kind: manifest.ContainerProject, OrderHint: 5}
	containers[0].ParentContainerID = "proj"
	containers[1].ParentContainerID = "proj"
	allConts := append([]manifest.Container{proj}, containers...)
	v.ContainerIDs = append([]string{"proj"}, v.ContainerIDs...)

	raw, err := BuildHTML(layoutManifest(allConts, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	// Force vertical stacking of box_top and box_bot to reproduce #7 geometry.
	stackedHTML := bytes.Replace(raw, []byte(`class="arch-box-body"`), []byte(`class="arch-box-body stack-vertical"`), 1)

	type clearanceRes struct {
		OK            bool    `json:"ok"`
		Collisions    int     `json:"collisions"`
		MinPillGap    float64 `json:"minPillGap"`
		PillBoxBorder bool    `json:"pillBoxBorder"`
	}
	got := evalRoutedPage[clearanceRes](t, chromePath, stackedHTML, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const pills = Array.from(document.querySelectorAll('svg.connector-layer g.verb-pill rect')).map(rc => ({
			l: parseFloat(rc.getAttribute('x')), t: parseFloat(rc.getAttribute('y')),
			r: parseFloat(rc.getAttribute('x')) + parseFloat(rc.getAttribute('width')),
			b: parseFloat(rc.getAttribute('y')) + parseFloat(rc.getAttribute('height')),
			txt: rc.parentElement.textContent
		}));
		const lines = Array.from(document.querySelectorAll('svg.connector-layer line')).map(ln => ({
			x1: parseFloat(ln.getAttribute('x1')), y1: parseFloat(ln.getAttribute('y1')),
			x2: parseFloat(ln.getAttribute('x2')), y2: parseFloat(ln.getAttribute('y2')),
			stroke: ln.getAttribute('stroke')
		}));
		let minGap = 999;
		for (const p of pills) {
			for (const s of lines) {
				const dx = Math.max(p.l - Math.max(s.x1, s.x2), Math.min(s.x1, s.x2) - p.r, 0);
				const dy = Math.max(p.t - Math.max(s.y1, s.y2), Math.min(s.y1, s.y2) - p.b, 0);
				const d = Math.hypot(dx, dy);
				if (d > 0.01 && d < minGap) minGap = d;
			}
		}
		return { ok: r.ok, collisions: r.collisions.length, minPillGap: minGap, pillBoxBorder: r.collisions.some(c => c.kind === 'pill_border_collision') };
	})`)
	if !got.OK || got.Collisions != 0 || got.MinPillGap < 2.9 || got.PillBoxBorder {
		t.Fatalf("expected clean pill-to-wire and pill-to-border clearance, got %+v", got)
	}
}

func TestHeadlessChromeCleanUnderscoreWrappingAndOrphanAudit(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{
				ID:            "warehouse",
				Title:         "enterprise_commerce_raw_events_warehouse",
				Subtitle:      "Raw Commerce Events BigQuery Dataset",
				IconKey:       "bigquery",
				ComponentKind: manifest.KindDatastore,
				ProjectID:     "p",
				BackedBy:      []manifest.BackedResource{{URI: "//bq/ds", AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p"}},
			},
			layoutComp("worker"),
		},
		Views: []manifest.View{{
			ID:         manifest.SystemIndexViewID,
			Title:      "Underscore Wrapping",
			Archetype:  manifest.ArchetypeLayeredFlow,
			AccentMode: manifest.AccentRuntime,
			Placements: []manifest.Placement{
				{ComponentID: "worker", Column: 0},
				{ComponentID: "warehouse", Column: 1},
			},
			Edges: []manifest.Edge{runtimeEdge("worker", "warehouse")},
		}},
	}

	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	htmlStr := string(raw)
	if !strings.Contains(htmlStr, `data-wide="2"`) {
		t.Fatalf("expected data-wide=\"2\" for 40-char unbroken identifier")
	}
	if !strings.Contains(htmlStr, `enterprise_<wbr>commerce_<wbr>raw_<wbr>events_<wbr>warehouse`) {
		t.Fatalf("expected <wbr> breaks after underscores in .arch-card-title")
	}

	outDir := t.TempDir()
	summary, err := Render(context.Background(), m, reg, RenderOptions{
		Formats:    []Format{FormatPNG, FormatHTML},
		OutputDir:  outDir,
		ChromePath: chromePath,
	})
	if err != nil || !summary.GeometryReport.AllPass() {
		t.Fatalf("expected clean render on long underscore identifier, err=%v rep=%+v", err, summary)
	}

	// Verify that removing <wbr> and squeezing card width to 320px triggers text_orphan_wrap in Chrome.
	broken := bytes.ReplaceAll(raw, []byte("enterprise_<wbr>commerce_<wbr>raw_<wbr>events_<wbr>warehouse"), []byte("enterprise_commerce_raw_events_warehouse"))
	broken = bytes.Replace(broken, []byte("</head>"), []byte(`<style>.arch-card[data-wide="2"]{width:320px!important}.arch-card-title{overflow-wrap:anywhere!important;word-break:break-word!important}</style></head>`), 1)
	runner := &ChromeDPRunner{ChromePath: chromePath}
	_, orphanErr := runner.Render(context.Background(), BrowserRenderRequest{HTML: broken})
	var colErr *LayoutCollisionError
	if !errors.As(orphanErr, &colErr) || !strings.Contains(colErr.Error(), "text_orphan_wrap") {
		t.Fatalf("expected text_orphan_wrap collision when mid-word orphan split occurs, got %v", orphanErr)
	}
}

func TestHeadlessChromeEagerBusTrunkBundling(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	comps := []manifest.Component{
		{ID: "bus", Title: "domain-events-topic", IconKey: "pubsub", ComponentKind: manifest.KindMessaging, ProjectID: "p", BackedBy: []manifest.BackedResource{{URI: "//ps/t", AssetType: "pubsub.googleapis.com/Topic", ProjectID: "p"}}},
	}
	placements := []manifest.Placement{{ComponentID: "bus", Column: 1}}
	var edges []manifest.Edge
	for i := range 12 {
		id := fmt.Sprintf("pub_%02d", i)
		comps = append(comps, layoutComp(id))
		placements = append(placements, manifest.Placement{ComponentID: id, Column: 0})
		edges = append(edges, manifest.Edge{
			From: id, To: "bus", Verb: "Publishes", FlowKind: manifest.FlowRuntime,
			SemanticTag: "async", Provenance: manifest.ProvenanceInferred, InferenceRationale: "bus fan-in",
		})
	}
	for i := range 8 {
		id := fmt.Sprintf("sub_%02d", i)
		comps = append(comps, layoutComp(id))
		placements = append(placements, manifest.Placement{ComponentID: id, Column: 2})
		edges = append(edges, manifest.Edge{
			From: "bus", To: id, Verb: "Pushes event", FlowKind: manifest.FlowRuntime,
			SemanticTag: "async", Provenance: manifest.ProvenanceInferred, InferenceRationale: "bus fan-out",
		})
	}
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components:    comps,
		Views: []manifest.View{{
			ID: manifest.SystemIndexViewID, Title: "Eager Bus Bundling", Archetype: manifest.ArchetypeLayeredFlow,
			AccentMode: manifest.AccentRuntime, Placements: placements, Edges: edges,
		}},
	}

	outDir := t.TempDir()
	summary, err := Render(context.Background(), m, reg, RenderOptions{
		Formats:    []Format{FormatPNG, FormatHTML},
		OutputDir:  outDir,
		ChromePath: chromePath,
	})
	if err != nil {
		t.Fatalf("Render bus bundling failed: %v", err)
	}
	if summary.GeometryReport == nil || !summary.GeometryReport.AllPass() {
		t.Fatalf("expected GeometryReport AllPass, got %+v", summary.GeometryReport)
	}
	vr := summary.GeometryReport.Views[0]
	if len(vr.UnplacedLabels) != 0 {
		t.Fatalf("expected 0 unplaced_labels, got %v", vr.UnplacedLabels)
	}
	if len(vr.LabelBoxes) != 2 {
		t.Fatalf("expected exactly 2 bundled pills (12x fan-in + 8x fan-out), got %d: %+v", len(vr.LabelBoxes), vr.LabelBoxes)
	}
	htmlBytes, err := os.ReadFile(summary.HTMLPath)
	if err != nil {
		t.Fatalf("read html: %v", err)
	}
	htmlStr := string(htmlBytes)
	if !strings.Contains(htmlStr, "Publishes (12×)") || !strings.Contains(htmlStr, "Pushes event (8×)") {
		t.Fatalf("expected bundled pill labels in routed HTML")
	}
	if !strings.Contains(htmlStr, "<circle ") || !strings.Contains(htmlStr, `stroke-width="2.6"`) {
		t.Fatalf("expected bus junction circles and 2.6px trunk strokes in routed SVG")
	}
}

func TestHeadlessChromeVerticalEdgeAcrossFiveStackedBorders(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "proj", Title: "ERP Core Prod", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "vpc", Title: "VPC: erp-vpc", Kind: manifest.ContainerVPC, ParentContainerID: "proj", OrderHint: 20},
		{ID: "reg", Title: "Region: europe-west1", Kind: manifest.ContainerRegion, ParentContainerID: "vpc", OrderHint: 30},
		{ID: "sub", Title: "Subnet: erp-app-subnet", Kind: manifest.ContainerSubnet, Exposure: "PRIVATE", ParentContainerID: "reg", OrderHint: 40},
		{ID: "zone_pub", Title: "Public Exposure", Kind: manifest.ContainerExposureZone, Exposure: "PUBLIC", ParentContainerID: "sub", OrderHint: 50},
		{ID: "zone_priv", Title: "Private Workloads", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "sub", OrderHint: 55},
		{ID: "zone_managed", Title: "Managed Services & Messaging", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 80},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Five Stacked Container Borders",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "vpc", "reg", "sub", "zone_pub", "zone_priv", "zone_managed"},
		Placements: []manifest.Placement{
			{ComponentID: "dns_zone", ContainerID: "zone_managed", Column: 1},
			{ComponentID: "ext_lb", ContainerID: "zone_pub", Column: 2},
			{ComponentID: "app_mig", ContainerID: "zone_priv", Column: 3},
			{ComponentID: "backups", ContainerID: "zone_managed", Column: 5},
		},
		Edges: []manifest.Edge{
			{From: "dns_zone", To: "ext_lb", Verb: "Resolves DNS", FlowKind: manifest.FlowRuntime, SemanticTag: "ingress", Provenance: manifest.ProvenanceInferred, InferenceRationale: "dns"},
			{From: "ext_lb", To: "app_mig", Verb: "Routes traffic", FlowKind: manifest.FlowRuntime, SemanticTag: "ingress", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "app_mig", To: "backups", Verb: "Writes backups", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
		},
	}

	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type auditRes struct {
		OK            bool     `json:"ok"`
		Collisions    []string `json:"collisions"`
		UnplacedCount int      `json:"unplacedCount"`
		PillWire      bool     `json:"pillWire"`
		PillBorder    bool     `json:"pillBorder"`
		PillsPlaced   int      `json:"pillsPlaced"`
	}
	got := evalRoutedPage[auditRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const cols = r.collisions || [];
		return {
			ok: r.ok,
			collisions: cols.map(c => c.kind + ':' + c.detail),
			unplacedCount: cols.filter(c => c.kind === 'unplaced_label').length,
			pillWire: cols.some(c => c.kind === 'pill_wire_collision'),
			pillBorder: cols.some(c => c.kind === 'pill_border_collision'),
			pillsPlaced: document.querySelectorAll('svg.connector-layer g.verb-pill').length
		};
	})`)
	if !got.OK || got.UnplacedCount != 0 || got.PillWire || got.PillBorder || got.PillsPlaced != 3 {
		t.Fatalf("expected 3 placed pills with zero unplaced_label, pill_wire_collision, or pill_border_collision, got %+v", got)
	}

	outDir := t.TempDir()
	summary, err := Render(context.Background(), layoutManifest(containers, v), reg, RenderOptions{
		Formats:    []Format{FormatPNG, FormatHTML},
		OutputDir:  outDir,
		ChromePath: chromePath,
	})
	if err != nil {
		t.Fatalf("Render 5-border vertical stack failed: %v", err)
	}
	if summary.GeometryReport == nil || !summary.GeometryReport.AllPass() {
		t.Fatalf("expected GeometryReport AllPass, got %+v", summary.GeometryReport)
	}
}

func TestPrepareComponentCardDeduplicatesSubtitleTokens(t *testing.T) {
	c := manifest.Component{
		ID:       "cohort_1",
		Title:    "platform-commerce (5x Service)",
		Subtitle: "Private Cloud Run Cohort (5 Services) (5x) (5x) (5x) (5x) (5x)",
		IconKey:  "cloud_run",
	}
	card := resolveComponentCardForView(c, manifest.Placement{ComponentID: "cohort_1", Column: 1}, 0, false)
	want := "Private Cloud Run Cohort (5 Services) (5x)"
	if card.Subtitle != want {
		t.Fatalf("resolveComponentCard Subtitle = %q, want %q", card.Subtitle, want)
	}
}

func TestHeadlessChromeSharedSidePortsSeparated(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "priv_zone", Title: "Private Workloads", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", OrderHint: 10},
		{ID: "managed", Title: "Managed Services & Messaging", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", OrderHint: 20},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Shared Side In/Out Ports",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"priv_zone", "managed"},
		Placements: []manifest.Placement{
			{ComponentID: "worker", ContainerID: "priv_zone", Column: 1},
			{ComponentID: "raw_uploads", ContainerID: "managed", Column: 0},
			{ComponentID: "retry_tasks", ContainerID: "managed", Column: 2},
		},
		Edges: []manifest.Edge{
			{From: "worker", To: "raw_uploads", Verb: "Reads raw", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "retry_tasks", To: "worker", Verb: "HTTP dispatch", FlowKind: manifest.FlowRuntime, SemanticTag: "retry", IsRetryOrDLQ: true, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	stacked := bytes.Replace(raw, []byte(`class="diagram-stage"`), []byte(`class="diagram-stage wrap-stage" style="max-width:700px"`), 1)

	type portRes struct {
		OK       bool    `json:"ok"`
		ReadsX   float64 `json:"readsX"`
		RetryX   float64 `json:"retryX"`
		WorkerBo float64 `json:"workerBottom"`
	}
	got := evalRoutedPage[portRes](t, chromePath, stacked, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const wr = document.querySelector('.arch-card[data-component-id="worker"]').getBoundingClientRect();
		const workerBottom = wr.bottom - stage.top;
		let readsX = -1, retryX = -1;
		for (const ln of document.querySelectorAll('svg.connector-layer line')) {
			const x1 = parseFloat(ln.getAttribute('x1')), y1 = parseFloat(ln.getAttribute('y1'));
			const x2 = parseFloat(ln.getAttribute('x2')), y2 = parseFloat(ln.getAttribute('y2'));
			const stroke = ln.getAttribute('stroke');
			if (stroke === '#0d9488' && Math.abs(y1 - workerBottom) < 2) readsX = x1;
			if (stroke === '#d97706' && Math.abs(y2 - workerBottom) < 2) retryX = x2;
		}
		return { ok: r.ok, readsX, retryX, workerBottom };
	})`)
	if !got.OK || got.ReadsX <= 0 || got.RetryX <= 0 {
		t.Fatalf("expected clean route and both bottom ports found, got %+v", got)
	}
	if math.Abs(got.RetryX-got.ReadsX) < 20 || got.ReadsX >= got.RetryX {
		t.Fatalf("expected separated bottom ports with Reads raw left of HTTP dispatch, got %+v", got)
	}
}

func TestHeadlessChromeWideHeaderWhitespaceDirectVerticalEntry(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "top_box", Title: "VPC Compute", Kind: manifest.ContainerVPC, OrderHint: 10},
		{ID: "bot_box", Title: "Managed Services", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", OrderHint: 20},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Wide Header Direct Vertical Entry",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"top_box", "bot_box"},
		Placements: []manifest.Placement{
			{ComponentID: "left_a", ContainerID: "top_box", Column: 0},
			{ComponentID: "right_a", ContainerID: "top_box", Column: 2},
			{ComponentID: "left_b", ContainerID: "bot_box", Column: 0},
			{ComponentID: "mid_b", ContainerID: "bot_box", Column: 1},
			{ComponentID: "right_b", ContainerID: "bot_box", Column: 2},
		},
		Edges: []manifest.Edge{
			{From: "left_a", To: "right_a", Verb: "Calls", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "left_b", To: "mid_b", Verb: "Reads", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
			{From: "mid_b", To: "right_b", Verb: "Writes", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e3"}},
			{From: "right_a", To: "right_b", Verb: "Streams CDC", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e4"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	stacked := bytes.Replace(raw, []byte(`class="diagram-stage"`), []byte(`class="diagram-stage wrap-stage" style="max-width:1100px"`), 1)

	type entryRes struct {
		OK          bool    `json:"ok"`
		DetouredOut bool    `json:"detouredOut"`
		HeaderWidth float64 `json:"headerWidth"`
		BoxWidth    float64 `json:"boxWidth"`
		RightCardX  float64 `json:"rightCardX"`
	}
	got := evalRoutedPage[entryRes](t, chromePath, stacked, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const bot = document.querySelector('.arch-box[data-container-id="bot_box"]').getBoundingClientRect();
		const hdr = document.querySelector('.arch-box[data-container-id="bot_box"] > .arch-box-header');
		const rc = document.querySelector('.arch-card[data-component-id="right_b"]').getBoundingClientRect();
		const bl = bot.left - stage.left, br = bot.right - stage.left;
		let kidsR = 0;
		for (const ch of hdr.children) kidsR = Math.max(kidsR, ch.getBoundingClientRect().right - stage.left);
		let detouredOut = false;
		for (const ln of document.querySelectorAll('svg.connector-layer line')) {
			if (ln.getAttribute('stroke') !== '#0d9488') continue;
			const x1 = parseFloat(ln.getAttribute('x1')), x2 = parseFloat(ln.getAttribute('x2'));
			if (Math.min(x1, x2) < bl - 2 || Math.max(x1, x2) > br + 2) detouredOut = true;
		}
		return {
			ok: r.ok,
			detouredOut,
			headerWidth: kidsR - bl,
			boxWidth: br - bl,
			rightCardX: rc.left - stage.left
		};
	})`)
	if !got.OK || got.DetouredOut || got.BoxWidth <= got.HeaderWidth+100 || got.RightCardX <= got.HeaderWidth {
		t.Fatalf("expected direct vertical entry through empty header whitespace without far-edge detour, got %+v", got)
	}
}

func TestHeadlessChromePillBorderClearanceAndAuditThreshold(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "priv_zone", Title: "Private Workloads", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", OrderHint: 10},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Pill Border Clearance",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"priv_zone"},
		Placements: []manifest.Placement{
			{ComponentID: "svc_a", ContainerID: "priv_zone", Column: 0},
			{ComponentID: "svc_b", ContainerID: "priv_zone", Column: 1},
		},
		Edges: []manifest.Edge{
			{From: "svc_a", To: "svc_b", Verb: "Calls", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	// Verify normal render achieves >= 6.0 CSS px border clearance.
	type gapRes struct {
		OK           bool    `json:"ok"`
		MinBorderGap float64 `json:"minBorderGap"`
	}
	clean := evalRoutedPage[gapRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const box = document.querySelector('.arch-box[data-container-id="priv_zone"]').getBoundingClientRect();
		const b = { l: box.left - stage.left, t: box.top - stage.top, r: box.right - stage.left, b: box.bottom - stage.top };
		let minGap = 999;
		for (const rc of document.querySelectorAll('svg.connector-layer g.verb-pill rect')) {
			const pl = parseFloat(rc.getAttribute('x')), pt = parseFloat(rc.getAttribute('y'));
			const pr = pl + parseFloat(rc.getAttribute('width')), pb = pt + parseFloat(rc.getAttribute('height'));
			minGap = Math.min(minGap, Math.abs(pt - b.t), Math.abs(b.b - pb), Math.abs(pl - b.l), Math.abs(b.r - pr));
		}
		return { ok: r.ok, minBorderGap: minGap };
	})`)
	if !clean.OK || clean.MinBorderGap < 5.9 {
		t.Fatalf("expected clean pill-to-border gap >= 6.0 CSS px, got %+v", clean)
	}

	// Verify the audit rule triggers pill_border_collision when a pill sits < 6.0 CSS px from a container border.
	vTight := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Pill Border Audit",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"priv_zone"},
		Placements: []manifest.Placement{
			{ComponentID: "svc_a", ContainerID: "priv_zone", Column: 0},
			{ComponentID: "svc_b", ContainerID: "priv_zone", Column: 1},
		},
		Edges: []manifest.Edge{
			{From: "svc_b", To: "svc_a", Verb: "Retry loop", FlowKind: manifest.FlowRuntime, IsRetryOrDLQ: true, SemanticTag: "retry", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
		},
	}
	rawTight, err := BuildHTML(layoutManifest(containers, vTight), reg)
	if err != nil {
		t.Fatalf("BuildHTML tight: %v", err)
	}
	rawTight = bytes.ReplaceAll(rawTight, []byte("borderPad: 5.5"), []byte("borderPad: 1"))
	rawTight = bytes.ReplaceAll(rawTight, []byte("borderPad: 4.5"), []byte("borderPad: 1"))
	rawTight = bytes.Replace(rawTight, []byte("</head>"), []byte(`<style>.arch-box{padding-bottom:16px!important}</style></head>`), 1)
	rawTight = bytes.Replace(rawTight, []byte("const MAX_REFLOW_PASSES = 3;"), []byte("const MAX_REFLOW_PASSES = 0;"), 1)

	runner := &ChromeDPRunner{ChromePath: chromePath}
	_, colErr := runner.Render(context.Background(), BrowserRenderRequest{HTML: rawTight})
	var lce *LayoutCollisionError
	if !errors.As(colErr, &lce) || !strings.Contains(lce.Error(), "pill_border_collision") {
		t.Fatalf("expected pill_border_collision when pill is < 6.0 CSS px from border, got %v", colErr)
	}
}

func buildGenTestDenseAndFanOutManifest() *manifest.Manifest {
	containers := []manifest.Container{
		{ID: "proj", Title: "roiback-dwh-ai-prod", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "vpc", Title: "vpc-analytics", Kind: manifest.ContainerVPC, ParentContainerID: "proj", OrderHint: 20},
		{ID: "sub_workloads", Title: "europe-west1 / sub-workloads", Kind: manifest.ContainerSubnet, Exposure: "PRIVATE", ParentContainerID: "vpc", OrderHint: 30},
		{ID: "managed", Title: "Managed Services & Messaging", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 80},
	}

	comps := []manifest.Component{
		{
			ID: "ext_owner", Title: "External DWH Governance Principal", IconKey: "project_cohort",
			ComponentKind: manifest.KindExternalCaller, ProjectID: "external",
			BackedBy: []manifest.BackedResource{{URI: "//iam/ext_owner", AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "external"}},
		},
		layoutComp("ing_api"),
		layoutComp("etl_worker"),
		layoutComp("ml_scorer"),
		layoutComp("sync_job"),
	}

	v0Placements := []manifest.Placement{
		{ComponentID: "ing_api", ContainerID: "sub_workloads", Column: 1},
		{ComponentID: "etl_worker", ContainerID: "sub_workloads", Column: 2},
		{ComponentID: "ml_scorer", ContainerID: "sub_workloads", Column: 3},
		{ComponentID: "sync_job", ContainerID: "sub_workloads", Column: 3},
	}

	// Add 65 cards to Managed Services & Messaging (12 BQ datasets + 53 zero-degree buckets/topics/datasets across columns 0..5).
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("bq_ds_%02d", i)
		comps = append(comps, manifest.Component{
			ID: id, Title: fmt.Sprintf("analytics_mart_%02d", i), Subtitle: "BigQuery Dataset",
			IconKey: "bigquery", ComponentKind: manifest.KindDatastore, ProjectID: "p",
			BackedBy: []manifest.BackedResource{{URI: "//bq/" + id, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p"}},
		})
		v0Placements = append(v0Placements, manifest.Placement{ComponentID: id, ContainerID: "managed", Column: 3 + (i % 3)})
	}
	for i := 1; i <= 53; i++ {
		id := fmt.Sprintf("idle_svc_%02d", i)
		comps = append(comps, manifest.Component{
			ID: id, Title: fmt.Sprintf("archive_bucket_%02d", i), Subtitle: "Cloud Storage Bucket",
			IconKey: "cloud_storage", ComponentKind: manifest.KindDatastore, ProjectID: "p",
			BackedBy: []manifest.BackedResource{{URI: "//gcs/" + id, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p"}},
		})
		v0Placements = append(v0Placements, manifest.Placement{ComponentID: id, ContainerID: "managed", Column: i % 6})
	}

	v0Edges := []manifest.Edge{
		{From: "ing_api", To: "etl_worker", Verb: "Streams events", FlowKind: manifest.FlowRuntime, SemanticTag: "ingress", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
		{From: "etl_worker", To: "ml_scorer", Verb: "Triggers score", FlowKind: manifest.FlowRuntime, SemanticTag: "async", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
		{From: "etl_worker", To: "bq_ds_01", Verb: "Writes curated", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e3"}},
		{From: "ml_scorer", To: "bq_ds_02", Verb: "Writes scores", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e4"}},
		{From: "sync_job", To: "bq_ds_03", Verb: "Exports mart", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e5"}},
	}

	v1Placements := []manifest.Placement{
		{ComponentID: "ext_owner", Column: 0},
		{ComponentID: "etl_worker", ContainerID: "sub_workloads", Column: 1},
	}
	v1Edges := []manifest.Edge{
		{From: "etl_worker", To: "bq_ds_01", Verb: "Writes curated", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e3"}},
	}
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("bq_ds_%02d", i)
		v1Placements = append(v1Placements, manifest.Placement{ComponentID: id, ContainerID: "managed", Column: 2})
		v1Edges = append(v1Edges, manifest.Edge{
			From: "ext_owner", To: id, Verb: "Data owner", FlowKind: manifest.FlowRuntime,
			SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{fmt.Sprintf("ev_bq_%d", i)},
		})
	}

	v2Placements := []manifest.Placement{
		{ComponentID: "ing_api", ContainerID: "sub_workloads", Column: 1},
		{ComponentID: "etl_worker", ContainerID: "sub_workloads", Column: 2},
		{ComponentID: "ml_scorer", ContainerID: "sub_workloads", Column: 3},
		{ComponentID: "sync_job", ContainerID: "sub_workloads", Column: 3},
	}
	for i := 1; i <= 53; i++ {
		id := fmt.Sprintf("idle_svc_%02d", i)
		v2Placements = append(v2Placements, manifest.Placement{ComponentID: id, ContainerID: "managed", Column: i % 6})
	}

	var trans []manifest.TransversalItem
	for i := 1; i <= 6; i++ {
		trans = append(trans, manifest.TransversalItem{
			ID: fmt.Sprintf("sa_%d", i), Category: "IAM_SA", AssetType: "iam.googleapis.com/ServiceAccount",
			DisplayName: fmt.Sprintf("dwh-worker-%02d@roiback-dwh.iam.gserviceaccount.com", i), ProjectID: "p",
		})
	}
	for i := 1; i <= 4; i++ {
		trans = append(trans, manifest.TransversalItem{
			ID: fmt.Sprintf("obs_%d", i), Category: "OBSERVABILITY", AssetType: "logging.googleapis.com/LogSink",
			DisplayName: fmt.Sprintf("audit-sink-%02d", i), ProjectID: "p",
		})
	}
	for i := 1; i <= 4; i++ {
		trans = append(trans, manifest.TransversalItem{
			ID: fmt.Sprintf("fw_%d", i), Category: "FIREWALL_ARMOR", AssetType: "compute.googleapis.com/Firewall",
			DisplayName: fmt.Sprintf("allow-internal-analytics-%02d", i), ProjectID: "p",
		})
	}

	return &manifest.Manifest{
		SchemaVersion:            manifest.SchemaVersion,
		Containers:               containers,
		Components:               comps,
		TransversalItems:         trans,
		SuppressedPlumbingCounts: map[string]int{"compute.googleapis.com/Route": 12, "compute.googleapis.com/Subnetwork": 4},
		Views: []manifest.View{
			{
				ID: manifest.SystemIndexViewID, Title: "DWH Overview", Archetype: manifest.ArchetypeLayeredFlow,
				AccentMode: manifest.AccentRuntime, IncludeTransversalPanel: true,
				ContainerIDs: []string{"proj", "vpc", "sub_workloads", "managed"},
				Placements:   v0Placements, Edges: v0Edges,
			},
			{
				ID: "bq_dataset_ownership", Title: "BigQuery Dataset Ownership", Archetype: manifest.ArchetypeLayeredFlow,
				AccentMode:   manifest.AccentRuntime,
				ContainerIDs: []string{"proj", "vpc", "sub_workloads", "managed"},
				Placements:   v1Placements, Edges: v1Edges,
			},
			{
				ID: "dwh_storage_catalog", Title: "DWH Storage & Runtime Catalog", Archetype: manifest.ArchetypeLayeredFlow,
				AccentMode:   manifest.AccentRuntime,
				ContainerIDs: []string{"proj", "vpc", "sub_workloads", "managed"},
				Placements:   v2Placements,
				Edges: []manifest.Edge{
					{From: "ing_api", To: "etl_worker", Verb: "Streams events", FlowKind: manifest.FlowRuntime, SemanticTag: "ingress", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
					{From: "etl_worker", To: "ml_scorer", Verb: "Triggers score", FlowKind: manifest.FlowRuntime, SemanticTag: "async", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
				},
			},
		},
	}
}

func findPreparedContainer(nodes []PreparedContainerNode, id string) *PreparedContainerNode {
	for i := range nodes {
		if nodes[i].ID == id {
			return &nodes[i]
		}
		if got := findPreparedContainer(nodes[i].Children, id); got != nil {
			return got
		}
	}
	return nil
}

func TestHeadlessChromeGenTestDenseManagedWrappingAndSub20BusBundling(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)
	m := buildGenTestDenseAndFanOutManifest()

	// Verify PrepareDocument splits connected lanes from disconnected orphan shelf and configures wrapping.
	doc := mustPrepare(t, m, reg)
	managedNode := findPreparedContainer(doc.Views[0].RootContainers, "managed")
	if managedNode == nil || managedNode.LayoutMode == LayoutStackVertical || len(managedNode.OrphanCards) != 62 || managedNode.OrphanCols < 3 {
		t.Fatalf("expected managed leaf container to place 62 disconnected cards in orphan shelf (>=3 cols, non-stacked), got %+v", managedNode)
	}
	connectedSet := map[string]bool{"bq_ds_01": true, "bq_ds_02": true, "bq_ds_03": true}
	for idx, lane := range managedNode.DirectLanes {
		if !slices.ContainsFunc(lane.Cards, func(c PreparedCard) bool { return connectedSet[c.ComponentID] }) {
			t.Fatalf("unexpected disconnected lane %d in DirectLanes when orphan shelf is active", idx)
		}
	}
	managedNode2 := findPreparedContainer(doc.Views[2].RootContainers, "managed")
	if managedNode2 == nil || managedNode2.WrapLaneCols < 3 || managedNode2.LayoutMode == LayoutStackVertical {
		t.Fatalf("expected all-disconnected managed leaf container in View 2 to wrap lanes (>=3 cols, non-stacked), got %+v", managedNode2)
	}

	outDir := t.TempDir()
	summary, err := Render(context.Background(), m, reg, RenderOptions{
		Formats:    []Format{FormatPNG, FormatHTML},
		OutputDir:  outDir,
		ChromePath: chromePath,
	})
	if err != nil {
		t.Fatalf("Render gen-test reproduction failed: %v", err)
	}
	if summary.GeometryReport == nil || !summary.GeometryReport.AllPass() {
		t.Fatalf("expected GeometryReport.AllPass() == true, got %+v", summary.GeometryReport)
	}

	// View 0 assertions: 69 nodes (4 VPC workloads + 65 managed cards), zero collisions, balanced AR in [0.50, 2.45].
	vr0 := summary.GeometryReport.Views[0]
	if len(vr0.NodeBoxes) != 69 {
		t.Fatalf("expected 69 NodeBoxes in View 0, got %d", len(vr0.NodeBoxes))
	}
	if vr0.AspectRatio < 0.50 || vr0.AspectRatio > 2.45 {
		t.Fatalf("View 0 AspectRatio = %.3f, want inside [0.50, 2.45]", vr0.AspectRatio)
	}

	// View 1 assertions: 13 total edges (< 20) must bundle 12 "Data owner" edges into 1 bus pill + 1 singleton pill = 2 LabelBoxes.
	vr1 := summary.GeometryReport.Views[1]
	if len(vr1.UnplacedLabels) != 0 {
		t.Fatalf("expected 0 unplaced_labels in View 1, got %v", vr1.UnplacedLabels)
	}
	if len(vr1.LabelBoxes) != 2 {
		t.Fatalf("View 1 LabelBoxes count = %d, want 2 (bundled Data owner + Writes curated): %+v", len(vr1.LabelBoxes), vr1.LabelBoxes)
	}
	hasBundledOwner := slices.ContainsFunc(vr1.LabelBoxes, func(b Box) bool { return strings.Contains(b.ID, "Data owner (12×)") })
	hasWorkloadVerb := slices.ContainsFunc(vr1.LabelBoxes, func(b Box) bool { return strings.Contains(b.ID, "Writes curated") })
	if !hasBundledOwner || !hasWorkloadVerb {
		t.Fatalf("expected bundled 'Data owner (12×)' and 'Writes curated' pills, got %+v", vr1.LabelBoxes)
	}
}

func TestHeadlessChromeBottomGovernanceGridAndARPingPongGuards(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	// 6 lanes (<= 6 pre-wrap threshold) inside Managed Services on a wide diagram triggers:
	// 1. shouldDockGovBottom (m.ar > 2.35) -> multi-column .dock-bottom > .governance-panel grid.
	// 2. narrowWideStage stepping --lane-cols down (6 -> 5 -> 4...) instead of .stack-vertical.
	containers := []manifest.Container{
		{ID: "proj", Title: "wide-gov-proj", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "managed", Title: "Managed Services & Messaging", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 20},
	}
	var placements []manifest.Placement
	for col := range 6 {
		id := fmt.Sprintf("svc_col_%d", col)
		placements = append(placements, manifest.Placement{ComponentID: id, ContainerID: "managed", Column: col})
	}
	var edges []manifest.Edge
	for col := range 5 {
		edges = append(edges, manifest.Edge{
			From: fmt.Sprintf("svc_col_%d", col), To: fmt.Sprintf("svc_col_%d", col+1),
			Verb: fmt.Sprintf("step %d", col+1), FlowKind: manifest.FlowRuntime,
			Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{fmt.Sprintf("e_%d", col)},
		})
	}
	m := layoutManifest(containers, manifest.View{
		ID: manifest.SystemIndexViewID, Title: "Wide Governance & Lane Stepping",
		Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		IncludeTransversalPanel: true,
		ContainerIDs:            []string{"proj", "managed"},
		Placements:              placements,
		Edges:                   edges,
	})
	m.TransversalItems = []manifest.TransversalItem{
		{ID: "sa1", Category: "IAM_SA", AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa-runtime@wide.iam.gserviceaccount.com", ProjectID: "p"},
		{ID: "obs1", Category: "OBSERVABILITY", AssetType: "logging.googleapis.com/LogSink", DisplayName: "central-audit-sink", ProjectID: "p"},
		{ID: "fw1", Category: "FIREWALL_ARMOR", AssetType: "compute.googleapis.com/Firewall", DisplayName: "allow-health-checks", ProjectID: "p"},
	}
	m.SuppressedPlumbingCounts = map[string]int{"compute.googleapis.com/Route": 9}

	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type domCheck struct {
		OK            bool    `json:"ok"`
		DockedBottom  bool    `json:"dockedBottom"`
		GovColXs      int     `json:"govColXs"`
		StackVertical bool    `json:"stackVertical"`
		WrapLanes     bool    `json:"wrapLanes"`
		LaneCols      int     `json:"laneCols"`
		AR            float64 `json:"ar"`
	}
	got := evalRoutedPage[domCheck](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const vb = document.querySelector('.view-body');
		const body = document.querySelector('.arch-box[data-container-id="managed"] > .arch-box-body');
		const cells = Array.from(document.querySelectorAll('.governance-panel .gov-group, .governance-panel .gov-footer'));
		const xs = new Set(cells.map(el => Math.round(el.getBoundingClientRect().left / 20)));
		return {
			ok: r.ok,
			dockedBottom: vb.classList.contains('dock-bottom'),
			govColXs: xs.size,
			stackVertical: body.classList.contains('stack-vertical'),
			wrapLanes: body.classList.contains('wrap-lanes'),
			laneCols: parseInt(body.style.getPropertyValue('--lane-cols') || '6', 10),
			ar: r.viewReports[0].aspect_ratio
		};
	})`)
	if !got.OK || !got.DockedBottom || got.GovColXs < 3 {
		t.Fatalf("expected bottom-docked governance panel with >= 3 side-by-side grid columns, got %+v", got)
	}
	if got.StackVertical || !got.WrapLanes || got.LaneCols < 2 || got.LaneCols >= 6 {
		t.Fatalf("expected narrowWideStage to wrap 6 lanes into 2..5 columns without stack-vertical, got %+v", got)
	}
	if got.AR < 0.45 || got.AR > 2.35 {
		t.Fatalf("expected balanced aspect ratio in [0.45, 2.35], got %.3f", got.AR)
	}
}

func TestHeadlessChromeIntraProjectEdgeAndPillStayInsideProject(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "proj", Title: "roiback-translator", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "zone_pub", Title: "Public Ingress", Kind: manifest.ContainerExposureZone, Exposure: "PUBLIC", ParentContainerID: "proj", OrderHint: 20},
		{ID: "zone_priv", Title: "Private Workloads", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 30},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Intra-Project Containment & Footnote Pill",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "zone_pub", "zone_priv"},
		Placements: []manifest.Placement{
			{ComponentID: "lb_edge", ContainerID: "zone_pub", Column: 0},
			{ComponentID: "api_gw", ContainerID: "zone_priv", Column: 0},
			{ComponentID: "worker", ContainerID: "zone_priv", Column: 1},
		},
		Edges: []manifest.Edge{
			{From: "lb_edge", To: "api_gw", Verb: "HTTPS :443", FlowKind: manifest.FlowRuntime, SemanticTag: "ingress", Provenance: manifest.ProvenanceInferred, InferenceRationale: "TLS ingress route"},
			{From: "api_gw", To: "worker", Verb: "Dispatches", FlowKind: manifest.FlowRuntime, SemanticTag: "traffic", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}
	stacked := bytes.Replace(raw, []byte(`class="arch-box-body"`), []byte(`class="arch-box-body stack-vertical"`), 1)

	type projRes struct {
		OK            bool     `json:"ok"`
		WireEscaped   bool     `json:"wireEscaped"`
		PillEscaped   bool     `json:"pillEscaped"`
		FootnoteFound bool     `json:"footnoteFound"`
		PillLabels    []string `json:"pillLabels"`
	}
	got := evalRoutedPage[projRes](t, chromePath, stacked, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const pr = document.querySelector('.arch-box[data-container-id="proj"]').getBoundingClientRect();
		const pb = { l: pr.left - stage.left, t: pr.top - stage.top, r: pr.right - stage.left, b: pr.bottom - stage.top };
		let wireEscaped = false;
		for (const ln of document.querySelectorAll('svg.connector-layer line')) {
			if (ln.getAttribute('stroke') !== '#2563eb') continue;
			const x1 = parseFloat(ln.getAttribute('x1')), y1 = parseFloat(ln.getAttribute('y1'));
			const x2 = parseFloat(ln.getAttribute('x2')), y2 = parseFloat(ln.getAttribute('y2'));
			if (Math.min(x1, x2) < pb.l - 2.5 || Math.max(x1, x2) > pb.r + 2.5 || Math.min(y1, y2) < pb.t - 2.5 || Math.max(y1, y2) > pb.b + 2.5) {
				wireEscaped = true;
			}
		}
		let pillEscaped = false;
		let footnoteFound = false;
		const pillLabels = [];
		for (const g of document.querySelectorAll('svg.connector-layer g.verb-pill')) {
			const txt = (g.textContent || '').trim();
			pillLabels.push(txt);
			if (txt.includes('HTTPS :443')) {
				if (txt === 'HTTPS :443 [1]') footnoteFound = true;
				const rc = g.querySelector('rect');
				const pl = parseFloat(rc.getAttribute('x')), pt = parseFloat(rc.getAttribute('y'));
				const prx = pl + parseFloat(rc.getAttribute('width')), pby = pt + parseFloat(rc.getAttribute('height'));
				if (pl < pb.l || prx > pb.r || pt < pb.t || pby > pb.b) pillEscaped = true;
			}
		}
		return { ok: r.ok, wireEscaped, pillEscaped, footnoteFound, pillLabels };
	})`)
	if !got.OK || got.WireEscaped || got.PillEscaped || !got.FootnoteFound {
		t.Fatalf("expected intra-project wire and footnote pill 'HTTPS :443 [1]' strictly inside PROJECT, got %+v", got)
	}
}

func TestHeadlessChromeBottomFacePortOrderingZeroCrossings(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "proj", Title: "core-proj", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "targets", Title: "Stacked Services", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 20},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Bottom Face Down-Left Port Ordering",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "targets"},
		Placements: []manifest.Placement{
			{ComponentID: "svc_top", ContainerID: "targets", Column: 0},
			{ComponentID: "svc_mid", ContainerID: "targets", Column: 0},
			{ComponentID: "svc_bot", ContainerID: "targets", Column: 0},
			{ComponentID: "ext_targets", Column: 2},
		},
		// Order edges deliberately bottom-to-top to ensure port sorting fixes crossings regardless of edge order.
		Edges: []manifest.Edge{
			{From: "ext_targets", To: "svc_bot", Verb: "Calls bot", FlowKind: manifest.FlowRuntime, SemanticTag: "traffic", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "ext_targets", To: "svc_mid", Verb: "Calls mid", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
			{From: "ext_targets", To: "svc_top", Verb: "Calls top", FlowKind: manifest.FlowRuntime, SemanticTag: "async", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e3"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type crossRes struct {
		OK       bool    `json:"ok"`
		Bridges  int     `json:"bridges"`
		Crosses  int     `json:"crosses"`
		TopExitX float64 `json:"topExitX"`
		MidExitX float64 `json:"midExitX"`
		BotExitX float64 `json:"botExitX"`
	}
	got := evalRoutedPage[crossRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const er = document.querySelector('.arch-card[data-component-id="ext_targets"]').getBoundingClientRect();
		const extBottom = er.bottom - stage.top;
		const segs = Array.from(document.querySelectorAll('svg.connector-layer line')).map(ln => ({
			x1: parseFloat(ln.getAttribute('x1')), y1: parseFloat(ln.getAttribute('y1')),
			x2: parseFloat(ln.getAttribute('x2')), y2: parseFloat(ln.getAttribute('y2')),
			stroke: ln.getAttribute('stroke')
		}));
		let crosses = 0;
		for (let i = 0; i < segs.length; i++) {
			const a = segs[i];
			const aH = Math.abs(a.y1 - a.y2) < 0.5;
			for (let j = i + 1; j < segs.length; j++) {
				const b = segs[j];
				if (a.stroke === b.stroke) continue;
				const bH = Math.abs(b.y1 - b.y2) < 0.5;
				if (aH === bH) continue;
				const h = aH ? a : b;
				const v = aH ? b : a;
				if (v.x1 > Math.min(h.x1, h.x2) + 1 && v.x1 < Math.max(h.x1, h.x2) - 1 &&
					h.y1 > Math.min(v.y1, v.y2) + 1 && h.y1 < Math.max(v.y1, v.y2) - 1) {
					crosses++;
				}
			}
		}
		const exitX = stroke => {
			for (const s of segs) {
				if (s.stroke === stroke && Math.abs(s.y1 - extBottom) < 2) return s.x1;
			}
			return -1;
		};
		return {
			ok: r.ok,
			bridges: document.querySelectorAll('svg.connector-layer path[data-bridge="1"]').length,
			crosses,
			topExitX: exitX('#6366f1'),
			midExitX: exitX('#0d9488'),
			botExitX: exitX('#475569')
		};
	})`)
	if !got.OK || got.Bridges != 0 || got.Crosses != 0 {
		t.Fatalf("expected 0 crossings and 0 bridges on down-left bottom-face fan-out, got %+v", got)
	}
	if got.TopExitX <= 0 || !(got.TopExitX < got.MidExitX && got.MidExitX < got.BotExitX) {
		t.Fatalf("expected bottom exit ports ordered top < mid < bot left-to-right, got %+v", got)
	}
}

func TestHeadlessChromeDistinctVerbsNotMisBundled(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	comps := []manifest.Component{
		layoutComp("bq_ds"),
		layoutComp("cfg_bucket"),
		layoutComp("bus_topic"),
		layoutComp("svc_a"),
		layoutComp("svc_b"),
		layoutComp("svc_c"),
	}
	placements := []manifest.Placement{
		{ComponentID: "svc_a", Column: 0},
		{ComponentID: "svc_b", Column: 0},
		{ComponentID: "svc_c", Column: 0},
		{ComponentID: "bq_ds", Column: 1},
		{ComponentID: "cfg_bucket", Column: 1},
		{ComponentID: "bus_topic", Column: 1},
	}
	edges := []manifest.Edge{
		// 3 distinct verbs with the same target and same SemanticTag ("data") must NOT merge into 1 misleading verb!
		{From: "svc_a", To: "bq_ds", Verb: "Loads terms", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
		{From: "svc_b", To: "bq_ds", Verb: "Updates BQ", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
		{From: "svc_c", To: "bq_ds", Verb: "Queries BQ", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e3"}},
		// 2 identical-verb edges to cfg_bucket MUST bundle consistently at minBundleSize=2.
		{From: "svc_a", To: "cfg_bucket", Verb: "Reads config", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e4"}},
		{From: "svc_b", To: "cfg_bucket", Verb: "Reads config", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e5"}},
	}
	// Push active edge count >= 20 so the old multi-verb fallback branch would have triggered.
	for i := range 16 {
		id := fmt.Sprintf("pub_%02d", i)
		comps = append(comps, layoutComp(id))
		placements = append(placements, manifest.Placement{ComponentID: id, Column: 0})
		edges = append(edges, manifest.Edge{
			From: id, To: "bus_topic", Verb: "Publishes", FlowKind: manifest.FlowRuntime,
			SemanticTag: "async", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{fmt.Sprintf("ep_%d", i)},
		})
	}
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components:    comps,
		Views: []manifest.View{{
			ID: manifest.SystemIndexViewID, Title: "Distinct Verbs Preserved",
			Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
			Placements: placements, Edges: edges,
		}},
	}
	raw, err := BuildHTML(m, reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type bundleRes struct {
		OK     bool     `json:"ok"`
		Labels []string `json:"labels"`
	}
	got := evalRoutedPage[bundleRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => ({
		ok: r.ok,
		labels: Array.from(document.querySelectorAll('svg.connector-layer g.verb-pill text')).map(t => t.textContent.trim())
	}))`)
	if !got.OK {
		t.Fatalf("expected clean render, got %+v", got)
	}
	for _, want := range []string{"Loads terms", "Updates BQ", "Queries BQ", "Reads config (2×)", "Publishes (16×)"} {
		if !slices.Contains(got.Labels, want) {
			t.Fatalf("expected pill %q in %v", want, got.Labels)
		}
	}
	for _, lbl := range got.Labels {
		if strings.Contains(lbl, "(3×)") {
			t.Fatalf("distinct-verb edges were erroneously merged into %q (all labels: %v)", lbl, got.Labels)
		}
	}
}

func TestHeadlessChromeMultiColumnBottomFacePortOrderingZeroCrossings(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "proj", Title: "roiback-translator-dev", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "targets", Title: "Multi-Column Targets", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 20},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Multi-Column Bottom-Face Port Ordering",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "targets"},
		Placements: []manifest.Placement{
			{ComponentID: "col0_top", ContainerID: "targets", Column: 0},
			{ComponentID: "col0_mid", ContainerID: "targets", Column: 0},
			{ComponentID: "col0_deeper", ContainerID: "targets", Column: 0},
			{ComponentID: "col1_higher", ContainerID: "targets", Column: 1},
			{ComponentID: "right_hub", Column: 2},
		},
		Edges: []manifest.Edge{
			{From: "col0_top", To: "col0_mid", Verb: "Step 1", FlowKind: manifest.FlowRuntime, SemanticTag: "traffic", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e0a"}},
			{From: "right_hub", To: "col0_deeper", Verb: "Calls deep", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			{From: "right_hub", To: "col1_higher", Verb: "Calls high", FlowKind: manifest.FlowRuntime, SemanticTag: "async", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e2"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type multiColRes struct {
		OK        bool    `json:"ok"`
		CxDiff    float64 `json:"cxDiff"`
		Bridges   int     `json:"bridges"`
		Crosses   int     `json:"crosses"`
		HighExitX float64 `json:"highExitX"`
		DeepExitX float64 `json:"deepExitX"`
	}
	got := evalRoutedPage[multiColRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const rectOf = id => {
			const cr = document.querySelector('.arch-card[data-component-id="' + id + '"]').getBoundingClientRect();
			return { left: cr.left - stage.left, right: cr.right - stage.left, top: cr.top - stage.top, bottom: cr.bottom - stage.top, cx: cr.left - stage.left + cr.width / 2 };
		};
		const deep = rectOf('col0_deeper');
		const high = rectOf('col1_higher');
		const hub = rectOf('right_hub');
		const segs = Array.from(document.querySelectorAll('svg.connector-layer line')).map(ln => ({
			x1: parseFloat(ln.getAttribute('x1')), y1: parseFloat(ln.getAttribute('y1')),
			x2: parseFloat(ln.getAttribute('x2')), y2: parseFloat(ln.getAttribute('y2')),
			stroke: ln.getAttribute('stroke')
		}));
		const pairStrokes = new Set(['#0d9488', '#6366f1']);
		let crosses = 0;
		for (let i = 0; i < segs.length; i++) {
			const a = segs[i];
			if (!pairStrokes.has(a.stroke)) continue;
			const aH = Math.abs(a.y1 - a.y2) < 0.5;
			for (let j = i + 1; j < segs.length; j++) {
				const b = segs[j];
				if (!pairStrokes.has(b.stroke) || a.stroke === b.stroke) continue;
				const bH = Math.abs(b.y1 - b.y2) < 0.5;
				if (aH === bH) continue;
				const h = aH ? a : b;
				const v = aH ? b : a;
				if (v.x1 > Math.min(h.x1, h.x2) + 1 && v.x1 < Math.max(h.x1, h.x2) - 1 &&
					h.y1 > Math.min(v.y1, v.y2) + 1 && h.y1 < Math.max(v.y1, v.y2) - 1) {
					crosses++;
				}
			}
		}
		const exitX = stroke => {
			for (const s of segs) {
				if (s.stroke === stroke && Math.abs(s.y1 - hub.bottom) < 2) return s.x1;
			}
			return -1;
		};
		return {
			ok: r.ok,
			cxDiff: Math.abs(high.cx - deep.cx),
			bridges: document.querySelectorAll('svg.connector-layer path[data-bridge="1"]').length,
			crosses,
			highExitX: exitX('#6366f1'),
			deepExitX: exitX('#0d9488')
		};
	})`)
	if !got.OK || got.CxDiff <= 150 {
		t.Fatalf("expected clean multi-column render with |oa.cx - ob.cx| > 150, got %+v", got)
	}
	if got.Crosses != 0 || got.Bridges != 0 || got.HighExitX <= 0 || got.HighExitX >= got.DeepExitX {
		t.Fatalf("expected 0 crossings on multi-column down-left bottom ports (highExitX < deepExitX), got %+v", got)
	}

	// Verify right-side EXTERNAL_ZONE source enters internal target via its right port.
	extConts := []manifest.Container{
		{ID: "proj", Title: "roiback-dwh", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "managed", Title: "BigQuery Datasets", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 20},
		{ID: "ext_zone", Title: "External Zone", Kind: manifest.ContainerExternalZone, OrderHint: 600},
	}
	extView := manifest.View{
		ID: manifest.SystemIndexViewID, Title: "External Right Source",
		Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "managed", "ext_zone"},
		Placements: []manifest.Placement{
			{ComponentID: "bq_target", ContainerID: "managed", Column: 0},
			{ComponentID: "ext_sync", ContainerID: "ext_zone", Column: 2},
		},
		Edges: []manifest.Edge{
			{From: "ext_sync", To: "bq_target", Verb: "SQL ELT sync", FlowKind: manifest.FlowRuntime, SemanticTag: "cicd", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"e_ext"}},
		},
	}
	extRaw, err := BuildHTML(layoutManifest(extConts, extView), reg)
	if err != nil {
		t.Fatalf("BuildHTML ext: %v", err)
	}
	extGot := evalRoutedPage[bool](t, chromePath, extRaw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		if (!r.ok) return false;
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const bq = document.querySelector('.arch-card[data-component-id="bq_target"]').getBoundingClientRect();
		const bqRight = bq.right - stage.left;
		return Array.from(document.querySelectorAll('svg.connector-layer line')).some(ln =>
			Boolean(ln.getAttribute('marker-end')) && Math.abs(parseFloat(ln.getAttribute('x2')) - bqRight) < 2
		);
	})`)
	if !extGot {
		t.Fatalf("expected right-side EXTERNAL_ZONE source to enter target right port")
	}
}

func TestHeadlessChromeLeftToRightFanOutJunctionAndLeftPorts(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "proj", Title: "roiback-scraping", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "zone", Title: "Private Workloads & Queues", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 20},
	}
	placements := []manifest.Placement{{ComponentID: "scrape_chain", ContainerID: "zone", Column: 0}}
	var edges []manifest.Edge
	for i := range 4 {
		qid := fmt.Sprintf("task_queue_%d", i)
		placements = append(placements, manifest.Placement{ComponentID: qid, ContainerID: "zone", Column: 1})
		edges = append(edges, manifest.Edge{
			From: "scrape_chain", To: qid, Verb: "Enqueues task", FlowKind: manifest.FlowRuntime,
			SemanticTag: "async", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{fmt.Sprintf("eq_%d", i)},
		})
	}
	raw, err := BuildHTML(layoutManifest(containers, manifest.View{
		ID: manifest.SystemIndexViewID, Title: "Left-to-Right Fan-Out Corridor",
		Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "zone"}, Placements: placements, Edges: edges,
	}), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type fanOutRes struct {
		OK            bool     `json:"ok"`
		JunctionX     float64  `json:"junctionX"`
		HubRight      float64  `json:"hubRight"`
		MinTargetLeft float64  `json:"minTargetLeft"`
		LeftEntries   int      `json:"leftEntries"`
		Labels        []string `json:"labels"`
	}
	got := evalRoutedPage[fanOutRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const hub = document.querySelector('.arch-card[data-component-id="scrape_chain"]').getBoundingClientRect();
		const hubRight = hub.right - stage.left;
		const targets = [0, 1, 2, 3].map(i => {
			const cr = document.querySelector('.arch-card[data-component-id="task_queue_' + i + '"]').getBoundingClientRect();
			return { left: cr.left - stage.left, top: cr.top - stage.top, bottom: cr.bottom - stage.top };
		});
		const minTargetLeft = Math.min(...targets.map(t => t.left));
		const circle = document.querySelector('svg.connector-layer circle');
		const junctionX = circle ? parseFloat(circle.getAttribute('cx')) : -1;
		const arrowSegs = Array.from(document.querySelectorAll('svg.connector-layer line'))
			.filter(ln => ln.getAttribute('marker-end'))
			.map(ln => ({ x2: parseFloat(ln.getAttribute('x2')), y2: parseFloat(ln.getAttribute('y2')) }));
		let leftEntries = 0;
		for (const t of targets) {
			if (arrowSegs.some(s => Math.abs(s.x2 - t.left) < 2 && s.y2 >= t.top && s.y2 <= t.bottom)) {
				leftEntries++;
			}
		}
		const labels = Array.from(document.querySelectorAll('svg.connector-layer g.verb-pill text')).map(el => el.textContent.trim());
		return { ok: r.ok, junctionX, hubRight, minTargetLeft, leftEntries, labels };
	})`)
	if !got.OK || !slices.Contains(got.Labels, "Enqueues task (4×)") {
		t.Fatalf("expected clean render with 'Enqueues task (4×)' pill, got %+v", got)
	}
	if got.JunctionX < got.HubRight || got.JunctionX > got.MinTargetLeft {
		t.Fatalf("expected junctionX %.1f inside [hub.right=%.1f, minTarget.left=%.1f]", got.JunctionX, got.HubRight, got.MinTargetLeft)
	}
	if got.LeftEntries != 4 {
		t.Fatalf("expected all 4 fan-out targets entered on their left face, got %d (%+v)", got.LeftEntries, got)
	}

	// Also verify left-to-right fan_in (e.g. Shared VPC (2×) -> external VPN project) places junction in [maxSrc.right, hub.left].
	fanInConts := []manifest.Container{
		{ID: "proj", Title: "roiback-app", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "vpc", Title: "vpc-app", Kind: manifest.ContainerVPC, ParentContainerID: "proj", OrderHint: 20},
		{ID: "ext", Title: "External Zone", Kind: manifest.ContainerExternalZone, OrderHint: 600},
	}
	fanInRaw, err := BuildHTML(layoutManifest(fanInConts, manifest.View{
		ID: manifest.SystemIndexViewID, Title: "Left-to-Right Fan-In Corridor",
		Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "vpc", "ext"},
		Placements: []manifest.Placement{
			{ComponentID: "crj_worker", ContainerID: "vpc", Column: 0},
			{ComponentID: "vm_vpn_test", ContainerID: "vpc", Column: 0},
			{ComponentID: "shared_vpn", ContainerID: "ext", Column: 2},
		},
		Edges: []manifest.Edge{
			{From: "crj_worker", To: "shared_vpn", Verb: "Shared VPC", FlowKind: manifest.FlowRuntime, SemanticTag: "hybrid", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"ev1"}},
			{From: "vm_vpn_test", To: "shared_vpn", Verb: "Shared VPC", FlowKind: manifest.FlowRuntime, SemanticTag: "hybrid", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"ev2"}},
		},
	}), reg)
	if err != nil {
		t.Fatalf("BuildHTML fan-in: %v", err)
	}
	type fanInRes struct {
		OK          bool    `json:"ok"`
		JunctionX   float64 `json:"junctionX"`
		MaxSrcRight float64 `json:"maxSrcRight"`
		HubLeft     float64 `json:"hubLeft"`
	}
	gotIn := evalRoutedPage[fanInRes](t, chromePath, fanInRaw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const s1 = document.querySelector('.arch-card[data-component-id="crj_worker"]').getBoundingClientRect();
		const s2 = document.querySelector('.arch-card[data-component-id="vm_vpn_test"]').getBoundingClientRect();
		const hub = document.querySelector('.arch-card[data-component-id="shared_vpn"]').getBoundingClientRect();
		const circle = document.querySelector('svg.connector-layer circle');
		return {
			ok: r.ok,
			junctionX: circle ? parseFloat(circle.getAttribute('cx')) : -1,
			maxSrcRight: Math.max(s1.right, s2.right) - stage.left,
			hubLeft: hub.left - stage.left
		};
	})`)
	if !gotIn.OK || gotIn.JunctionX < gotIn.MaxSrcRight || gotIn.JunctionX > gotIn.HubLeft {
		t.Fatalf("expected fan-in junction inside [maxSrc.right, hub.left], got %+v", gotIn)
	}
}

func TestHeadlessChromeBundledPillFootnotesAndOrphanShelfAvoidance(t *testing.T) {
	chromePath := requireChromeForTest(t)
	reg := loadTestIcons(t)

	containers := []manifest.Container{
		{ID: "proj", Title: "roiback-data", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "managed", Title: "Managed Services", Kind: manifest.ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "proj", OrderHint: 20},
		{ID: "ext", Title: "External", Kind: manifest.ContainerExternalZone, OrderHint: 600},
	}
	v := manifest.View{
		ID:           manifest.SystemIndexViewID,
		Title:        "Mixed Footnote Bundles & Orphan Shelf Avoidance",
		Archetype:    manifest.ArchetypeLayeredFlow,
		AccentMode:   manifest.AccentRuntime,
		ContainerIDs: []string{"proj", "managed", "ext"},
		Placements: []manifest.Placement{
			{ComponentID: "app_a", ContainerID: "managed", Column: 0},
			{ComponentID: "app_b", ContainerID: "managed", Column: 0},
			{ComponentID: "bucket_rw", ContainerID: "managed", Column: 1},
			{ComponentID: "bq_mart", ContainerID: "managed", Column: 1},
			{ComponentID: "orphan_1", ContainerID: "managed", Column: 0},
			{ComponentID: "orphan_2", ContainerID: "managed", Column: 1},
			{ComponentID: "vpn_ext", ContainerID: "ext", Column: 3},
		},
		Edges: []manifest.Edge{
			// Mixed footnote bundle: edge 0 has rationale -> [1], edge 1 has empty rationale -> 0, bundled pill must preserve [1].
			{From: "app_a", To: "bucket_rw", Verb: "Reads/writes", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceInferred, InferenceRationale: "IAM roles/storage.objectAdmin"},
			{From: "app_b", To: "bucket_rw", Verb: "Reads/writes", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceInferred, InferenceRationale: ""},
			// Multi-footnote bundle: edges carry [2] and [3], bundled pill must preserve [2,3].
			{From: "app_a", To: "bq_mart", Verb: "Queries BQ", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceInferred, InferenceRationale: "SA bigquery.jobUser"},
			{From: "app_b", To: "bq_mart", Verb: "Queries BQ", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceInferred, InferenceRationale: "Env BQ_DATASET"},
			// Cross-container wire whose endpoints are outside .orphan-shelf.
			{From: "app_b", To: "vpn_ext", Verb: "Refs VPN proj", FlowKind: manifest.FlowRuntime, SemanticTag: "hybrid", Provenance: manifest.ProvenanceVerified, EvidenceEdgeIDs: []string{"ev_vpn"}},
		},
	}
	raw, err := BuildHTML(layoutManifest(containers, v), reg)
	if err != nil {
		t.Fatalf("BuildHTML: %v", err)
	}

	type checkRes struct {
		OK             bool     `json:"ok"`
		Labels         []string `json:"labels"`
		HasOrphanShelf bool     `json:"hasOrphanShelf"`
		OrphanShelfHit bool     `json:"orphanShelfHit"`
	}
	got := evalRoutedPage[checkRes](t, chromePath, raw, `window.__GCP_ARCH_RENDER_PROMISE__.then(r => {
		const stage = document.querySelector('.diagram-stage').getBoundingClientRect();
		const shelf = document.querySelector('.orphan-shelf');
		let orphanShelfHit = false;
		if (shelf) {
			const sr = shelf.getBoundingClientRect();
			const sb = { l: sr.left - stage.left, t: sr.top - stage.top, r: sr.right - stage.left, b: sr.bottom - stage.top };
			for (const ln of document.querySelectorAll('svg.connector-layer line')) {
				const x1 = parseFloat(ln.getAttribute('x1')), y1 = parseFloat(ln.getAttribute('y1'));
				const x2 = parseFloat(ln.getAttribute('x2')), y2 = parseFloat(ln.getAttribute('y2'));
				if (!(Math.max(x1, x2) <= sb.l + 0.5 || Math.min(x1, x2) >= sb.r - 0.5 || Math.max(y1, y2) <= sb.t + 0.5 || Math.min(y1, y2) >= sb.b - 0.5)) {
					orphanShelfHit = true;
				}
			}
		}
		const labels = Array.from(document.querySelectorAll('svg.connector-layer g.verb-pill text')).map(el => el.textContent.trim());
		return { ok: r.ok, labels, hasOrphanShelf: Boolean(shelf), orphanShelfHit };
	})`)
	if !got.OK || !got.HasOrphanShelf {
		t.Fatalf("expected clean render with .orphan-shelf present, got %+v", got)
	}
	if !slices.Contains(got.Labels, "Reads/writes (2×) [1]") {
		t.Fatalf("expected mixed-footnote bundled pill 'Reads/writes (2×) [1]', got %v", got.Labels)
	}
	if !slices.Contains(got.Labels, "Queries BQ (2×) [2,3]") {
		t.Fatalf("expected multi-footnote bundled pill 'Queries BQ (2×) [2,3]', got %v", got.Labels)
	}
	if got.OrphanShelfHit {
		t.Fatalf("expected active wires to avoid .orphan-shelf, got %+v", got)
	}
}
