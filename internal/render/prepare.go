package render

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

// PreparedDocument holds the fully resolved layout structures for HTML emission and JS routing.
type PreparedDocument struct {
	Views        []PreparedView
	UsedIconKeys []string
}

// PreparedView contains the nested container tree, topological card lanes, transversal panel,
// routing edges, and footnotes for one rendered diagram sheet.
type PreparedView struct {
	Index                   int
	ID                      string
	Title                   string
	Subtitle                string
	FocusSummary            string
	IncludeTransversalPanel bool
	IsDense                 bool
	LegendItems             []PreparedLegendItem
	StageBanners            []StageBanner
	RootContainers          []PreparedContainerNode
	LeftUncontainedLanes    []PreparedLane
	RightUncontainedLanes   []PreparedLane
	Edges                   []RoutingEdge
	TransversalGroups       []PreparedTransversalGroup
	TransversalCount        int
	SuppressedTotal         int
	SuppressedTypes         int
	SuppressedSummary       string
	Footnotes               []PreparedFootnote
	Excluded                []manifest.ExcludedResource
}

// PreparedLegendItem describes one semantic connector style shown in a view's header legend.
type PreparedLegendItem struct {
	CSSClass string
	Label    string
}

// StageBanner labels a topological column in a stage_pipeline view.
type StageBanner struct {
	Label string
}

// RoutingEdge is serialized to JSON for router.js to measure and route orthogonal SVG connectors.
type RoutingEdge struct {
	From         string            `json:"from"`
	To           string            `json:"to"`
	Verb         string            `json:"verb"`
	FlowKind     manifest.FlowKind `json:"flow_kind"`
	SemanticTag  string            `json:"semantic_tag,omitempty"`
	IsRetryOrDLQ bool              `json:"is_retry_or_dlq,omitempty"`
	Heuristic    bool              `json:"heuristic,omitempty"`
	FootnoteNum  int               `json:"footnote_num,omitempty"`
}

// PreparedFootnote records a numbered inference rationale rendered below a view sheet.
type PreparedFootnote struct {
	Number    int
	EdgeLabel string
	Rationale string
}

// PrepareDocument resolves hierarchical containers, topological card lanes, transversal side-bands,
// and routing edges for all views in m.
func PrepareDocument(m *manifest.Manifest, reg *icons.Registry) (*PreparedDocument, error) {
	if m == nil {
		return nil, fmt.Errorf("manifest must not be nil")
	}
	if reg == nil {
		return nil, fmt.Errorf("icons registry must not be nil")
	}

	compByID := make(map[string]manifest.Component, len(m.Components))
	for _, c := range m.Components {
		compByID[c.ID] = c
	}
	contByID := make(map[string]manifest.Container, len(m.Containers))
	for _, ct := range m.Containers {
		contByID[ct.ID] = ct
	}
	detailByID := make(map[string]manifest.View, len(m.Views))
	for _, v := range m.Views {
		if v.ID != manifest.SystemIndexViewID {
			detailByID[v.ID] = v
		}
	}

	usedIcons := make(map[string]bool)
	dp := &docPreparer{
		m:          m,
		reg:        reg,
		compByID:   compByID,
		contByID:   contByID,
		rawParent:  manifest.ContainerParentMap(m.Containers),
		detailByID: detailByID,
		usedIcons:  usedIcons,
	}
	views := make([]PreparedView, 0, len(m.Views))
	for i, v := range m.Views {
		views = append(views, dp.prepareView(i, v))
	}

	if len(views) > 0 && len(m.ExcludedResources) > 0 {
		excl := slices.Clone(m.ExcludedResources)
		slices.SortFunc(excl, func(a, b manifest.ExcludedResource) int {
			return cmp.Compare(a.URI, b.URI)
		})
		views[0].Excluded = excl
	}

	iconKeys := make([]string, 0, len(usedIcons))
	for k := range usedIcons {
		iconKeys = append(iconKeys, k)
	}
	slices.Sort(iconKeys)

	return &PreparedDocument{
		Views:        views,
		UsedIconKeys: iconKeys,
	}, nil
}

type docPreparer struct {
	m          *manifest.Manifest
	reg        *icons.Registry
	compByID   map[string]manifest.Component
	contByID   map[string]manifest.Container
	rawParent  map[string]string
	detailByID map[string]manifest.View
	usedIcons  map[string]bool
}

