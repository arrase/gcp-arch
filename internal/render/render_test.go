package render

import (
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

func loadTestIcons(t *testing.T) *icons.Registry {
	t.Helper()
	reg, err := icons.Load()
	if err != nil {
		t.Fatalf("icons.Load: %v", err)
	}
	return reg
}

func mustPrepare(t *testing.T, m *manifest.Manifest, reg *icons.Registry) *PreparedDocument {
	t.Helper()
	doc, err := PrepareDocument(m, reg)
	if err != nil {
		t.Fatalf("PrepareDocument: %v", err)
	}
	return doc
}

func findPreparedContainer(nodes []PreparedContainerNode, id string) *PreparedContainerNode {
	for i := range nodes {
		if nodes[i].ID == id {
			return &nodes[i]
		}
		if hit := findPreparedContainer(nodes[i].Children, id); hit != nil {
			return hit
		}
		if hit := findPreparedContainer(nodes[i].PrimaryChildren, id); hit != nil {
			return hit
		}
		if hit := findPreparedContainer(nodes[i].SecondaryChildren, id); hit != nil {
			return hit
		}
	}
	return nil
}

func TestPrepareSevenLevelHierarchyAndSkippedAncestors(t *testing.T) {
	reg := loadTestIcons(t)
	containers := []manifest.Container{
		{ID: "org", Title: "Acme Org", Kind: manifest.ContainerOrg},
		{ID: "fld", Title: "Prod Folder", Kind: manifest.ContainerFolder, ParentContainerID: "org"},
		{ID: "proj", Title: "App Project", Kind: manifest.ContainerProject, ParentContainerID: "fld"},
		{ID: "vpc", Title: "Prod VPC", Kind: manifest.ContainerVPC, ParentContainerID: "proj"},
		{ID: "reg", Title: "us-central1", Kind: manifest.ContainerRegion, ParentContainerID: "vpc"},
		{ID: "sub_priv", Title: "Private Subnet", Kind: manifest.ContainerSubnet, Exposure: "PRIVATE", ParentContainerID: "reg"},
		{ID: "gke", Title: "GKE Prod", Kind: manifest.ContainerGKECluster, ParentContainerID: "sub_priv"},
		{ID: "psa", Title: "PSA Zone", Kind: manifest.ContainerPSAZone, Exposure: "PSA", ParentContainerID: "reg"},
	}
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Containers:    containers,
		Components: []manifest.Component{
			{ID: "app", Title: "App Service", IconKey: "google_kubernetes_engine", ComponentKind: manifest.KindWorkload, ProjectID: "p"},
			{ID: "db", Title: "Primary DB", IconKey: "alloydb", ComponentKind: manifest.KindDatastore, ProjectID: "p"},
		},
		ExcludedResources: []manifest.ExcludedResource{{
			URI: "//logging.googleapis.com/projects/p/sinks/_Default", AssetType: "logging.googleapis.com/LogSink",
			ProjectID: "p", Reason: "Default sink omitted",
		}},
		Views: []manifest.View{
			{
				ID: manifest.SystemIndexViewID, Title: "Overview", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				ContainerIDs: []string{"org", "fld", "proj", "vpc", "reg", "sub_priv", "gke", "psa"},
				Placements: []manifest.Placement{
					{ComponentID: "app", ContainerID: "gke", Column: 2},
					{ComponentID: "db", ContainerID: "psa", Column: 4},
				},
				Edges: []manifest.Edge{{From: "app", To: "db", Verb: "Queries", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified}},
			},
			{
				ID: "skip_level", Title: "Skipped", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				ContainerIDs: []string{"proj", "gke"},
				Placements: []manifest.Placement{
					{ComponentID: "app", ContainerID: "gke", Column: 0},
					{ComponentID: "db", ContainerID: "proj", Column: 1},
				},
				Edges: []manifest.Edge{{From: "app", To: "db", Verb: "Queries", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified}},
			},
		},
	}

	doc := mustPrepare(t, m, reg)
	if got := findPreparedContainer(doc.Views[0].RootContainers, "gke").Depth; got != 7 {
		t.Fatalf("expected 7-level container depth for gke, got %d", got)
	}
	if got := findPreparedContainer(doc.Views[1].RootContainers, "gke").Depth; got != 2 {
		t.Fatalf("expected skipped-level container depth 2 for gke under proj, got %d", got)
	}

	raw, err := BuildDrawio(m, reg)
	if err != nil {
		t.Fatalf("BuildDrawio: %v", err)
	}
	s := string(raw)
	if strings.Contains(s, "Excluded (1)") || strings.Contains(s, "Default sink omitted") {
		t.Fatalf("expected excluded_resources omitted from rendered draw.io XML")
	}
	verifyDrawioXMLInvariants(t, m, reg, raw)
}

