package render

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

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

// PreparedContainerNode represents a nested Flexbox container box and its children/lanes.
type PreparedContainerNode struct {
	ID                string
	Title             string
	Subtitle          string
	Kind              manifest.ContainerKind
	KindPill          string
	ExposureLower     string
	Depth             int
	BackedAnchor      bool
	Badges            []string
	StackVertical     bool
	WrapLaneCols      int
	SplitTwoColumn    bool
	SplitTopBottom    bool
	SplitSideStack    bool
	DirectLanes       []PreparedLane
	OrphanCards       []PreparedCard
	OrphanCols        int
	Children          []PreparedContainerNode
	PrimaryChildren   []PreparedContainerNode
	SecondaryChildren []PreparedContainerNode
}

// PreparedLane represents a vertical column of cards sharing a topological band inside a container.
type PreparedLane struct {
	Cards []PreparedCard
}

// PreparedCard holds resolved display fields for a rendered component card.
type PreparedCard struct {
	ComponentID string
	Title       string
	Subtitle    string
	IconKey     string
	RoleTag     string
	Wide        bool
	ExtraWide   bool
	TopoRank    int
	SubRank     int
	RawName     string
	Members     []string
	Badges      []manifest.ComponentBadge
	InlineMeta  []manifest.InlineMeta
	OffPageRefs []manifest.OffPageRef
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

// PreparedTransversalGroup groups transversal items for the right-hand governance panel.
type PreparedTransversalGroup struct {
	Title string
	Items []PreparedTransversalItem
}

// PreparedTransversalItem holds display details for one transversal control-plane entry.
type PreparedTransversalItem struct {
	DisplayName string
	Meta        string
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
	detailByID map[string]manifest.View
	usedIcons  map[string]bool
}

func (dp *docPreparer) prepareView(index int, v manifest.View) PreparedView {
	isOverview := index == 0 || v.ID == manifest.SystemIndexViewID
	viewParent := buildViewParents(v.ContainerIDs, dp.contByID)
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
				for cur := p.ContainerID; cur != ""; cur = viewParent[cur] {
					activeContainers[cur] = true
				}
				continue
			}
		}
		uncontainedCards = append(uncontainedCards, card)
	}
	cardTitles = disambiguateViewCardTitles(directCardsByCont, uncontainedCards, dp.compByID)
	return placedSet, activeContainers, directCardsByCont, uncontainedCards, cardTitles
}

var iconKeyDisambiguators = map[string]string{
	"artifact_registry":        "Registry",
	"cloud_tasks":              "Queue",
	"pubsub":                   "Topic",
	"cloud_storage":            "Bucket",
	"bigquery":                 "Dataset",
	"firestore":                "Firestore",
	"data_transfer":            "Transfer",
	"cloud_scheduler":          "Scheduler",
	"cloud_build":              "Build",
	"cloud_deploy":             "Pipeline",
	"workflows":                "Workflow",
	"eventarc":                 "Trigger",
	"managed_kafka":            "Kafka",
	"dataflow":                 "Dataflow",
	"datastream":               "Stream",
	"cloud_composer":           "Composer",
	"dataproc":                 "Dataproc",
	"dataform":                 "Dataform",
	"cloud_sql":                "SQL",
	"alloydb":                  "AlloyDB",
	"memorystore":              "Redis",
	"cloud_spanner":            "Spanner",
	"cloud_bigtable":           "Bigtable",
	"filestore":                "Filestore",
	"cloud_run":                "Cloud Run",
	"cloud_functions":          "Function",
	"k8s_workload":             "Workload",
	"google_kubernetes_engine": "GKE",
	"compute_engine":           "VM",
	"app_engine":               "App Engine",
	"batch":                    "Batch",
	"api_gateway":              "Gateway",
	"apigee_api_platform":      "Apigee",
	"cloud_load_balancing":     "LB",
	"cloud_dns":                "DNS",
	"cloud_vpn":                "VPN",
	"private_service_connect":  "PSC",
	"vertex_agent_engine":      "Agent",
	"vertexai":                 "Vertex AI",
	"vertex_search":            "Search",
	"vertex_vector_search":     "Vector Search",
	"foundation_model":         "Model",
}

func cardTitleDisambiguator(c manifest.Component) string {
	if s, ok := iconKeyDisambiguators[c.IconKey]; ok {
		return s
	}
	switch c.ComponentKind {
	case manifest.KindIngress:
		return "Ingress"
	case manifest.KindWorkload:
		return "Workload"
	case manifest.KindPipeline:
		return "Pipeline"
	case manifest.KindMessaging:
		return "Messaging"
	case manifest.KindDatastore:
		return "Store"
	case manifest.KindCohort:
		return "Cohort"
	case manifest.KindExternalCaller, manifest.KindExternalTarget:
		return "External"
	default:
		return ""
	}
}

