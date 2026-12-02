package synth

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

const (
	assetK8sDeployment     = "apps.k8s.io/Deployment"
	assetCloudBuildTrigger = "cloudbuild.googleapis.com/BuildTrigger"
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

	cohorts, nonCohorts := buildHomogeneousCohorts(primaryCandidates, sortedEdges, candContainerID, resByURI)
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
		resolveRep:          resolveRep,
		pureNetwork:         pureNetwork,
		execSAByNode:        make(map[string]map[string]bool),
	}
	edges, structuralEdges := eb.buildSkeletonEdges(sortedEdges, structuralEdges)
	attachResourceBadges(nodes, resByURI, transversalItems)
	edges = eb.connectOrphanSkeletonNodes(edges, sortedEdges)

	markIngressBuckets(nodes, edges)
	computeTopoRanks(nodes, edges)
	refineSubRanks(nodes, edges)

	containers := cb.finalizeContainers(nodes)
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
		if cat, ok := classifyTransversalAsset(r.AssetType); ok {
			transversalCatByURI[r.URI] = cat
			continue
		}
		if isStructuralContainerAsset(r) {
			structuralByURI[r.URI] = r
		}
	}
	return transversalCatByURI, structuralByURI
}

func makeFoldResolver(foldTargetURI map[string]string) func(string) string {
	return func(uri string) string {
		for range 4 {
			next, ok := foldTargetURI[uri]
			if !ok || next == uri {
				break
			}
			uri = next
		}
		return uri
	}
}