func TestPrepareFullMembersAndNoStageBanners(t *testing.T) {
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
			},
			{ID: "df_etl", Title: "CDC Dataflow Job", IconKey: "dataflow", ComponentKind: manifest.KindPipeline, ProjectID: "p"},
			{ID: "vertex_llm", Title: "Vertex Endpoint", IconKey: "vertexai", ComponentKind: manifest.KindPipeline, ProjectID: "p"},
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
					{From: "cohort_triggers", To: "df_etl", Verb: "deploys pipeline", FlowKind: manifest.FlowCICD, Provenance: manifest.ProvenanceVerified},
					{From: "df_etl", To: "vertex_llm", Verb: "streams features", FlowKind: manifest.FlowRuntime, Provenance: manifest.ProvenanceVerified},
				},
			},
		},
	}

	raw, err := BuildDrawio(m, reg)
	if err != nil {
		t.Fatalf("BuildDrawio: %v", err)
	}
	s := string(raw)
	for _, mem := range members {
		if !strings.Contains(s, mem) {
			t.Fatalf("cohort member %q was omitted from draw.io XML", mem)
		}
	}
	if !strings.Contains(s, "svc-storefront") {
		t.Fatalf("expected service_project_id chip in draw.io XML")
	}
	verifyDrawioXMLInvariants(t, m, reg, raw)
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

func TestGroupLeafContainerLanesRankOrderAndOrphanShelf(t *testing.T) {
	cards := []PreparedCard{
		{ComponentID: "idle_0", Title: "Idle 0", TopoRank: 0},
		{ComponentID: "conn_1", Title: "Conn 1", TopoRank: 1},
		{ComponentID: "idle_2", Title: "Idle 2", TopoRank: 2},
		{ComponentID: "conn_7", Title: "Conn 7", TopoRank: 7},
	}
	connected := map[string]bool{"conn_1": true, "conn_7": true}

	t.Run("InternalLeafSplitsOrphansAndPreservesRankOrder", func(t *testing.T) {
		lanes, orphans := groupLeafContainerLanes(cards, 4, connected, true)
		if len(lanes) != 2 || lanes[0].Cards[0].ComponentID != "conn_1" || lanes[1].Cards[0].ComponentID != "conn_7" {
			t.Fatalf("expected strict ascending TopoRank (conn_1 then conn_7), got %+v", lanes)
		}
		if len(orphans) != 2 || orphans[0].ComponentID != "idle_0" || orphans[1].ComponentID != "idle_2" {
			t.Fatalf("expected 2 sorted orphan cards, got %+v", orphans)
		}
		if cols := orphanGridColumnCount(len(orphans)); cols != 2 {
			t.Fatalf("orphanGridColumnCount(2) = %d, want 2", cols)
		}
	})

	t.Run("ExternalZoneNeverUsesOrphanShelf", func(t *testing.T) {
		lanes, orphans := groupLeafContainerLanes(cards, 4, connected, false)
		if len(orphans) != 0 || len(lanes) != 4 {
			t.Fatalf("expected 4 lanes and 0 orphans for EXTERNAL_ZONE, got lanes=%d orphans=%d", len(lanes), len(orphans))
		}
	})

	t.Run("OnlyDisconnectedCardsStayInDirectLanes", func(t *testing.T) {
		lanes, orphans := groupLeafContainerLanes(cards, 4, map[string]bool{}, true)
		if len(orphans) != 0 || len(lanes) != 4 {
			t.Fatalf("expected all-disconnected cards in DirectLanes, got lanes=%d orphans=%d", len(lanes), len(orphans))
		}
	})
}

func TestWrapLaneColumnThresholds(t *testing.T) {
	if got := wrapLaneColumnCount(7); got != 0 {
		t.Fatalf("wrapLaneColumnCount(7) = %d, want 0", got)
	}
	if got := wrapLaneColumnCount(8); got < 4 {
		t.Fatalf("wrapLaneColumnCount(8) = %d, want >= 4", got)
	}
	if got := wrapLaneColumnCount(9); got != 5 {
		t.Fatalf("wrapLaneColumnCount(9) = %d, want 5", got)
	}
}

