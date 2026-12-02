package synth

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/genai"

	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

const defaultOverviewTitle = "System Architecture Overview"

type annotationPromptPayload struct {
	Scopes                []string               `json:"scopes"`
	TargetDetailViewCount int                    `json:"target_detail_view_count"`
	TransversalCount      int                    `json:"transversal_count"`
	Nodes                 []annotationPromptNode `json:"nodes"`
	Edges                 []annotationPromptEdge `json:"edges"`
}

type annotationPromptNode struct {
	NodeID      string `json:"node_id"`
	Title       string `json:"title"`
	AssetType   string `json:"asset_type"`
	ProjectID   string `json:"project_id"`
	ContainerID string `json:"container_id"`
	TopoRank    int    `json:"topo_rank"`
	Exposure    string `json:"exposure,omitempty"`
	CohortCount int    `json:"cohort_count,omitempty"`
}

type annotationPromptEdge struct {
	EdgeID       string   `json:"edge_id"`
	FromNodeID   string   `json:"from_node_id"`
	ToNodeID     string   `json:"to_node_id"`
	Kinds        []string `json:"kinds"`
	Details      []string `json:"details,omitempty"`
	IsRetryOrDLQ bool     `json:"is_retry_or_dlq,omitempty"`
}

type annotationResponse struct {
	FocusSummary    string                 `json:"focus_summary"`
	DetailViews     []annotationDetailView `json:"detail_views"`
	NodeEnrichments []annotationNodeEnrich `json:"node_enrichments"`
	EdgeEnrichments []annotationEdgeEnrich `json:"edge_enrichments"`
}

type annotationDetailView struct {
	ViewSlot     string   `json:"view_slot"`
	Title        string   `json:"title"`
	Subtitle     string   `json:"subtitle"`
	FocusSummary string   `json:"focus_summary"`
	NodeIDs      []string `json:"node_ids"`
}

type annotationNodeEnrich struct {
	NodeID   string `json:"node_id"`
	Subtitle string `json:"subtitle"`
}

type annotationEdgeEnrich struct {
	EdgeID      string `json:"edge_id"`
	Verb        string `json:"verb"`
	FlowKind    string `json:"flow_kind"`
	SemanticTag string `json:"semantic_tag"`
}

var flowKindEnum = []string{
	string(manifest.FlowRuntime),
	string(manifest.FlowCICD),
	string(manifest.FlowAdmin),
}

var semanticTagEnum = []string{
	"ingress", "traffic", "data", "async", "retry", "dlq", "cicd", "peering", "hybrid",
}

func annotationSchema() *genai.Schema {
	viewSchema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"view_slot":     {Type: genai.TypeString, Enum: []string{"view_1", "view_2", "view_3"}},
			"title":         {Type: genai.TypeString, Description: "Short cohesive subsystem title"},
			"subtitle":      {Type: genai.TypeString, Description: "Concise scope summary (<=60 chars)"},
			"focus_summary": {Type: genai.TypeString, Description: "One-line architectural focus"},
			"node_ids":      {Type: genai.TypeArray, Items: &genai.Schema{Type: genai.TypeString}},
		},
		Required: []string{"view_slot", "title", "subtitle", "focus_summary", "node_ids"},
	}

	nodeEnrichSchema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"node_id":  {Type: genai.TypeString},
			"subtitle": {Type: genai.TypeString, Description: "Concise runtime/role label (<=44 chars)"},
		},
		Required: []string{"node_id", "subtitle"},
	}

	edgeEnrichSchema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"edge_id":      {Type: genai.TypeString},
			"verb":         {Type: genai.TypeString, Description: "Concise action verb <= 14 chars"},
			"flow_kind":    {Type: genai.TypeString, Enum: flowKindEnum},
			"semantic_tag": {Type: genai.TypeString, Enum: semanticTagEnum},
		},
		Required: []string{"edge_id", "verb", "flow_kind", "semantic_tag"},
	}

	return &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"focus_summary":    {Type: genai.TypeString, Description: "One-line end-to-end architecture summary"},
			"detail_views":     {Type: genai.TypeArray, Items: viewSchema},
			"node_enrichments": {Type: genai.TypeArray, Items: nodeEnrichSchema},
			"edge_enrichments": {Type: genai.TypeArray, Items: edgeEnrichSchema},
		},
		Required: []string{"focus_summary", "detail_views", "node_enrichments", "edge_enrichments"},
	}
}

const annotationSystemPrompt = `You are a Principal Google Cloud Platform architect annotating a pre-computed deterministic GCP architecture skeleton.
Topology, containers, node titles, icons, and view IDs are ALREADY locked in Go. NEVER invent or omit node_id or edge_id entries.

Rules:
1. focus_summary:
   - Concise one-line overview of the end-to-end architecture.
2. detail_views:
   - Emit EXACTLY target_detail_view_count entries.
   - If target_detail_view_count == 0, return an empty array [].
   - If target_detail_view_count >= 2, emit slots "view_1" .. "view_N" partitioning input.nodes into VERTICAL end-to-end functional flows.
   - NEVER slice horizontally by topo_rank into separate ingress-only, pipeline-only, or datastore-only views.
   - Each detail view MUST group cohesive end-to-end paths from upstream callers/triggers/ingress through primary compute/pipelines/workflows down to their connected messaging, datastores, and external targets so internal input.edges are preserved inside each view.
   - A shared hub component (central gateway, orchestrator, message bus, or shared datastore) may appear in multiple detail views when needed to keep each view's flows connected.
   - Every node_id in input.nodes MUST appear in at least one detail view, and every view MUST contain at least 2 valid node_id values from input.nodes. Keep partitioning deterministic across runs.
3. node_enrichments:
   - Provide one entry for EVERY node_id in input.nodes.
   - subtitle: concise <= 44 chars describing runtime/role/exposure (never use "...").
4. edge_enrichments:
   - Provide one entry for EVERY edge_id in input.edges.
   - verb: ultra-concise action verb <= 14 characters (e.g. "HTTPS :443", "Publishes", "Dead-letter", "Retry push", "Queries SQL", "VPC peering").
   - flow_kind: RUNTIME, CICD, or ADMIN.
   - semantic_tag: ingress, traffic, data, async, retry, dlq, cicd, peering, or hybrid ("dlq" / "retry" when is_retry_or_dlq is true).`