func disambiguateViewCardTitles(
	directCardsByCont map[string][]PreparedCard,
	uncontainedCards []PreparedCard,
	compByID map[string]manifest.Component,
) map[string]string {
	var all []*PreparedCard
	for cid := range directCardsByCont {
		cards := directCardsByCont[cid]
		for i := range cards {
			all = append(all, &cards[i])
		}
	}
	for i := range uncontainedCards {
		all = append(all, &uncontainedCards[i])
	}

	byTitle := make(map[string][]*PreparedCard, len(all))
	for _, card := range all {
		if key := strings.ToLower(strings.TrimSpace(card.Title)); key != "" {
			byTitle[key] = append(byTitle[key], card)
		}
	}
	for _, group := range byTitle {
		if len(group) >= 2 {
			disambiguateTitleGroup(group, compByID)
		}
	}

	titles := make(map[string]string, len(all))
	for _, card := range all {
		titles[card.ComponentID] = card.Title
	}
	return titles
}

func disambiguateTitleGroup(group []*PreparedCard, compByID map[string]manifest.Component) {
	workloadCount := 0
	for _, card := range group {
		if compByID[card.ComponentID].ComponentKind == manifest.KindWorkload {
			workloadCount++
		}
	}
	for _, card := range group {
		comp, ok := compByID[card.ComponentID]
		if !ok || (workloadCount == 1 && comp.ComponentKind == manifest.KindWorkload) {
			continue
		}
		suffix := cardTitleDisambiguator(comp)
		if suffix == "" {
			continue
		}
		tag := " (" + suffix + ")"
		if !strings.HasSuffix(strings.ToLower(card.Title), strings.ToLower(tag)) {
			card.Title += tag
			card.Wide = isCardWide(card.Title, card.RawName, card.Members, card.Badges)
			card.ExtraWide = isCardExtraWide(card.Title, card.RawName)
		}
	}
}

func activateEdgeContainers(
	edges []manifest.Edge,
	contByID map[string]manifest.Container,
	viewParent map[string]string,
	activeContainers map[string]bool,
) {
	// Ensure containers explicitly referenced as edge endpoints remain active if present in contByID.
	for _, e := range edges {
		for _, id := range []string{e.From, e.To} {
			if _, ok := contByID[id]; !ok {
				continue
			}
			for cur := id; cur != ""; cur = viewParent[cur] {
				activeContainers[cur] = true
			}
		}
	}
}

func splitUncontainedLanes(uncontainedCards []PreparedCard, maxCardsPerLane int) ([]PreparedLane, []PreparedLane) {
	var leftUncontained, rightUncontained []PreparedCard
	for _, card := range uncontainedCards {
		if card.RoleTag == "external_caller" || (card.TopoRank <= 1 && card.RoleTag != "external_target") {
			leftUncontained = append(leftUncontained, card)
		} else {
			rightUncontained = append(rightUncontained, card)
		}
	}
	return groupCardsIntoLanes(leftUncontained, maxCardsPerLane), groupCardsIntoLanes(rightUncontained, maxCardsPerLane)
}

// buildViewParents maps every view container to its nearest ancestor also listed in
// view.container_ids ("" for top-level frames).
func buildViewParents(containerIDs []string, contByID map[string]manifest.Container) map[string]string {
	inView := make(map[string]bool, len(containerIDs))
	for _, cid := range containerIDs {
		inView[cid] = true
	}
	viewParent := make(map[string]string, len(containerIDs))
	for _, cid := range containerIDs {
		parent := contByID[cid].ParentContainerID
		seen := map[string]bool{cid: true}
		for parent != "" && !inView[parent] && !seen[parent] {
			seen[parent] = true
			parent = contByID[parent].ParentContainerID
		}
		if seen[parent] {
			parent = ""
		}
		viewParent[cid] = parent
	}
	return viewParent
}

func structuralDepth(cid string, viewParent map[string]string) int {
	depth := 1
	seen := map[string]bool{cid: true}
	for p := viewParent[cid]; p != "" && !seen[p]; p = viewParent[p] {
		seen[p] = true
		depth++
	}
	return depth
}

func buildContainerTree(
	containerIDs []string,
	active map[string]bool,
	viewParent map[string]string,
	contByID map[string]manifest.Container,
	directCards map[string][]PreparedCard,
	connectedIDs map[string]bool,
	maxCardsPerLane int,
) []PreparedContainerNode {
	rootsRaw, childRaw := collectContainerHierarchy(containerIDs, active, viewParent, contByID)
	vpcCache := make(map[string]bool, len(active))
	sortContainersForLayout(rootsRaw, childRaw, vpcCache)
	for pid := range childRaw {
		sortContainersForLayout(childRaw[pid], childRaw, vpcCache)
	}

	roots := make([]PreparedContainerNode, 0, len(rootsRaw))
	for _, r := range rootsRaw {
		roots = append(roots, buildPreparedContainerNode(r, childRaw, viewParent, directCards, connectedIDs, maxCardsPerLane, vpcCache))
	}
	return roots
}