func TestDynamicViewLegendAndHybridTag(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{ID: "vpn", Title: "Cloud VPN", IconKey: "cloud_vpn", ComponentKind: manifest.KindIngress, ProjectID: "p"},
			{ID: "app", Title: "Core App", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "p"},
			{ID: "db", Title: "Primary DB", IconKey: "cloud_sql", ComponentKind: manifest.KindDatastore, ProjectID: "p"},
		},
		Views: []manifest.View{
			{
				ID: manifest.SystemIndexViewID, Title: "Hybrid Verified View", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				Placements: []manifest.Placement{{ComponentID: "vpn", Column: 0}, {ComponentID: "app", Column: 1}, {ComponentID: "db", Column: 2}},
				Edges: []manifest.Edge{
					{From: "vpn", To: "app", Verb: "Tunnel", FlowKind: manifest.FlowRuntime, SemanticTag: "hybrid", Provenance: manifest.ProvenanceVerified},
					{From: "app", To: "db", Verb: "Reads", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceVerified},
				},
			},
			{
				ID: "inferred_view", Title: "Inferred View", Archetype: manifest.ArchetypeLayeredFlow, AccentMode: manifest.AccentRuntime,
				Placements: []manifest.Placement{{ComponentID: "app", Column: 0}, {ComponentID: "db", Column: 1}},
				Edges: []manifest.Edge{
					{From: "app", To: "db", Verb: "Queries", FlowKind: manifest.FlowRuntime, SemanticTag: "data", Provenance: manifest.ProvenanceInferred},
				},
			},
		},
	}

	doc := mustPrepare(t, m, reg)
	v0Legend := doc.Views[0].LegendItems
	if len(v0Legend) != 2 || v0Legend[0].CSSClass != "data" || v0Legend[1].CSSClass != "hybrid" {
		t.Fatalf("expected [data, hybrid] in v0 legend, got %+v", v0Legend)
	}
	v1Legend := doc.Views[1].LegendItems
	if len(v1Legend) != 2 || v1Legend[0].CSSClass != "data" || v1Legend[1].CSSClass != "inferred" {
		t.Fatalf("expected [data, inferred] in v1 legend, got %+v", v1Legend)
	}

	raw, err := BuildDrawio(m, reg)
	if err != nil {
		t.Fatalf("BuildDrawio: %v", err)
	}
	verifyDrawioXMLInvariants(t, m, reg, raw)
}

func TestDeriveRoleTagMappings(t *testing.T) {
	cases := []struct {
		name string
		comp manifest.Component
		want string
	}{
		{name: "cloud_scheduler", comp: manifest.Component{ID: "sched", Title: "Nightly Cron", IconKey: "cloud_scheduler", ComponentKind: manifest.KindPipeline}, want: "async"},
		{name: "dataform", comp: manifest.Component{ID: "df", Title: "SQLX Repo", IconKey: "dataform", ComponentKind: manifest.KindPipeline}, want: "data"},
		{name: "artifact_registry", comp: manifest.Component{ID: "ar", Title: "Container Repo", IconKey: "artifact_registry", ComponentKind: manifest.KindDatastore}, want: "cicd"},
		{name: "cohort_bigquery", comp: manifest.Component{ID: "bq_coh", Title: "Dataset (6x)", IconKey: "bigquery", ComponentKind: manifest.KindCohort}, want: "data"},
		{name: "cohort_alloydb", comp: manifest.Component{ID: "adb_coh", Title: "AlloyDB (2x)", IconKey: "alloydb", ComponentKind: manifest.KindCohort}, want: "data"},
		{name: "dialogflow", comp: manifest.Component{ID: "df_ai", Title: "Bot", IconKey: "dialogflow"}, want: "ai"},
		{name: "cloud_router", comp: manifest.Component{ID: "rtr", Title: "Router", IconKey: "cloud_router"}, want: "hybrid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveRoleTag(tc.comp); got != tc.want {
				t.Fatalf("deriveRoleTag(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestSingleProjectBadgeSuppressionAndMultiProjectRetention(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{
				ID: "a", Title: "App A", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload,
				ProjectID: "proj-a", ServiceProjectID: "proj-a",
				Badges: []manifest.ComponentBadge{{Kind: "project", Label: "proj-a"}, {Kind: "sa", Label: "sa: app-a"}},
			},
			{ID: "b", Title: "App B", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "proj-b", ServiceProjectID: "proj-b"},
			{
				ID: "c", Title: "Cross Svc", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload,
				ProjectID: "proj-a", ServiceProjectID: "svc-other",
				Badges: []manifest.ComponentBadge{{Kind: "project", Label: "proj-a"}, {Kind: "project", Label: "svc-other"}},
			},
		},
		Views: []manifest.View{
			{ID: manifest.SystemIndexViewID, Title: "Multi-Project", Placements: []manifest.Placement{{ComponentID: "a", Column: 0}, {ComponentID: "b", Column: 1}}},
			{ID: "single_proj", Title: "Single-Project", Placements: []manifest.Placement{{ComponentID: "a", Column: 0}, {ComponentID: "c", Column: 1}}},
		},
	}

	doc := mustPrepare(t, m, reg)
	hasBadge := func(card PreparedCard, kind, label string) bool {
		return slices.ContainsFunc(card.Badges, func(b manifest.ComponentBadge) bool {
			return b.Kind == kind && b.Label == label
		})
	}
	if !hasBadge(doc.Views[0].LeftUncontainedLanes[0].Cards[0], "project", "proj-a") {
		t.Fatalf("expected project badge retained in multi-project view")
	}
	cardA := doc.Views[1].LeftUncontainedLanes[0].Cards[0]
	if hasBadge(cardA, "project", "proj-a") || !hasBadge(cardA, "sa", "sa: app-a") {
		t.Fatalf("unexpected badges on single-project cardA: %+v", cardA.Badges)
	}
	cardC := doc.Views[1].LeftUncontainedLanes[1].Cards[0]
	if hasBadge(cardC, "project", "proj-a") || !hasBadge(cardC, "project", "svc-other") {
		t.Fatalf("unexpected badges on cross-project cardC: %+v", cardC.Badges)
	}
}

