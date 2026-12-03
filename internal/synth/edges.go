package synth

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/manifest"
)

const labelVPCPeering = "VPC Peering"

type edgePairKey struct {
	from string
	to   string
}

type edgeBuilder struct {
	transversalItems    []manifest.TransversalItem
	transversalIdxByURI map[string]int
	uriToNodeID         map[string]string
	nodeIdxByID         map[string]int
	nodes               []skeletonNode
	cb                  *containerBuilder
	resByURI            map[string]extract.FactResource
	pureNetwork         bool
	execSAByNode        map[string]map[string]bool
}

func (eb *edgeBuilder) nodeAt(id string) *skeletonNode {
	if idx, ok := eb.nodeIdxByID[id]; ok {
		return &eb.nodes[idx]
	}
	return nil
}

func (eb *edgeBuilder) buildSkeletonEdges(
	sortedEdges []extract.FactEdge,
	initialStructural []manifest.StructuralEdge,
) ([]skeletonEdge, []manifest.StructuralEdge) {
	foldedEdgeSet := make(map[string]bool, len(initialStructural))
	for _, se := range initialStructural {
		foldedEdgeSet[se.EdgeID] = true
	}
	structuralOut := slices.Clone(initialStructural)

	edgeAgg := make(map[edgePairKey]*skeletonEdge)
	var edgeOrder []edgePairKey

	for _, e := range sortedEdges {
		if foldedEdgeSet[e.ID] {
			continue
		}
		if se, hasStructural := eb.processFactEdge(e, edgeAgg, &edgeOrder); hasStructural {
			structuralOut = append(structuralOut, se)
		}
	}

	return finalizeSkeletonEdges(edgeAgg, edgeOrder), structuralOut
}

func (eb *edgeBuilder) processFactEdge(
	e extract.FactEdge,
	edgeAgg map[edgePairKey]*skeletonEdge,
	edgeOrder *[]edgePairKey,
) (manifest.StructuralEdge, bool) {
	if eb.handleTransversalFactEdge(e) {
		return manifest.StructuralEdge{}, false
	}
	if se, handled := eb.handleSpecialStructuralEdge(e); handled {
		return se, true
	}

	fromNID := eb.uriToNodeID[e.FromURI]
	toNID := eb.uriToNodeID[e.ToURI]
	if fromNID != "" && fromNID == toNID {
		if fn := eb.nodeAt(fromNID); fn != nil {
			fn.FoldedEdgeIDs = extract.AppendUnique(fn.FoldedEdgeIDs, e.ID)
		}
		return manifest.StructuralEdge{
			EdgeID: e.ID, Kind: string(e.Kind), FromURI: e.FromURI, ToURI: e.ToURI,
			Reason: manifest.StructuralReasonIntraComponentFold, TargetID: fromNID,
		}, true
	}
	if fromNID == "" || toNID == "" {
		return eb.handleUnmappedEndpointEdge(e, fromNID, toNID), true
	}
	return eb.accumulateSkeletonEdge(e, fromNID, toNID, edgeAgg, edgeOrder)
}

func finalizeSkeletonEdges(edgeAgg map[edgePairKey]*skeletonEdge, edgeOrder []edgePairKey) []skeletonEdge {
	edges := make([]skeletonEdge, 0, len(edgeOrder))
	for i, key := range edgeOrder {
		agg := edgeAgg[key]
		agg.ID = fmt.Sprintf("edge_%03d", i+1)
		if agg.Provenance == manifest.ProvenanceVerified && allKindsPermissionOnly(agg.Kinds) {
			agg.FlowKind = manifest.FlowAdmin
		}
		edges = append(edges, *agg)
	}
	return edges
}

func (eb *edgeBuilder) handleTransversalFactEdge(e extract.FactEdge) bool {
	fromIdx, hasFrom := eb.transversalIdxByURI[e.FromURI]
	toIdx, hasTo := eb.transversalIdxByURI[e.ToURI]
	if !hasFrom && !hasTo {
		return false
	}
	if hasTo {
		eb.attachTransversalEdge(&eb.transversalItems[toIdx], e, e.FromURI)
		eb.foldContainerEdge(e.FromURI, e.ID, "")
	}
	if hasFrom {
		fromTI := &eb.transversalItems[fromIdx]
		eb.attachTransversalEdge(fromTI, e, e.ToURI)
		natBadge := ""
		if fromTI.Category == manifest.TransversalCategoryNATRouter {
			natBadge = "NAT: " + fromTI.DisplayName
		}
		eb.foldContainerEdge(e.ToURI, e.ID, natBadge)
	}
	return true
}

func (eb *edgeBuilder) foldContainerEdge(uri, edgeID, badge string) {
	if cid := eb.cb.containerByBackedURI[uri]; cid != "" {
		if ct, ok := eb.cb.byID[cid]; ok {
			ct.FoldedEdgeIDs = extract.AppendUnique(ct.FoldedEdgeIDs, edgeID)
			ct.Badges = extract.AppendUnique(ct.Badges, badge)
		}
	}
}

func (eb *edgeBuilder) attachTransversalEdge(
	ti *manifest.TransversalItem,
	e extract.FactEdge,
	otherURI string,
) {
	ti.BackedEdgeIDs = extract.AppendUnique(ti.BackedEdgeIDs, e.ID)
	if strings.HasPrefix(e.Detail, "roles/") {
		ti.Roles = extract.AppendUnique(ti.Roles, e.Detail)
	}
	nid, ok := eb.uriToNodeID[otherURI]
	if !ok {
		return
	}
	cn := eb.nodeAt(nid)
	if cn == nil || isExternalComponentKind(cn.ComponentKind) {
		return
	}
	skipAttach, skipBadge := eb.shouldSkipSABadgeOrAttachment(ti, e, cn, otherURI)
	if !skipAttach {
		ti.AttachedNodeIDs = extract.AppendUnique(ti.AttachedNodeIDs, nid)
	}
	if ti.AssetType == assetServiceAccount && isExecSAEdge(e, otherURI) {
		if eb.execSAByNode[nid] == nil {
			eb.execSAByNode[nid] = make(map[string]bool)
		}
		eb.execSAByNode[nid][ti.ID] = true
	}
	if skipBadge {
		return
	}
	if badge, hasBadge := eb.transversalBadge(ti); hasBadge {
		addUniqueBadge(cn, badge)
	}
}

