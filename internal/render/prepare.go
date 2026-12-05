package render

import (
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

// PreparedView contains the nested container tree, topological card lanes,
// and routing edges for one rendered diagram sheet.
type PreparedView struct {
	Index                 int
	ID                    string
	Title                 string
	IsDense               bool
	LegendItems           []PreparedLegendItem
	RootContainers        []PreparedContainerNode
	LeftUncontainedLanes  []PreparedLane
	RightUncontainedLanes []PreparedLane
	Edges                 []RoutingEdge
}

// PreparedLegendItem describes one semantic connector style shown in a view's header legend.
type PreparedLegendItem struct {
	CSSClass string
	Label    string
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
}

// PrepareDocument resolves hierarchical containers, topological card lanes,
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

	placedSet, activeContainers, directCardsByCont, uncontainedCards := dp.collectViewPlacements(v, viewParent, singleProject)
	activateEdgeContainers(v.Edges, dp.contByID, viewParent, activeContainers)
	routingEdges := dp.buildPreparedEdges(v.Edges, placedSet, activeContainers)
	connectedIDs := collectConnectedIDs(routingEdges)

	const maxCardsPerLane = 6

	rootContainers := buildContainerTree(v.ContainerIDs, activeContainers, viewParent, dp.contByID, directCardsByCont, connectedIDs, maxCardsPerLane)
	leftLanes, rightLanes := splitUncontainedLanes(uncontainedCards, maxCardsPerLane)

	return PreparedView{
		Index:                 index,
		ID:                    v.ID,
		Title:                 v.Title,
		IsDense:               isOverview && len(v.Placements) >= 15,
		LegendItems:           buildViewLegend(routingEdges),
		RootContainers:        rootContainers,
		LeftUncontainedLanes:  leftLanes,
		RightUncontainedLanes: rightLanes,
		Edges:                 routingEdges,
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
	disambiguateViewCardTitles(directCardsByCont, uncontainedCards, dp.compByID)
	return placedSet, activeContainers, directCardsByCont, uncontainedCards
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

func (dp *docPreparer) buildPreparedEdges(
	edges []manifest.Edge,
	placedSet, activeContainers map[string]bool,
) []RoutingEdge {
	routingEdges := make([]RoutingEdge, 0, len(edges))

	for _, e := range edges {
		fromOK := placedSet[e.From] || activeContainers[e.From]
		toOK := placedSet[e.To] || activeContainers[e.To]
		if !fromOK || !toOK {
			continue
		}

		routingEdges = append(routingEdges, RoutingEdge{
			From:         e.From,
			To:           e.To,
			Verb:         e.Verb,
			FlowKind:     e.FlowKind,
			SemanticTag:  deriveSemanticTag(e, dp.compByID),
			IsRetryOrDLQ: e.IsRetryOrDLQ,
			Heuristic:    e.Provenance == manifest.ProvenanceInferred,
		})
	}
	return routingEdges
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