func TestDuplicateTitleDisambiguationAndSixCardLane(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Containers:    []manifest.Container{{ID: "proj", Title: "hkb-dev", Kind: manifest.ContainerProject}},
		Components: []manifest.Component{
			{ID: "run_admin", Title: "admin-next", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "p"},
			{ID: "ar_admin", Title: "admin-next", IconKey: "artifact_registry", ComponentKind: manifest.KindDatastore, ProjectID: "p"},
			{ID: "run_scrape", Title: "scrape-chain", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "p"},
			{ID: "q_scrape", Title: "scrape-chain", IconKey: "cloud_tasks", ComponentKind: manifest.KindMessaging, ProjectID: "p"},
			{ID: "ps_events", Title: "events", IconKey: "pubsub", ComponentKind: manifest.KindMessaging, ProjectID: "p"},
			{ID: "bq_events", Title: "events", IconKey: "bigquery", ComponentKind: manifest.KindDatastore, ProjectID: "p"},
		},
		Views: []manifest.View{{
			ID: manifest.SystemIndexViewID, Title: "Duplicate Titles View", ContainerIDs: []string{"proj"},
			Placements: []manifest.Placement{
				{ComponentID: "run_admin", ContainerID: "proj", Column: 1},
				{ComponentID: "ar_admin", ContainerID: "proj", Column: 1},
				{ComponentID: "run_scrape", ContainerID: "proj", Column: 1},
				{ComponentID: "q_scrape", ContainerID: "proj", Column: 1},
				{ComponentID: "ps_events", ContainerID: "proj", Column: 1},
				{ComponentID: "bq_events", ContainerID: "proj", Column: 1},
			},
			Edges: []manifest.Edge{{From: "run_scrape", To: "q_scrape", Verb: "enqueues", FlowKind: manifest.FlowRuntime}},
		}},
	}

	doc := mustPrepare(t, m, reg)
	v0Root := doc.Views[0].RootContainers[0]
	gotTitles := make(map[string]string)
	for _, lane := range v0Root.DirectLanes {
		for _, c := range lane.Cards {
			gotTitles[c.ComponentID] = c.Title
		}
	}
	for _, c := range v0Root.OrphanCards {
		gotTitles[c.ComponentID] = c.Title
	}
	wantTitles := map[string]string{
		"run_admin":  "admin-next",
		"ar_admin":   "admin-next (Registry)",
		"run_scrape": "scrape-chain",
		"q_scrape":   "scrape-chain (Queue)",
		"ps_events":  "events (Topic)",
		"bq_events":  "events (Dataset)",
	}
	for id, want := range wantTitles {
		if gotTitles[id] != want {
			t.Fatalf("card %s Title = %q, want %q", id, gotTitles[id], want)
		}
	}
}

func TestSortContainersForLayoutMixedFolderProjectTransitivity(t *testing.T) {
	containers := []manifest.Container{
		{ID: "f_no_vpc", Title: "Ops Folder", Kind: manifest.ContainerFolder, OrderHint: 10},
		{ID: "p_app", Title: "App Project", Kind: manifest.ContainerProject, OrderHint: 10},
		{ID: "f_with_vpc", Title: "Net Folder", Kind: manifest.ContainerFolder, OrderHint: 10},
		{ID: "vpc_child", Title: "Prod VPC", Kind: manifest.ContainerVPC, ParentContainerID: "f_with_vpc", OrderHint: 10},
		{ID: "reg_other", Title: "Region", Kind: manifest.ContainerRegion, OrderHint: 10},
	}
	children := map[string][]manifest.Container{"f_with_vpc": {containers[3]}}
	siblings := []manifest.Container{containers[0], containers[1], containers[2], containers[4]}
	want := []string{"f_with_vpc", "p_app", "reg_other", "f_no_vpc"}

	var permute func(int)
	permute = func(k int) {
		if k == len(siblings) {
			cp := slices.Clone(siblings)
			sortContainersForLayout(cp, children, make(map[string]bool))
			got := []string{cp[0].ID, cp[1].ID, cp[2].ID, cp[3].ID}
			if !slices.Equal(got, want) {
				t.Fatalf("permutation produced %v, want %v", got, want)
			}
			return
		}
		for i := k; i < len(siblings); i++ {
			siblings[k], siblings[i] = siblings[i], siblings[k]
			permute(k + 1)
			siblings[k], siblings[i] = siblings[i], siblings[k]
		}
	}
	permute(0)
}