func targetDetailViewCount(nodeCount int) int {
	switch {
	case nodeCount <= 14:
		return 0
	case nodeCount <= 28:
		return 2
	default:
		return 3
	}
}

func pluralCount(n int, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func overviewSubtitle(compCount, edgeCount, transCount int) string {
	return fmt.Sprintf("%s · %s · %s",
		pluralCount(compCount, "component", "components"),
		pluralCount(edgeCount, "flow", "flows"),
		pluralCount(transCount, "governance item", "governance items"))
}

func annotateSkeleton(
	ctx context.Context,
	client ModelClient,
	skel *skeleton,
) (annotationResponse, UsageStats, error) {
	pNodes := make([]annotationPromptNode, len(skel.Nodes))
	for i, n := range skel.Nodes {
		pNodes[i] = annotationPromptNode{
			NodeID:      n.ID,
			Title:       n.Title,
			AssetType:   n.AssetType,
			ProjectID:   n.ProjectID,
			ContainerID: n.ContainerID,
			TopoRank:    n.TopoRank,
			Exposure:    n.Exposure,
			CohortCount: n.CohortCount,
		}
	}

	pEdges := make([]annotationPromptEdge, len(skel.Edges))
	for i, e := range skel.Edges {
		kinds := make([]string, len(e.Kinds))
		for j, k := range e.Kinds {
			kinds[j] = string(k)
		}
		details := e.Details
		if len(details) > 2 {
			details = details[:2]
		}
		pEdges[i] = annotationPromptEdge{
			EdgeID:       e.ID,
			FromNodeID:   e.FromNodeID,
			ToNodeID:     e.ToNodeID,
			Kinds:        kinds,
			Details:      details,
			IsRetryOrDLQ: e.IsRetryOrDLQ,
		}
	}

	payload := annotationPromptPayload{
		Scopes:                skel.Scopes,
		TargetDetailViewCount: targetDetailViewCount(len(skel.Nodes)),
		TransversalCount:      len(skel.TransversalItems),
		Nodes:                 pNodes,
		Edges:                 pEdges,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return annotationResponse{}, UsageStats{}, fmt.Errorf("marshal annotation prompt payload: %w", err)
	}
	userPrompt := "Annotate this deterministic GCP architecture skeleton:\n" + string(payloadBytes)

	var (
		raw   []byte
		stats UsageStats
	)
	if uc, ok := client.(UsageModelClient); ok {
		raw, stats, err = uc.GenerateJSONWithUsage(ctx, annotationSystemPrompt, userPrompt, annotationSchema())
	} else {
		start := time.Now()
		raw, err = client.GenerateJSON(ctx, annotationSystemPrompt, userPrompt, annotationSchema())
		stats = UsageStats{
			DurationMs:    time.Since(start).Milliseconds(),
			ResponseBytes: len(raw),
		}
	}
	if err != nil {
		return annotationResponse{}, stats, err
	}

	var parsed annotationResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return annotationResponse{}, stats, fmt.Errorf("decode annotation JSON: %w", err)
	}
	return parsed, stats, nil
}

func assembleManifest(
	skel *skeleton,
	llm annotationResponse,
	reg *icons.Registry,
	generatedAt string,
) *manifest.Manifest {
	components := buildManifestComponents(skel.Nodes, llm.NodeEnrichments, reg)
	edges, accent := buildManifestEdges(skel.Edges, llm.EdgeEnrichments)

	contByID := make(map[string]manifest.Container, len(skel.Containers))
	allContIDs := make([]string, len(skel.Containers))
	for i, ct := range skel.Containers {
		contByID[ct.ID] = ct
		allContIDs[i] = ct.ID
	}

	// Build deterministic View 0 covering 100% of primary components.
	orderedNodes := slices.Clone(skel.Nodes)
	slices.SortFunc(orderedNodes, func(a, b skeletonNode) int {
		return cmp.Or(
			cmp.Compare(a.TopoRank, b.TopoRank),
			cmp.Compare(a.SubRank, b.SubRank),
			cmp.Compare(a.ID, b.ID),
		)
	})
	v0Placements := make([]manifest.Placement, len(orderedNodes))
	for i, n := range orderedNodes {
		v0Placements[i] = manifest.Placement{
			ComponentID: n.ID,
			ContainerID: n.ContainerID,
			Column:      n.TopoRank,
		}
	}

	focusSummary := cleanAnnotation(llm.FocusSummary)
	if focusSummary == "" {
		focusSummary = fmt.Sprintf("End-to-end architecture across %s and %s",
			pluralCount(len(components), "component", "components"),
			pluralCount(len(edges), "functional flow", "functional flows"))
	}

	views := []manifest.View{{
		ID:                      manifest.SystemIndexViewID,
		Title:                   defaultOverviewTitle,
		Subtitle:                overviewSubtitle(len(components), len(edges), len(skel.TransversalItems)),
		FocusSummary:            focusSummary,
		IncludeTransversalPanel: true,
		Archetype:               manifest.ArchetypeLayeredFlow,
		AccentMode:              accent,
		ContainerIDs:            allContIDs,
		Placements:              v0Placements,
		Edges:                   edges,
	}}

	// Build deterministic-ID detail views when > 14 primary nodes.
	if targetViews := targetDetailViewCount(len(orderedNodes)); targetViews > 0 {
		views = append(views, buildDetailViews(targetViews, orderedNodes, llm.DetailViews, contByID, edges, accent)...)
	}

	return &manifest.Manifest{
		SchemaVersion:            manifest.SchemaVersion,
		Metadata:                 manifest.Metadata{GeneratedAt: generatedAt, Scopes: slices.Clone(skel.Scopes)},
		Components:               components,
		Containers:               slices.Clone(skel.Containers),
		TransversalItems:         slices.Clone(skel.TransversalItems),
		StructuralEdges:          slices.Clone(skel.StructuralEdges),
		SuppressedPlumbingCounts: maps.Clone(skel.SuppressedPlumbingCounts),
		Views:                    views,
	}
}