func collectContainerHierarchy(
	containerIDs []string,
	active map[string]bool,
	viewParent map[string]string,
	contByID map[string]manifest.Container,
) ([]manifest.Container, map[string][]manifest.Container) {
	childRaw := make(map[string][]manifest.Container)
	var rootsRaw []manifest.Container
	seen := make(map[string]bool, len(containerIDs))

	addCID := func(cid string) {
		if seen[cid] {
			return
		}
		seen[cid] = true
		ct, ok := contByID[cid]
		if !ok {
			return
		}
		pid := viewParent[cid]
		if pid == "" || !active[pid] {
			rootsRaw = append(rootsRaw, ct)
		} else {
			childRaw[pid] = append(childRaw[pid], ct)
		}
	}

	for _, cid := range containerIDs {
		if active[cid] {
			addCID(cid)
		}
	}
	// Also capture any active container reached via placements even if omitted from container_ids.
	for cid := range active {
		addCID(cid)
	}
	return rootsRaw, childRaw
}

func buildPreparedContainerNode(
	ct manifest.Container,
	childRaw map[string][]manifest.Container,
	viewParent map[string]string,
	directCards map[string][]PreparedCard,
	connectedIDs map[string]bool,
	maxCardsPerLane int,
	vpcCache map[string]bool,
) PreparedContainerNode {
	rawKids := childRaw[ct.ID]
	kids := make([]PreparedContainerNode, 0, len(rawKids))
	for _, ch := range rawKids {
		kids = append(kids, buildPreparedContainerNode(ch, childRaw, viewParent, directCards, connectedIDs, maxCardsPerLane, vpcCache))
	}

	expLower := strings.ToLower(strings.TrimSpace(ct.Exposure))
	pill := strings.ReplaceAll(string(ct.Kind), "_", " ")
	if ct.Kind == manifest.ContainerExposureZone && expLower != "" {
		pill = strings.ToUpper(strings.ReplaceAll(expLower, "_", " "))
	}

	var lanes []PreparedLane
	var orphans []PreparedCard
	if len(kids) == 0 {
		lanes, orphans = groupLeafContainerLanes(directCards[ct.ID], maxCardsPerLane, connectedIDs, ct.Kind != manifest.ContainerExternalZone)
	} else {
		lanes = groupCardsIntoLanes(directCards[ct.ID], maxCardsPerLane)
	}

	node := PreparedContainerNode{
		ID:            ct.ID,
		Title:         ct.Title,
		Subtitle:      ct.Subtitle,
		Kind:          ct.Kind,
		KindPill:      pill,
		ExposureLower: expLower,
		Depth:         structuralDepth(ct.ID, viewParent),
		BackedAnchor:  len(ct.BackedBy) > 0,
		Badges:        slices.Clone(ct.Badges),
		DirectLanes:   lanes,
		OrphanCards:   orphans,
		OrphanCols:    orphanGridColumnCount(len(orphans)),
		Children:      kids,
	}
	configureContainerLayoutMode(&node, ct, kids, childRaw, vpcCache)
	return node
}

func configureContainerLayoutMode(
	node *PreparedContainerNode,
	ct manifest.Container,
	kids []PreparedContainerNode,
	childRaw map[string][]manifest.Container,
	vpcCache map[string]bool,
) {
	if len(kids) == 0 {
		node.WrapLaneCols = wrapLaneColumnCount(len(node.DirectLanes))
		if len(node.DirectLanes) > 2 {
			return
		}
	}
	switch ct.Kind {
	case manifest.ContainerVPC:
		configureVPCContainerLayout(node, kids)
	case manifest.ContainerRegion:
		configureRegionContainerLayout(node, kids)
	case manifest.ContainerFolder:
		configureFolderContainerLayout(node, ct.ID, kids, childRaw, vpcCache)
	case manifest.ContainerOrg:
		configureOrgContainerLayout(node, ct.ID, kids, childRaw, vpcCache)
	case manifest.ContainerProject:
		if hasVPCDescendant(ct.ID, childRaw, vpcCache) && len(kids) > 1 {
			node.StackVertical = true
		}
	}
}

func configureVPCContainerLayout(node *PreparedContainerNode, kids []PreparedContainerNode) {
	if !hasPublicChildNode(kids) {
		node.StackVertical = true
		return
	}
	node.SplitTwoColumn = true
	for _, k := range kids {
		if k.ExposureLower == "public" {
			node.PrimaryChildren = append(node.PrimaryChildren, k)
		} else {
			node.SecondaryChildren = append(node.SecondaryChildren, k)
		}
	}
}

func configureRegionContainerLayout(node *PreparedContainerNode, kids []PreparedContainerNode) {
	if len(kids) < 4 {
		return
	}
	var computeKids, zoneKids []PreparedContainerNode
	for _, k := range kids {
		if isVPCZoneContainerKind(k.Kind) {
			zoneKids = append(zoneKids, k)
		} else {
			computeKids = append(computeKids, k)
		}
	}
	if len(computeKids) >= 1 && len(zoneKids) >= 2 {
		node.SplitTwoColumn = true
		node.PrimaryChildren = computeKids
		node.SecondaryChildren = zoneKids
	}
}