func groupFoldedChildren(
	foldTargetURI map[string]string,
	resolveRep func(string) string,
	resByURI map[string]extract.FactResource,
) map[string][]extract.FactResource {
	grouped := make(map[string][]extract.FactResource)
	for foldedURI := range foldTargetURI {
		rep := resolveRep(foldedURI)
		grouped[rep] = append(grouped[rep], resByURI[foldedURI])
	}
	for rep := range grouped {
		slices.SortFunc(grouped[rep], func(a, b extract.FactResource) int {
			return cmp.Compare(a.URI, b.URI)
		})
	}
	return grouped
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
		case assetComputeNetwork:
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
	var foldedEdgeIDs []string
	var structEdges []manifest.StructuralEdge
	for _, m := range coh.members {
		backed = append(backed, manifest.BackedResource{URI: m.URI, AssetType: m.AssetType, ProjectID: m.ProjectID})
		memberRes = append(memberRes, m)
		nm.uriToNodeID[m.URI] = nid
		for _, child := range nm.foldedChildrenByRep[m.URI] {
			backed = append(backed, manifest.BackedResource{URI: child.URI, AssetType: child.AssetType, ProjectID: child.ProjectID})
			memberRes = append(memberRes, child)
			nm.uriToNodeID[child.URI] = nid
		}
		for _, fe := range nm.foldedEdgesByRep[m.URI] {
			foldedEdgeIDs = append(foldedEdgeIDs, fe.ID)
			structEdges = append(structEdges, manifest.StructuralEdge{
				EdgeID:   fe.ID,
				Kind:     string(fe.Kind),
				FromURI:  fe.FromURI,
				ToURI:    fe.ToURI,
				Reason:   "1to1_plumbing_fold",
				TargetID: nid,
			})
		}
	}
	memberNames := buildCohortMemberNames(memberRes)

	var badges []manifest.ComponentBadge
	svcProj := nm.cb.serviceProjectID(first.ProjectID)
	if svcProj != "" {
		badges = append(badges, manifest.ComponentBadge{Kind: "project", Label: svcProj})
	}

	return skeletonNode{
		ID:               nid,
		Title:            coh.title,
		Subtitle:         fmt.Sprintf("%s · %d members", shortAssetType(first.AssetType), len(coh.members)),
		IconKey:          spec.iconKey,
		ComponentKind:    manifest.KindCohort,
		RoleTag:          spec.roleTag,
		AssetType:        first.AssetType,
		ProjectID:        first.ProjectID,
		ServiceProjectID: svcProj,
		ContainerID:      nm.candContainerID[first.URI],
		Exposure:         nm.candExposure[first.URI],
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
			Reason:   "1to1_plumbing_fold",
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
		base := fmt.Sprintf("tr_%s_%s_%s", sanitizeID(r.ProjectID), sanitizeID(shortAssetType(r.AssetType)), sanitizeID(r.DisplayName))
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
	if base := path.Base(r.URI); strings.Contains(base, "@") {
		return base
	}
	return ""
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
	byURI         map[string]int
	byEmail       map[string]int
	byProjShort   map[string]int
	byShort       map[string]int
	shortAmbig    map[string]bool
	byDisplayName map[string]int
}

func buildSATransversalLookup(items []manifest.TransversalItem, resByURI map[string]extract.FactResource) saTransversalLookup {
	idx := saTransversalLookup{
		byURI:         make(map[string]int),
		byEmail:       make(map[string]int),
		byProjShort:   make(map[string]int),
		byShort:       make(map[string]int),
		shortAmbig:    make(map[string]bool),
		byDisplayName: make(map[string]int),
	}
	for i, ti := range items {
		if ti.AssetType != "iam.googleapis.com/ServiceAccount" || len(ti.BackedBy) == 0 {
			continue
		}
		uri := ti.BackedBy[0].URI
		idx.byURI[strings.ToLower(uri)] = i
		r := resByURI[uri]
		email := serviceAccountEmail(r)
		if email != "" {
			idx.byEmail[strings.ToLower(email)] = i
		}
		if short := strings.ToLower(shortSA(cmp.Or(email, uri))); short != "" {
			if ti.ProjectID != "" {
				idx.byProjShort[strings.ToLower(ti.ProjectID)+"|"+short] = i
			}
			if prev, exists := idx.byShort[short]; exists && prev != i {
				idx.shortAmbig[short] = true
			} else {
				idx.byShort[short] = i
			}
		}
		if dn := strings.ToLower(strings.TrimSpace(r.DisplayName)); dn != "" {
			idx.byDisplayName[dn] = i
		}
	}
	return idx
}

func (l saTransversalLookup) match(rawSA, projectID string) (int, bool) {
	low := strings.ToLower(strings.TrimSpace(rawSA))
	if low == "" {
		return -1, false
	}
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
	if i, ok := l.byEmail[base]; ok {
		return i, true
	}
	short := strings.ToLower(shortSA(rawSA))
	if short != "" && projectID != "" {
		if i, ok := l.byProjShort[strings.ToLower(projectID)+"|"+short]; ok {
			return i, true
		}
	}
	if short != "" && !l.shortAmbig[short] {
		if i, ok := l.byShort[short]; ok {
			return i, true
		}
	}
	if i, ok := l.byDisplayName[low]; ok {
		return i, true
	}
	return -1, false
}

func attachResourceBadges(nodes []skeletonNode, resByURI map[string]extract.FactResource, transversalItems []manifest.TransversalItem) {
	saLookup := buildSATransversalLookup(transversalItems, resByURI)
	for i := range nodes {
		n := &nodes[i]
		for _, br := range n.BackedBy {
			r, ok := resByURI[br.URI]
			if !ok {
				continue
			}
			if rawSA := attrStr(r.Attributes, "service_account"); rawSA != "" {
				if sa := shortSA(rawSA); sa != "" {
					addUniqueBadge(n, manifest.ComponentBadge{Kind: "sa", Label: "SA: " + sa})
				}
				if tiIdx, found := saLookup.match(rawSA, r.ProjectID); found {
					appendUniqueStr(&transversalItems[tiIdx].AttachedNodeIDs, n.ID)
				}
			}
			if kms := attrStr(r.Attributes, "kms_key_uri"); kms != "" {
				addUniqueBadge(n, manifest.ComponentBadge{Kind: "kms", Label: "KMS: " + path.Base(kms)})
			}
		}
	}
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
	return !strings.Contains(low, "dlq") && !strings.Contains(low, "archive") && !strings.Contains(low, "backup")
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

func detectOneToOneFolds(
	sortedRes []extract.FactResource,
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
) (map[string]string, map[string][]extract.FactEdge) {
	foldTarget := make(map[string]string)
	foldedEdges := make(map[string][]extract.FactEdge)

	foldK8sServicesToDeployments(sortedEdges, resByURI, foldTarget, foldedEdges)
	foldK8sIngressToWorkloads(sortedEdges, resByURI, foldTarget, foldedEdges)
	foldBackendServicesToForwardingRules(sortedEdges, resByURI, foldTarget, foldedEdges)
	foldVpnGatewaysToTunnels(sortedRes, resByURI, foldTarget)
	foldPubSubSubscriptionsToTopics(sortedEdges, resByURI, foldTarget, foldedEdges)

	return foldTarget, foldedEdges
}

func foldK8sServicesToDeployments(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	svcToDeps := make(map[string][]extract.FactEdge)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeK8sServiceSelector {
			continue
		}
		fr, okF := resByURI[e.FromURI]
		to, okT := resByURI[e.ToURI]
		if okF && okT && fr.AssetType == "k8s.io/Service" && to.AssetType == assetK8sDeployment {
			svcToDeps[fr.URI] = append(svcToDeps[fr.URI], e)
		}
	}
	for svcURI, es := range svcToDeps {
		if len(es) == 1 {
			depURI := es[0].ToURI
			foldTarget[svcURI] = depURI
			foldedEdges[depURI] = append(foldedEdges[depURI], es[0])
		}
	}
}

func foldK8sIngressToWorkloads(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	ingToBackends := make(map[string][]extract.FactEdge)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeK8sIngressBackend {
			continue
		}
		if fr, ok := resByURI[e.FromURI]; ok && fr.AssetType == "networking.k8s.io/Ingress" {
			ingToBackends[fr.URI] = append(ingToBackends[fr.URI], e)
		}
	}
	for ingURI, es := range ingToBackends {
		if len(es) != 1 {
			continue
		}
		targetURI := es[0].ToURI
		if depURI, ok := foldTarget[targetURI]; ok {
			foldTarget[ingURI] = depURI
			foldedEdges[depURI] = append(foldedEdges[depURI], es[0])
		} else if toR, ok := resByURI[targetURI]; ok && toR.AssetType == assetK8sDeployment {
			foldTarget[ingURI] = targetURI
			foldedEdges[targetURI] = append(foldedEdges[targetURI], es[0])
		}
	}
}