func TestPrepareAndBuildDrawioCycleSafety(t *testing.T) {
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

	raw, err := BuildDrawio(m, reg)
	if err != nil {
		t.Fatalf("BuildDrawio on cyclic containers: %v", err)
	}
	for _, id := range []string{"n_s1", "n_s2", "n_s3"} {
		if !strings.Contains(string(raw), `id="`+id+`"`) {
			t.Fatalf("expected cell %q rendered despite container cycles", id)
		}
	}
	verifyDrawioXMLInvariants(t, m, reg, raw)
}

func TestPrepareCardSubRankAndShortTailWidening(t *testing.T) {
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
	cards := doc.Views[0].LeftUncontainedLanes[0].Cards
	got := []string{cards[0].ComponentID, cards[1].ComponentID, cards[2].ComponentID}
	want := []string{"m_sub0_first", "a_sub0_second", "z_sub1"}
	if !slices.Equal(got, want) {
		t.Fatalf("card order = %v, want %v", got, want)
	}

	for _, tok := range []string{"abcdefghijklmnop_ab", "abcdefghijklmnopq_ab", "abcdefghijklmnopqr_ab"} {
		prefix, nb, ok := splitShortTailToken(tok)
		if !ok || prefix+nb != tok || utf8.RuneCountInString(nb) <= maxNarrowNBChunkRunes || !isCardWide(tok, "", nil, nil) {
			t.Fatalf("short-tail widening failed for %q", tok)
		}
	}
}

func TestBuildDrawioOmitsLegacyChromeAndEscapesHTML(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Metadata:      manifest.Metadata{GeneratedAt: "2026-12-04T00:00:00Z", Scopes: []string{"projects/demo-app"}},
		Components: []manifest.Component{
			{
				ID: "svc_a", Title: `App <script>alert(1)</script>`, Subtitle: `A & B "quoted"`,
				IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "demo-app",
				Badges: []manifest.ComponentBadge{{Kind: "sa", Label: "sa: <b>bad</b>"}},
			},
			{ID: "db_a", Title: "Orders DB", IconKey: "cloud_sql", ComponentKind: manifest.KindDatastore, ProjectID: "demo-app"},
		},
		TransversalItems: []manifest.TransversalItem{
			{ID: "tr_sa", Category: "IAM_SA", AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa-runtime@demo-app.iam.gserviceaccount.com", ProjectID: "demo-app", AttachedNodeIDs: []string{"svc_a"}},
		},
		SuppressedPlumbingCounts: map[string]int{"compute.googleapis.com/Route": 4},
		Views: []manifest.View{{
			ID:                      manifest.SystemIndexViewID,
			Title:                   "Core Pipeline",
			Subtitle:                "Subtitle omitted from sheet",
			FocusSummary:            "Focus summary omitted from sheet",
			IncludeTransversalPanel: true,
			Placements: []manifest.Placement{
				{ComponentID: "svc_a", Column: 0},
				{ComponentID: "db_a", Column: 1},
			},
			Edges: []manifest.Edge{{
				From: "svc_a", To: "db_a", Verb: "Queries <SQL>",
				FlowKind: manifest.FlowRuntime, SemanticTag: "data",
				Provenance: manifest.ProvenanceInferred, InferenceRationale: "SA read role",
			}},
		}},
	}

	raw, err := BuildDrawio(m, reg)
	if err != nil {
		t.Fatalf("BuildDrawio: %v", err)
	}
	s := string(raw)
	for _, forbidden := range []string{
		"Subtitle omitted from sheet",
		"Focus summary omitted from sheet",
		"Suppressed plumbing",
		"Governance &amp; Transversal",
		"SA read role",
		"<script>alert(1)</script>",
		"<b>bad</b>",
	} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("unexpected content %q found in draw.io XML", forbidden)
		}
	}
	verifyDrawioXMLInvariants(t, m, reg, raw)
}