func buildManifestComponents(
	nodes []skeletonNode,
	enrichments []annotationNodeEnrich,
	reg *icons.Registry,
) []manifest.Component {
	nodeEnrichByID := make(map[string]annotationNodeEnrich, len(enrichments))
	for _, ne := range enrichments {
		nodeEnrichByID[ne.NodeID] = ne
	}

	components := make([]manifest.Component, len(nodes))
	for i, cn := range nodes {
		subtitle := cn.Subtitle
		if ne, ok := nodeEnrichByID[cn.ID]; ok {
			if s := cleanAnnotation(ne.Subtitle); s != "" {
				subtitle = s
			}
		}
		iconKey := cn.IconKey
		if reg != nil && !reg.Has(iconKey) {
			iconKey = "family_compute"
		}
		components[i] = manifest.Component{
			ID:               cn.ID,
			Title:            cn.Title,
			Subtitle:         subtitle,
			IconKey:          iconKey,
			ComponentKind:    cn.ComponentKind,
			ProjectID:        cn.ProjectID,
			ServiceProjectID: cn.ServiceProjectID,
			TopoRank:         cn.TopoRank,
			SubRank:          cn.SubRank,
			BackedBy:         slices.Clone(cn.BackedBy),
			Members:          slices.Clone(cn.Members),
			Badges:           slices.Clone(cn.Badges),
			FoldedEdgeIDs:    slices.Clone(cn.FoldedEdgeIDs),
			InlineMeta:       slices.Clone(cn.InlineMeta),
		}
	}
	return components
}

func buildManifestEdges(
	skelEdges []skeletonEdge,
	enrichments []annotationEdgeEnrich,
) ([]manifest.Edge, manifest.AccentMode) {
	edgeEnrichByID := make(map[string]annotationEdgeEnrich, len(enrichments))
	for _, ee := range enrichments {
		edgeEnrichByID[ee.EdgeID] = ee
	}
	validSemanticTag := make(map[string]bool, len(semanticTagEnum))
	for _, s := range semanticTagEnum {
		validSemanticTag[s] = true
	}

	edges := make([]manifest.Edge, len(skelEdges))
	var hasCICD, hasRuntime bool
	for i, ce := range skelEdges {
		me := buildManifestEdge(ce, edgeEnrichByID, validSemanticTag)
		if me.FlowKind == manifest.FlowCICD {
			hasCICD = true
		} else {
			hasRuntime = true
		}
		edges[i] = me
	}

	accent := manifest.AccentRuntime
	if hasCICD && hasRuntime {
		accent = manifest.AccentMixed
	} else if hasCICD {
		accent = manifest.AccentCICD
	}
	return edges, accent
}

func buildManifestEdge(
	ce skeletonEdge,
	edgeEnrichByID map[string]annotationEdgeEnrich,
	validSemanticTag map[string]bool,
) manifest.Edge {
	verb, flowKind, semTag := ce.Verb, ce.FlowKind, ce.SemanticTag
	if ee, ok := edgeEnrichByID[ce.ID]; ok {
		if v := clampVerb(ee.Verb, 14); v != "" {
			verb = v
		}
		switch manifest.FlowKind(ee.FlowKind) {
		case manifest.FlowRuntime, manifest.FlowCICD, manifest.FlowAdmin:
			flowKind = manifest.FlowKind(ee.FlowKind)
		}
		if validSemanticTag[ee.SemanticTag] {
			semTag = ee.SemanticTag
		}
	}
	if ce.IsRetryOrDLQ && semTag != "dlq" && semTag != "retry" {
		semTag = ce.SemanticTag
	}
	if ce.Provenance == manifest.ProvenanceVerified && allKindsPermissionOnly(ce.Kinds) {
		flowKind = manifest.FlowAdmin
	}
	return manifest.Edge{
		From:               ce.FromNodeID,
		To:                 ce.ToNodeID,
		Verb:               clampVerb(verb, 14),
		FlowKind:           flowKind,
		SemanticTag:        semTag,
		IsRetryOrDLQ:       ce.IsRetryOrDLQ,
		Provenance:         ce.Provenance,
		EvidenceEdgeIDs:    slices.Clone(ce.EvidenceEdgeIDs),
		InferenceRationale: ce.InferenceRationale,
	}
}

func buildDetailViews(
	targetViews int,
	orderedNodes []skeletonNode,
	llmViews []annotationDetailView,
	contByID map[string]manifest.Container,
	allEdges []manifest.Edge,
	accent manifest.AccentMode,
) []manifest.View {
	nodeByID := make(map[string]skeletonNode, len(orderedNodes))
	for _, n := range orderedNodes {
		nodeByID[n.ID] = n
	}

	llmBySlot := make(map[string]annotationDetailView, len(llmViews))
	for i, lv := range llmViews {
		slot := lv.ViewSlot
		if slot == "" && i < targetViews {
			slot = fmt.Sprintf("view_%d", i+1)
		}
		if _, exists := llmBySlot[slot]; !exists {
			llmBySlot[slot] = lv
		}
	}

	pickedByView, usedFallbackSlices := partitionDetailViewNodes(targetViews, orderedNodes, nodeByID, allEdges, llmBySlot)
	titleCounts := countFallbackBaseTitles(pickedByView, nodeByID)
	seenTitles := make(map[string]int, targetViews)

	out := make([]manifest.View, 0, targetViews)
	for i := range targetViews {
		slotID := fmt.Sprintf("view_%d", i+1)
		lv := llmBySlot[slotID]
		picked := pickedByView[i]

		slices.SortFunc(picked, func(a, b string) int {
			na, nb := nodeByID[a], nodeByID[b]
			return cmp.Or(
				cmp.Compare(na.TopoRank, nb.TopoRank),
				cmp.Compare(na.SubRank, nb.SubRank),
				cmp.Compare(na.ID, nb.ID),
			)
		})
		picked = slices.Compact(picked)

		contIDs, placements := buildDetailPlacements(picked, nodeByID, contByID)
		viewEdges := collectDetailViewEdges(picked, allEdges)

		title, subtitle, focus := resolveDetailViewLabels(lv, usedFallbackSlices, picked, viewEdges, nodeByID, titleCounts, seenTitles)
		out = append(out, manifest.View{
			ID:                      slotID,
			Title:                   title,
			Subtitle:                subtitle,
			FocusSummary:            focus,
			IncludeTransversalPanel: true,
			Archetype:               manifest.ArchetypeLayeredFlow,
			AccentMode:              accent,
			ContainerIDs:            contIDs,
			Placements:              placements,
			Edges:                   viewEdges,
		})
	}

	populateOffPageRefs(out, allEdges, nodeByID)
	return out
}