func isExecSAEdge(e extract.FactEdge, nodeURI string) bool {
	return e.FromURI == nodeURI &&
		((e.Kind == extract.EdgeConfigRef && e.Detail == "service_account") || e.Kind == extract.EdgeWorkloadIdentity)
}

func isExternalComponentKind(k manifest.ComponentKind) bool {
	return k == manifest.KindExternalTarget || k == manifest.KindExternalCaller
}

func effectiveComponentKind(cn *skeletonNode) manifest.ComponentKind {
	if cn.ComponentKind == manifest.KindCohort {
		if spec, ok := internalAssetSpecs[cn.AssetType]; ok {
			return spec.componentKind
		}
	}
	return cn.ComponentKind
}

func (eb *edgeBuilder) shouldSkipSABadgeOrAttachment(
	ti *manifest.TransversalItem,
	e extract.FactEdge,
	cn *skeletonNode,
	otherURI string,
) (skipAttach, skipBadge bool) {
	if ti.Category != manifest.TransversalCategoryIAMSA || ti.AssetType != assetServiceAccount || isExecSAEdge(e, otherURI) {
		return false, false
	}
	saText := saSearchText(*ti, eb.resByURI)
	crossProj := ti.ProjectID != "" && cn.ProjectID != "" && ti.ProjectID != cn.ProjectID
	return saAttachmentPolicy(effectiveComponentKind(cn), saText, e.Detail, crossProj)
}

func saAttachmentPolicy(kind manifest.ComponentKind, saText, role string, crossProj bool) (skipAttach, skipBadge bool) {
	switch kind {
	case manifest.KindWorkload, manifest.KindPipeline:
		return true, true
	case manifest.KindIngress:
		if hasAlwaysBlockedDeployerKeyword(saText) || hasScopedAutomationKeyword(saText) || (crossProj && isAdminIAMRole(role)) {
			return true, true
		}
	case manifest.KindMessaging, manifest.KindDatastore:
		if hasAlwaysBlockedDeployerKeyword(saText) || (crossProj && isAdminIAMRole(role)) {
			return true, true
		}
		if hasScopedAutomationKeyword(saText) {
			return crossProj, true
		}
	}
	return false, false
}

func saSearchText(ti manifest.TransversalItem, resByURI map[string]extract.FactResource) string {
	em := transversalSAEmail(ti, resByURI)
	return strings.ToLower(strings.TrimSpace(ti.DisplayName + " " + shortSA(cmp.Or(em, ti.DisplayName)) + " " + em))
}

func hasAlwaysBlockedDeployerKeyword(saText string) bool {
	for _, kw := range []string{"deployer", "terraform", "gitlab"} {
		if strings.Contains(saText, kw) {
			return true
		}
	}
	return false
}

func hasScopedAutomationKeyword(saText string) bool {
	return strings.Contains(saText, "atlantis") || strings.Contains(saText, "cloudbuild")
}

func isAdminIAMRole(role string) bool {
	r := strings.ToLower(strings.TrimSpace(role))
	if strings.HasSuffix(r, ".admin") {
		return true
	}
	switch r {
	case "roles/owner",
		"roles/editor",
		"roles/storage.objectadmin",
		"roles/bigquery.dataowner",
		"roles/artifactregistry.repoadmin":
		return true
	}
	return false
}

func (eb *edgeBuilder) transversalBadge(ti *manifest.TransversalItem) (manifest.ComponentBadge, bool) {
	switch ti.Category {
	case manifest.TransversalCategoryIAMSA:
		switch ti.AssetType {
		case "iam.googleapis.com/WorkloadIdentityPool", "iam.googleapis.com/WorkloadIdentityPoolProvider":
			return manifest.ComponentBadge{Kind: "sa", Label: "WIF: " + ti.DisplayName}, true
		case "iam.googleapis.com/Role":
			return manifest.ComponentBadge{Kind: "iam", Label: "Role: " + ti.DisplayName}, true
		case "identitytoolkit.googleapis.com/Config":
			return manifest.ComponentBadge{Kind: "iam", Label: "Auth: " + ti.DisplayName}, true
		}
		rawSA := cmp.Or(transversalSAEmail(*ti, eb.resByURI), ti.DisplayName)
		if sa := shortSA(rawSA); sa != "" {
			return manifest.ComponentBadge{Kind: "sa", Label: "SA: " + sa}, true
		}
	case manifest.TransversalCategoryKMS:
		return manifest.ComponentBadge{Kind: "kms", Label: "KMS: " + ti.DisplayName}, true
	case manifest.TransversalCategorySecret:
		if ti.AssetType == "apikeys.googleapis.com/Key" {
			return manifest.ComponentBadge{Kind: "secret", Label: "API Key: " + ti.DisplayName}, true
		}
		return manifest.ComponentBadge{Kind: "secret", Label: "Secret: " + ti.DisplayName}, true
	case manifest.TransversalCategoryFirewallArmor:
		if ti.AssetType == "compute.googleapis.com/SecurityPolicy" {
			return manifest.ComponentBadge{Kind: "armor", Label: "WAF: " + ti.DisplayName}, true
		}
	case manifest.TransversalCategoryVPCAccess:
		return manifest.ComponentBadge{Kind: "vpc_conn", Label: "VPC-Conn: " + ti.DisplayName}, true
	case manifest.TransversalCategoryNATRouter:
		return manifest.ComponentBadge{Kind: "nat", Label: "Router: " + ti.DisplayName}, true
	case manifest.TransversalCategoryObservability:
		return manifest.ComponentBadge{Kind: "log", Label: "Obs: " + ti.DisplayName}, true
	}
	return manifest.ComponentBadge{}, false
}