func TestRenderWritesDirectoryAndExplicitDrawioFile(t *testing.T) {
	reg := loadTestIcons(t)
	m := &manifest.Manifest{
		SchemaVersion: manifest.SchemaVersion,
		Components: []manifest.Component{
			{ID: "a", Title: "Frontend", IconKey: "cloud_run", ComponentKind: manifest.KindWorkload, ProjectID: "p"},
			{ID: "b", Title: "Backend", IconKey: "cloud_sql", ComponentKind: manifest.KindDatastore, ProjectID: "p"},
		},
		Views: []manifest.View{{
			ID: manifest.SystemIndexViewID, Title: "Overview",
			Placements: []manifest.Placement{{ComponentID: "a", Column: 0}, {ComponentID: "b", Column: 1}},
			Edges:      []manifest.Edge{{From: "a", To: "b", Verb: "Reads", FlowKind: manifest.FlowRuntime}},
		}},
	}

	dirOut := filepath.Join(t.TempDir(), "out")
	resDir, err := Render(m, reg, RenderOptions{OutputPath: dirOut})
	if err != nil {
		t.Fatalf("Render(dir): %v", err)
	}
	wantDirPath := filepath.Join(dirOut, DefaultOutputFilename)
	if resDir.DrawioPath != wantDirPath || resDir.PageCount != 1 || resDir.ByteSize <= 0 {
		t.Fatalf("unexpected directory RenderResult: %+v", resDir)
	}
	data, err := os.ReadFile(resDir.DrawioPath)
	if err != nil {
		t.Fatalf("read %s: %v", resDir.DrawioPath, err)
	}
	if len(data) != resDir.ByteSize {
		t.Fatalf("ByteSize mismatch: got %d, file has %d", resDir.ByteSize, len(data))
	}

	fileOut := filepath.Join(t.TempDir(), "custom-diagram.drawio")
	resFile, err := Render(m, reg, RenderOptions{OutputPath: fileOut})
	if err != nil {
		t.Fatalf("Render(file): %v", err)
	}
	if resFile.DrawioPath != fileOut {
		t.Fatalf("DrawioPath = %q, want %q", resFile.DrawioPath, fileOut)
	}
	if _, err := os.Stat(fileOut); err != nil {
		t.Fatalf("expected file %q to exist: %v", fileOut, err)
	}

	if _, err := Render(m, reg, RenderOptions{OutputPath: "   "}); err == nil {
		t.Fatalf("expected error for empty OutputPath")
	}
}

func TestRenderAllExampleAndProdManifestsInvariants(t *testing.T) {
	reg := loadTestIcons(t)
	patterns := []string{
		filepath.Join("..", "..", "examples", "*", "architecture.yaml"),
		filepath.Join("..", "..", "prod-examples", "*", "*", "architecture.yaml"),
	}

	var paths []string
	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err != nil {
			t.Fatalf("glob %q: %v", pat, err)
		}
		paths = append(paths, matches...)
	}
	if len(paths) < 6 {
		t.Fatalf("expected at least 6 example manifests, found %d", len(paths))
	}
	slices.Sort(paths)

	for _, p := range paths {
		rel, _ := filepath.Rel(filepath.Join("..", ".."), p)
		t.Run(rel, func(t *testing.T) {
			m, err := manifest.Load(p)
			if err != nil {
				t.Fatalf("LoadFile(%s): %v", p, err)
			}
			raw, err := BuildDrawio(m, reg)
			if err != nil {
				t.Fatalf("BuildDrawio(%s): %v", p, err)
			}
			verifyDrawioXMLInvariants(t, m, reg, raw)
		})
	}
}

var dataURIRe = regexp.MustCompile(`data:image/svg\+xml;base64,([A-Za-z0-9+/=]+)`)

func verifyDrawioXMLInvariants(t *testing.T, m *manifest.Manifest, reg *icons.Registry, raw []byte) {
	t.Helper()

	var file mxFile
	if err := xml.Unmarshal(raw, &file); err != nil {
		t.Fatalf("xml.Unmarshal draw.io output failed: %v", err)
	}
	if len(file.Diagrams) != len(m.Views) {
		t.Fatalf("diagram count = %d, want %d", len(file.Diagrams), len(m.Views))
	}

	doc := mustPrepare(t, m, reg)
	for i, diag := range file.Diagrams {
		verifyDiagramCells(t, diag)
		verifyViewLayoutAndRouting(t, doc.Views[i])
	}
}