func partitionDetailViewNodes(
	targetViews int,
	orderedNodes []skeletonNode,
	nodeByID map[string]skeletonNode,
	allEdges []manifest.Edge,
	llmBySlot map[string]annotationDetailView,
) ([][]string, bool) {
	adj := buildFlowAdjacency(orderedNodes, allEdges)
	fallbackSlices := computeVerticalFlowPartitions(targetViews, orderedNodes, nodeByID, allEdges, adj)

	fallbackSlot := make(map[string]int, len(orderedNodes))
	for i, slice := range fallbackSlices {
		for _, nid := range slice {
			if _, seen := fallbackSlot[nid]; !seen {
				fallbackSlot[nid] = i
			}
		}
	}

	pickedByView := make([][]string, targetViews)
	assigned := make(map[string]bool, len(orderedNodes))
	llmPopulatedSlots := 0
	for i := range targetViews {
		slotID := fmt.Sprintf("view_%d", i+1)
		picked := filterValidNodeIDs(llmBySlot[slotID].NodeIDs, nodeByID)
		if len(picked) >= 2 {
			llmPopulatedSlots++
		} else {
			picked = slices.Clone(fallbackSlices[i])
		}
		pickedByView[i] = picked
		for _, nid := range picked {
			assigned[nid] = true
		}
	}

	assignRemainingNodesByFlowAffinity(pickedByView, orderedNodes, assigned, adj, fallbackSlot)

	if llmPopulatedSlots >= 2 && hasAvoidableZeroEdgeView(pickedByView, fallbackSlices, allEdges) {
		return fallbackSlices, true
	}

	bridgeSharedHubsForViews(pickedByView, orderedNodes, allEdges)
	return pickedByView, llmPopulatedSlots == 0
}

func hasAvoidableZeroEdgeView(candidate, fallback [][]string, allEdges []manifest.Edge) bool {
	candNonZero := countViewsWithEdges(candidate, allEdges)
	fbNonZero := countViewsWithEdges(fallback, allEdges)
	return candNonZero < fbNonZero && candNonZero < len(candidate)
}

func countViewsWithEdges(views [][]string, allEdges []manifest.Edge) int {
	n := 0
	for _, picked := range views {
		if len(collectDetailViewEdges(picked, allEdges)) > 0 {
			n++
		}
	}
	return n
}

func assignRemainingNodesByFlowAffinity(
	pickedByView [][]string,
	orderedNodes []skeletonNode,
	assigned map[string]bool,
	adj map[string][]string,
	fallbackSlot map[string]int,
) {
	for _, n := range orderedNodes {
		if assigned[n.ID] {
			continue
		}
		bestSlot := bestAffinitySlot(n.ID, pickedByView, adj, fallbackSlot[n.ID])
		pickedByView[bestSlot] = append(pickedByView[bestSlot], n.ID)
		assigned[n.ID] = true
	}
}

func bestAffinitySlot(nid string, pickedByView [][]string, adj map[string][]string, defaultSlot int) int {
	neighbors := adj[nid]
	if len(neighbors) == 0 {
		return defaultSlot
	}
	bestSlot := defaultSlot
	bestHits := -1
	for i, viewNodes := range pickedByView {
		hits := countSharedMembers(neighbors, viewNodes)
		if hits > bestHits || (hits == bestHits && hits > 0 && len(viewNodes) < len(pickedByView[bestSlot])) {
			bestHits = hits
			bestSlot = i
		}
	}
	if bestHits <= 0 {
		return defaultSlot
	}
	return bestSlot
}

func countSharedMembers(sortedA, listB []string) int {
	count := 0
	for _, id := range listB {
		if _, ok := slices.BinarySearch(sortedA, id); ok {
			count++
		}
	}
	return count
}

func buildFlowAdjacency(orderedNodes []skeletonNode, allEdges []manifest.Edge) map[string][]string {
	valid := make(map[string]bool, len(orderedNodes))
	adj := make(map[string][]string, len(orderedNodes))
	for _, n := range orderedNodes {
		valid[n.ID] = true
	}
	for _, e := range allEdges {
		if e.From == e.To || !valid[e.From] || !valid[e.To] {
			continue
		}
		adj[e.From] = append(adj[e.From], e.To)
		adj[e.To] = append(adj[e.To], e.From)
	}
	for id := range adj {
		slices.Sort(adj[id])
		adj[id] = slices.Compact(adj[id])
	}
	return adj
}

func computeVerticalFlowPartitions(
	targetViews int,
	orderedNodes []skeletonNode,
	nodeByID map[string]skeletonNode,
	allEdges []manifest.Edge,
	adj map[string][]string,
) [][]string {
	wccs, isolated := extractFlowWCCs(orderedNodes, adj)
	clusters := splitOversizedFlowClusters(wccs, targetViews, adj, nodeByID)
	views := packFlowClustersIntoViews(targetViews, clusters, adj)
	distributeIsolatedNodes(views, isolated, nodeByID)
	rebalanceUnderfilledViews(views)
	bridgeSharedHubsForViews(views, orderedNodes, allEdges)
	return views
}