func isVPCZoneContainerKind(kind manifest.ContainerKind) bool {
	return kind == manifest.ContainerExposureZone || kind == manifest.ContainerPSAZone || kind == manifest.ContainerHybridZone
}

func configureFolderContainerLayout(
	node *PreparedContainerNode,
	id string,
	kids []PreparedContainerNode,
	childRaw map[string][]manifest.Container,
	vpcCache map[string]bool,
) {
	if !hasVPCDescendant(id, childRaw, vpcCache) {
		node.StackVertical = true
		return
	}
	vpcBearing, nonVPC := splitFolderProjectChildren(kids, childRaw, vpcCache)
	if len(vpcBearing) == 1 && len(nonVPC) >= 2 {
		node.StackVertical = true
		node.SplitTopBottom = true
		node.PrimaryChildren = vpcBearing
		node.SecondaryChildren = nonVPC
		return
	}
	if len(vpcBearing) >= 1 && len(nonVPC) >= 2 {
		node.SplitSideStack = true
		node.PrimaryChildren = vpcBearing
		node.SecondaryChildren = nonVPC
		return
	}
	if countDirectVPCChildren(kids) >= 2 || len(vpcBearing) >= 2 {
		node.StackVertical = true
	}
}

func configureOrgContainerLayout(
	node *PreparedContainerNode,
	id string,
	kids []PreparedContainerNode,
	childRaw map[string][]manifest.Container,
	vpcCache map[string]bool,
) {
	if !hasVPCDescendant(id, childRaw, vpcCache) {
		return
	}
	vpcBearing, nonVPC := splitFolderProjectChildren(kids, childRaw, vpcCache)
	if len(vpcBearing) == 1 && len(nonVPC) >= 2 {
		node.StackVertical = true
		node.SplitTopBottom = true
		node.PrimaryChildren = vpcBearing
		node.SecondaryChildren = nonVPC
	}
}

func externalZoneSide(ct manifest.Container) int {
	if ct.Kind != manifest.ContainerExternalZone {
		return 0
	}
	if ct.OrderHint < 0 {
		return -1
	}
	if ct.OrderHint >= 500 {
		return 1
	}
	return 0
}

func compareFolderVPC(a, b manifest.Container, children map[string][]manifest.Container, vpcCache map[string]bool) int {
	if a.Kind != manifest.ContainerFolder || b.Kind != manifest.ContainerFolder {
		return 0
	}
	aHasVPC := hasVPCDescendant(a.ID, children, vpcCache)
	bHasVPC := hasVPCDescendant(b.ID, children, vpcCache)
	if aHasVPC == bHasVPC {
		return 0
	}
	if aHasVPC {
		return -1
	}
	return 1
}

func sortContainersForLayout(list []manifest.Container, children map[string][]manifest.Container, vpcCache map[string]bool) {
	slices.SortStableFunc(list, func(a, b manifest.Container) int {
		return cmp.Or(
			cmp.Compare(externalZoneSide(a), externalZoneSide(b)),
			compareFolderVPC(a, b, children, vpcCache),
			cmp.Compare(a.OrderHint, b.OrderHint),
			cmp.Compare(a.Title, b.Title),
			cmp.Compare(a.ID, b.ID),
		)
	})
}

func hasVPCDescendant(id string, children map[string][]manifest.Container, cache map[string]bool) bool {
	if v, ok := cache[id]; ok {
		return v
	}
	for _, ch := range children[id] {
		if ch.Kind == manifest.ContainerVPC || ch.Kind == manifest.ContainerSharedHub || hasVPCDescendant(ch.ID, children, cache) {
			cache[id] = true
			return true
		}
	}
	cache[id] = false
	return false
}

func hasPublicChildNode(children []PreparedContainerNode) bool {
	for _, ch := range children {
		if ch.ExposureLower == "public" {
			return true
		}
	}
	return false
}

func countDirectVPCChildren(children []PreparedContainerNode) int {
	n := 0
	for _, ch := range children {
		if ch.Kind == manifest.ContainerVPC || ch.Kind == manifest.ContainerSharedHub {
			n++
		}
	}
	return n
}

func splitFolderProjectChildren(children []PreparedContainerNode, childRaw map[string][]manifest.Container, vpcCache map[string]bool) (vpcBearing, nonVPC []PreparedContainerNode) {
	for _, ch := range children {
		if ch.Kind == manifest.ContainerVPC || ch.Kind == manifest.ContainerSharedHub || hasVPCDescendant(ch.ID, childRaw, vpcCache) {
			vpcBearing = append(vpcBearing, ch)
		} else {
			nonVPC = append(nonVPC, ch)
		}
	}
	return vpcBearing, nonVPC
}

func collectConnectedIDs(edges []RoutingEdge) map[string]bool {
	connected := make(map[string]bool, len(edges)*2)
	for _, e := range edges {
		connected[e.From] = true
		connected[e.To] = true
	}
	return connected
}

func wrapLaneColumnCount(laneCount int) int {
	if laneCount <= 7 {
		return 0
	}
	return max(4, int(math.Ceil(math.Sqrt(float64(laneCount)*1.8))))
}