func foldBackendServicesToForwardingRules(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	frOutBS := make(map[string][]extract.FactEdge)
	bsInFR := make(map[string][]extract.FactEdge)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeConfigRef {
			continue
		}
		fr := resByURI[e.FromURI]
		to := resByURI[e.ToURI]
		isFR := fr.AssetType == "compute.googleapis.com/GlobalForwardingRule" || fr.AssetType == "compute.googleapis.com/ForwardingRule"
		if isFR && to.AssetType == "compute.googleapis.com/BackendService" {
			frOutBS[fr.URI] = append(frOutBS[fr.URI], e)
			bsInFR[to.URI] = append(bsInFR[to.URI], e)
		}
	}
	for bsURI, inEs := range bsInFR {
		if len(inEs) == 1 && len(frOutBS[inEs[0].FromURI]) == 1 {
			frURI := inEs[0].FromURI
			foldTarget[bsURI] = frURI
			foldedEdges[frURI] = append(foldedEdges[frURI], inEs[0])
		}
	}
}

func foldVpnGatewaysToTunnels(
	sortedRes []extract.FactResource,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
) {
	tunnelsByGW := make(map[string][]extract.FactResource)
	for _, r := range sortedRes {
		if r.AssetType != "compute.googleapis.com/VpnTunnel" || r.ParentURI == "" {
			continue
		}
		if pr, ok := resByURI[r.ParentURI]; ok && (pr.AssetType == "compute.googleapis.com/VpnGateway" || pr.AssetType == "compute.googleapis.com/TargetVpnGateway") {
			tunnelsByGW[pr.URI] = append(tunnelsByGW[pr.URI], r)
		}
	}
	for gwURI, tunnels := range tunnelsByGW {
		if len(tunnels) == 1 {
			foldTarget[gwURI] = tunnels[0].URI
		}
	}
}

func foldPubSubSubscriptionsToTopics(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	subToTopic := make(map[string][]extract.FactEdge)
	subsByTopic := make(map[string][]string)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeConfigRef || e.Detail != "subscription" {
			continue
		}
		fr := resByURI[e.FromURI]
		to := resByURI[e.ToURI]
		if fr.AssetType != "pubsub.googleapis.com/Topic" || to.AssetType != "pubsub.googleapis.com/Subscription" {
			continue
		}
		subToTopic[to.URI] = append(subToTopic[to.URI], e)
		if !slices.Contains(subsByTopic[fr.URI], to.URI) {
			subsByTopic[fr.URI] = append(subsByTopic[fr.URI], to.URI)
		}
	}
	for subURI, es := range subToTopic {
		if len(es) == 1 && len(subsByTopic[es[0].FromURI]) == 1 {
			topicURI := es[0].FromURI
			foldTarget[subURI] = topicURI
			foldedEdges[topicURI] = append(foldedEdges[topicURI], es[0])
		}
	}
}

type cohortGroup struct {
	title   string
	members []extract.FactResource
}