func extractFlowWCCs(orderedNodes []skeletonNode, adj map[string][]string) ([][]string, []string) {
	visited := make(map[string]bool, len(orderedNodes))
	var wccs [][]string
	var isolated []string

	for _, n := range orderedNodes {
		if visited[n.ID] {
			continue
		}
		if len(adj[n.ID]) == 0 {
			visited[n.ID] = true
			isolated = append(isolated, n.ID)
			continue
		}
		var comp []string
		queue := []string{n.ID}
		visited[n.ID] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nb := range adj[cur] {
				if !visited[nb] {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		slices.Sort(comp)
		wccs = append(wccs, comp)
	}
	return wccs, isolated
}

func splitOversizedFlowClusters(
	wccs [][]string,
	targetViews int,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) [][]string {
	clusters := slices.Clone(wccs)
	connectedTotal := 0
	for _, c := range clusters {
		connectedTotal += len(c)
	}
	if connectedTotal == 0 {
		return nil
	}
	idealSize := max(4, (connectedTotal+targetViews-1)/targetViews)
	maxSize := idealSize + max(3, idealSize/2)

	for range targetViews * 4 {
		idx := largestSplittableClusterIdx(clusters)
		if idx < 0 {
			break
		}
		if len(clusters) >= targetViews && len(clusters[idx]) <= maxSize {
			break
		}
		left, right := bisectFlowCluster(clusters[idx], adj, nodeByID)
		if len(left) < 2 || len(right) < 2 {
			break
		}
		clusters[idx] = left
		clusters = append(clusters, right)
	}

	slices.SortFunc(clusters, func(a, b []string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a[0], b[0]))
	})
	return clusters
}

func largestSplittableClusterIdx(clusters [][]string) int {
	best := -1
	for i, c := range clusters {
		if len(c) < 4 {
			continue
		}
		if best < 0 || len(c) > len(clusters[best]) || (len(c) == len(clusters[best]) && c[0] < clusters[best][0]) {
			best = i
		}
	}
	return best
}

func bisectFlowCluster(
	cluster []string,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) ([]string, []string) {
	inCluster := make(map[string]bool, len(cluster))
	for _, id := range cluster {
		inCluster[id] = true
	}
	seedA := farthestClusterNode(cluster[0], inCluster, adj)
	seedB := farthestClusterNode(seedA, inCluster, adj)
	if seedA == seedB {
		mid := len(cluster) / 2
		return slices.Clone(cluster[:mid]), slices.Clone(cluster[mid:])
	}

	sideOf := map[string]int{seedA: 0, seedB: 1}
	sides := [2][]string{{seedA}, {seedB}}

	for len(sides[0])+len(sides[1]) < len(cluster) {
		turn := 0
		if len(sides[1]) < len(sides[0]) {
			turn = 1
		}
		next, ok := pickBestClusterNeighbor(turn, cluster, sideOf, adj, nodeByID)
		if !ok {
			turn = 1 - turn
			next, ok = pickBestClusterNeighbor(turn, cluster, sideOf, adj, nodeByID)
		}
		if !ok {
			break
		}
		sideOf[next] = turn
		sides[turn] = append(sides[turn], next)
	}

	for _, id := range cluster {
		if _, ok := sideOf[id]; !ok {
			turn := 0
			if len(sides[1]) < len(sides[0]) {
				turn = 1
			}
			sideOf[id] = turn
			sides[turn] = append(sides[turn], id)
		}
	}

	rebalanceStarBisection(&sides, inCluster, adj)
	slices.Sort(sides[0])
	slices.Sort(sides[1])
	return sides[0], sides[1]
}

func farthestClusterNode(start string, inCluster map[string]bool, adj map[string][]string) string {
	dist := map[string]int{start: 0}
	queue := []string{start}
	farthest := start
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if dist[cur] > dist[farthest] || (dist[cur] == dist[farthest] && cur < farthest) {
			farthest = cur
		}
		for _, nb := range adj[cur] {
			if inCluster[nb] {
				if _, seen := dist[nb]; !seen {
					dist[nb] = dist[cur] + 1
					queue = append(queue, nb)
				}
			}
		}
	}
	return farthest
}

func pickBestClusterNeighbor(
	side int,
	cluster []string,
	sideOf map[string]int,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) (string, bool) {
	bestID := ""
	bestLinks := 0
	bestCrossRank := 0
	bestSameProj := 0

	for _, cand := range cluster {
		if _, taken := sideOf[cand]; taken {
			continue
		}
		links, crossRank, sameProj := scoreSideNeighbor(cand, side, sideOf, adj, nodeByID)
		if links == 0 {
			continue
		}
		if bestID == "" ||
			cmp.Or(
				cmp.Compare(links, bestLinks),
				cmp.Compare(crossRank, bestCrossRank),
				cmp.Compare(sameProj, bestSameProj),
				cmp.Compare(bestID, cand),
			) > 0 {
			bestID = cand
			bestLinks = links
			bestCrossRank = crossRank
			bestSameProj = sameProj
		}
	}
	return bestID, bestID != ""
}

func scoreSideNeighbor(
	cand string,
	side int,
	sideOf map[string]int,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) (links, crossRank, sameProj int) {
	cn := nodeByID[cand]
	for _, nb := range adj[cand] {
		s, ok := sideOf[nb]
		if !ok || s != side {
			continue
		}
		links++
		peer := nodeByID[nb]
		if peer.TopoRank != cn.TopoRank {
			crossRank = 1
		}
		if peer.ProjectID == cn.ProjectID {
			sameProj = 1
		}
	}
	return links, crossRank, sameProj
}

// rebalanceStarBisection handles hub-and-spoke clusters where one side captured the central cut-vertex
// and all spokes; moving leaf spokes balances the two halves so bridgeSharedHubsForViews can replicate
// the shared hub cleanly in both views.
func rebalanceStarBisection(sides *[2][]string, inCluster map[string]bool, adj map[string][]string) {
	big, small := 0, 1
	if len(sides[1]) > len(sides[0]) {
		big, small = 1, 0
	}
	total := len(sides[0]) + len(sides[1])
	if len(sides[small]) >= max(2, total/4) {
		return
	}
	target := total / 2
	var keep, move []string
	for i := len(sides[big]) - 1; i >= 0; i-- {
		id := sides[big][i]
		if len(sides[small])+len(move) < target && len(sides[big])-len(move) > 2 && clusterDegree(id, inCluster, adj) <= 1 {
			move = append(move, id)
		} else {
			keep = append(keep, id)
		}
	}
	sides[big] = keep
	sides[small] = append(sides[small], move...)
}