func (dp *docPreparer) prepareView(index int, v manifest.View) PreparedView {
	isOverview := index == 0 || v.ID == manifest.SystemIndexViewID
	viewParent := buildViewParents(v.ContainerIDs, dp.rawParent)
	singleProject := isSingleProjectView(v.Placements, dp.compByID)

	placedSet, activeContainers, directCardsByCont, uncontainedCards, cardTitles := dp.collectViewPlacements(v, viewParent, singleProject)
	activateEdgeContainers(v.Edges, dp.contByID, viewParent, activeContainers)
	routingEdges, footnotes := dp.buildPreparedEdges(v.Edges, placedSet, activeContainers, cardTitles)
	connectedIDs := collectConnectedIDs(routingEdges)

	const maxCardsPerLane = 6

	rootContainers := buildContainerTree(v.ContainerIDs, activeContainers, viewParent, dp.contByID, directCardsByCont, connectedIDs, maxCardsPerLane)
	leftLanes, rightLanes := splitUncontainedLanes(uncontainedCards, maxCardsPerLane)
	banners := buildStageBanners(v.Archetype, v.Placements, dp.compByID)

	wantTransversal := v.IncludeTransversalPanel || (isOverview && len(dp.m.TransversalItems) > 0)
	var transGroups []PreparedTransversalGroup
	var transCount, suppressedTotal, suppressedTypes int
	var suppressedSummary string
	if wantTransversal {
		transGroups, transCount = buildTransversalGroups(dp.m.TransversalItems, placedSet, activeContainers, dp.compByID, dp.contByID, isOverview)
	}
	if isOverview && len(dp.m.SuppressedPlumbingCounts) > 0 {
		suppressedTypes = len(dp.m.SuppressedPlumbingCounts)
		suppressedSummary = formatSuppressedSummary(dp.m.SuppressedPlumbingCounts, &suppressedTotal)
	}

	return PreparedView{
		Index:                   index,
		ID:                      v.ID,
		Title:                   v.Title,
		Subtitle:                v.Subtitle,
		FocusSummary:            v.FocusSummary,
		IncludeTransversalPanel: wantTransversal && transCount > 0,
		IsDense:                 isOverview && len(v.Placements) >= 15,
		LegendItems:             buildViewLegend(routingEdges),
		StageBanners:            banners,
		RootContainers:          rootContainers,
		LeftUncontainedLanes:    leftLanes,
		RightUncontainedLanes:   rightLanes,
		Edges:                   routingEdges,
		TransversalGroups:       transGroups,
		TransversalCount:        transCount,
		SuppressedTotal:         suppressedTotal,
		SuppressedTypes:         suppressedTypes,
		SuppressedSummary:       suppressedSummary,
		Footnotes:               footnotes,
	}
}

func isSingleProjectView(placements []manifest.Placement, compByID map[string]manifest.Component) bool {
	seenProject := ""
	for _, p := range placements {
		c, ok := compByID[p.ComponentID]
		if !ok || c.ComponentKind == manifest.KindExternalCaller || c.ComponentKind == manifest.KindExternalTarget {
			continue
		}
		pid := strings.TrimSpace(c.ProjectID)
		if pid == "" || strings.EqualFold(pid, "external") {
			continue
		}
		if seenProject == "" {
			seenProject = pid
		} else if seenProject != pid {
			return false
		}
	}
	return seenProject != ""
}

func (dp *docPreparer) collectViewPlacements(
	v manifest.View,
	viewParent map[string]string,
	singleProject bool,
) (
	placedSet, activeContainers map[string]bool,
	directCardsByCont map[string][]PreparedCard,
	uncontainedCards []PreparedCard,
	cardTitles map[string]string,
) {
	placedSet = make(map[string]bool, len(v.Placements))
	activeContainers = make(map[string]bool, len(v.ContainerIDs))
	directCardsByCont = make(map[string][]PreparedCard)

	for pIdx, p := range v.Placements {
		placedSet[p.ComponentID] = true
		card := dp.resolveCard(v.ID, p, pIdx, singleProject)
		dp.usedIcons[card.IconKey] = true

		if p.ContainerID != "" {
			if _, ok := dp.contByID[p.ContainerID]; ok {
				directCardsByCont[p.ContainerID] = append(directCardsByCont[p.ContainerID], card)
				manifest.WalkContainerAncestors(p.ContainerID, viewParent, func(cid string) bool {
					activeContainers[cid] = true
					return true
				})
				continue
			}
		}
		uncontainedCards = append(uncontainedCards, card)
	}
	cardTitles = disambiguateViewCardTitles(directCardsByCont, uncontainedCards, dp.compByID)
	return placedSet, activeContainers, directCardsByCont, uncontainedCards, cardTitles
}