func buildHomogeneousCohorts(
	candidates []extract.FactResource,
	edges []extract.FactEdge,
	candContainerID map[string]string,
	resByURI map[string]extract.FactResource,
) ([]cohortGroup, []extract.FactResource) {
	inSig, outSig := buildCohortEdgeSignatures(edges, resByURI)

	triggerCountByProj := make(map[string]int)
	for _, r := range candidates {
		if r.AssetType == assetCloudBuildTrigger {
			triggerCountByProj[r.ProjectID]++
		}
	}

	groups, passthrough := groupCohortCandidates(candidates, candContainerID, inSig, outSig)

	var cohorts []cohortGroup
	for _, k := range slices.Sorted(maps.Keys(groups)) {
		members := groups[k]
		slices.SortFunc(members, func(a, b extract.FactResource) int {
			return cmp.Compare(a.URI, b.URI)
		})
		first := members[0]
		minCohort := 3
		switch first.AssetType {
		case assetCloudBuildTrigger:
			if triggerCountByProj[first.ProjectID] >= 3 {
				minCohort = 2
			}
		case "bigquery.googleapis.com/Dataset":
			minCohort = 4
		}
		if len(members) < minCohort {
			passthrough = append(passthrough, members...)
			continue
		}
		title := buildCohortTitle(first, members, outSig[first.URI], resByURI)
		cohorts = append(cohorts, cohortGroup{title: title, members: members})
	}

	slices.SortFunc(passthrough, func(a, b extract.FactResource) int {
		return cmp.Or(cmp.Compare(a.URI, b.URI), cmp.Compare(a.AssetType, b.AssetType))
	})
	return cohorts, passthrough
}

func buildCohortMemberNames(resources []extract.FactResource) []string {
	type nameLoc struct{ name, loc string }
	nameCount := make(map[string]int, len(resources))
	nameLocCount := make(map[nameLoc]int, len(resources))
	for _, r := range resources {
		name := cmp.Or(strings.TrimSpace(r.DisplayName), path.Base(r.URI))
		nameCount[name]++
		if r.Location != "" {
			nameLocCount[nameLoc{name, r.Location}]++
		}
	}
	used := make(map[string]bool, len(resources))
	out := make([]string, 0, len(resources))
	for _, r := range resources {
		name := cmp.Or(strings.TrimSpace(r.DisplayName), path.Base(r.URI))
		label := name
		if nameCount[name] > 1 {
			label = disambiguateCohortMember(name, r, nameLocCount[nameLoc{name, r.Location}])
		}
		if used[label] {
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s #%d", label, n)
				if !used[cand] {
					label = cand
					break
				}
			}
		}
		used[label] = true
		out = append(out, label)
	}
	slices.Sort(out)
	return out
}

func disambiguateCohortMember(name string, r extract.FactResource, sameLocCount int) string {
	if r.Location != "" && sameLocCount == 1 {
		return fmt.Sprintf("%s (%s)", name, r.Location)
	}
	suffix := path.Base(r.URI)
	if len(suffix) > 16 {
		suffix = suffix[:8]
	}
	if r.Location != "" && suffix != "" && !strings.EqualFold(suffix, name) {
		return fmt.Sprintf("%s (%s/%s)", name, r.Location, suffix)
	}
	if suffix != "" && !strings.EqualFold(suffix, name) {
		return fmt.Sprintf("%s (%s)", name, suffix)
	}
	return name
}

func buildCohortEdgeSignatures(
	edges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
) (map[string][]string, map[string][]string) {
	inSig := make(map[string][]string)
	outSig := make(map[string][]string)
	for _, e := range edges {
		if e.Heuristic {
			continue
		}
		fromRes := resByURI[e.FromURI]
		toRes := resByURI[e.ToURI]
		if _, isTransTo := classifyTransversalAsset(toRes.AssetType); !isTransTo {
			outSig[e.FromURI] = append(outSig[e.FromURI], string(e.Kind)+":"+e.ToURI)
		}
		fromTransCat, isTransFrom := classifyTransversalAsset(fromRes.AssetType)
		if !isTransFrom || (toRes.AssetType == "bigquery.googleapis.com/Dataset" && fromTransCat == "IAM_SA") {
			inSig[e.ToURI] = append(inSig[e.ToURI], string(e.Kind)+":"+e.FromURI)
		}
	}
	return inSig, outSig
}

func groupCohortCandidates(
	candidates []extract.FactResource,
	candContainerID map[string]string,
	inSig, outSig map[string][]string,
) (map[string][]extract.FactResource, []extract.FactResource) {
	groups := make(map[string][]extract.FactResource)
	var passthrough []extract.FactResource
	for _, r := range candidates {
		if !isCohortEligibleResource(r) {
			passthrough = append(passthrough, r)
			continue
		}
		sig := cohortSignature(r, candContainerID[r.URI], inSig[r.URI], outSig[r.URI])
		groups[sig] = append(groups[sig], r)
	}
	return groups, passthrough
}