func clusterDegree(id string, inCluster map[string]bool, adj map[string][]string) int {
	deg := 0
	for _, nb := range adj[id] {
		if inCluster[nb] {
			deg++
		}
	}
	return deg
}

func packFlowClustersIntoViews(targetViews int, clusters [][]string, adj map[string][]string) [][]string {
	views := make([][]string, targetViews)
	for _, cl := range clusters {
		best := pickTargetViewForCluster(views, cl, adj)
		views[best] = append(views[best], cl...)
	}
	return views
}

func pickTargetViewForCluster(views [][]string, cluster []string, adj map[string][]string) int {
	for i, v := range views {
		if len(v) == 0 {
			return i
		}
	}
	bestIdx := 0
	bestScore := viewPackPenalty(views[0], cluster, adj)
	for i := 1; i < len(views); i++ {
		score := viewPackPenalty(views[i], cluster, adj)
		if score < bestScore || (score == bestScore && len(views[i]) < len(views[bestIdx])) {
			bestScore = score
			bestIdx = i
		}
	}
	return bestIdx
}

func viewPackPenalty(viewNodes, cluster []string, adj map[string][]string) int {
	crossEdges := 0
	for _, cid := range cluster {
		crossEdges += countSharedMembers(adj[cid], viewNodes)
	}
	return len(viewNodes) - 3*crossEdges
}

func distributeIsolatedNodes(views [][]string, isolated []string, nodeByID map[string]skeletonNode) {
	sortedIso := slices.Clone(isolated)
	slices.SortFunc(sortedIso, func(a, b string) int {
		na, nb := nodeByID[a], nodeByID[b]
		return cmp.Or(
			cmp.Compare(na.ProjectID, nb.ProjectID),
			cmp.Compare(na.RoleTag, nb.RoleTag),
			cmp.Compare(na.ID, nb.ID),
		)
	})
	for _, id := range sortedIso {
		smallest := 0
		for i := 1; i < len(views); i++ {
			if len(views[i]) < len(views[smallest]) {
				smallest = i
			}
		}
		views[smallest] = append(views[smallest], id)
	}
}

func rebalanceUnderfilledViews(views [][]string) {
	for i := range views {
		for len(views[i]) < 2 {
			largest := 0
			for j := 1; j < len(views); j++ {
				if len(views[j]) > len(views[largest]) {
					largest = j
				}
			}
			if len(views[largest]) <= 2 {
				return
			}
			last := len(views[largest]) - 1
			moved := views[largest][last]
			views[largest] = views[largest][:last]
			views[i] = append(views[i], moved)
		}
	}
}

func bridgeSharedHubsForViews(views [][]string, orderedNodes []skeletonNode, allEdges []manifest.Edge) {
	for i := range views {
		views[i] = addSharedHubsToSingleView(views[i], orderedNodes, allEdges)
	}
}

func addSharedHubsToSingleView(picked []string, orderedNodes []skeletonNode, allEdges []manifest.Edge) []string {
	for range 2 {
		inView := make(map[string]bool, len(picked))
		for _, id := range picked {
			inView[id] = true
		}
		inViewDeg := make(map[string]int, len(picked))
		viewEdgeCount := 0
		for _, e := range allEdges {
			if e.From != e.To && inView[e.From] && inView[e.To] {
				inViewDeg[e.From]++
				inViewDeg[e.To]++
				viewEdgeCount++
			}
		}

		hubID, totalLinks, orphanLinks := findBestExternalHub(inView, inViewDeg, orderedNodes, allEdges)
		if hubID == "" {
			break
		}
		if (viewEdgeCount == 0 && totalLinks >= 1) || orphanLinks >= 3 {
			picked = append(picked, hubID)
			continue
		}
		break
	}
	return picked
}

func findBestExternalHub(
	inView map[string]bool,
	inViewDeg map[string]int,
	orderedNodes []skeletonNode,
	allEdges []manifest.Edge,
) (bestID string, bestTotal, bestOrphans int) {
	totalByCand, orphanByCand := collectExternalHubCandidates(inView, inViewDeg, allEdges)
	for _, n := range orderedNodes {
		tot := len(totalByCand[n.ID])
		if tot == 0 {
			continue
		}
		orph := len(orphanByCand[n.ID])
		if bestID == "" || cmp.Or(cmp.Compare(orph, bestOrphans), cmp.Compare(tot, bestTotal), cmp.Compare(bestID, n.ID)) > 0 {
			bestID, bestTotal, bestOrphans = n.ID, tot, orph
		}
	}
	return bestID, bestTotal, bestOrphans
}

func collectExternalHubCandidates(
	inView map[string]bool,
	inViewDeg map[string]int,
	allEdges []manifest.Edge,
) (totalByCand, orphanByCand map[string]map[string]bool) {
	totalByCand = make(map[string]map[string]bool)
	orphanByCand = make(map[string]map[string]bool)
	for _, e := range allEdges {
		if e.From == e.To || inView[e.From] == inView[e.To] {
			continue
		}
		extID, memberID := e.From, e.To
		if inView[e.From] {
			extID, memberID = e.To, e.From
		}
		if totalByCand[extID] == nil {
			totalByCand[extID] = make(map[string]bool)
			orphanByCand[extID] = make(map[string]bool)
		}
		totalByCand[extID][memberID] = true
		if inViewDeg[memberID] == 0 {
			orphanByCand[extID][memberID] = true
		}
	}
	return totalByCand, orphanByCand
}

func countFallbackBaseTitles(views [][]string, nodeByID map[string]skeletonNode) map[string]int {
	counts := make(map[string]int, len(views))
	for _, picked := range views {
		counts[dominantFlowBaseTitle(picked, nodeByID)]++
	}
	return counts
}