var legendCatalog = []PreparedLegendItem{
	{CSSClass: manifest.SemanticTagIngress, Label: "Ingress"},
	{CSSClass: manifest.SemanticTagTraffic, Label: "Traffic"},
	{CSSClass: manifest.SemanticTagData, Label: "Data / AI"},
	{CSSClass: manifest.SemanticTagAsync, Label: "Async"},
	{CSSClass: manifest.SemanticTagRetry, Label: "Retry"},
	{CSSClass: manifest.SemanticTagDLQ, Label: "DLQ"},
	{CSSClass: manifest.SemanticTagCICD, Label: "CI/CD"},
	{CSSClass: manifest.SemanticTagPeering, Label: "Peering"},
	{CSSClass: manifest.SemanticTagHybrid, Label: "Hybrid"},
}

func buildViewLegend(edges []RoutingEdge) []PreparedLegendItem {
	if len(edges) == 0 {
		return nil
	}
	seenTags := make(map[string]bool, len(edges))
	hasInferred := false
	for _, e := range edges {
		if tag := strings.ToLower(strings.TrimSpace(e.SemanticTag)); tag != "" {
			if !manifest.IsValidSemanticTag(tag) {
				tag = manifest.SemanticTagTraffic
			}
			seenTags[tag] = true
		}
		if e.Heuristic {
			hasInferred = true
		}
	}
	items := make([]PreparedLegendItem, 0, len(legendCatalog)+1)
	for _, spec := range legendCatalog {
		if seenTags[spec.CSSClass] {
			items = append(items, spec)
		}
	}
	if hasInferred {
		items = append(items, PreparedLegendItem{CSSClass: "inferred", Label: "Inferred"})
	}
	return items
}

func (dp *docPreparer) titleOf(id string) string {
	if c, ok := dp.compByID[id]; ok && c.Title != "" {
		return c.Title
	}
	if ct, ok := dp.contByID[id]; ok && ct.Title != "" {
		return ct.Title
	}
	if dv, ok := dp.detailByID[id]; ok && dv.Title != "" {
		return dv.Title
	}
	return id
}

func (dp *docPreparer) titleOfInView(id string, cardTitles map[string]string) string {
	if t, ok := cardTitles[id]; ok && t != "" {
		return t
	}
	return dp.titleOf(id)
}

func (dp *docPreparer) buildPreparedEdges(
	edges []manifest.Edge,
	placedSet, activeContainers map[string]bool,
	cardTitles map[string]string,
) ([]RoutingEdge, []PreparedFootnote) {
	routingEdges := make([]RoutingEdge, 0, len(edges))
	var footnotes []PreparedFootnote

	for _, e := range edges {
		fromOK := placedSet[e.From] || activeContainers[e.From]
		toOK := placedSet[e.To] || activeContainers[e.To]
		if !fromOK || !toOK {
			continue
		}

		re := RoutingEdge{
			From:         e.From,
			To:           e.To,
			Verb:         e.Verb,
			FlowKind:     e.FlowKind,
			SemanticTag:  deriveSemanticTag(e, dp.compByID),
			IsRetryOrDLQ: e.IsRetryOrDLQ,
			Heuristic:    e.Provenance == manifest.ProvenanceInferred,
		}
		if e.Provenance == manifest.ProvenanceInferred && strings.TrimSpace(e.InferenceRationale) != "" {
			num := len(footnotes) + 1
			re.FootnoteNum = num
			footnotes = append(footnotes, PreparedFootnote{
				Number:    num,
				EdgeLabel: dp.titleOfInView(e.From, cardTitles) + " → " + dp.titleOfInView(e.To, cardTitles),
				Rationale: e.InferenceRationale,
			})
		}
		routingEdges = append(routingEdges, re)
	}
	return routingEdges, footnotes
}

func deriveSemanticTag(e manifest.Edge, compByID map[string]manifest.Component) string {
	if tag := strings.ToLower(strings.TrimSpace(e.SemanticTag)); tag != "" {
		if manifest.IsValidSemanticTag(tag) {
			return tag
		}
		return manifest.SemanticTagTraffic
	}
	if e.IsRetryOrDLQ {
		return deriveRetryOrDLQTag(e, compByID[e.To].Title)
	}
	if e.FlowKind == manifest.FlowCICD {
		return manifest.SemanticTagCICD
	}
	return deriveEndpointSemanticTag(e, compByID)
}