func verifyDiagramCells(t *testing.T, diag mxDiagram) {
	t.Helper()
	if diag.ID == "" || diag.Name == "" {
		t.Fatalf("diagram missing id or name: %+v", diag)
	}
	cells := diag.Model.Root.Cells
	if len(cells) < 2 || cells[0].ID != "0" || cells[1].ID != "1" || cells[1].Parent != "0" {
		t.Fatalf("diagram %q missing root cells 0/1", diag.ID)
	}

	byID := make(map[string]mxCell, len(cells))
	for _, c := range cells {
		if c.ID == "" {
			t.Fatalf("diagram %q contains cell with empty ID", diag.ID)
		}
		if _, dup := byID[c.ID]; dup {
			t.Fatalf("diagram %q contains duplicate cell ID %q", diag.ID, c.ID)
		}
		byID[c.ID] = c
		verifyCellContent(t, diag.ID, c)
	}

	verifyCellReferences(t, diag.ID, cells, byID)
}

func verifyCellContent(t *testing.T, diagID string, c mxCell) {
	t.Helper()
	if strings.Contains(c.Value, "\n") {
		t.Fatalf("diagram %q cell %q value contains raw newline (breaks draw.io layout)", diagID, c.ID)
	}
	if strings.Contains(c.Style, "html=1") && c.Edge != "1" && !strings.Contains(c.Style, "nl2Br=0") {
		t.Fatalf("diagram %q HTML cell %q missing nl2Br=0 in style", diagID, c.ID)
	}
	for _, match := range dataURIRe.FindAllStringSubmatch(c.Value, -1) {
		decoded, err := base64.StdEncoding.DecodeString(match[1])
		if err != nil {
			t.Fatalf("diagram %q cell %q invalid base64 icon: %v", diagID, c.ID, err)
		}
		if !strings.Contains(string(decoded), "<svg") {
			t.Fatalf("diagram %q cell %q decoded data URI is not SVG", diagID, c.ID)
		}
	}
}

func verifyCellReferences(t *testing.T, diagID string, cells []mxCell, byID map[string]mxCell) {
	t.Helper()
	for _, c := range cells {
		if c.ID == "0" {
			continue
		}
		if _, ok := byID[c.Parent]; !ok {
			t.Fatalf("diagram %q cell %q references missing parent %q", diagID, c.ID, c.Parent)
		}
		if c.Edge != "1" {
			continue
		}
		if _, ok := byID[c.Source]; !ok {
			t.Fatalf("diagram %q edge %q references missing source %q", diagID, c.ID, c.Source)
		}
		if _, ok := byID[c.Target]; !ok {
			t.Fatalf("diagram %q edge %q references missing target %q", diagID, c.ID, c.Target)
		}
	}
}

func verifyViewLayoutAndRouting(t *testing.T, v PreparedView) {
	t.Helper()
	vl := layoutView(v)

	verifyLayoutContainment(t, v.ID, vl)
	verifyLayoutNoOverlaps(t, v.ID, vl)
	verifyRoutedEdges(t, v.ID, vl)

	if ar := vl.CanvasW / max(vl.CanvasH, 1.0); len(vl.Cards) >= 4 && ar > 2.85 {
		t.Errorf("view %q overly panoramic aspect ratio %.2fx (%.0fx%.0f)", v.ID, ar, vl.CanvasW, vl.CanvasH)
	}
}

func verifyLayoutContainment(t *testing.T, viewID string, vl viewLayout) {
	t.Helper()
	for _, ct := range vl.Containers {
		if !vl.StageRect.contains(ct.Abs) {
			t.Fatalf("view %q container %q %+v exceeds stage %+v", viewID, ct.Node.ID, ct.Abs, vl.StageRect)
		}
		if ct.ParentID != "" && !vl.ContAbs[ct.ParentID].contains(ct.Abs) {
			t.Fatalf("view %q container %q %+v exceeds parent %q %+v", viewID, ct.Node.ID, ct.Abs, ct.ParentID, vl.ContAbs[ct.ParentID])
		}
	}
	for _, c := range vl.Cards {
		if !vl.StageRect.contains(c.Abs) {
			t.Fatalf("view %q card %q %+v exceeds stage %+v", viewID, c.Card.ComponentID, c.Abs, vl.StageRect)
		}
		if c.ParentID != "" && !vl.ContAbs[c.ParentID].contains(c.Abs) {
			t.Fatalf("view %q card %q %+v exceeds parent %q %+v", viewID, c.Card.ComponentID, c.Abs, c.ParentID, vl.ContAbs[c.ParentID])
		}
	}
}