func orphanGridColumnCount(n int) int {
	if n <= 0 {
		return 0
	}
	if n == 1 {
		return 1
	}
	return min(5, max(2, int(math.Ceil(math.Sqrt(float64(n))))))
}

func sortCardsByRank(cards []PreparedCard) []PreparedCard {
	sorted := slices.Clone(cards)
	slices.SortStableFunc(sorted, func(a, b PreparedCard) int {
		return cmp.Or(
			cmp.Compare(a.TopoRank, b.TopoRank),
			cmp.Compare(a.SubRank, b.SubRank),
			cmp.Compare(a.Title, b.Title),
			cmp.Compare(a.ComponentID, b.ComponentID),
		)
	})
	return sorted
}

func chunkSortedCardsByRank(sorted []PreparedCard, maxCardsPerLane int) []PreparedLane {
	var lanes []PreparedLane
	for i := 0; i < len(sorted); {
		rank := sorted[i].TopoRank
		j := i + 1
		for j < len(sorted) && sorted[j].TopoRank == rank {
			j++
		}
		group := sorted[i:j]
		for start := 0; start < len(group); start += maxCardsPerLane {
			end := min(len(group), start+maxCardsPerLane)
			lanes = append(lanes, PreparedLane{
				Cards: group[start:end],
			})
		}
		i = j
	}
	return lanes
}

func groupLeafContainerLanes(cards []PreparedCard, maxCardsPerLane int, connectedIDs map[string]bool, allowOrphanShelf bool) ([]PreparedLane, []PreparedCard) {
	if len(cards) == 0 {
		return nil, nil
	}
	if allowOrphanShelf {
		var connected, disconnected []PreparedCard
		for _, c := range cards {
			if connectedIDs[c.ComponentID] {
				connected = append(connected, c)
			} else {
				disconnected = append(disconnected, c)
			}
		}
		if len(connected) > 0 && len(disconnected) > 0 {
			return groupCardsIntoLanes(connected, maxCardsPerLane), sortCardsByRank(disconnected)
		}
	}
	return groupCardsIntoLanes(cards, maxCardsPerLane), nil
}

func groupCardsIntoLanes(cards []PreparedCard, maxCardsPerLane int) []PreparedLane {
	if len(cards) == 0 {
		return nil
	}
	return chunkSortedCardsByRank(sortCardsByRank(cards), maxCardsPerLane)
}

func (dp *docPreparer) resolveCard(viewID string, p manifest.Placement, placementIdx int, singleProject bool) PreparedCard {
	if c, ok := dp.compByID[p.ComponentID]; ok {
		return resolveComponentCardForView(c, p, placementIdx, singleProject)
	}
	if viewID == manifest.SystemIndexViewID {
		if dv, ok := dp.detailByID[p.ComponentID]; ok {
			return resolveDetailViewCard(dv, p, placementIdx, dp.reg)
		}
	}
	return PreparedCard{
		ComponentID: p.ComponentID,
		Title:       p.ComponentID,
		IconKey:     "family_compute",
		RoleTag:     "compute",
		TopoRank:    p.Column,
		SubRank:     placementIdx,
		OffPageRefs: slices.Clone(p.OffPageRefs),
	}
}

func resolveComponentCard(c manifest.Component, p manifest.Placement, placementIdx int) PreparedCard {
	return resolveComponentCardForView(c, p, placementIdx, false)
}

func resolveComponentCardForView(c manifest.Component, p manifest.Placement, placementIdx int, singleProject bool) PreparedCard {
	rank := p.Column
	if p.Column == 0 && c.TopoRank > 0 {
		rank = c.TopoRank
	}
	subRank := c.SubRank
	if subRank == 0 {
		subRank = placementIdx
	}
	members := slices.Clone(c.Members)
	rawName := ""
	if len(members) == 1 && members[0] != "" && members[0] != c.Title {
		rawName = members[0]
	}
	badges := appendProjectBadge(slices.Clone(c.Badges), c.ProjectID, c.ServiceProjectID, singleProject)
	inlineMeta := slices.Clone(c.InlineMeta)
	if c.ComponentKind == manifest.KindCohort && len(members) > 1 {
		inlineMeta = slices.DeleteFunc(inlineMeta, func(m manifest.InlineMeta) bool {
			return strings.EqualFold(strings.TrimSpace(m.Label), "Members")
		})
	}
	sub := strings.Join(slices.Compact(strings.Fields(c.Subtitle)), " ")
	return PreparedCard{
		ComponentID: c.ID,
		Title:       c.Title,
		Subtitle:    sub,
		IconKey:     c.IconKey,
		RoleTag:     deriveRoleTag(c),
		Wide:        isCardWide(c.Title, rawName, members, badges),
		ExtraWide:   isCardExtraWide(c.Title, rawName),
		TopoRank:    rank,
		SubRank:     subRank,
		RawName:     rawName,
		Members:     members,
		Badges:      badges,
		InlineMeta:  inlineMeta,
		OffPageRefs: slices.Clone(p.OffPageRefs),
	}
}

