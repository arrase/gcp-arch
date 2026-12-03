package render

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/manifest"
)

// ContainerLayoutMode controls how a PreparedContainerNode arranges its direct lanes or child boxes.
type ContainerLayoutMode string

// Supported container body layout modes.
const (
	LayoutHorizontal     ContainerLayoutMode = ""
	LayoutStackVertical  ContainerLayoutMode = "stack_vertical"
	LayoutSplitTwoColumn ContainerLayoutMode = "split_two_column"
	LayoutSplitTopBottom ContainerLayoutMode = "split_top_bottom"
	LayoutSplitSideStack ContainerLayoutMode = "split_side_stack"
)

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
	LayoutMode        ContainerLayoutMode
	WrapLaneCols      int
	DirectLanes       []PreparedLane
	OrphanCards       []PreparedCard
	OrphanCols        int
	Children          []PreparedContainerNode
	PrimaryChildren   []PreparedContainerNode
	SecondaryChildren []PreparedContainerNode
}

// BodyClass returns the optional CSS modifier class for .arch-box-body.
func (n PreparedContainerNode) BodyClass() string {
	switch n.LayoutMode {
	case LayoutStackVertical, LayoutSplitTopBottom:
		return "stack-vertical"
	default:
		if n.WrapLaneCols > 0 {
			return "wrap-lanes"
		}
		return ""
	}
}

// SecondaryWrapperClass returns the wrapper class for SecondaryChildren, or "" when unsplit.
func (n PreparedContainerNode) SecondaryWrapperClass() string {
	switch n.LayoutMode {
	case LayoutSplitTwoColumn:
		return "vpc-regions-stack"
	case LayoutSplitTopBottom:
		return "projects-row"
	case LayoutSplitSideStack:
		return "projects-stack"
	default:
		return ""
	}
}

// PreparedLane represents a vertical column of cards sharing a topological band inside a container.
type PreparedLane struct {
	Cards []PreparedCard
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
			manifest.WalkContainerAncestors(id, viewParent, func(cid string) bool {
				activeContainers[cid] = true
				return true
			})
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
// view.container_ids ("" for top-level frames), severing any cycles deterministically.
func buildViewParents(containerIDs []string, rawParent map[string]string) map[string]string {
	inView := make(map[string]bool, len(containerIDs))
	for _, cid := range containerIDs {
		inView[cid] = true
	}
	viewParent := make(map[string]string, len(containerIDs))
	for _, cid := range containerIDs {
		nearest := ""
		manifest.WalkContainerAncestors(rawParent[cid], rawParent, func(anc string) bool {
			if anc == cid {
				return false
			}
			if inView[anc] {
				nearest = anc
				return false
			}
			return true
		})
		viewParent[cid] = nearest
	}
	breakParentCycles(containerIDs, viewParent)
	return viewParent
}

const (
	cycleVisiting uint8 = 1
	cycleDone     uint8 = 2
)

func breakParentCycles(containerIDs []string, viewParent map[string]string) {
	state := make(map[string]uint8, len(containerIDs))
	for _, cid := range containerIDs {
		if state[cid] == cycleDone {
			continue
		}
		breakCycleFrom(cid, viewParent, state)
	}
}

func breakCycleFrom(start string, viewParent map[string]string, state map[string]uint8) {
	var chain []string
	for cur := start; cur != ""; cur = viewParent[cur] {
		if state[cur] == cycleDone {
			break
		}
		if state[cur] == cycleVisiting {
			if len(chain) > 0 {
				viewParent[chain[len(chain)-1]] = ""
			}
			break
		}
		state[cur] = cycleVisiting
		chain = append(chain, cur)
	}
	for _, id := range chain {
		state[id] = cycleDone
	}
}

func structuralDepth(cid string, viewParent map[string]string) int {
	depth := 1
	manifest.WalkContainerAncestors(viewParent[cid], viewParent, func(anc string) bool {
		if anc == cid {
			return false
		}
		depth++
		return true
	})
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

	builder := containerTreeBuilder{
		childRaw:        childRaw,
		viewParent:      viewParent,
		directCards:     directCards,
		connectedIDs:    connectedIDs,
		maxCardsPerLane: maxCardsPerLane,
		vpcCache:        vpcCache,
		visiting:        make(map[string]bool, len(active)),
	}
	roots := make([]PreparedContainerNode, 0, len(rootsRaw))
	for _, r := range rootsRaw {
		roots = append(roots, builder.buildNode(r))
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

type containerTreeBuilder struct {
	childRaw        map[string][]manifest.Container
	viewParent      map[string]string
	directCards     map[string][]PreparedCard
	connectedIDs    map[string]bool
	maxCardsPerLane int
	vpcCache        map[string]bool
	visiting        map[string]bool
}

func (b *containerTreeBuilder) buildNode(ct manifest.Container) PreparedContainerNode {
	b.visiting[ct.ID] = true
	rawKids := b.childRaw[ct.ID]
	kids := make([]PreparedContainerNode, 0, len(rawKids))
	for _, ch := range rawKids {
		if b.visiting[ch.ID] {
			continue
		}
		kids = append(kids, b.buildNode(ch))
	}
	delete(b.visiting, ct.ID)

	expLower := strings.ToLower(strings.TrimSpace(ct.Exposure))
	pill := strings.ReplaceAll(string(ct.Kind), "_", " ")
	if ct.Kind == manifest.ContainerExposureZone && expLower != "" {
		pill = strings.ToUpper(strings.ReplaceAll(expLower, "_", " "))
	}

	var lanes []PreparedLane
	var orphans []PreparedCard
	if len(kids) == 0 {
		lanes, orphans = groupLeafContainerLanes(b.directCards[ct.ID], b.maxCardsPerLane, b.connectedIDs, ct.Kind != manifest.ContainerExternalZone)
	} else {
		lanes = groupCardsIntoLanes(b.directCards[ct.ID], b.maxCardsPerLane)
	}

	node := PreparedContainerNode{
		ID:            ct.ID,
		Title:         ct.Title,
		Subtitle:      ct.Subtitle,
		Kind:          ct.Kind,
		KindPill:      pill,
		ExposureLower: expLower,
		Depth:         structuralDepth(ct.ID, b.viewParent),
		BackedAnchor:  len(ct.BackedBy) > 0,
		Badges:        slices.Clone(ct.Badges),
		DirectLanes:   lanes,
		OrphanCards:   orphans,
		OrphanCols:    orphanGridColumnCount(len(orphans)),
		Children:      kids,
	}
	configureContainerLayoutMode(&node, ct, kids, b.childRaw, b.vpcCache)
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
		return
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
			node.LayoutMode = LayoutStackVertical
		}
	}
}

func configureVPCContainerLayout(node *PreparedContainerNode, kids []PreparedContainerNode) {
	if !hasPublicChildNode(kids) {
		node.LayoutMode = LayoutStackVertical
		return
	}
	node.LayoutMode = LayoutSplitTwoColumn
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
		node.LayoutMode = LayoutSplitTwoColumn
		node.PrimaryChildren = computeKids
		node.SecondaryChildren = zoneKids
	}
}