func isCohortEligibleResource(r extract.FactResource) bool {
	if r.IsExternal {
		return false
	}
	switch r.AssetType {
	case assetCloudBuildTrigger,
		assetK8sDeployment,
		"run.googleapis.com/Service",
		"run.googleapis.com/Job",
		"run.googleapis.com/WorkerPool",
		"cloudfunctions.googleapis.com/CloudFunction",
		"batch.k8s.io/CronJob",
		"geminidataanalytics.googleapis.com/DataAgent",
		"bigquery.googleapis.com/Dataset",
		"dataform.googleapis.com/Repository":
		return true
	default:
		return false
	}
}

func cohortSignature(r extract.FactResource, containerID string, inEdges, outEdges []string) string {
	ins := slices.Clone(inEdges)
	outs := slices.Clone(outEdges)
	slices.Sort(ins)
	slices.Sort(outs)
	ins = slices.Compact(ins)
	outs = slices.Compact(outs)
	return fmt.Sprintf("%s|%s|%s|in=%s|out=%s",
		r.ProjectID, r.AssetType, containerID,
		strings.Join(ins, ","), strings.Join(outs, ","))
}

func buildCohortTitle(first extract.FactResource, members []extract.FactResource, outSigs []string, resByURI map[string]extract.FactResource) string {
	if first.AssetType == assetCloudBuildTrigger {
		prefix := "Build"
		lowerName := strings.ToLower(first.DisplayName)
		if strings.Contains(lowerName, "deploy") {
			prefix = "App Deploy"
		} else if strings.Contains(lowerName, "terraform") {
			prefix = "Terraform"
		}
		if prefix != "Build" {
			if targetProj := singleExternalTargetProject(first.ProjectID, outSigs, resByURI); targetProj != "" {
				return fmt.Sprintf("%s %s Triggers (%dx)", targetProj, prefix, len(members))
			}
		}
		return fmt.Sprintf("CI %s Triggers (%dx)", prefix, len(members))
	}
	if common := commonPrefixName(members); common != "" {
		return fmt.Sprintf("%s (%dx %s)", common, len(members), shortAssetType(first.AssetType))
	}
	return fmt.Sprintf("%s (%dx)", shortAssetType(first.AssetType), len(members))
}

func singleExternalTargetProject(srcProj string, outSigs []string, resByURI map[string]extract.FactResource) string {
	var target string
	for _, sig := range outSigs {
		_, uri, ok := strings.Cut(sig, ":")
		if !ok {
			continue
		}
		r, exists := resByURI[uri]
		if !exists || r.ProjectID == "" || r.ProjectID == srcProj || strings.EqualFold(r.ProjectID, "external") {
			continue
		}
		if target == "" {
			target = r.ProjectID
		} else if target != r.ProjectID {
			return ""
		}
	}
	return target
}

func commonPrefixName(members []extract.FactResource) string {
	if len(members) == 0 {
		return ""
	}
	parts := strings.Split(members[0].DisplayName, "-")
	for len(parts) > 1 {
		prefix := strings.Join(parts, "-")
		all := true
		for _, m := range members[1:] {
			if !strings.HasPrefix(m.DisplayName, prefix) {
				all = false
				break
			}
		}
		if all && len(prefix) >= 4 {
			return prefix
		}
		parts = parts[:len(parts)-1]
	}
	return ""
}

func buildNodeSubtitle(r extract.FactResource, folded []extract.FactResource) string {
	if isTriggerlessCloudBuildProject(r) {
		return fmt.Sprintf("Ad-hoc builds · %s", r.ProjectID)
	}
	parts := []string{shortAssetType(r.AssetType)}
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
	case assetComputeNetwork:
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
		return shortAssetType(r.AssetType)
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

func regionFromLocation(loc string) string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return "global"
	}
	if len(loc) > 3 && loc[len(loc)-2] == '-' {
		last := loc[len(loc)-1]
		if last >= 'a' && last <= 'z' {
			return loc[:len(loc)-2]
		}
	}
	return loc
}

func shortAssetType(at string) string {
	if idx := strings.LastIndex(at, "/"); idx >= 0 {
		return at[idx+1:]
	}
	return at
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

func appendUniqueStr(dst *[]string, val string) {
	if val == "" || slices.Contains(*dst, val) {
		return
	}
	*dst = append(*dst, val)
}