func (eb *edgeBuilder) handleSpecialStructuralEdge(e extract.FactEdge) (manifest.StructuralEdge, bool) {
	if e.Kind == extract.EdgePSAPeering {
		targetNID := eb.uriToNodeID[e.ToURI]
		targetCID := ""
		if tn := eb.nodeAt(targetNID); tn != nil {
			targetCID = tn.ContainerID
			addUniqueBadge(tn, manifest.ComponentBadge{Kind: "psa", Label: "PSA Peering"})
		}
		if ct, ok := eb.cb.byID[targetCID]; ok {
			ct.FoldedEdgeIDs = extract.AppendUnique(ct.FoldedEdgeIDs, e.ID)
			ct.Badges = extract.AppendUnique(ct.Badges, "PSA Peering")
		}
		eb.foldContainerEdge(e.FromURI, e.ID, "")
		return manifest.StructuralEdge{
			EdgeID: e.ID, Kind: string(e.Kind), FromURI: e.FromURI, ToURI: e.ToURI,
			Reason: manifest.StructuralReasonPSAContainerBoundary, TargetID: cmp.Or(targetCID, targetNID),
		}, true
	}
	if e.Kind != extract.EdgeVPCPeering {
		return manifest.StructuralEdge{}, false
	}
	fromNID, targetNID := eb.uriToNodeID[e.FromURI], eb.uriToNodeID[e.ToURI]
	if fromNID != "" && targetNID != "" && fromNID != targetNID {
		// Both peered VPCs are promoted primary components; render as a View 0 edge for conservation.
		return manifest.StructuralEdge{}, false
	}
	fromR, toR := eb.resByURI[e.FromURI], eb.resByURI[e.ToURI]
	srcCID, dstCID := eb.cb.containerByBackedURI[e.FromURI], eb.cb.containerByBackedURI[e.ToURI]
	if tn := eb.nodeAt(targetNID); tn != nil {
		addUniqueBadge(tn, manifest.ComponentBadge{Kind: "peering", Label: labelVPCPeering})
	}
	if fn := eb.nodeAt(fromNID); fn != nil {
		addUniqueBadge(fn, manifest.ComponentBadge{Kind: "peering", Label: labelVPCPeering})
	}
	eb.attachVPCPeeringContainer(srcCID, toR.DisplayName, e.ID)
	eb.attachVPCPeeringContainer(dstCID, fromR.DisplayName, e.ID)
	reason := manifest.StructuralReasonVPCPeering
	targetID := cmp.Or(targetNID, dstCID, srcCID)
	if srcCID != "" && dstCID != "" && targetNID == "" {
		reason = manifest.StructuralReasonVPCPeeringContainerLink
		targetID = dstCID
	}
	return manifest.StructuralEdge{
		EdgeID: e.ID, Kind: string(e.Kind), FromURI: e.FromURI, ToURI: e.ToURI,
		Reason: reason, TargetID: targetID,
	}, true
}

func (eb *edgeBuilder) attachVPCPeeringContainer(cid, peerName, edgeID string) {
	if ct, ok := eb.cb.byID[cid]; ok {
		ct.FoldedEdgeIDs = extract.AppendUnique(ct.FoldedEdgeIDs, edgeID)
		if peerName != "" {
			ct.Badges = extract.AppendUnique(ct.Badges, "Peering: "+peerName)
		} else {
			ct.Badges = extract.AppendUnique(ct.Badges, labelVPCPeering)
		}
	}
}

func (eb *edgeBuilder) handleUnmappedEndpointEdge(
	e extract.FactEdge,
	fromNID, toNID string,
) manifest.StructuralEdge {
	fromCID := eb.cb.containerByBackedURI[e.FromURI]
	toCID := eb.cb.containerByBackedURI[e.ToURI]
	eb.attachContainerEndpointEdge(e, eb.nodeAt(fromNID), eb.nodeAt(toNID), fromCID, toCID)
	reason := manifest.StructuralReasonStructuralLink
	if fromCID != "" || toCID != "" {
		reason = manifest.StructuralReasonContainerAttachment
	}
	return manifest.StructuralEdge{
		EdgeID: e.ID, Kind: string(e.Kind), FromURI: e.FromURI, ToURI: e.ToURI,
		Reason: reason, TargetID: cmp.Or(toCID, fromCID, toNID, fromNID),
	}
}

func (eb *edgeBuilder) attachContainerEndpointEdge(
	e extract.FactEdge,
	fromNode, toNode *skeletonNode,
	fromCID, toCID string,
) {
	fromR, toR := eb.resByURI[e.FromURI], eb.resByURI[e.ToURI]
	det := strings.ToLower(e.Detail)
	attachToContainer := func(cid string, peerR extract.FactResource) {
		ct, ok := eb.cb.byID[cid]
		if !ok {
			return
		}
		ct.FoldedEdgeIDs = extract.AppendUnique(ct.FoldedEdgeIDs, e.ID)
		switch {
		case det == "private_zone":
			ct.Badges = extract.AppendUnique(ct.Badges, "DNS: "+peerR.DisplayName)
		case det == "psc_network":
			ct.Badges = extract.AppendUnique(ct.Badges, "PSC Network")
		case det == "ncc_spoke":
			ct.Badges = extract.AppendUnique(ct.Badges, "NCC Spoke")
		case det == "mgmt_transit":
			ct.Badges = extract.AppendUnique(ct.Badges, "Mgmt Transit: "+peerR.DisplayName)
		case peerR.DisplayName != "":
			ct.Badges = extract.AppendUnique(ct.Badges, extract.ShortResourceName(peerR.AssetType)+": "+peerR.DisplayName)
		}
	}
	if fromCID != "" {
		attachToContainer(fromCID, toR)
	}
	if toCID != "" {
		attachToContainer(toCID, fromR)
	}

	attachToNode := func(n *skeletonNode, contR extract.FactResource) {
		if n == nil {
			return
		}
		switch det {
		case "private_zone":
			addUniqueBadge(n, manifest.ComponentBadge{Kind: "dns", Label: "DNS: " + contR.DisplayName})
		case "psc_network":
			addUniqueBadge(n, manifest.ComponentBadge{Kind: "psc", Label: "PSC: " + contR.DisplayName})
		case "ncc_spoke":
			addUniqueBadge(n, manifest.ComponentBadge{Kind: "ncc", Label: "NCC Spoke"})
		case "mgmt_transit":
			addUniqueBadge(n, manifest.ComponentBadge{Kind: "transit", Label: "Transit: " + contR.DisplayName})
		}
	}
	if fromNode != nil && toCID != "" {
		attachToNode(fromNode, toR)
	}
	if toNode != nil && fromCID != "" {
		attachToNode(toNode, fromR)
	}
}

