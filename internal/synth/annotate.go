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

const (
	defaultOverviewTitle     = "System Architecture Overview"
	maxEdgeVerbRunes         = 14
	maxNodeSubtitleRunes     = 96
	maxViewTitleRunes        = 80
	maxViewSubtitleRunes     = 120
	maxViewFocusSummaryRunes = 240
)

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
			"semantic_tag": {Type: genai.TypeString, Enum: manifest.CanonicalSemanticTags()},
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

func detailViewAutoSubtitle(compCount, edgeCount int) string {
	return fmt.Sprintf("%s · %s",
		pluralCount(compCount, "component", "components"),
		pluralCount(edgeCount, "flow", "flows"))
}

func overviewAutoFocusSummary(compCount, edgeCount int) string {
	return fmt.Sprintf("End-to-end architecture across %s and %s",
		pluralCount(compCount, "component", "components"),
		pluralCount(edgeCount, "functional flow", "functional flows"))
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

	contParent := manifest.ContainerParentMap(skel.Containers)
	allContIDs := make([]string, len(skel.Containers))
	for i, ct := range skel.Containers {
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

	focusSummary := cleanBoundedAnnotation(llm.FocusSummary, maxViewFocusSummaryRunes)
	if focusSummary == "" {
		focusSummary = overviewAutoFocusSummary(len(components), len(edges))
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
		views = append(views, buildDetailViews(targetViews, orderedNodes, llm.DetailViews, contParent, edges, accent)...)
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
			if s := cleanBoundedAnnotation(ne.Subtitle, maxNodeSubtitleRunes); s != "" {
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

	edges := make([]manifest.Edge, len(skelEdges))
	var hasCICD, hasRuntime bool
	for i, ce := range skelEdges {
		me := buildManifestEdge(ce, edgeEnrichByID)
		switch me.FlowKind {
		case manifest.FlowCICD:
			hasCICD = true
		case manifest.FlowRuntime:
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
) manifest.Edge {
	verb, flowKind, semTag := ce.Verb, ce.FlowKind, ce.SemanticTag
	if ee, ok := edgeEnrichByID[ce.ID]; ok {
		if v := sanitizeVerb(ee.Verb); v != "" {
			verb = v
		}
		switch manifest.FlowKind(ee.FlowKind) {
		case manifest.FlowRuntime, manifest.FlowCICD, manifest.FlowAdmin:
			flowKind = manifest.FlowKind(ee.FlowKind)
		}
		if manifest.IsValidSemanticTag(ee.SemanticTag) {
			semTag = ee.SemanticTag
		}
	}
	if ce.IsRetryOrDLQ && semTag != manifest.SemanticTagDLQ && semTag != manifest.SemanticTagRetry {
		semTag = ce.SemanticTag
	}
	if ce.Provenance == manifest.ProvenanceVerified && allKindsPermissionOnly(ce.Kinds) {
		flowKind = manifest.FlowAdmin
	}
	return manifest.Edge{
		From:               ce.FromNodeID,
		To:                 ce.ToNodeID,
		Verb:               clampVerb(verb),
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
	contParent map[string]string,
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

	pickedByView, usedFallback := partitionDetailViewNodes(targetViews, orderedNodes, nodeByID, allEdges, llmBySlot)
	titleCounts := countFallbackBaseTitles(pickedByView, usedFallback, llmBySlot, nodeByID)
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

		contIDs, placements := buildDetailPlacements(picked, nodeByID, contParent)
		viewEdges := collectDetailViewEdges(picked, allEdges)

		title, subtitle, focus := resolveDetailViewLabels(lv, usedFallback[i], picked, viewEdges, nodeByID, titleCounts, seenTitles)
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

func buildDetailPlacements(
	picked []string,
	nodeByID map[string]skeletonNode,
	contParent map[string]string,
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
		manifest.WalkContainerAncestors(n.ContainerID, contParent, func(id string) bool {
			if contSet[id] {
				return false
			}
			contSet[id] = true
			return true
		})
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
			peersByKey[k] = append(peersByKey[k], otherTitle)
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

func cleanBoundedAnnotation(s string, maxRunes int) string {
	s = cleanAnnotation(s)
	if s == "" || maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:maxRunes])
	if sp := strings.LastIndex(cut, " "); sp >= maxRunes/2 {
		cut = cut[:sp]
	}
	cut = stripTrailingStrayPunct(cut)
	if cut == "" {
		cut = stripTrailingStrayPunct(string(runes[:maxRunes]))
	}
	return cut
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

func sanitizeVerb(s string) string {
	s = strings.ReplaceAll(s, "...", "")
	s = strings.ReplaceAll(s, "\u2026", "")
	s = stripTrailingStrayPunct(s)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxEdgeVerbRunes {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:maxEdgeVerbRunes])
	if sp := strings.LastIndex(cut, " "); sp >= 4 {
		cut = cut[:sp]
	}
	cut = stripTrailingStrayPunct(cut)
	if cut == "" {
		cut = stripTrailingStrayPunct(string(runes[:maxEdgeVerbRunes]))
	}
	return cut
}

func clampVerb(s string) string {
	if v := sanitizeVerb(s); v != "" {
		return v
	}
	return "Calls"
}