func isVPCZoneContainerKind(kind manifest.ContainerKind) bool {
	return kind == manifest.ContainerExposureZone || kind == manifest.ContainerPSAZone || kind == manifest.ContainerHybridZone
}

func tryConfigureTopBottomSplit(node *PreparedContainerNode, vpcBearing, nonVPC []PreparedContainerNode) bool {
	if len(vpcBearing) == 1 && len(nonVPC) >= 2 {
		node.LayoutMode = LayoutSplitTopBottom
		node.PrimaryChildren = vpcBearing
		node.SecondaryChildren = nonVPC
		return true
	}
	return false
}

func configureFolderContainerLayout(
	node *PreparedContainerNode,
	id string,
	kids []PreparedContainerNode,
	childRaw map[string][]manifest.Container,
	vpcCache map[string]bool,
) {
	if !hasVPCDescendant(id, childRaw, vpcCache) {
		node.LayoutMode = LayoutStackVertical
		return
	}
	vpcBearing, nonVPC := splitFolderProjectChildren(kids, childRaw, vpcCache)
	if tryConfigureTopBottomSplit(node, vpcBearing, nonVPC) {
		return
	}
	if len(vpcBearing) >= 1 && len(nonVPC) >= 2 {
		node.LayoutMode = LayoutSplitSideStack
		node.PrimaryChildren = vpcBearing
		node.SecondaryChildren = nonVPC
		return
	}
	if len(vpcBearing) >= 2 {
		node.LayoutMode = LayoutStackVertical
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
	tryConfigureTopBottomSplit(node, vpcBearing, nonVPC)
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

// folderVPCRank assigns a scalar rank so container sorting is a strict total preorder even across
// mixed FOLDER and PROJECT siblings: VPC-bearing folders first (0), non-folder containers (1),
// and non-VPC folders last (2).
func folderVPCRank(ct manifest.Container, children map[string][]manifest.Container, vpcCache map[string]bool) int {
	if ct.Kind != manifest.ContainerFolder {
		return 1
	}
	if hasVPCDescendant(ct.ID, children, vpcCache) {
		return 0
	}
	return 2
}

func sortContainersForLayout(list []manifest.Container, children map[string][]manifest.Container, vpcCache map[string]bool) {
	slices.SortStableFunc(list, func(a, b manifest.Container) int {
		return cmp.Or(
			cmp.Compare(externalZoneSide(a), externalZoneSide(b)),
			cmp.Compare(folderVPCRank(a, children, vpcCache), folderVPCRank(b, children, vpcCache)),
			cmp.Compare(a.OrderHint, b.OrderHint),
			cmp.Compare(a.Title, b.Title),
			cmp.Compare(a.ID, b.ID),
		)
	})
}

func hasVPCDescendant(id string, children map[string][]manifest.Container, cache map[string]bool) bool {
	return hasVPCDescendantVisit(id, children, cache, make(map[string]bool))
}

func hasVPCDescendantVisit(id string, children map[string][]manifest.Container, cache, visiting map[string]bool) bool {
	if v, ok := cache[id]; ok {
		return v
	}
	if visiting[id] {
		return false
	}
	visiting[id] = true
	defer delete(visiting, id)
	for _, ch := range children[id] {
		if ch.Kind == manifest.ContainerVPC || ch.Kind == manifest.ContainerSharedHub || hasVPCDescendantVisit(ch.ID, children, cache, visiting) {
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