func resolveDetailViewLabels(
	lv annotationDetailView,
	usedFallbackSlices bool,
	picked []string,
	viewEdges []manifest.Edge,
	nodeByID map[string]skeletonNode,
	titleCounts, seenTitles map[string]int,
) (title, subtitle, focus string) {
	title, subtitle, focus = fallbackDetailViewSpec(picked, viewEdges, nodeByID, titleCounts, seenTitles)
	if usedFallbackSlices {
		return title, subtitle, focus
	}
	if t := cleanAnnotation(lv.Title); t != "" {
		title = t
	}
	if s := cleanAnnotation(lv.Subtitle); s != "" {
		subtitle = s
	}
	if f := cleanAnnotation(lv.FocusSummary); f != "" {
		focus = f
	}
	return title, subtitle, focus
}

func fallbackDetailViewSpec(
	picked []string,
	viewEdges []manifest.Edge,
	nodeByID map[string]skeletonNode,
	titleCounts, seenTitles map[string]int,
) (title, subtitle, focus string) {
	base := dominantFlowBaseTitle(picked, nodeByID)
	seenTitles[base]++
	title = base
	if titleCounts[base] > 1 {
		title = fmt.Sprintf("%s (%d)", base, seenTitles[base])
	}
	subtitle = fmt.Sprintf("%s · %s",
		pluralCount(len(picked), "component", "components"),
		pluralCount(len(viewEdges), "flow", "flows"))
	lead := leadFlowAnchorTitles(picked, nodeByID)
	if lead != "" {
		focus = fmt.Sprintf("End-to-end %s centered on %s (%s, %s)",
			strings.ToLower(base), lead,
			pluralCount(len(picked), "component", "components"),
			pluralCount(len(viewEdges), "flow", "flows"))
	} else {
		focus = fmt.Sprintf("End-to-end %s across %s and %s",
			strings.ToLower(base),
			pluralCount(len(picked), "component", "components"),
			pluralCount(len(viewEdges), "flow", "flows"))
	}
	return title, subtitle, focus
}

func dominantFlowBaseTitle(picked []string, nodeByID map[string]skeletonNode) string {
	scores := make(map[string]int)
	for _, id := range picked {
		n := nodeByID[id]
		if n.IsExternal {
			continue
		}
		weight := 1
		if isActiveSharedSAActor(n.ComponentKind) {
			weight = 2
		}
		role := n.RoleTag
		if role == "retry" || role == "dlq" {
			role = "async"
		}
		scores[role] += weight
	}

	order := []struct {
		role  string
		title string
	}{
		{"cicd", "CI/CD Build & Delivery Flow"},
		{"ai", "AI & Analytics Agents Flow"},
		{"pipeline", "Data & Workflow Orchestration Flow"},
		{"async", "Event-Driven Messaging Flow"},
		{"hybrid", "Hybrid & Network Connectivity"},
		{"ingress", "Edge Ingress & Runtime Flow"},
		{"compute", "Application Runtime & Data Flow"},
		{"data", "Data & Storage Services"},
		{"network", "VPC Network Topology"},
	}

	bestTitle := "Application & Data Flow"
	bestScore := 0
	for _, item := range order {
		if scores[item.role] > bestScore {
			bestScore = scores[item.role]
			bestTitle = item.title
		}
	}
	return bestTitle
}

func leadFlowAnchorTitles(picked []string, nodeByID map[string]skeletonNode) string {
	var anchors []string
	for _, id := range picked {
		n := nodeByID[id]
		if !n.IsExternal && isActiveSharedSAActor(n.ComponentKind) && n.Title != "" {
			anchors = append(anchors, n.Title)
			if len(anchors) == 2 {
				break
			}
		}
	}
	return strings.Join(anchors, " & ")
}

func filterValidNodeIDs(nodeIDs []string, nodeByID map[string]skeletonNode) []string {
	seen := make(map[string]bool, len(nodeIDs))
	var picked []string
	for _, nid := range nodeIDs {
		if _, ok := nodeByID[nid]; ok && !seen[nid] {
			seen[nid] = true
			picked = append(picked, nid)
		}
	}
	return picked
}

func buildDetailPlacements(
	picked []string,
	nodeByID map[string]skeletonNode,
	contByID map[string]manifest.Container,
) ([]string, []manifest.Placement) {
	contSet := make(map[string]bool)
	placements := make([]manifest.Placement, len(picked))
	for idx, nid := range picked {
		n := nodeByID[nid]
		placements[idx] = manifest.Placement{
			ComponentID: n.ID,
			ContainerID: n.ContainerID,
			Column:      n.TopoRank,
		}
		cur := n.ContainerID
		for cur != "" && !contSet[cur] {
			contSet[cur] = true
			if ct, ok := contByID[cur]; ok {
				cur = ct.ParentContainerID
			} else {
				break
			}
		}
	}
	contIDs := slices.Sorted(maps.Keys(contSet))
	return contIDs, placements
}

func collectDetailViewEdges(picked []string, allEdges []manifest.Edge) []manifest.Edge {
	inView := make(map[string]bool, len(picked))
	for _, nid := range picked {
		inView[nid] = true
	}
	var viewEdges []manifest.Edge
	for _, e := range allEdges {
		if e.From != e.To && inView[e.From] && inView[e.To] {
			viewEdges = append(viewEdges, e)
		}
	}
	return viewEdges
}

type offPageRefKey struct {
	targetViewID string
	direction    string
}

func populateOffPageRefs(views []manifest.View, allEdges []manifest.Edge, nodeByID map[string]skeletonNode) {
	viewIDsByNode := indexViewIDsByNode(views)
	viewTitleByID := make(map[string]string, len(views))
	for _, v := range views {
		viewTitleByID[v.ID] = shortenViewLabel(v.Title, v.ID, 34)
	}
	outEdges := make(map[string][]manifest.Edge)
	inEdges := make(map[string][]manifest.Edge)
	for _, e := range allEdges {
		outEdges[e.From] = append(outEdges[e.From], e)
		inEdges[e.To] = append(inEdges[e.To], e)
	}

	for vi := range views {
		v := &views[vi]
		inView := make(map[string]bool, len(v.Placements))
		for _, p := range v.Placements {
			inView[p.ComponentID] = true
		}
		for pi := range v.Placements {
			nid := v.Placements[pi].ComponentID
			v.Placements[pi].OffPageRefs = buildPlacementOffPageRefs(
				v.ID, inView, outEdges[nid], inEdges[nid], nodeByID, viewIDsByNode, viewTitleByID,
			)
		}
	}
}