func verifyLayoutNoOverlaps(t *testing.T, viewID string, vl viewLayout) {
	t.Helper()
	for i := range vl.Cards {
		for j := i + 1; j < len(vl.Cards); j++ {
			if vl.Cards[i].Abs.intersects(vl.Cards[j].Abs) {
				t.Fatalf("view %q cards %q and %q overlap: %+v vs %+v",
					viewID, vl.Cards[i].Card.ComponentID, vl.Cards[j].Card.ComponentID, vl.Cards[i].Abs, vl.Cards[j].Abs)
			}
		}
	}
	for i := range vl.Containers {
		for j := i + 1; j < len(vl.Containers); j++ {
			if vl.Containers[i].ParentID == vl.Containers[j].ParentID && vl.Containers[i].Abs.intersects(vl.Containers[j].Abs) {
				t.Fatalf("view %q sibling containers %q and %q overlap: %+v vs %+v",
					viewID, vl.Containers[i].Node.ID, vl.Containers[j].Node.ID, vl.Containers[i].Abs, vl.Containers[j].Abs)
			}
		}
	}
}

func verifyRoutedEdges(t *testing.T, viewID string, vl viewLayout) {
	t.Helper()
	edges := routeViewEdges(vl)
	placedPills := make([]rect, 0, len(edges))
	for _, re := range edges {
		verifyEdgePolyline(t, viewID, re, vl.Cards)
		if re.HasLabel {
			verifyEdgeLabelPlacement(t, viewID, re, vl, placedPills)
			placedPills = append(placedPills, re.LabelRect)
		}
	}
}

func verifyEdgePolyline(t *testing.T, viewID string, re routedEdge, cards []laidOutCard) {
	t.Helper()
	if re.ExitX < 0 || re.ExitX > 1 || re.ExitY < 0 || re.ExitY > 1 || re.EntryX < 0 || re.EntryX > 1 || re.EntryY < 0 || re.EntryY > 1 {
		t.Fatalf("view %q edge %s->%s has out-of-range ports", viewID, re.Edge.From, re.Edge.To)
	}
	poly := make([]point, 0, len(re.AbsPoints)+2)
	poly = append(poly, re.SrcPort)
	poly = append(poly, re.AbsPoints...)
	poly = append(poly, re.DstPort)
	for k := 0; k+1 < len(poly); k++ {
		a, b := poly[k], poly[k+1]
		if math.Abs(a.X-b.X) > 0.5 && math.Abs(a.Y-b.Y) > 0.5 {
			t.Fatalf("view %q edge %s->%s non-orthogonal segment %+v -> %+v", viewID, re.Edge.From, re.Edge.To, a, b)
		}
		verifySegmentClearsCards(t, viewID, re.Edge, a, b, cards)
	}
}

func verifySegmentClearsCards(t *testing.T, viewID string, edge RoutingEdge, a, b point, cards []laidOutCard) {
	t.Helper()
	for _, card := range cards {
		cid := card.Card.ComponentID
		if cid == edge.From || cid == edge.To {
			continue
		}
		if segmentIntersectsRectInterior(a, b, card.Abs) {
			t.Fatalf("view %q edge %s->%s segment %+v->%+v crosses unrelated card %q %+v",
				viewID, edge.From, edge.To, a, b, cid, card.Abs)
		}
	}
}

func verifyEdgeLabelPlacement(t *testing.T, viewID string, re routedEdge, vl viewLayout, placedPills []rect) {
	t.Helper()
	for _, card := range vl.Cards {
		if re.LabelRect.intersects(card.Abs) {
			t.Errorf("view %q edge %s->%s label %q %+v overlaps card %q %+v",
				viewID, re.Edge.From, re.Edge.To, re.Edge.Verb, re.LabelRect, card.Card.ComponentID, card.Abs)
		}
	}
	for _, ct := range vl.Containers {
		hdr := rect{X: ct.Abs.X, Y: ct.Abs.Y, W: ct.Abs.W, H: ct.HeaderH}
		if re.LabelRect.intersects(hdr) {
			t.Errorf("view %q edge %s->%s label %q %+v overlaps container header %q %+v",
				viewID, re.Edge.From, re.Edge.To, re.Edge.Verb, re.LabelRect, ct.Node.ID, hdr)
		}
	}
	for _, prev := range placedPills {
		if re.LabelRect.intersects(prev) {
			t.Errorf("view %q edge %s->%s label %q %+v overlaps another pill %+v",
				viewID, re.Edge.From, re.Edge.To, re.Edge.Verb, re.LabelRect, prev)
		}
	}
}

func segmentIntersectsRectInterior(a, b point, r rect) bool {
	minX, maxX := min(a.X, b.X), max(a.X, b.X)
	minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
	if math.Abs(a.Y-b.Y) <= 0.5 {
		return a.Y > r.Y+0.5 && a.Y < r.bottom()-0.5 && maxX > r.X+0.5 && minX < r.right()-0.5
	}
	if math.Abs(a.X-b.X) <= 0.5 {
		return a.X > r.X+0.5 && a.X < r.right()-0.5 && maxY > r.Y+0.5 && minY < r.bottom()-0.5
	}
	return false
}