func (eb *edgeBuilder) accumulateSkeletonEdge(
	e extract.FactEdge,
	fromNID, toNID string,
	edgeAgg map[edgePairKey]*skeletonEdge,
	edgeOrder *[]edgePairKey,
) (manifest.StructuralEdge, bool) {
	key := edgePairKey{from: fromNID, to: toNID}
	agg, exists := edgeAgg[key]
	fromR, toR := eb.resByURI[e.FromURI], eb.resByURI[e.ToURI]
	retryDLQ := isRetryOrDLQEdge(e, fromR, toR)
	if !exists {
		agg = eb.newSkeletonEdge(e, fromNID, toNID, retryDLQ)
		edgeAgg[key] = agg
		*edgeOrder = append(*edgeOrder, key)
	} else {
		mergeSkeletonEdge(agg, e, toR, retryDLQ)
	}
	if !slices.Contains(agg.Kinds, e.Kind) {
		agg.Kinds = append(agg.Kinds, e.Kind)
	}
	if e.Detail != "" && !slices.Contains(agg.Details, e.Detail) {
		agg.Details = append(agg.Details, e.Detail)
	}
	if !e.Heuristic {
		agg.EvidenceEdgeIDs = append(agg.EvidenceEdgeIDs, e.ID)
		return manifest.StructuralEdge{}, false
	}
	return manifest.StructuralEdge{
		EdgeID: e.ID, Kind: string(e.Kind), FromURI: e.FromURI, ToURI: e.ToURI,
		Reason: manifest.StructuralReasonHeuristicCorrelation, TargetID: toNID,
	}, true
}

func (eb *edgeBuilder) newSkeletonEdge(e extract.FactEdge, fromNID, toNID string, retryDLQ bool) *skeletonEdge {
	verb, semTag, flowKind := defaultEdgeAnnotation(e, eb.nodeAt(fromNID), eb.nodeAt(toNID), retryDLQ)
	prov := manifest.ProvenanceVerified
	rationale := ""
	if e.Heuristic {
		prov = manifest.ProvenanceInferred
		rationale = buildInferenceRationale(e)
	}
	return &skeletonEdge{
		FromNodeID: fromNID, ToNodeID: toNID, Verb: verb, FlowKind: flowKind, SemanticTag: semTag,
		Provenance: prov, InferenceRationale: rationale, IsRetryOrDLQ: retryDLQ,
	}
}

func mergeSkeletonEdge(agg *skeletonEdge, e extract.FactEdge, toR extract.FactResource, retryDLQ bool) {
	if !e.Heuristic && agg.Provenance == manifest.ProvenanceInferred {
		agg.Provenance = manifest.ProvenanceVerified
		agg.InferenceRationale = ""
	}
	if !retryDLQ {
		return
	}
	agg.IsRetryOrDLQ = true
	if isDLQName(e.Detail) || isDLQName(toR.DisplayName) {
		agg.SemanticTag = manifest.SemanticTagDLQ
	} else if agg.SemanticTag != manifest.SemanticTagDLQ {
		agg.SemanticTag = manifest.SemanticTagRetry
	}
}

// connectOrphanSkeletonNodes adds evidence-backed INFERRED edges for container-bridged
// resources (VPC peering hybrid gateways, Private DNS zones, NCC hub spokes, and shared-SA
// build staging buckets) so zero primary nodes float disconnected.
func (eb *edgeBuilder) connectOrphanSkeletonNodes(
	edges []skeletonEdge,
	sortedEdges []extract.FactEdge,
) []skeletonEdge {
	adder := newOrphanEdgeAdder(eb, edges)
	if eb.pureNetwork && len(eb.nodes) >= 2 {
		adder.connectPureNetworkNodes()
	}
	adder.connectContainerBridgedEdges(sortedEdges)
	adder.connectSharedSAOrphans()
	return adder.edges
}

type orphanEdgeAdder struct {
	eb                    *edgeBuilder
	edges                 []skeletonEdge
	pairSeen              map[edgePairKey]bool
	deg                   map[string]int
	functionalInternalDeg map[string]int
	nodesInCont           map[string][]skeletonNode
}

func newOrphanEdgeAdder(eb *edgeBuilder, edges []skeletonEdge) *orphanEdgeAdder {
	pairSeen := make(map[edgePairKey]bool, len(edges))
	deg := make(map[string]int, len(eb.nodes))
	functionalInternalDeg := make(map[string]int, len(eb.nodes))
	for _, e := range edges {
		pairSeen[edgePairKey{from: e.FromNodeID, to: e.ToNodeID}] = true
		deg[e.FromNodeID]++
		deg[e.ToNodeID]++
		if eb.isFunctionalInternalEdge(e.FromNodeID, e.ToNodeID, e.FlowKind) {
			functionalInternalDeg[e.FromNodeID]++
			functionalInternalDeg[e.ToNodeID]++
		}
	}
	return &orphanEdgeAdder{
		eb:                    eb,
		edges:                 edges,
		pairSeen:              pairSeen,
		deg:                   deg,
		functionalInternalDeg: functionalInternalDeg,
		nodesInCont:           indexNodesUnderContainers(eb.nodes, eb.cb),
	}
}

