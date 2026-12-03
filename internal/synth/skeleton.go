package synth

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

const (
	assetK8sDeployment     = "apps.k8s.io/Deployment"
	assetCloudBuildTrigger = "cloudbuild.googleapis.com/BuildTrigger"
	assetBigQueryDataset   = "bigquery.googleapis.com/Dataset"
	assetServiceAccount    = "iam.googleapis.com/ServiceAccount"
)

type skeletonNode struct {
	ID               string
	Title            string
	Subtitle         string
	IconKey          string
	ComponentKind    manifest.ComponentKind
	RoleTag          string
	AssetType        string
	ProjectID        string
	ServiceProjectID string
	ContainerID      string
	IsExternal       bool
	Exposure         string // PUBLIC | PRIVATE | INTERNAL | EXTERNAL
	TopoRank         int
	SubRank          int
	CohortCount      int
	Members          []string
	BackedBy         []manifest.BackedResource
	Badges           []manifest.ComponentBadge
	FoldedEdgeIDs    []string
	InlineMeta       []manifest.InlineMeta
}

type skeletonEdge struct {
	ID                 string
	FromNodeID         string
	ToNodeID           string
	Verb               string
	FlowKind           manifest.FlowKind
	SemanticTag        string
	Provenance         manifest.Provenance
	EvidenceEdgeIDs    []string
	InferenceRationale string
	Kinds              []extract.FactEdgeKind
	Details            []string
	IsRetryOrDLQ       bool
}

type skeleton struct {
	Scopes                   []string
	Containers               []manifest.Container
	Nodes                    []skeletonNode
	Edges                    []skeletonEdge
	TransversalItems         []manifest.TransversalItem
	StructuralEdges          []manifest.StructuralEdge
	SuppressedPlumbingCounts map[string]int
}

// buildSkeleton deterministically constructs the containment tree, 1:1 plumbing folds,
// homogeneous cohorts, transversal separation, topological ranks, and barycenter sub-ranks
// from a v3 FactsFile without calling any LLM.
func buildSkeleton(facts *extract.FactsFile, reg *icons.Registry) *skeleton {
	sortedRes, resByURI, sortedEdges := sortFacts(facts)
	transversalCatByURI, structuralByURI := classifySkeletonResources(sortedRes)

	foldTargetURI, foldedEdgesByRep := detectOneToOneFolds(sortedRes, sortedEdges, resByURI)
	resolveRep := makeFoldResolver(foldTargetURI)
	foldedChildrenByRep := groupFoldedChildren(foldTargetURI, resolveRep, resByURI)

	primaryCandidates := collectPrimaryCandidates(sortedRes, transversalCatByURI, structuralByURI, foldTargetURI)
	pureNetwork := false
	if len(primaryCandidates) == 0 {
		primaryCandidates = promotePureNetworkCandidates(sortedRes, transversalCatByURI, structuralByURI)
		pureNetwork = len(primaryCandidates) > 0
	}
	cb := newContainerBuilder(facts, structuralByURI, resByURI)
	candContainerID, candExposure := placePrimaryCandidates(cb, primaryCandidates, reg)

	cohorts, nonCohorts := buildHomogeneousCohorts(primaryCandidates, sortedEdges, candContainerID, resByURI, resolveRep)
	nm := &nodeMaterializer{
		foldedChildrenByRep: foldedChildrenByRep,
		foldedEdgesByRep:    foldedEdgesByRep,
		candContainerID:     candContainerID,
		candExposure:        candExposure,
		cb:                  cb,
		reg:                 reg,
		uriToNodeID:         make(map[string]string),
		emittedNodeIDs:      make(map[string]bool),
	}
	nodes, structuralEdges := nm.materialize(cohorts, nonCohorts)

	nodeIdxByID := indexNodePositions(nodes)
	transversalItems, transversalIdxByURI := buildSkeletonTransversalItems(sortedRes, transversalCatByURI, cb)

	eb := &edgeBuilder{
		transversalItems:    transversalItems,
		transversalIdxByURI: transversalIdxByURI,
		uriToNodeID:         nm.uriToNodeID,
		nodeIdxByID:         nodeIdxByID,
		nodes:               nodes,
		cb:                  cb,
		resByURI:            resByURI,
		pureNetwork:         pureNetwork,
		execSAByNode:        make(map[string]map[string]bool),
	}
	edges, structuralEdges := eb.buildSkeletonEdges(sortedEdges, structuralEdges)
	attachResourceBadges(nodes, resByURI, transversalItems, eb.execSAByNode)
	edges = eb.connectOrphanSkeletonNodes(edges, sortedEdges)

	markIngressBuckets(nodes, edges)
	computeTopoRanks(nodes, edges)
	refineSubRanks(nodes, edges)

	containers := cb.finalizeContainers(nodes, transversalItems)
	slices.SortFunc(transversalItems, func(a, b manifest.TransversalItem) int {
		return cmp.Or(cmp.Compare(a.Category, b.Category), cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.ID, b.ID))
	})

	return &skeleton{
		Scopes:                   slices.Clone(facts.Scopes),
		Containers:               containers,
		Nodes:                    nodes,
		Edges:                    edges,
		TransversalItems:         transversalItems,
		StructuralEdges:          structuralEdges,
		SuppressedPlumbingCounts: maps.Clone(facts.SuppressedPlumbingCounts),
	}
}