func deriveRetryOrDLQTag(e manifest.Edge, dstTitle string) string {
	lowTo := strings.ToLower(e.To + " " + dstTitle + " " + e.Verb)
	if strings.Contains(lowTo, "dlq") || strings.Contains(lowTo, "dead") {
		return manifest.SemanticTagDLQ
	}
	return manifest.SemanticTagRetry
}

func deriveEndpointSemanticTag(e manifest.Edge, compByID map[string]manifest.Component) string {
	if dst, ok := compByID[e.To]; ok {
		switch dst.ComponentKind {
		case manifest.KindMessaging:
			return manifest.SemanticTagAsync
		case manifest.KindDatastore:
			return manifest.SemanticTagData
		}
	}
	if src, ok := compByID[e.From]; ok {
		if src.ComponentKind == manifest.KindExternalCaller || src.ComponentKind == manifest.KindIngress {
			return manifest.SemanticTagIngress
		}
	}
	return manifest.SemanticTagTraffic
}

func buildStageBanners(archetype manifest.Archetype, placements []manifest.Placement, compByID map[string]manifest.Component) []StageBanner {
	if archetype != manifest.ArchetypeStagePipeline {
		return nil
	}
	colsMap := make(map[int][]manifest.Component)
	seenCols := make(map[int]bool)
	var cols []int
	for _, p := range placements {
		comp, ok := compByID[p.ComponentID]
		col := resolvedPlacementColumn(p, comp, ok)
		if !seenCols[col] {
			seenCols[col] = true
			cols = append(cols, col)
		}
		if ok {
			colsMap[col] = append(colsMap[col], comp)
		}
	}
	slices.Sort(cols)
	banners := make([]StageBanner, 0, len(cols))
	for i, col := range cols {
		banners = append(banners, StageBanner{
			Label: stageBannerLabel(i, colsMap[col]),
		})
	}
	return banners
}

const (
	stageBannerPipelinesETL = "Pipelines & ETL"
	stageBannerDataStorage  = "Data & Storage"
)

func stageBannerRoleForComponent(c manifest.Component) string {
	switch c.IconKey {
	case "dataflow", "datastream", "cloud_composer", "dataproc", "workflows", "data_transfer", "dataform", "cloud_data_fusion":
		return stageBannerPipelinesETL
	case "vertexai", "vertex_agent_engine", "vertex_search", "foundation_model", "vertex_vector_search", "dialogflow", "document_ai":
		return "AI & ML"
	case "looker":
		return stageBannerDataStorage
	case "artifact_registry":
		return "Artifacts & Registry"
	case "cloud_build", "cloud_deploy":
		return "Build & CI"
	case "cloud_scheduler", "pubsub", "eventarc", "cloud_tasks", "managed_kafka":
		return "Messaging"
	case "cloud_router", "cloud_vpn", "cloud_interconnect", "network_connectivity_center":
		return "Ingress"
	}
	switch c.ComponentKind {
	case manifest.KindExternalCaller:
		return "Source"
	case manifest.KindIngress:
		return "Ingress"
	case manifest.KindPipeline:
		return stageBannerPipelinesETL
	case manifest.KindWorkload:
		return "Workloads"
	case manifest.KindMessaging:
		return "Messaging"
	case manifest.KindDatastore:
		return stageBannerDataStorage
	case manifest.KindCohort:
		return "Services"
	case manifest.KindExternalTarget:
		return "Deploy Targets"
	default:
		return ""
	}
}

func stageBannerLabel(stageIdx int, comps []manifest.Component) string {
	counts := make(map[string]int)
	for _, c := range comps {
		if role := stageBannerRoleForComponent(c); role != "" {
			counts[role]++
		}
	}
	bestRole := ""
	bestCount := 0
	for _, role := range []string{
		"Source", "Ingress", "Build & CI", stageBannerPipelinesETL,
		"Workloads", "Messaging", "AI & ML", "Artifacts & Registry",
		stageBannerDataStorage, "Services", "Deploy Targets",
	} {
		if counts[role] > bestCount {
			bestCount = counts[role]
			bestRole = role
		}
	}
	if bestRole == "" {
		return fmt.Sprintf("Stage %d", stageIdx+1)
	}
	return fmt.Sprintf("Stage %d · %s", stageIdx+1, bestRole)
}