func (eb *edgeBuilder) isFunctionalInternalEdge(fromID, toID string, fk manifest.FlowKind) bool {
	if fk == manifest.FlowAdmin {
		return false
	}
	fn := eb.nodeAt(fromID)
	tn := eb.nodeAt(toID)
	if fn == nil || tn == nil {
		return false
	}
	return fn.ComponentKind != manifest.KindExternalTarget && tn.ComponentKind != manifest.KindExternalTarget
}

func (a *orphanEdgeAdder) addInferred(fromID, toID, verb, semTag string, fk manifest.FlowKind, rationale string) {
	if fromID == "" || toID == "" || fromID == toID {
		return
	}
	k := edgePairKey{from: fromID, to: toID}
	if a.pairSeen[k] {
		return
	}
	a.pairSeen[k] = true
	a.deg[fromID]++
	a.deg[toID]++
	if a.eb.isFunctionalInternalEdge(fromID, toID, fk) {
		a.functionalInternalDeg[fromID]++
		a.functionalInternalDeg[toID]++
	}
	a.edges = append(a.edges, skeletonEdge{
		ID:                 fmt.Sprintf("edge_%03d", len(a.edges)+1),
		FromNodeID:         fromID,
		ToNodeID:           toID,
		Verb:               clampVerb(verb),
		FlowKind:           fk,
		SemanticTag:        semTag,
		Provenance:         manifest.ProvenanceInferred,
		InferenceRationale: rationale,
	})
}

func (a *orphanEdgeAdder) connectContainerBridgedEdges(sortedEdges []extract.FactEdge) {
	for _, e := range sortedEdges {
		det := strings.ToLower(e.Detail)
		switch {
		case e.Kind == extract.EdgeConfigRef && det == "ncc_spoke":
			a.connectNCCSpoke(e)
		case e.Kind == extract.EdgeVPCPeering:
			a.connectVPCPeeringGateways(e)
		case e.Kind == extract.EdgeConfigRef && det == "private_zone":
			a.connectPrivateDNSZone(e)
		}
	}
}

func (a *orphanEdgeAdder) connectNCCSpoke(e extract.FactEdge) {
	fromNID := a.eb.uriToNodeID[e.FromURI]
	toCID := a.eb.cb.containerByBackedURI[e.ToURI]
	if fromNID == "" || toCID == "" {
		return
	}
	if rep := pickRepresentativeNode(a.nodesInCont[toCID], fromNID); rep != nil {
		a.addInferred(fromNID, rep.ID, "NCC spoke", manifest.SemanticTagPeering, manifest.FlowRuntime,
			fmt.Sprintf("NCC hub spoke attachment to VPC %s", a.eb.resByURI[e.ToURI].DisplayName))
	}
}

func (a *orphanEdgeAdder) connectVPCPeeringGateways(e extract.FactEdge) {
	fromCID := a.eb.cb.containerByBackedURI[e.FromURI]
	toNID := a.eb.uriToNodeID[e.ToURI]
	if fromCID == "" || toNID == "" {
		return
	}
	for _, hn := range gatewayNodesInContainer(a.nodesInCont[fromCID]) {
		verb := "Hybrid VPN"
		if hn.AssetType == "compute.googleapis.com/InterconnectAttachment" {
			verb = "Interconnect"
		}
		a.addInferred(hn.ID, toNID, verb, manifest.SemanticTagHybrid, manifest.FlowRuntime,
			fmt.Sprintf("Hybrid gateway %s in peered VPC %s (%s)", hn.Title, a.eb.resByURI[e.FromURI].DisplayName, cmp.Or(e.Detail, manifest.StructuralReasonVPCPeering)))
	}
}

func (a *orphanEdgeAdder) connectPrivateDNSZone(e extract.FactEdge) {
	zoneNID := a.eb.uriToNodeID[e.FromURI]
	vpcCID := a.eb.cb.containerByBackedURI[e.ToURI]
	if zoneNID == "" || vpcCID == "" || a.deg[zoneNID] > 0 {
		return
	}
	rep := pickRepresentativeNode(a.nodesInCont[vpcCID], zoneNID)
	if rep == nil {
		return
	}
	zoneNode := a.eb.nodeAt(zoneNID)
	if zoneNode == nil {
		return
	}
	fromID, toID := zoneNID, rep.ID
	if rep.TopoRank < zoneNode.TopoRank {
		fromID, toID = rep.ID, zoneNID
	}
	a.addInferred(fromID, toID, "Private DNS", manifest.SemanticTagTraffic, manifest.FlowRuntime,
		fmt.Sprintf("Private DNS zone %s attached to VPC %s", zoneNode.Title, a.eb.resByURI[e.ToURI].DisplayName))
}

func (a *orphanEdgeAdder) connectPureNetworkNodes() {
	var routers, subnets, vpcs []skeletonNode
	for _, n := range a.eb.nodes {
		switch n.AssetType {
		case "compute.googleapis.com/Router":
			routers = append(routers, n)
		case "compute.googleapis.com/Subnetwork":
			subnets = append(subnets, n)
		case assetTypeComputeNetwork:
			vpcs = append(vpcs, n)
		}
	}
	a.connectPureNetworkRouters(routers, subnets, vpcs)
	a.connectPureNetworkSubnetsToVPCs(subnets, vpcs)
}