func sortFacts(facts *extract.FactsFile) ([]extract.FactResource, map[string]extract.FactResource, []extract.FactEdge) {
	sortedRes := slices.Clone(facts.Resources)
	slices.SortFunc(sortedRes, func(a, b extract.FactResource) int {
		return cmp.Or(
			cmp.Compare(a.URI, b.URI),
			cmp.Compare(a.AssetType, b.AssetType),
			cmp.Compare(a.ProjectID, b.ProjectID),
		)
	})
	resByURI := make(map[string]extract.FactResource, len(sortedRes))
	for _, r := range sortedRes {
		resByURI[r.URI] = r
	}

	sortedEdges := slices.Clone(facts.Edges)
	for i := range sortedEdges {
		if sortedEdges[i].ID == "" {
			sortedEdges[i].ID = extract.EdgeID(sortedEdges[i].Kind, sortedEdges[i].FromURI, sortedEdges[i].ToURI, sortedEdges[i].Detail)
		}
	}
	slices.SortFunc(sortedEdges, func(a, b extract.FactEdge) int {
		return cmp.Or(
			cmp.Compare(a.FromURI, b.FromURI),
			cmp.Compare(a.ToURI, b.ToURI),
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(a.Detail, b.Detail),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return sortedRes, resByURI, sortedEdges
}

func classifySkeletonResources(sortedRes []extract.FactResource) (map[string]string, map[string]extract.FactResource) {
	transversalCatByURI := make(map[string]string)
	structuralByURI := make(map[string]extract.FactResource)
	for _, r := range sortedRes {
		if r.IsExternal {
			continue
		}
		if cat, ok := manifest.TransversalAssetCategory(r.AssetType); ok {
			transversalCatByURI[r.URI] = cat
			continue
		}
		if manifest.IsStructuralContainerAssetType(r.AssetType) {
			structuralByURI[r.URI] = r
		}
	}
	return transversalCatByURI, structuralByURI
}

func collectPrimaryCandidates(
	sortedRes []extract.FactResource,
	transversalCatByURI map[string]string,
	structuralByURI map[string]extract.FactResource,
	foldTargetURI map[string]string,
) []extract.FactResource {
	var candidates []extract.FactResource
	for _, r := range sortedRes {
		if transversalCatByURI[r.URI] != "" || structuralByURI[r.URI].URI != "" || foldTargetURI[r.URI] != "" {
			continue
		}
		candidates = append(candidates, r)
	}
	return candidates
}

func promotePureNetworkCandidates(
	sortedRes []extract.FactResource,
	transversalCatByURI map[string]string,
	structuralByURI map[string]extract.FactResource,
) []extract.FactResource {
	var routers, subnets, networks []extract.FactResource
	for _, r := range sortedRes {
		if r.IsExternal {
			continue
		}
		switch r.AssetType {
		case "compute.googleapis.com/Router":
			routers = append(routers, r)
		case "compute.googleapis.com/Subnetwork":
			subnets = append(subnets, r)
		case assetTypeComputeNetwork:
			networks = append(networks, r)
		}
	}

	var promoted []extract.FactResource
	switch {
	case len(routers) > 0 && len(subnets) > 0:
		promoted = append(promoted, routers...)
		promoted = append(promoted, subnets...)
	case len(subnets) > 0:
		promoted = append(promoted, subnets...)
		promoted = append(promoted, networks...)
	case len(routers) > 0:
		promoted = append(promoted, routers...)
		promoted = append(promoted, networks...)
	default:
		promoted = append(promoted, networks...)
	}

	for _, r := range promoted {
		delete(transversalCatByURI, r.URI)
		delete(structuralByURI, r.URI)
	}
	slices.SortFunc(promoted, func(a, b extract.FactResource) int {
		return cmp.Or(cmp.Compare(a.URI, b.URI), cmp.Compare(a.AssetType, b.AssetType))
	})
	return promoted
}

func placePrimaryCandidates(cb *containerBuilder, candidates []extract.FactResource, reg *icons.Registry) (map[string]string, map[string]string) {
	candContainerID := make(map[string]string, len(candidates))
	candExposure := make(map[string]string, len(candidates))
	for _, r := range candidates {
		cid, exp := cb.placePrimaryResource(r, reg)
		candContainerID[r.URI] = cid
		candExposure[r.URI] = exp
	}
	return candContainerID, candExposure
}

type nodeMaterializer struct {
	foldedChildrenByRep map[string][]extract.FactResource
	foldedEdgesByRep    map[string][]extract.FactEdge
	candContainerID     map[string]string
	candExposure        map[string]string
	cb                  *containerBuilder
	reg                 *icons.Registry
	uriToNodeID         map[string]string
	emittedNodeIDs      map[string]bool
}

func (nm *nodeMaterializer) nextNodeID(prefix, proj, name string) string {
	base := fmt.Sprintf("%s_%s_%s", prefix, sanitizeID(proj), sanitizeID(name))
	if len(base) > 72 {
		base = strings.TrimRight(base[:72], "_")
	}
	return uniqueID(base, nm.emittedNodeIDs)
}

func (nm *nodeMaterializer) materialize(
	cohorts []cohortGroup,
	nonCohorts []extract.FactResource,
) ([]skeletonNode, []manifest.StructuralEdge) {
	var nodes []skeletonNode
	var structuralEdges []manifest.StructuralEdge

	for _, coh := range cohorts {
		node, edges := nm.buildCohortNode(coh)
		nodes = append(nodes, node)
		structuralEdges = append(structuralEdges, edges...)
	}
	for _, r := range nonCohorts {
		node, edges := nm.buildSingleNode(r)
		nodes = append(nodes, node)
		structuralEdges = append(structuralEdges, edges...)
	}
	return nodes, structuralEdges
}

func uniqueID(base string, emitted map[string]bool) string {
	id := base
	for n := 2; emitted[id]; n++ {
		id = fmt.Sprintf("%s_%d", base, n)
	}
	emitted[id] = true
	return id
}

func (nm *nodeMaterializer) buildCohortNode(coh cohortGroup) (skeletonNode, []manifest.StructuralEdge) {
	first := coh.members[0]
	spec := classifyAssetSpec(first, nm.reg)
	nid := nm.nextNodeID("cohort", first.ProjectID, coh.title)

	backed := make([]manifest.BackedResource, 0, len(coh.members))
	memberRes := make([]extract.FactResource, 0, len(coh.members))
	var foldedChildren []extract.FactResource
	var foldedEdgeIDs []string
	var structEdges []manifest.StructuralEdge
	for _, m := range coh.members {
		backed = append(backed, manifest.BackedResource{URI: m.URI, AssetType: m.AssetType, ProjectID: m.ProjectID})
		memberRes = append(memberRes, m)
		nm.uriToNodeID[m.URI] = nid
		for _, child := range nm.foldedChildrenByRep[m.URI] {
			backed = append(backed, manifest.BackedResource{URI: child.URI, AssetType: child.AssetType, ProjectID: child.ProjectID})
			memberRes = append(memberRes, child)
			foldedChildren = append(foldedChildren, child)
			nm.uriToNodeID[child.URI] = nid
		}
		for _, fe := range nm.foldedEdgesByRep[m.URI] {
			foldedEdgeIDs = append(foldedEdgeIDs, fe.ID)
			structEdges = append(structEdges, manifest.StructuralEdge{
				EdgeID:   fe.ID,
				Kind:     string(fe.Kind),
				FromURI:  fe.FromURI,
				ToURI:    fe.ToURI,
				Reason:   manifest.StructuralReasonOneToOnePlumbingFold,
				TargetID: nid,
			})
		}
	}
	memberNames := buildCohortMemberNames(memberRes)

	exposure := nm.candExposure[first.URI]
	svcProj := nm.cb.serviceProjectID(first.ProjectID)
	badges := buildNodeBadges(first, exposure, svcProj, foldedChildren)

	return skeletonNode{
		ID:               nid,
		Title:            coh.title,
		Subtitle:         fmt.Sprintf("%s · %d members", extract.ShortResourceName(first.AssetType), len(coh.members)),
		IconKey:          spec.iconKey,
		ComponentKind:    manifest.KindCohort,
		RoleTag:          spec.roleTag,
		AssetType:        first.AssetType,
		ProjectID:        first.ProjectID,
		ServiceProjectID: svcProj,
		ContainerID:      nm.candContainerID[first.URI],
		Exposure:         exposure,
		TopoRank:         spec.baseLayer,
		CohortCount:      len(coh.members),
		Members:          memberNames,
		BackedBy:         backed,
		Badges:           badges,
		FoldedEdgeIDs:    foldedEdgeIDs,
		InlineMeta: []manifest.InlineMeta{
			{Label: "Members", Value: fmt.Sprintf("%d homogeneous resources", len(coh.members))},
		},
	}, structEdges
}

func (nm *nodeMaterializer) buildSingleNode(r extract.FactResource) (skeletonNode, []manifest.StructuralEdge) {
	foldedChildren := nm.foldedChildrenByRep[r.URI]
	foldedEdges := nm.foldedEdgesByRep[r.URI]
	containerID := nm.candContainerID[r.URI]
	exposure := nm.candExposure[r.URI]

	spec := classifyAssetSpec(r, nm.reg)
	title := r.DisplayName
	if isTriggerlessCloudBuildProject(r) {
		title = "Cloud Build (Ad-hoc)"
	} else if r.AssetType == "firestore.googleapis.com/Database" && strings.TrimSpace(r.DisplayName) == "(default)" {
		title = "Firestore (default)"
	}
	nid := nm.nextNodeID("n", r.ProjectID, title)

	backed := []manifest.BackedResource{{URI: r.URI, AssetType: r.AssetType, ProjectID: r.ProjectID}}
	memberNames := []string{r.DisplayName}
	if isTriggerlessCloudBuildProject(r) {
		memberNames = []string{title}
	}
	nm.uriToNodeID[r.URI] = nid

	svcProj := nm.cb.serviceProjectID(r.ProjectID)
	badges := buildNodeBadges(r, exposure, svcProj, foldedChildren)

	for _, child := range foldedChildren {
		backed = append(backed, manifest.BackedResource{URI: child.URI, AssetType: child.AssetType, ProjectID: child.ProjectID})
		memberNames = append(memberNames, child.DisplayName)
		nm.uriToNodeID[child.URI] = nid
	}

	var foldedEdgeIDs []string
	var structEdges []manifest.StructuralEdge
	for _, fe := range foldedEdges {
		foldedEdgeIDs = append(foldedEdgeIDs, fe.ID)
		structEdges = append(structEdges, manifest.StructuralEdge{
			EdgeID:   fe.ID,
			Kind:     string(fe.Kind),
			FromURI:  fe.FromURI,
			ToURI:    fe.ToURI,
			Reason:   manifest.StructuralReasonOneToOnePlumbingFold,
			TargetID: nid,
		})
	}

	slices.Sort(memberNames)
	memberNames = slices.Compact(memberNames)

	return skeletonNode{
		ID:               nid,
		Title:            title,
		Subtitle:         buildNodeSubtitle(r, foldedChildren),
		IconKey:          spec.iconKey,
		ComponentKind:    spec.componentKind,
		RoleTag:          spec.roleTag,
		AssetType:        r.AssetType,
		ProjectID:        r.ProjectID,
		ServiceProjectID: svcProj,
		ContainerID:      containerID,
		IsExternal:       r.IsExternal,
		Exposure:         exposure,
		TopoRank:         spec.baseLayer,
		Members:          memberNames,
		BackedBy:         backed,
		Badges:           badges,
		FoldedEdgeIDs:    foldedEdgeIDs,
		InlineMeta:       extractInlineMeta(r, foldedChildren),
	}, structEdges
}

func buildNodeBadges(
	r extract.FactResource,
	exposure, svcProj string,
	foldedChildren []extract.FactResource,
) []manifest.ComponentBadge {
	var badges []manifest.ComponentBadge
	if r.IsExternal {
		appendUniqueBadge(&badges, manifest.ComponentBadge{Kind: "exposure", Label: "EXTERNAL"})
	} else if exposure == "PUBLIC" || exposure == "INTERNAL" {
		appendUniqueBadge(&badges, manifest.ComponentBadge{Kind: "exposure", Label: exposure})
	}
	if svcProj != "" {
		appendUniqueBadge(&badges, manifest.ComponentBadge{Kind: "project", Label: svcProj})
	}
	for _, child := range foldedChildren {
		if badge, ok := foldedChildBadge(child); ok {
			appendUniqueBadge(&badges, badge)
		}
	}
	return badges
}

func foldedChildBadge(child extract.FactResource) (manifest.ComponentBadge, bool) {
	switch child.AssetType {
	case "k8s.io/Service":
		return manifest.ComponentBadge{Kind: "svc", Label: "svc: " + child.DisplayName}, true
	case "networking.k8s.io/Ingress":
		return manifest.ComponentBadge{Kind: "ingress", Label: "ing: " + child.DisplayName}, true
	case "compute.googleapis.com/BackendService":
		return manifest.ComponentBadge{Kind: "backend", Label: "be: " + child.DisplayName}, true
	case "pubsub.googleapis.com/Subscription":
		return manifest.ComponentBadge{Kind: "sub", Label: "sub: " + child.DisplayName}, true
	case "compute.googleapis.com/VpnGateway", "compute.googleapis.com/TargetVpnGateway":
		return manifest.ComponentBadge{Kind: "vpn", Label: "gw: " + child.DisplayName}, true
	default:
		return manifest.ComponentBadge{}, false
	}
}

func indexNodePositions(nodes []skeletonNode) map[string]int {
	idxByID := make(map[string]int, len(nodes))
	for i := range nodes {
		idxByID[nodes[i].ID] = i
	}
	return idxByID
}

func buildSkeletonTransversalItems(
	sortedRes []extract.FactResource,
	transversalCatByURI map[string]string,
	cb *containerBuilder,
) ([]manifest.TransversalItem, map[string]int) {
	var items []manifest.TransversalItem
	emittedIDs := make(map[string]bool)
	for _, r := range sortedRes {
		cat := transversalCatByURI[r.URI]
		if cat == "" {
			continue
		}
		base := fmt.Sprintf("tr_%s_%s_%s", sanitizeID(r.ProjectID), sanitizeID(extract.ShortResourceName(r.AssetType)), sanitizeID(r.DisplayName))
		if len(base) > 64 {
			base = strings.TrimRight(base[:64], "_")
		}
		tid := uniqueID(base, emittedIDs)
		items = append(items, manifest.TransversalItem{
			ID:               tid,
			Category:         cat,
			AssetType:        r.AssetType,
			DisplayName:      formatTransversalDisplayName(r),
			Detail:           summarizeTransversal(r),
			ProjectID:        r.ProjectID,
			OwnerContainerID: cb.resolveTransversalOwnerContainer(r),
			BackedBy:         []manifest.BackedResource{{URI: r.URI, AssetType: r.AssetType, ProjectID: r.ProjectID}},
		})
	}
	idxByURI := make(map[string]int, len(items))
	for i := range items {
		idxByURI[items[i].BackedBy[0].URI] = i
	}
	return items, idxByURI
}

func serviceAccountEmail(r extract.FactResource) string {
	if em := attrStr(r.Attributes, "email"); em != "" {
		return em
	}
	if base := extract.ShortResourceName(r.URI); strings.Contains(base, "@") {
		return base
	}
	return ""
}

func transversalSAEmail(ti manifest.TransversalItem, resByURI map[string]extract.FactResource) string {
	if len(ti.BackedBy) == 0 {
		return ""
	}
	return serviceAccountEmail(resByURI[ti.BackedBy[0].URI])
}

func formatTransversalDisplayName(r extract.FactResource) string {
	raw := strings.TrimSpace(r.DisplayName)
	if r.AssetType != "iam.googleapis.com/ServiceAccount" {
		return raw
	}
	email := serviceAccountEmail(r)
	short := shortSA(email)
	if short == "" {
		return raw
	}
	if raw == "" {
		return short
	}
	if strings.EqualFold(short, raw) ||
		strings.EqualFold(email, raw) ||
		strings.EqualFold(short, shortSA(raw)) ||
		strings.HasPrefix(strings.ToLower(raw), strings.ToLower(short)+" (") {
		return raw
	}
	return fmt.Sprintf("%s (%s)", short, raw)
}

type saTransversalLookup struct {
	byURI            map[string]int
	byEmail          map[string]int
	byProjShort      map[string]int
	byShort          map[string]int
	shortAmbig       map[string]bool
	byDisplayName    map[string]int
	displayNameAmbig map[string]bool
}

func buildSATransversalLookup(items []manifest.TransversalItem, resByURI map[string]extract.FactResource) saTransversalLookup {
	idx := saTransversalLookup{
		byURI:            make(map[string]int),
		byEmail:          make(map[string]int),
		byProjShort:      make(map[string]int),
		byShort:          make(map[string]int),
		shortAmbig:       make(map[string]bool),
		byDisplayName:    make(map[string]int),
		displayNameAmbig: make(map[string]bool),
	}
	for i, ti := range items {
		if ti.AssetType != assetServiceAccount || len(ti.BackedBy) == 0 {
			continue
		}
		idx.addItem(i, ti, resByURI[ti.BackedBy[0].URI])
	}
	return idx
}

func (l *saTransversalLookup) addItem(i int, ti manifest.TransversalItem, r extract.FactResource) {
	uri := ti.BackedBy[0].URI
	l.byURI[strings.ToLower(uri)] = i
	email := serviceAccountEmail(r)
	if email != "" {
		l.byEmail[strings.ToLower(email)] = i
	}
	if short := strings.ToLower(shortSA(cmp.Or(email, uri))); short != "" {
		if ti.ProjectID != "" {
			l.byProjShort[strings.ToLower(ti.ProjectID)+"|"+short] = i
		}
		recordUniqueIndex(short, i, l.byShort, l.shortAmbig)
	}
	if dn := strings.ToLower(strings.TrimSpace(r.DisplayName)); dn != "" {
		recordUniqueIndex(dn, i, l.byDisplayName, l.displayNameAmbig)
	}
}

func recordUniqueIndex(key string, idx int, table map[string]int, ambig map[string]bool) {
	if prev, exists := table[key]; exists && prev != idx {
		ambig[key] = true
		return
	}
	table[key] = idx
}

func (l saTransversalLookup) match(rawSA, projectID string) (int, bool) {
	low := strings.ToLower(strings.TrimSpace(rawSA))
	if low == "" {
		return -1, false
	}
	if i, ok := l.matchURIOrEmail(low); ok {
		return i, true
	}
	if !strings.Contains(rawSA, "@") {
		if i, ok := l.matchShortName(rawSA, projectID); ok {
			return i, true
		}
	}
	if !l.displayNameAmbig[low] {
		if i, ok := l.byDisplayName[low]; ok {
			return i, true
		}
	}
	return -1, false
}

func (l saTransversalLookup) matchURIOrEmail(low string) (int, bool) {
	if i, ok := l.byURI[low]; ok {
		return i, true
	}
	if i, ok := l.byURI["//iam.googleapis.com/"+strings.TrimPrefix(low, "/")]; ok {
		return i, true
	}
	base := low
	if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
		base = base[slash+1:]
	}
	i, ok := l.byEmail[base]
	return i, ok
}

func (l saTransversalLookup) matchShortName(rawSA, projectID string) (int, bool) {
	short := strings.ToLower(shortSA(rawSA))
	if short == "" {
		return -1, false
	}
	if projectID != "" {
		if i, ok := l.byProjShort[strings.ToLower(projectID)+"|"+short]; ok {
			return i, true
		}
	}
	if !l.shortAmbig[short] {
		if i, ok := l.byShort[short]; ok {
			return i, true
		}
	}
	return -1, false
}

func attachResourceBadges(
	nodes []skeletonNode,
	resByURI map[string]extract.FactResource,
	transversalItems []manifest.TransversalItem,
	execSAByNode map[string]map[string]bool,
) {
	saLookup := buildSATransversalLookup(transversalItems, resByURI)
	for i := range nodes {
		n := &nodes[i]
		if n.IsExternal || isExternalComponentKind(n.ComponentKind) {
			continue
		}
		attachNodeResourceBadges(n, resByURI, saLookup, transversalItems, execSAByNode)
	}
}

func attachNodeResourceBadges(
	n *skeletonNode,
	resByURI map[string]extract.FactResource,
	saLookup saTransversalLookup,
	transversalItems []manifest.TransversalItem,
	execSAByNode map[string]map[string]bool,
) {
	for _, br := range n.BackedBy {
		r, ok := resByURI[br.URI]
		if !ok {
			continue
		}
		attachServiceAccountBadge(n, r, saLookup, transversalItems, execSAByNode)
		if kms := attrStr(r.Attributes, "kms_key_uri"); kms != "" {
			addUniqueBadge(n, manifest.ComponentBadge{Kind: "kms", Label: "KMS: " + extract.ShortResourceName(kms)})
		}
	}
}

func attachServiceAccountBadge(
	n *skeletonNode,
	r extract.FactResource,
	saLookup saTransversalLookup,
	transversalItems []manifest.TransversalItem,
	execSAByNode map[string]map[string]bool,
) {
	rawSA := attrStr(r.Attributes, "service_account")
	if rawSA == "" {
		return
	}
	if sa := shortSA(rawSA); sa != "" {
		addUniqueBadge(n, manifest.ComponentBadge{Kind: "sa", Label: "SA: " + sa})
	}
	tiIdx, found := saLookup.match(rawSA, r.ProjectID)
	if !found {
		return
	}
	ti := &transversalItems[tiIdx]
	ti.AttachedNodeIDs = extract.AppendUnique(ti.AttachedNodeIDs, n.ID)
	if execSAByNode[n.ID] == nil {
		execSAByNode[n.ID] = make(map[string]bool)
	}
	execSAByNode[n.ID][ti.ID] = true
}

func markIngressBuckets(nodes []skeletonNode, edges []skeletonEdge) {
	outEdges := make(map[string][]skeletonEdge)
	for _, e := range edges {
		if !e.IsRetryOrDLQ {
			outEdges[e.FromNodeID] = append(outEdges[e.FromNodeID], e)
		}
	}
	nodeIdxByID := indexNodePositions(nodes)
	for i := range nodes {
		n := &nodes[i]
		if !isIngressBucketCandidate(*n) {
			continue
		}
		if hasEventarcTriggerTarget(outEdges[n.ID], nodes, nodeIdxByID) {
			n.TopoRank = 1
		}
	}
}

func isIngressBucketCandidate(n skeletonNode) bool {
	if n.AssetType != "storage.googleapis.com/Bucket" {
		return false
	}
	low := strings.ToLower(n.Title)
	return !isDLQName(n.Title) && !strings.Contains(low, "archive") && !strings.Contains(low, "backup")
}

func hasEventarcTriggerTarget(outEdges []skeletonEdge, nodes []skeletonNode, nodeIdxByID map[string]int) bool {
	for _, e := range outEdges {
		toIdx, ok := nodeIdxByID[e.ToNodeID]
		if !ok {
			continue
		}
		if nodes[toIdx].AssetType == "eventarc.googleapis.com/Trigger" || slices.Contains(e.Details, "eventarc.bucket") {
			return true
		}
	}
	return false
}

func buildNodeSubtitle(r extract.FactResource, folded []extract.FactResource) string {
	if isTriggerlessCloudBuildProject(r) {
		return fmt.Sprintf("Ad-hoc builds · %s", r.ProjectID)
	}
	parts := []string{extract.ShortResourceName(r.AssetType)}
	if r.Location != "" && r.Location != "global" {
		parts = append(parts, r.Location)
	}
	if len(folded) > 0 {
		parts = append(parts, fmt.Sprintf("+%d folded", len(folded)))
	}
	return strings.Join(parts, " · ")
}

func extractInlineMeta(r extract.FactResource, folded []extract.FactResource) []manifest.InlineMeta {
	var meta []manifest.InlineMeta
	add := func(k, v string) {
		v = strings.TrimSpace(v)
		if v != "" && len(meta) < 4 {
			meta = append(meta, manifest.InlineMeta{Label: k, Value: v})
		}
	}
	if isTriggerlessCloudBuildProject(r) {
		if runs := attrStr(r.Attributes, "triggerless_builds"); runs != "true" {
			add("Builds", runs)
		}
		return meta
	}
	switch r.AssetType {
	case "compute.googleapis.com/GlobalForwardingRule", "compute.googleapis.com/ForwardingRule":
		add("VIP", forwardingRuleVIP(r.Attributes))
		add("Scheme", attrStr(r.Attributes, "load_balancing_scheme"))
	case "compute.googleapis.com/Subnetwork":
		add("CIDR", attrStr(r.Attributes, "cidr"))
	case assetTypeComputeNetwork:
		add("Routing Mode", attrStr(r.Attributes, "routing_mode"))
	case "compute.googleapis.com/Router":
		add("NATs", attrStr(r.Attributes, "nat_count"))
	case assetK8sDeployment:
		add("Namespace", attrStr(r.Attributes, "namespace"))
	case "run.googleapis.com/Service":
		add("Ingress", strings.TrimPrefix(attrStr(r.Attributes, "ingress"), "INGRESS_TRAFFIC_"))
	case "cloudfunctions.googleapis.com/CloudFunction":
		add("Runtime", attrStr(r.Attributes, "runtime"))
	case "sqladmin.googleapis.com/Instance", "alloydb.googleapis.com/Cluster":
		add("Engine", attrStr(r.Attributes, "database_version"))
		add("Private IP", attrStr(r.Attributes, "private_ip"))
	case "redis.googleapis.com/Instance", "redis.googleapis.com/Cluster":
		add("Redis", attrStr(r.Attributes, "redis_version"))
	case "bigquery.googleapis.com/Dataset":
		add("Location", attrStr(r.Attributes, "location"))
	case "storage.googleapis.com/Bucket":
		add("Class", attrStr(r.Attributes, "storage_class"))
	case "artifactregistry.googleapis.com/Repository":
		add("Format", attrStr(r.Attributes, "format"))
	case "pubsub.googleapis.com/Topic":
		if len(folded) > 0 {
			add("Subscriptions", fmt.Sprintf("%d", len(folded)))
		}
	}
	return meta
}

func forwardingRuleVIP(attrs map[string]any) string {
	ip := attrStr(attrs, "ip_address")
	if ip == "" {
		return ""
	}
	if port := attrStr(attrs, "port_range"); port != "" {
		return ip + ":" + port
	}
	return ip
}

func summarizeTransversal(r extract.FactResource) string {
	var parts []string
	if r.Location != "" {
		parts = append(parts, r.Location)
	}
	for _, k := range []string{"purpose", "cidr", "replication", "direction"} {
		if v := attrStr(r.Attributes, k); v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return extract.ShortResourceName(r.AssetType)
	}
	return strings.Join(parts, " | ")
}

func attrStr(attrs map[string]any, key string) string {
	if attrs == nil {
		return ""
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func regionOrGlobal(loc string) string {
	return cmp.Or(extract.RegionFromLocation(loc), "global")
}

func shortSA(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.LastIndexByte(raw, '/'); idx >= 0 {
		raw = raw[idx+1:]
	}
	if idx := strings.IndexByte(raw, '@'); idx > 0 {
		return raw[:idx]
	}
	return raw
}

func sanitizeID(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevUnderscore := true
	for _, ch := range strings.ToLower(s) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteRune(ch)
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	res := strings.TrimSuffix(b.String(), "_")
	if res == "" {
		return "item"
	}
	return res
}

func addUniqueBadge(n *skeletonNode, b manifest.ComponentBadge) {
	appendUniqueBadge(&n.Badges, b)
}

func appendUniqueBadge(dst *[]manifest.ComponentBadge, b manifest.ComponentBadge) {
	for _, ex := range *dst {
		if strings.EqualFold(ex.Kind, b.Kind) && strings.EqualFold(ex.Label, b.Label) {
			return
		}
	}
	*dst = append(*dst, b)
}