func appendProjectBadge(badges []manifest.ComponentBadge, projectID, serviceProjectID string, singleProject bool) []manifest.ComponentBadge {
	if singleProject && projectID != "" {
		badges = slices.DeleteFunc(badges, func(b manifest.ComponentBadge) bool {
			return b.Kind == "project" && b.Label == projectID
		})
	}
	if serviceProjectID == "" || (singleProject && serviceProjectID == projectID) {
		return badges
	}
	for _, b := range badges {
		if b.Kind == "project" && b.Label == serviceProjectID {
			return badges
		}
	}
	return append(badges, manifest.ComponentBadge{Kind: "project", Label: serviceProjectID})
}

func isCardWide(title, rawName string, members []string, badges []manifest.ComponentBadge) bool {
	if utf8.RuneCountInString(title) >= 34 || utf8.RuneCountInString(rawName) >= 34 || len(members) >= 5 || len(badges) >= 5 || hasLongStemWithShortTail(title) {
		return true
	}
	for _, m := range members {
		if utf8.RuneCountInString(m) >= 34 {
			return true
		}
	}
	return false
}

func hasLongStemWithShortTail(s string) bool {
	for _, tok := range strings.Fields(s) {
		if utf8.RuneCountInString(tok) < 22 {
			continue
		}
		sep := strings.LastIndexAny(tok, "-_")
		if sep <= 0 {
			continue
		}
		tailLen := utf8.RuneCountInString(tok[sep+1:])
		if tailLen >= 1 && tailLen <= 3 {
			prevSep := strings.LastIndexAny(tok[:sep], "-_")
			prevAndTail := utf8.RuneCountInString(tok[prevSep+1:])
			if prevAndTail > 18 {
				return true
			}
		}
	}
	return false
}

func maxTokenLen(s string) int {
	maxL := 0
	for _, tok := range strings.Fields(s) {
		if n := utf8.RuneCountInString(tok); n > maxL {
			maxL = n
		}
	}
	return maxL
}

func isCardExtraWide(title, rawName string) bool {
	return maxTokenLen(title) >= 36 || maxTokenLen(rawName) >= 36
}

func resolveDetailViewCard(dv manifest.View, p manifest.Placement, placementIdx int, reg *icons.Registry) PreparedCard {
	sub := dv.Subtitle
	if sub == "" {
		sub = fmt.Sprintf("%d components · %s", len(dv.Placements), dv.Archetype)
	}
	return PreparedCard{
		ComponentID: dv.ID,
		Title:       dv.Title,
		Subtitle:    sub,
		IconKey:     systemIndexViewIcon(dv, reg),
		RoleTag:     "compute",
		TopoRank:    p.Column,
		SubRank:     placementIdx,
		InlineMeta: []manifest.InlineMeta{
			{Label: "Archetype", Value: string(dv.Archetype)},
			{Label: "Blocks", Value: fmt.Sprintf("%d", len(dv.Placements))},
		},
		OffPageRefs: slices.Clone(p.OffPageRefs),
	}
}

func deriveRoleTag(c manifest.Component) string {
	low := strings.ToLower(c.ID + " " + c.Title)
	if strings.Contains(low, "dlq") || strings.Contains(low, "dead_letter") || strings.Contains(low, "dead-letter") {
		return "dlq"
	}
	if strings.Contains(low, "replay") || strings.Contains(low, "reprocessor") || strings.Contains(low, "remediation") {
		return "retry"
	}
	switch c.IconKey {
	case "cloud_vpn", "cloud_interconnect", "network_connectivity_center":
		return "hybrid"
	case "vertexai", "vertex_agent_engine", "vertex_search", "foundation_model", "vertex_vector_search":
		return "ai"
	case "cloud_build", "artifact_registry":
		return "cicd"
	case "pubsub", "eventarc", "cloud_tasks", "workflows", "cloud_scheduler":
		return "async"
	case "dataflow", "datastream", "cloud_composer", "dataproc", "dataplex", "dataform",
		"bigquery", "cloud_storage", "firestore", "cloud_sql", "alloydb", "memorystore",
		"cloud_spanner", "cloud_bigtable", "filestore", "dataproc_metastore", "data_transfer":
		return "data"
	}
	switch c.ComponentKind {
	case manifest.KindExternalCaller:
		return "external_caller"
	case manifest.KindExternalTarget:
		return "external_target"
	case manifest.KindIngress:
		return "ingress"
	case manifest.KindMessaging:
		return "async"
	case manifest.KindDatastore:
		return "data"
	case manifest.KindPipeline:
		return "cicd"
	default:
		return "compute"
	}
}

func systemIndexViewIcon(dv manifest.View, reg *icons.Registry) string {
	var candidates []string
	switch dv.Archetype {
	case manifest.ArchetypeStagePipeline:
		candidates = []string{"cloud_build", "family_integration", "family_compute"}
	case manifest.ArchetypeHubSpoke:
		candidates = []string{"virtual_private_cloud", "family_network", "family_compute"}
	default:
		if dv.AccentMode == manifest.AccentCICD {
			candidates = []string{"cloud_build", "family_compute"}
		} else {
			candidates = []string{"google_kubernetes_engine", "family_compute"}
		}
	}
	for _, k := range candidates {
		if reg.Has(k) {
			return k
		}
	}
	return candidates[len(candidates)-1]
}