func (a *orphanEdgeAdder) connectPureNetworkRouters(routers, subnets, vpcs []skeletonNode) {
	if len(routers) == 0 {
		return
	}
	for _, rtr := range routers {
		if len(subnets) > 0 {
			for _, sub := range a.matchingNetworkTargets(rtr, subnets, true) {
				a.addInferred(rtr.ID, sub.ID, "Routes NAT", manifest.SemanticTagTraffic, manifest.FlowRuntime,
					fmt.Sprintf("Cloud Router %s provides routing/NAT for subnet %s", rtr.Title, sub.Title))
			}
			continue
		}
		for _, vpc := range a.matchingNetworkTargets(rtr, vpcs, false) {
			a.addInferred(rtr.ID, vpc.ID, "Cloud Router", manifest.SemanticTagTraffic, manifest.FlowRuntime,
				fmt.Sprintf("Cloud Router %s attached to VPC %s", rtr.Title, vpc.Title))
		}
	}
	for _, sub := range subnets {
		if a.deg[sub.ID] == 0 {
			if peers := a.matchingNetworkTargets(sub, routers, false); len(peers) > 0 {
				a.addInferred(peers[0].ID, sub.ID, "Routes NAT", manifest.SemanticTagTraffic, manifest.FlowRuntime,
					fmt.Sprintf("Cloud Router %s provides routing for subnet %s", peers[0].Title, sub.Title))
			}
		}
	}
}

func (a *orphanEdgeAdder) connectPureNetworkSubnetsToVPCs(subnets, vpcs []skeletonNode) {
	if len(vpcs) == 0 {
		return
	}
	for _, sub := range subnets {
		for _, vpc := range a.matchingNetworkTargets(sub, vpcs, false) {
			a.addInferred(sub.ID, vpc.ID, "In VPC", manifest.SemanticTagTraffic, manifest.FlowRuntime,
				fmt.Sprintf("Subnetwork %s belongs to VPC %s", sub.Title, vpc.Title))
		}
	}
}

func (a *orphanEdgeAdder) matchingNetworkTargets(src skeletonNode, targets []skeletonNode, preferSameRegion bool) []skeletonNode {
	if len(targets) == 0 {
		return nil
	}
	srcVPC, srcReg := a.nodeVPCAndRegion(src)
	var sameVPCReg, sameVPC, sameProj []skeletonNode
	for _, t := range targets {
		tVPC, tReg := a.nodeVPCAndRegion(t)
		if srcVPC != "" && srcVPC == tVPC {
			sameVPC = append(sameVPC, t)
			if srcReg == tReg {
				sameVPCReg = append(sameVPCReg, t)
			}
		}
		if src.ProjectID == t.ProjectID {
			sameProj = append(sameProj, t)
		}
	}
	if preferSameRegion && len(sameVPCReg) > 0 {
		return sameVPCReg
	}
	if len(sameVPC) > 0 {
		return sameVPC
	}
	if len(sameProj) > 0 {
		return sameProj
	}
	return targets[:1]
}

func (a *orphanEdgeAdder) nodeVPCAndRegion(n skeletonNode) (vpcURI, region string) {
	if len(n.BackedBy) == 0 {
		return "", ""
	}
	r := a.eb.resByURI[n.BackedBy[0].URI]
	if r.AssetType == assetTypeComputeNetwork {
		return r.URI, regionOrGlobal(r.Location)
	}
	return cmp.Or(attrStr(r.Attributes, "vpc"), r.ParentURI), regionOrGlobal(r.Location)
}

func (a *orphanEdgeAdder) connectSharedSAOrphans() {
	tiByNode := make(map[string][]manifest.TransversalItem)
	execOwnerCount := a.countExecutionOwners()
	for _, ti := range a.eb.transversalItems {
		if ti.Category != manifest.TransversalCategoryIAMSA || ti.AssetType != assetServiceAccount {
			continue
		}
		for _, nid := range ti.AttachedNodeIDs {
			tiByNode[nid] = append(tiByNode[nid], ti)
		}
	}
	for _, n := range a.eb.nodes {
		if isExternalComponentKind(n.ComponentKind) || a.functionalInternalDeg[n.ID] > 0 {
			continue
		}
		a.connectOrphanViaSharedSA(n, tiByNode[n.ID], execOwnerCount)
	}
}

func (a *orphanEdgeAdder) countExecutionOwners() map[string]int {
	counts := make(map[string]int)
	for _, ti := range a.eb.transversalItems {
		if ti.Category != manifest.TransversalCategoryIAMSA || ti.AssetType != assetServiceAccount {
			continue
		}
		for _, n := range a.eb.nodes {
			if a.isExecutionSA(n, ti) {
				counts[ti.ID]++
			}
		}
	}
	return counts
}

type sharedSACandidate struct {
	peer skeletonNode
	ti   manifest.TransversalItem
}

func (a *orphanEdgeAdder) connectOrphanViaSharedSA(
	n skeletonNode,
	items []manifest.TransversalItem,
	execOwnerCount map[string]int,
) {
	cand, ok := a.pickBestSharedSACandidate(n, items, execOwnerCount)
	if !ok {
		return
	}
	from, to := a.orientSharedSAPairWithExec(n, cand.peer, cand.ti)
	fk, tag, verb := manifest.FlowRuntime, manifest.SemanticTagTraffic, "Shared SA"
	if from.RoleTag == "cicd" {
		fk, tag, verb = manifest.FlowCICD, manifest.SemanticTagCICD, "Build staging"
	}
	a.addInferred(from.ID, to.ID, verb, tag, fk,
		fmt.Sprintf("Shared service account %s connects %s to %s", cand.ti.DisplayName, from.Title, to.Title))
}

func (a *orphanEdgeAdder) pickBestSharedSACandidate(
	orphan skeletonNode,
	items []manifest.TransversalItem,
	execOwnerCount map[string]int,
) (sharedSACandidate, bool) {
	var best sharedSACandidate
	hasBest := false
	orphanActive := isActiveSharedSAActor(effectiveComponentKind(&orphan))

	for _, ti := range items {
		if ti.AssetType != assetServiceAccount {
			continue
		}
		cand, ok := a.bestSharedSAPeerForItem(orphan, orphanActive, ti, execOwnerCount)
		if ok && (!hasBest || a.betterSharedSACandidate(cand, best, orphan)) {
			best = cand
			hasBest = true
		}
	}
	return best, hasBest
}