func shortenViewLabel(title, fallbackID string, maxRunes int) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return fallbackID
	}
	runes := []rune(title)
	if len(runes) <= maxRunes {
		return title
	}
	limit := max(1, maxRunes-1)
	cut := string(runes[:limit])
	if runes[limit] != ' ' {
		if sp := strings.LastIndex(cut, " "); sp >= 4 {
			cut = cut[:sp]
		}
	}
	cut = trimTrailingViewLabelJoiners(cut)
	if cut == "" {
		cut = strings.TrimSpace(string(runes[:limit]))
	}
	if cut == "" {
		return fallbackID
	}
	return cut + "…"
}

func trimTrailingViewLabelJoiners(s string) string {
	for {
		prev := s
		s = strings.TrimRight(stripTrailingStrayPunct(s), " &-:/,")
		lower := strings.ToLower(s)
		for _, suffix := range []string{" and", " in"} {
			if strings.HasSuffix(lower, suffix) {
				s = strings.TrimSpace(s[:len(s)-len(suffix)])
				break
			}
		}
		if s == prev {
			return s
		}
	}
}

func indexViewIDsByNode(views []manifest.View) map[string][]string {
	viewIDsByNode := make(map[string][]string)
	for _, v := range views {
		for _, p := range v.Placements {
			viewIDsByNode[p.ComponentID] = append(viewIDsByNode[p.ComponentID], v.ID)
		}
	}
	for nid := range viewIDsByNode {
		slices.Sort(viewIDsByNode[nid])
		viewIDsByNode[nid] = slices.Compact(viewIDsByNode[nid])
	}
	return viewIDsByNode
}

func buildPlacementOffPageRefs(
	viewID string,
	inView map[string]bool,
	outList, inList []manifest.Edge,
	nodeByID map[string]skeletonNode,
	viewIDsByNode map[string][]string,
	viewTitleByID map[string]string,
) []manifest.OffPageRef {
	peersByKey := make(map[offPageRefKey][]string)
	seenPeerDir := make(map[string]bool)
	addPeer := func(other, dir string) {
		if inView[other] {
			return
		}
		peerDirKey := dir + "|" + other
		if seenPeerDir[peerDirKey] {
			return
		}
		otherTitle := other
		if cn, exists := nodeByID[other]; exists && cn.Title != "" {
			otherTitle = cn.Title
		}
		for _, targetVID := range viewIDsByNode[other] {
			if targetVID == viewID {
				continue
			}
			k := offPageRefKey{targetViewID: targetVID, direction: dir}
			if !slices.Contains(peersByKey[k], otherTitle) {
				peersByKey[k] = append(peersByKey[k], otherTitle)
			}
			seenPeerDir[peerDirKey] = true
			break
		}
	}
	for _, e := range outList {
		addPeer(e.To, "OUT")
	}
	for _, e := range inList {
		addPeer(e.From, "IN")
	}
	return formatOffPageRefs(peersByKey, viewTitleByID)
}

func formatOffPageRefs(peersByKey map[offPageRefKey][]string, viewTitleByID map[string]string) []manifest.OffPageRef {
	if len(peersByKey) == 0 {
		return nil
	}
	refs := make([]manifest.OffPageRef, 0, len(peersByKey))
	for k, peers := range peersByKey {
		slices.Sort(peers)
		targetLabel := viewTitleByID[k.targetViewID]
		if targetLabel == "" {
			targetLabel = k.targetViewID
		}
		label := fmt.Sprintf("%s (%s)", peers[0], targetLabel)
		if len(peers) > 1 {
			label = fmt.Sprintf("%s (+%d in %s)", peers[0], len(peers)-1, targetLabel)
		}
		refs = append(refs, manifest.OffPageRef{
			TargetViewID: k.targetViewID,
			Direction:    k.direction,
			Label:        label,
		})
	}
	slices.SortFunc(refs, func(a, b manifest.OffPageRef) int {
		return cmp.Or(
			cmp.Compare(a.Direction, b.Direction),
			cmp.Compare(a.TargetViewID, b.TargetViewID),
			cmp.Compare(a.Label, b.Label),
		)
	})
	return refs
}

func cleanAnnotation(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "...") || strings.ContainsRune(s, '\u2026') {
		return ""
	}
	fields := strings.Fields(s)
	out := fields[:0]
	for _, f := range fields {
		if len(out) > 0 && out[len(out)-1] == f && isParentheticalCount(f) {
			continue
		}
		out = append(out, f)
	}
	return stripTrailingStrayPunct(strings.Join(out, " "))
}

func isParentheticalCount(tok string) bool {
	if len(tok) < 4 || tok[0] != '(' || tok[len(tok)-1] != ')' {
		return false
	}
	if tok[len(tok)-2] != 'x' && tok[len(tok)-2] != 'X' {
		return false
	}
	for i := 1; i < len(tok)-2; i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return false
		}
	}
	return true
}

func stripTrailingStrayPunct(s string) string {
	for {
		prev := s
		s = strings.TrimSpace(s)
		s = strings.TrimRight(s, ",;")
		s = strings.TrimSpace(s)
		for _, q := range []string{"'", `"`} {
			if strings.HasSuffix(s, q) && strings.Count(s, q)%2 == 1 {
				s = strings.TrimSuffix(s, q)
			}
		}
		if s == prev {
			break
		}
	}
	return strings.TrimSpace(s)
}

func clampVerb(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "...", "")
	s = strings.ReplaceAll(s, "\u2026", "")
	s = stripTrailingStrayPunct(s)
	if s == "" {
		return "Calls"
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:maxRunes])
	if sp := strings.LastIndex(cut, " "); sp >= 4 {
		cut = cut[:sp]
	}
	cut = stripTrailingStrayPunct(cut)
	if cut == "" {
		cut = stripTrailingStrayPunct(string(runes[:maxRunes]))
	}
	if cut == "" {
		return "Calls"
	}
	return cut
}