var legendCatalog = []PreparedLegendItem{
	{CSSClass: "ingress", Label: "Ingress"},
	{CSSClass: "traffic", Label: "Traffic"},
	{CSSClass: "data", Label: "Data / AI"},
	{CSSClass: "async", Label: "Async"},
	{CSSClass: "retry", Label: "Retry"},
	{CSSClass: "dlq", Label: "DLQ"},
	{CSSClass: "cicd", Label: "CI/CD"},
	{CSSClass: "peering", Label: "Peering"},
	{CSSClass: "hybrid", Label: "Hybrid"},
}

func buildViewLegend(edges []RoutingEdge) []PreparedLegendItem {
	if len(edges) == 0 {
		return nil
	}
	seenTags := make(map[string]bool, len(edges))
	hasInferred := false
	for _, e := range edges {
		if tag := strings.ToLower(strings.TrimSpace(e.SemanticTag)); tag != "" {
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
		return tag
	}
	lowTo := strings.ToLower(e.To + " " + compByID[e.To].Title + " " + e.Verb)
	if e.IsRetryOrDLQ {
		if strings.Contains(lowTo, "dlq") || strings.Contains(lowTo, "dead") {
			return "dlq"
		}
		return "retry"
	}
	if e.FlowKind == manifest.FlowCICD {
		return "cicd"
	}
	if dst, ok := compByID[e.To]; ok {
		if dst.ComponentKind == manifest.KindMessaging {
			return "async"
		}
		if dst.ComponentKind == manifest.KindDatastore {
			return "data"
		}
	}
	if src, ok := compByID[e.From]; ok {
		if src.ComponentKind == manifest.KindExternalCaller || src.ComponentKind == manifest.KindIngress {
			return "ingress"
		}
	}
	return "traffic"
}

func buildStageBanners(archetype manifest.Archetype, placements []manifest.Placement, compByID map[string]manifest.Component) []StageBanner {
	if archetype != manifest.ArchetypeStagePipeline {
		return nil
	}
	colsMap := make(map[int][]manifest.Component)
	var cols []int
	for _, p := range placements {
		if _, seen := colsMap[p.Column]; !seen {
			cols = append(cols, p.Column)
		}
		if comp, ok := compByID[p.ComponentID]; ok {
			colsMap[p.Column] = append(colsMap[p.Column], comp)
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

const stageBannerPipelinesETL = "Pipelines & ETL"

func stageBannerLabel(stageIdx int, comps []manifest.Component) string {
	counts := make(map[string]int)
	for _, c := range comps {
		switch c.IconKey {
		case "dataflow", "datastream", "cloud_composer", "dataproc", "workflows", "data_transfer":
			counts[stageBannerPipelinesETL]++
		case "vertexai", "vertex_agent_engine", "vertex_search", "foundation_model", "vertex_vector_search":
			counts["AI & ML"]++
		case "artifact_registry":
			counts["Artifacts & Registry"]++
		case "cloud_build", "cloud_scheduler":
			counts["Build & CI"]++
		default:
			switch c.ComponentKind {
			case manifest.KindExternalCaller:
				counts["Source"]++
			case manifest.KindIngress:
				counts["Ingress"]++
			case manifest.KindPipeline:
				counts[stageBannerPipelinesETL]++
			case manifest.KindWorkload:
				counts["Workloads"]++
			case manifest.KindMessaging:
				counts["Messaging"]++
			case manifest.KindDatastore:
				counts["Data & Storage"]++
			case manifest.KindCohort:
				counts["Services"]++
			case manifest.KindExternalTarget:
				counts["Deploy Targets"]++
			}
		}
	}
	bestRole := ""
	bestCount := 0
	for _, role := range []string{
		"Source", "Ingress", "Build & CI", stageBannerPipelinesETL,
		"Workloads", "Messaging", "AI & ML", "Artifacts & Registry",
		"Data & Storage", "Services", "Deploy Targets",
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

var transversalCategoryOrder = []struct {
	Key   string
	Title string
}{
	{Key: "IAM_SA", Title: "Identity & IAM"},
	{Key: "KMS", Title: "Encryption (Cloud KMS)"},
	{Key: "SECRET", Title: "Secrets (Secret Manager)"},
	{Key: "FIREWALL_ARMOR", Title: "Edge Security & Firewall"},
	{Key: "NAT_ROUTER", Title: "Cloud Router & NAT"},
	{Key: "VPC_ACCESS", Title: "Serverless VPC Access"},
	{Key: "OBSERVABILITY", Title: "Observability (Logging & Monitoring)"},
}

func buildTransversalGroups(
	items []manifest.TransversalItem,
	placedSet, activeContainers map[string]bool,
	compByID map[string]manifest.Component,
	contByID map[string]manifest.Container,
	isOverview bool,
) ([]PreparedTransversalGroup, int) {
	if len(items) == 0 {
		return nil, 0
	}

	byCat := make(map[string][]PreparedTransversalItem)
	total := 0
	for _, item := range items {
		if !isTransversalItemRelevant(item, placedSet, activeContainers, compByID, contByID, isOverview) {
			continue
		}
		cat := cmp.Or(item.Category, "OTHER")
		byCat[cat] = append(byCat[cat], formatTransversalItem(item))
		total++
	}
	return orderTransversalGroups(byCat), total
}

func isBroadGovernanceScope(kind manifest.ContainerKind) bool {
	return kind == manifest.ContainerProject || kind == manifest.ContainerFolder || kind == manifest.ContainerOrg
}

func isPassiveDatastoreIcon(iconKey string) bool {
	switch iconKey {
	case "bigquery", "cloud_storage", "firestore", "cloud_sql", "alloydb",
		"memorystore", "cloud_spanner", "cloud_bigtable", "filestore",
		"dataproc_metastore", "dataplex", "artifact_registry":
		return true
	default:
		return false
	}
}

func isActiveGovernanceTarget(nid string, compByID map[string]manifest.Component) bool {
	c, ok := compByID[nid]
	if !ok {
		return true
	}
	switch c.ComponentKind {
	case manifest.KindWorkload, manifest.KindPipeline, manifest.KindMessaging, manifest.KindIngress:
		return true
	case manifest.KindCohort:
		return !isPassiveDatastoreIcon(c.IconKey)
	default:
		return false
	}
}

func isTransversalItemRelevant(
	item manifest.TransversalItem,
	placedSet, activeContainers map[string]bool,
	compByID map[string]manifest.Component,
	contByID map[string]manifest.Container,
	isOverview bool,
) bool {
	if isOverview {
		return true
	}
	for _, nid := range item.AttachedNodeIDs {
		if !placedSet[nid] {
			continue
		}
		if item.Category == "IAM_SA" && !isActiveGovernanceTarget(nid, compByID) {
			continue
		}
		return true
	}
	if item.OwnerContainerID != "" && activeContainers[item.OwnerContainerID] {
		if ct, ok := contByID[item.OwnerContainerID]; !ok || !isBroadGovernanceScope(ct.Kind) {
			return true
		}
	}
	return false
}

func formatTransversalItem(item manifest.TransversalItem) PreparedTransversalItem {
	name := cmp.Or(item.DisplayName, item.ID)
	var metaParts []string
	if item.ProjectID != "" {
		metaParts = append(metaParts, item.ProjectID)
	}
	if item.Detail != "" {
		metaParts = append(metaParts, item.Detail)
	}
	if len(item.Roles) > 0 {
		metaParts = append(metaParts, strings.Join(item.Roles, ", "))
	}
	if len(item.AttachedNodeIDs) > 0 {
		metaParts = append(metaParts, fmt.Sprintf("attached: %d", len(item.AttachedNodeIDs)))
	}
	return PreparedTransversalItem{
		DisplayName: name,
		Meta:        strings.Join(metaParts, " · "),
	}
}

func orderTransversalGroups(byCat map[string][]PreparedTransversalItem) []PreparedTransversalGroup {
	var groups []PreparedTransversalGroup
	seenCat := make(map[string]bool)
	for _, spec := range transversalCategoryOrder {
		seenCat[spec.Key] = true
		if list := byCat[spec.Key]; len(list) > 0 {
			groups = append(groups, PreparedTransversalGroup{
				Title: spec.Title,
				Items: list,
			})
		}
	}
	var extraCats []string
	for cat := range byCat {
		if !seenCat[cat] {
			extraCats = append(extraCats, cat)
		}
	}
	slices.Sort(extraCats)
	for _, cat := range extraCats {
		groups = append(groups, PreparedTransversalGroup{
			Title: strings.ReplaceAll(cat, "_", " "),
			Items: byCat[cat],
		})
	}
	return groups
}

func shortAssetTypeName(assetType string) (service, kind string) {
	idx := strings.LastIndex(assetType, "/")
	if idx < 0 {
		return "", assetType
	}
	host := assetType[:idx]
	kind = assetType[idx+1:]
	if dot := strings.Index(host, "."); dot > 0 {
		service = host[:dot]
	} else {
		service = host
	}
	return service, kind
}

func formatSuppressedSummary(counts map[string]int, totalOut *int) string {
	keys := make([]string, 0, len(counts))
	shortFreq := make(map[string]int, len(counts))
	total := 0
	for k, c := range counts {
		keys = append(keys, k)
		_, kind := shortAssetTypeName(k)
		shortFreq[kind]++
		total += c
	}
	slices.Sort(keys)
	*totalOut = total
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		svc, kind := shortAssetTypeName(k)
		label := kind
		if shortFreq[kind] > 1 && svc != "" {
			label = svc + "/" + kind
		}
		parts = append(parts, fmt.Sprintf("%s: %d", label, counts[k]))
	}
	return strings.Join(parts, ", ")
}