func (a *orphanEdgeAdder) bestSharedSAPeerForItem(
	orphan skeletonNode,
	orphanActive bool,
	ti manifest.TransversalItem,
	execOwnerCount map[string]int,
) (sharedSACandidate, bool) {
	var best sharedSACandidate
	hasBest := false
	for _, peerID := range ti.AttachedNodeIDs {
		peer := a.eb.nodeAt(peerID)
		if peer == nil || !a.isEligibleSharedSAPeer(orphan, *peer, orphanActive, ti, execOwnerCount) {
			continue
		}
		cand := sharedSACandidate{peer: *peer, ti: ti}
		if !hasBest || a.betterSharedSACandidate(cand, best, orphan) {
			best = cand
			hasBest = true
		}
	}
	return best, hasBest
}

func (a *orphanEdgeAdder) isEligibleSharedSAPeer(
	orphan, peer skeletonNode,
	orphanActive bool,
	ti manifest.TransversalItem,
	execOwnerCount map[string]int,
) bool {
	if peer.ID == orphan.ID || isExternalComponentKind(peer.ComponentKind) {
		return false
	}
	if !orphanActive && !isActiveSharedSAActor(effectiveComponentKind(&peer)) {
		return false
	}
	from, to := a.orientSharedSAPairWithExec(orphan, peer, ti)
	return a.isExecutionSA(from, ti) &&
		!a.isExecutionSA(to, ti) &&
		a.hasUniqueExecutionOwner(from, to, ti, execOwnerCount) &&
		!a.isBlockedSharedSA(ti, from, to)
}

func (a *orphanEdgeAdder) hasUniqueExecutionOwner(
	from, to skeletonNode,
	ti manifest.TransversalItem,
	execOwnerCount map[string]int,
) bool {
	if execOwnerCount[ti.ID] == 1 {
		return true
	}
	// Multiple Cloud Build trigger cohorts in a project routinely share the default
	// cloudbuild runner SA to access the project's build staging bucket.
	return from.ComponentKind == manifest.KindCohort &&
		from.RoleTag == "cicd" &&
		effectiveComponentKind(&to) == manifest.KindDatastore &&
		from.ProjectID == to.ProjectID &&
		strings.Contains(saSearchText(ti, a.eb.resByURI), "cloudbuild")
}

func (a *orphanEdgeAdder) orientSharedSAPairWithExec(orphan, peer skeletonNode, ti manifest.TransversalItem) (from, to skeletonNode) {
	orphanExec := a.isExecutionSA(orphan, ti)
	peerExec := a.isExecutionSA(peer, ti)
	if orphanExec && !peerExec {
		return orphan, peer
	}
	if peerExec && !orphanExec {
		return peer, orphan
	}
	return orientSharedSAPair(orphan, peer)
}

func (a *orphanEdgeAdder) isExecutionSA(n skeletonNode, ti manifest.TransversalItem) bool {
	return a.eb.execSAByNode[n.ID][ti.ID]
}

func (a *orphanEdgeAdder) isBlockedSharedSA(ti manifest.TransversalItem, from, to skeletonNode) bool {
	saText := saSearchText(ti, a.eb.resByURI)
	if hasAlwaysBlockedDeployerKeyword(saText) {
		return true
	}
	if strings.Contains(saText, "atlantis") {
		return !strings.Contains(strings.ToLower(from.Title), "atlantis") ||
			effectiveComponentKind(&to) != manifest.KindDatastore ||
			from.ProjectID != to.ProjectID
	}
	if strings.Contains(saText, "cloudbuild") {
		return from.RoleTag != "cicd" ||
			effectiveComponentKind(&to) != manifest.KindDatastore ||
			from.ProjectID != to.ProjectID
	}
	return false
}

func (a *orphanEdgeAdder) betterSharedSACandidate(cand, best sharedSACandidate, orphan skeletonNode) bool {
	candSameProj := cand.peer.ProjectID == orphan.ProjectID
	bestSameProj := best.peer.ProjectID == orphan.ProjectID
	if candSameProj != bestSameProj {
		return candSameProj
	}
	candRank := sharedSAActorRank(cand.peer)
	bestRank := sharedSAActorRank(best.peer)
	if candRank != bestRank {
		return candRank < bestRank
	}
	candConn := a.functionalInternalDeg[cand.peer.ID] > 0
	bestConn := a.functionalInternalDeg[best.peer.ID] > 0
	if candConn != bestConn {
		return candConn
	}
	return cmp.Or(cmp.Compare(cand.peer.ID, best.peer.ID), cmp.Compare(cand.ti.ID, best.ti.ID)) < 0
}

func isActiveSharedSAActor(k manifest.ComponentKind) bool {
	switch k {
	case manifest.KindWorkload, manifest.KindPipeline, manifest.KindIngress:
		return true
	default:
		return false
	}
}

func sharedSAActorRank(n skeletonNode) int {
	if !isActiveSharedSAActor(effectiveComponentKind(&n)) {
		return 2
	}
	switch n.RoleTag {
	case "compute", "pipeline", "cicd", "ai":
		return 0
	default:
		return 1
	}
}

func orientSharedSAPair(orphan, peer skeletonNode) (from, to skeletonNode) {
	orphanActive := isActiveSharedSAActor(effectiveComponentKind(&orphan))
	peerActive := isActiveSharedSAActor(effectiveComponentKind(&peer))
	if orphanActive && !peerActive {
		return orphan, peer
	}
	if !orphanActive && peerActive {
		return peer, orphan
	}
	if orphan.TopoRank < peer.TopoRank {
		return orphan, peer
	}
	return peer, orphan
}

func indexNodesUnderContainers(nodes []skeletonNode, cb *containerBuilder) map[string][]skeletonNode {
	parentOf := cb.parentMap()
	byCont := make(map[string][]skeletonNode)
	for _, n := range nodes {
		manifest.WalkContainerAncestors(n.ContainerID, parentOf, func(id string) bool {
			byCont[id] = append(byCont[id], n)
			return true
		})
	}
	for cid := range byCont {
		slices.SortFunc(byCont[cid], func(a, b skeletonNode) int {
			return cmp.Or(cmp.Compare(a.TopoRank, b.TopoRank), cmp.Compare(a.ID, b.ID))
		})
	}
	return byCont
}

func pickRepresentativeNode(candidates []skeletonNode, excludeID string) *skeletonNode {
	var fallback *skeletonNode
	for i := range candidates {
		c := &candidates[i]
		if c.ID == excludeID || c.AssetType == "dns.googleapis.com/ManagedZone" {
			continue
		}
		if fallback == nil {
			fallback = c
		}
		kind := effectiveComponentKind(c)
		if kind != manifest.KindDatastore && kind != manifest.KindExternalTarget {
			return c
		}
	}
	return fallback
}

func gatewayNodesInContainer(candidates []skeletonNode) []skeletonNode {
	var out []skeletonNode
	for _, c := range candidates {
		if isHybridGatewayAsset(c.AssetType) {
			out = append(out, c)
		}
	}
	return out
}

func isRetryOrDLQEdge(e extract.FactEdge, fromR, toR extract.FactResource) bool {
	det := strings.ToLower(e.Detail)
	if strings.Contains(det, "dead_letter") || strings.Contains(det, "dead-letter") || strings.Contains(det, "retry") {
		return true
	}
	fromLower := strings.ToLower(fromR.DisplayName)
	if (toR.AssetType == "pubsub.googleapis.com/Topic" || toR.AssetType == "pubsub.googleapis.com/Subscription") &&
		isDLQName(toR.DisplayName) {
		return true
	}
	if (isDLQName(fromR.DisplayName) || strings.Contains(fromLower, "replay")) &&
		(strings.Contains(det, "republish") || (toR.AssetType == "pubsub.googleapis.com/Topic" && strings.Contains(det, "pubsub.publish"))) {
		return true
	}
	return false
}

func defaultEdgeAnnotation(e extract.FactEdge, fromN, toN *skeletonNode, retryDLQ bool) (string, string, manifest.FlowKind) {
	if retryDLQ {
		if isDLQName(e.Detail) || (toN != nil && isDLQName(toN.Title)) {
			return "Dead-letter", manifest.SemanticTagDLQ, manifest.FlowRuntime
		}
		return "Retry publish", manifest.SemanticTagRetry, manifest.FlowRuntime
	}
	switch e.Kind {
	case extract.EdgeCloudBuildRepo:
		return "Git push", manifest.SemanticTagCICD, manifest.FlowCICD
	case extract.EdgeCloudBuildStepRef:
		if strings.Contains(e.Detail, "--project=") {
			return "Deploys to", manifest.SemanticTagCICD, manifest.FlowCICD
		}
		return "Pushes image", manifest.SemanticTagCICD, manifest.FlowCICD
	case extract.EdgeK8sIngressBackend, extract.EdgeK8sNEGBackend:
		return "Routes HTTP", manifest.SemanticTagIngress, manifest.FlowRuntime
	case extract.EdgeBQLineage:
		return "ETL lineage", manifest.SemanticTagData, manifest.FlowRuntime
	case extract.EdgeVPCPeering:
		return "Peers with", manifest.SemanticTagPeering, manifest.FlowRuntime
	case extract.EdgeMonitoringTraffic:
		return "Invokes", manifest.SemanticTagTraffic, manifest.FlowRuntime
	}
	det := strings.ToLower(e.Detail)
	switch {
	case strings.Contains(det, "pubsub_publish"):
		return "Publishes", manifest.SemanticTagAsync, manifest.FlowRuntime
	case strings.Contains(det, "pubsub_subscription"), strings.Contains(det, "pubsub.push"), strings.Contains(det, "pubsub.pull"):
		return "Delivers", manifest.SemanticTagAsync, manifest.FlowRuntime
	case strings.Contains(det, "datastream"):
		return "CDC stream", manifest.SemanticTagData, manifest.FlowRuntime
	case strings.Contains(det, "vertex"):
		return "Predicts", manifest.SemanticTagData, manifest.FlowRuntime
	case strings.Contains(det, "https:"):
		return "HTTPS :443", manifest.SemanticTagIngress, manifest.FlowRuntime
	case strings.Contains(det, "ipsec"), strings.Contains(det, "dedicated_10g"):
		return "Hybrid link", manifest.SemanticTagHybrid, manifest.FlowRuntime
	case toN != nil && effectiveComponentKind(toN) == manifest.KindDatastore:
		return "Reads/Writes", manifest.SemanticTagData, manifest.FlowRuntime
	case fromN != nil && effectiveComponentKind(fromN) == manifest.KindExternalCaller:
		return "Ingress", manifest.SemanticTagIngress, manifest.FlowRuntime
	}
	return "Calls", manifest.SemanticTagTraffic, manifest.FlowRuntime
}

func allKindsPermissionOnly(kinds []extract.FactEdgeKind) bool {
	if len(kinds) == 0 {
		return false
	}
	for _, k := range kinds {
		if !extract.IsPermissionOnlyEdgeKind(k) {
			return false
		}
	}
	return true
}

func buildInferenceRationale(e extract.FactEdge) string {
	if e.Detail != "" {
		return fmt.Sprintf("Heuristic %s correlation (%s)", e.Kind, e.Detail)
	}
	return fmt.Sprintf("Heuristic %s correlation", e.Kind)
}
