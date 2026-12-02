package extract

import (
	"cmp"
	"container/heap"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

func (st *extractState) reconcilePostCAI() {
	if len(st.projIdx) > 0 {
		st.rekeyProjectsAndServices()
		st.rekeyFoldedMaps()
		st.rekeyIntermediates()
		st.gke.rekey(st.projIdx)
		st.rekeyCloudBuild()
		st.rekeyAssets()
		for _, b := range st.iamBindings {
			b.resourceURI = CanonicalizeAIP122(b.resourceURI, st.projIdx)
			b.projectID = mapProject(b.projectID, st.projIdx)
		}
	}
	st.dedupAndSortAssets()
	st.indexServiceAccountsAndFoldedCounts()
	for _, a := range st.assets {
		switch a.assetType {
		case assetTypeRunService:
			st.reconcileCloudRunService(a)
			st.finalizeCloudRunNetworking(a)
		case assetTypeRunJob, assetTypeRunWorkerPool:
			st.finalizeCloudRunNetworking(a)
		case "appengine.googleapis.com/Service":
			st.reconcileAppEngineService(a)
			st.normalizeAssetServiceAccount(a)
		}
	}
}

func (st *extractState) finalizeCloudRunNetworking(a *ingestedAsset) {
	st.normalizeAssetServiceAccount(a)
	if vpc := getAttrString(a.attrs, "vpc"); vpc != "" {
		a.attrs["vpc"] = resolveComputeNetworkURI(vpc, a.projectID, st.projIdx)
	}
	st.expandBareSubnetAttr(a)
	st.expandBareVPCConnectorAttr(a)
	assignNetworkParentURI(a, true)
}

func (st *extractState) backfillSubnetVPC() {
	for _, a := range st.assets {
		if a.suppressed {
			continue
		}
		if sub := getAttrString(a.attrs, "subnet"); sub != "" {
			a.setAttrIfEmpty("vpc", st.subnetToVPC[sub])
		}
	}
}

func (st *extractState) normalizeAssetServiceAccount(a *ingestedAsset) {
	sa := getAttrString(a.attrs, "service_account")
	if sa == "" {
		return
	}
	a.attrs["service_account"] = normalizeServiceAccountEmail(sa, a.projectID, st.projIdx)
}

func (st *extractState) rekeyProjectsAndServices() {
	rekeyedProjects := make(map[string]ProjectNode, len(st.projects))
	for _, k := range slices.Sorted(maps.Keys(st.projects)) {
		p := st.projects[k]
		canonID := mapProject(k, st.projIdx)
		if p.ProjectID != "" {
			canonID = mapProject(p.ProjectID, st.projIdx)
		}
		if canonID == "" {
			canonID = k
		}
		p.ProjectID = canonID
		if p.DisplayName == "" || IsAllDigits(p.DisplayName) {
			p.DisplayName = canonID
		}
		if existing, ok := rekeyedProjects[canonID]; ok {
			p = mergeProjectNodes(p, existing)
		}
		rekeyedProjects[canonID] = p
		st.inScopeProjects[canonID] = true
	}
	st.projects = rekeyedProjects

	rekeyedSvcs := make(map[string]map[string]bool, len(st.enabledServices))
	for _, proj := range slices.Sorted(maps.Keys(st.enabledServices)) {
		set := st.enabledServices[proj]
		mp := mapProject(proj, st.projIdx)
		dst, ok := rekeyedSvcs[mp]
		if !ok {
			dst = make(map[string]bool, len(set))
			rekeyedSvcs[mp] = dst
		}
		for s := range set {
			dst[s] = true
		}
	}
	st.enabledServices = rekeyedSvcs
}

func isHumanProjectDisplayName(name, projectID string) bool {
	return name != "" && name != projectID && !IsAllDigits(name)
}

func mergeProjectNodes(p, existing ProjectNode) ProjectNode {
	if p.ProjectNumber == "" {
		p.ProjectNumber = existing.ProjectNumber
	}
	if p.Parent == "" {
		p.Parent = existing.Parent
	}
	if !isHumanProjectDisplayName(p.DisplayName, p.ProjectID) && isHumanProjectDisplayName(existing.DisplayName, existing.ProjectID) {
		p.DisplayName = existing.DisplayName
	} else if p.DisplayName == "" {
		p.DisplayName = existing.DisplayName
	}
	if p.SharedVPCHostProject == "" {
		p.SharedVPCHostProject = existing.SharedVPCHostProject
	}
	p.IsPSATenant = p.IsPSATenant || existing.IsPSATenant
	return p
}

func (st *extractState) rekeyFoldedMaps() {
	rekeyedFold := make(map[string]map[string]int, len(st.foldedCounts))
	for _, rawKey := range slices.Sorted(maps.Keys(st.foldedCounts)) {
		counts := st.foldedCounts[rawKey]
		ck := CanonicalizeAIP122(rawKey, st.projIdx)
		dst, ok := rekeyedFold[ck]
		if !ok {
			dst = make(map[string]int, len(counts))
			rekeyedFold[ck] = dst
		}
		for k, v := range counts {
			dst[k] += v
		}
	}
	st.foldedCounts = rekeyedFold

	rekeyedExt := make(map[string][]string, len(st.foldedExternalURIs))
	for _, rawKey := range slices.Sorted(maps.Keys(st.foldedExternalURIs)) {
		ck := CanonicalizeAIP122(rawKey, st.projIdx)
		for _, u := range st.foldedExternalURIs[rawKey] {
			appendUniqueMap(rekeyedExt, ck, CanonicalizeAIP122(u, st.projIdx))
		}
	}
	st.foldedExternalURIs = rekeyedExt
}

func (st *extractState) rekeyIntermediates() {
	st.rekeyLBIntermediates()
	st.rekeyAbsorbedRecords()
	st.rekeyRevisions()
}

func (st *extractState) rekeyLBIntermediates() {
	rekeyedLB := make(map[string]*lbIntermediate, len(st.lbAssets))
	for _, rawURI := range slices.Sorted(maps.Keys(st.lbAssets)) {
		lb := st.lbAssets[rawURI]
		lb.uri = CanonicalizeAIP122(lb.uri, st.projIdx)
		lb.projectID = mapProject(lb.projectID, st.projIdx)
		lb.urlMap = CanonicalizeAIP122WithService(lb.urlMap, svcCompute, st.projIdx)
		lb.service = CanonicalizeAIP122WithService(lb.service, svcCompute, st.projIdx)
		lb.defaultService = CanonicalizeAIP122WithService(lb.defaultService, svcCompute, st.projIdx)
		for i := range lb.urlMapBackends {
			lb.urlMapBackends[i].backendURI = CanonicalizeAIP122WithService(lb.urlMapBackends[i].backendURI, svcCompute, st.projIdx)
		}
		for i := range lb.backendGroups {
			lb.backendGroups[i] = CanonicalizeAIP122WithService(lb.backendGroups[i], svcCompute, st.projIdx)
		}
		lb.negPSCTarget = CanonicalizeAIP122WithService(lb.negPSCTarget, svcCompute, st.projIdx)
		if existing := rekeyedLB[lb.uri]; existing != nil {
			mergeLBIntermediate(existing, lb)
			continue
		}
		rekeyedLB[lb.uri] = lb
	}
	st.lbAssets = rekeyedLB
}

func mergeLBIntermediate(dst, src *lbIntermediate) {
	dst.urlMap = cmp.Or(dst.urlMap, src.urlMap)
	dst.service = cmp.Or(dst.service, src.service)
	dst.isTLS = dst.isTLS || src.isTLS
	dst.defaultService = cmp.Or(dst.defaultService, src.defaultService)
	dst.bucketName = cmp.Or(dst.bucketName, src.bucketName)
	dst.negCloudRunSvc = cmp.Or(dst.negCloudRunSvc, src.negCloudRunSvc)
	dst.negCloudFn = cmp.Or(dst.negCloudFn, src.negCloudFn)
	dst.negAppEngineSvc = cmp.Or(dst.negAppEngineSvc, src.negAppEngineSvc)
	dst.negPSCTarget = cmp.Or(dst.negPSCTarget, src.negPSCTarget)
	for _, h := range src.urlMapHosts {
		appendUnique(&dst.urlMapHosts, h)
	}
	for _, g := range src.backendGroups {
		appendUnique(&dst.backendGroups, g)
	}
	dst.urlMapBackends = append(dst.urlMapBackends, src.urlMapBackends...)
}

func (st *extractState) rekeyAbsorbedRecords() {
	rekeyedAbs := make(map[string]*absorbedRecord, len(st.absorbed))
	for _, rawURI := range slices.Sorted(maps.Keys(st.absorbed)) {
		ab := st.absorbed[rawURI]
		ab.uri = CanonicalizeAIP122(ab.uri, st.projIdx)
		ab.projectID = mapProject(ab.projectID, st.projIdx)
		ab.router = CanonicalizeAIP122WithService(ab.router, svcCompute, st.projIdx)
		ab.vpnGateway = CanonicalizeAIP122WithService(ab.vpnGateway, svcCompute, st.projIdx)
		ab.peerVpnGateway = CanonicalizeAIP122WithService(ab.peerVpnGateway, svcCompute, st.projIdx)
		ab.hub = CanonicalizeAIP122WithService(ab.hub, svcNetworkConnectivity, st.projIdx)
		ab.linkedVPC = CanonicalizeAIP122WithService(ab.linkedVPC, svcCompute, st.projIdx)
		for i := range ab.linkedVPNs {
			ab.linkedVPNs[i] = CanonicalizeAIP122WithService(ab.linkedVPNs[i], svcCompute, st.projIdx)
		}
		for i := range ab.linkedInterconnects {
			ab.linkedInterconnects[i] = CanonicalizeAIP122WithService(ab.linkedInterconnects[i], svcCompute, st.projIdx)
		}
		ab.privateConnection = CanonicalizeAIP122WithService(ab.privateConnection, svcDatastream, st.projIdx)
		ab.vpc = CanonicalizeAIP122WithService(ab.vpc, svcCompute, st.projIdx)
		ab.parentURI = CanonicalizeAIP122(ab.parentURI, st.projIdx)
		if existing := rekeyedAbs[ab.uri]; existing != nil {
			mergeAbsorbedRecord(existing, ab)
			continue
		}
		rekeyedAbs[ab.uri] = ab
	}
	st.absorbed = rekeyedAbs
}

func mergeAbsorbedRecord(dst, src *absorbedRecord) {
	dst.router = cmp.Or(dst.router, src.router)
	dst.vpnGateway = cmp.Or(dst.vpnGateway, src.vpnGateway)
	dst.peerVpnGateway = cmp.Or(dst.peerVpnGateway, src.peerVpnGateway)
	dst.hub = cmp.Or(dst.hub, src.hub)
	dst.linkedVPC = cmp.Or(dst.linkedVPC, src.linkedVPC)
	dst.gcsBucket = cmp.Or(dst.gcsBucket, src.gcsBucket)
	dst.privateConnection = cmp.Or(dst.privateConnection, src.privateConnection)
	dst.vpc = cmp.Or(dst.vpc, src.vpc)
	dst.parentURI = cmp.Or(dst.parentURI, src.parentURI)
	dst.privateIP = cmp.Or(dst.privateIP, src.privateIP)
	dst.bqSourceURI = cmp.Or(dst.bqSourceURI, src.bqSourceURI)
	dst.resourceSpecName = cmp.Or(dst.resourceSpecName, src.resourceSpecName)
	for _, u := range src.linkedVPNs {
		appendUnique(&dst.linkedVPNs, u)
	}
	for _, u := range src.linkedInterconnects {
		appendUnique(&dst.linkedInterconnects, u)
	}
	for _, h := range src.hostnames {
		appendUnique(&dst.hostnames, h)
	}
}

func (st *extractState) rekeyRevisions() {
	rekeyedRevs := make(map[string]*revisionSummary, len(st.revisions))
	for _, rawURI := range slices.Sorted(maps.Keys(st.revisions)) {
		rev := st.revisions[rawURI]
		rev.uri = CanonicalizeAIP122(rev.uri, st.projIdx)
		revProj := extractProjectID(rev.uri, nil, st.projIdx)
		revLoc := extractLocationFromURI(rev.uri)
		rev.vpcConnector = resolveVPCConnectorURI(rev.vpcConnector, revProj, revLoc, st.projIdx)
		rev.networkURI = canonicalizeComputePathIfSlash(rev.networkURI, st.projIdx)
		rev.subnetURI = canonicalizeComputePathIfSlash(rev.subnetURI, st.projIdx)
		rev.envRefs = canonicalizeSlice(rev.envRefs, st.projIdx)
		rev.secretRefs = canonicalizeSlice(rev.secretRefs, st.projIdx)
		rev.cloudSQLInstances = canonicalizeSlice(rev.cloudSQLInstances, st.projIdx)
		if existing := rekeyedRevs[rev.uri]; existing != nil {
			mergeRevisionSummary(existing, rev)
			continue
		}
		rekeyedRevs[rev.uri] = rev
	}
	st.revisions = rekeyedRevs
}

func mergeRevisionSummary(dst, src *revisionSummary) {
	dst.serviceAccount = cmp.Or(dst.serviceAccount, src.serviceAccount)
	dst.vpcConnector = cmp.Or(dst.vpcConnector, src.vpcConnector)
	dst.networkURI = cmp.Or(dst.networkURI, src.networkURI)
	dst.subnetURI = cmp.Or(dst.subnetURI, src.subnetURI)
	for _, r := range src.envRefs {
		appendUnique(&dst.envRefs, r)
	}
	for _, r := range src.secretRefs {
		appendUnique(&dst.secretRefs, r)
	}
	for _, r := range src.cloudSQLInstances {
		appendUnique(&dst.cloudSQLInstances, r)
	}
}

func sortCBHeapKeys[V any](m map[cbHeapKey]V) []cbHeapKey {
	keys := slices.Collect(maps.Keys(m))
	slices.SortFunc(keys, func(a, b cbHeapKey) int {
		return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.triggerID, b.triggerID))
	})
	return keys
}

func (st *extractState) rekeyCloudBuild() {
	rekeyedTriggers := make(map[cbHeapKey]string, len(st.cbTriggers))
	for _, k := range sortCBHeapKeys(st.cbTriggers) {
		uri := st.cbTriggers[k]
		k.projectID = mapProject(k.projectID, st.projIdx)
		if _, exists := rekeyedTriggers[k]; !exists {
			rekeyedTriggers[k] = CanonicalizeAIP122(uri, st.projIdx)
		}
	}
	st.cbTriggers = rekeyedTriggers

	rekeyedHeaps := make(map[cbHeapKey]*cbBuildMinHeap, len(st.cbHeaps))
	seenByKey := make(map[cbHeapKey]map[string]struct{}, len(st.cbHeaps))
	for _, rawKey := range sortCBHeapKeys(st.cbHeaps) {
		h := st.cbHeaps[rawKey]
		k := cbHeapKey{projectID: mapProject(rawKey.projectID, st.projIdx), triggerID: rawKey.triggerID}
		dst, ok := rekeyedHeaps[k]
		if !ok {
			dst = &cbBuildMinHeap{}
			heap.Init(dst)
			rekeyedHeaps[k] = dst
			seenByKey[k] = make(map[string]struct{})
		}
		seen := seenByKey[k]
		for _, item := range *h {
			item.uri = CanonicalizeAIP122(item.uri, st.projIdx)
			if _, dup := seen[item.uri]; dup {
				continue
			}
			seen[item.uri] = struct{}{}
			item.refs = canonicalizeSlice(item.refs, st.projIdx)
			item.secretRefs = canonicalizeSlice(item.secretRefs, st.projIdx)
			heap.Push(dst, item)
		}
		limit := st.cloudBuildRuns
		if k.triggerID == "" {
			limit = maxTriggerlessCloudBuildRuns
		}
		for dst.Len() > limit {
			heap.Pop(dst)
		}
	}
	st.cbHeaps = rekeyedHeaps
}

func (st *extractState) rekeyAssets() {
	st.assetsByURI = make(map[string]*ingestedAsset, len(st.assets))
	for _, a := range st.assets {
		a.uri = CanonicalizeAIP122(a.uri, st.projIdx)
		a.projectID = mapProject(a.projectID, st.projIdx)
		a.parentURI = CanonicalizeAIP122(a.parentURI, st.projIdx)
		a.frTarget = CanonicalizeAIP122WithService(a.frTarget, svcCompute, st.projIdx)
		a.frBackendSvc = CanonicalizeAIP122WithService(a.frBackendSvc, svcCompute, st.projIdx)
		a.envRefs = canonicalizeSlice(a.envRefs, st.projIdx)
		a.secretRefs = canonicalizeSlice(a.secretRefs, st.projIdx)
		a.cbInlineRefs = canonicalizeSlice(a.cbInlineRefs, st.projIdx)
		a.cbInlineSecs = canonicalizeSlice(a.cbInlineSecs, st.projIdx)
		for i := range a.nicPrivateIPs {
			if a.nicPrivateIPs[i].network != "" {
				a.nicPrivateIPs[i].network = resolveComputeNetworkURI(a.nicPrivateIPs[i].network, a.projectID, st.projIdx)
			}
			if a.nicPrivateIPs[i].subnetwork != "" {
				a.nicPrivateIPs[i].subnetwork = resolveComputeSubnetURI(a.nicPrivateIPs[i].subnetwork, a.projectID, a.location, st.projIdx)
			}
		}
		recanonicalizeAttrURIs(a.attrs, st.projIdx)
		st.normalizeAssetServiceAccount(a)
		st.assetsByURI[a.uri] = a
	}
}

func (st *extractState) dedupAndSortAssets() {
	if len(st.assets) != len(st.assetsByURI) {
		st.assets = slices.Collect(maps.Values(st.assetsByURI))
	}
	slices.SortFunc(st.assets, func(a, b *ingestedAsset) int {
		return cmp.Or(cmp.Compare(a.uri, b.uri), cmp.Compare(a.assetType, b.assetType))
	})
}

func (st *extractState) indexServiceAccountsAndFoldedCounts() {
	for _, a := range st.assets {
		if a.assetType == assetTypeServiceAccount && a.saEmail != "" {
			st.saByEmail[a.saEmail] = a
			if a.saUniqueID != "" {
				st.saByUniqueID[a.saUniqueID] = a.saEmail
			}
		}
		applyFoldedCounts(a, st.foldedCounts[a.uri])
	}
}

func applyFoldedCounts(a *ingestedAsset, fc map[string]int) {
	if len(fc) == 0 {
		return
	}
	for _, ck := range slices.Sorted(maps.Keys(fc)) {
		if prev, ok := a.attrs[ck].(int); ok && prev >= fc[ck] {
			continue
		}
		a.setAttr(ck, fc[ck])
	}
}

func (st *extractState) reconcileCloudRunService(svc *ingestedAsset) {
	matched := 0
	for _, te := range svc.runTraffic {
		rName := te.revisionName
		if rName == "" && te.latest {
			rName = svc.runLatestReady
		}
		if rev, ok := st.revisions[st.cloudRunRevisionURI(svc, rName)]; ok {
			mergeCloudRunRevision(svc, rev, st.projIdx)
			matched++
		}
	}
	if matched == 0 && svc.runLatestReady != "" {
		if rev, ok := st.revisions[st.cloudRunRevisionURI(svc, svc.runLatestReady)]; ok {
			mergeCloudRunRevision(svc, rev, st.projIdx)
		}
	}
}

func (st *extractState) cloudRunRevisionURI(svc *ingestedAsset, rName string) string {
	if rName == "" {
		return ""
	}
	if strings.Contains(rName, "/") {
		return CanonicalizeAIP122WithService(rName, svcRun, st.projIdx)
	}
	return prefixRunProjects + svc.projectID + segLocations + svc.location + "/revisions/" + rName
}

func mergeServiceRevisionBase(svc *ingestedAsset, rev *revisionSummary, projIdx map[string]string) {
	for _, r := range rev.envRefs {
		appendUnique(&svc.envRefs, r)
	}
	for _, s := range rev.secretRefs {
		appendUnique(&svc.secretRefs, s)
	}
	svc.setAttrIfEmpty("service_account", rev.serviceAccount)
	if rev.vpcConnector != "" {
		conn := resolveVPCConnectorURI(rev.vpcConnector, svc.projectID, svc.location, projIdx)
		if svc.setAttrIfEmpty("vpc_connector", conn) {
			svc.addOutRef(conn, svcVPCAccess, "vpc_connector", "")
		}
	}
}

func (a *ingestedAsset) setAttr(key string, val any) {
	if a.attrs == nil {
		a.attrs = make(map[string]any)
	}
	a.attrs[key] = val
}

func (a *ingestedAsset) setAttrIfEmpty(key, val string) bool {
	if val == "" || getAttrString(a.attrs, key) != "" {
		return false
	}
	a.setAttr(key, val)
	return true
}

func mergeCloudRunRevision(svc *ingestedAsset, rev *revisionSummary, projIdx map[string]string) {
	mergeServiceRevisionBase(svc, rev, projIdx)
	for _, db := range rev.cloudSQLInstances {
		appendUnique(&svc.envRefs, db)
	}
	svc.setAttrIfEmpty("vpc", rev.networkURI)
	svc.setAttrIfEmpty("subnet", rev.subnetURI)
}

func (st *extractState) reconcileAppEngineService(svc *ingestedAsset) {
	if len(svc.aeSplit) == 0 {
		return
	}
	for _, verID := range slices.Sorted(maps.Keys(svc.aeSplit)) {
		if rev, ok := st.revisions[svc.uri+"/versions/"+verID]; ok {
			mergeServiceRevisionBase(svc, rev, st.projIdx)
		}
	}
}

func (st *extractState) resolveCloudBuild() {
	st.resolveCloudBuildTriggers()
	st.resolveCloudBuildHeaps()
}

func (st *extractState) resolveCloudBuildTriggers() {
	for _, a := range st.assets {
		if a.assetType != assetTypeBuildTrigger {
			continue
		}
		if a.cbRepoOwner != "" && a.cbRepoName != "" && a.cbRepoHost != "" {
			host := strings.ToLower(a.cbRepoHost)
			extURI := "//" + host + "/" + strings.ToLower(a.cbRepoOwner) + "/" + strings.ToLower(a.cbRepoName)
			extType := "external." + host + "/Repository"
			if _, exists := st.externalResources[extURI]; !exists {
				st.externalResources[extURI] = FactResource{
					URI:         extURI,
					AssetType:   extType,
					ProjectID:   "external",
					DisplayName: a.cbRepoName,
					IsExternal:  true,
				}
			}
			st.addEdge(extURI, a.uri, EdgeCloudBuildRepo, a.cbTriggerFilter)
		}
		if sa := getAttrString(a.attrs, "service_account"); sa != "" {
			st.markServiceAccountRef(a.uri, a.projectID, sa)
		}
		st.resolveCloudBuildRefList(a.uri, a.projectID, a.cbInlineRefs, a.cbInlineSecs)
	}
}

func (st *extractState) resolveCloudBuildHeaps() {
	for _, k := range sortCBHeapKeys(st.cbHeaps) {
		st.flushCloudBuildHeap(k, st.cbHeaps[k])
	}
}

func (st *extractState) flushCloudBuildHeap(k cbHeapKey, h *cbBuildMinHeap) {
	if h.Len() == 0 {
		return
	}
	sourceURI := ""
	if k.triggerID != "" {
		sourceURI = st.cbTriggers[k]
	}
	if sourceURI == "" && k.projectID != "" {
		sourceURI = prefixCRMProjects + k.projectID
		st.cbTriggerless[k.projectID] += h.Len()
	}
	if sourceURI == "" {
		return
	}
	items := slices.Clone(*h)
	slices.SortFunc(items, func(a, b *cbBuildItem) int {
		return cmp.Or(a.createTime.Compare(b.createTime), cmp.Compare(a.uri, b.uri))
	})
	for _, item := range items {
		st.resolveCloudBuildRefList(sourceURI, k.projectID, item.refs, item.secretRefs)
		if item.serviceAccount != "" && st.assetsByURI[sourceURI] != nil {
			sa := normalizeServiceAccountEmail(item.serviceAccount, k.projectID, st.projIdx)
			st.markServiceAccountRef(sourceURI, k.projectID, sa)
		}
	}
}

func (st *extractState) pruneDefaultSandboxAssets() {
	candidates, isCandidate := st.collectCandidateDefaultAssets()
	if len(candidates) == 0 {
		return
	}

	used := make(map[string]bool, len(candidates))
	functionalUsed := make(map[string]bool, len(candidates))
	for _, a := range st.assets {
		if !a.suppressed && !isCandidate[a.uri] {
			st.markAssetRefsUsed(a, used)
		}
	}

	keptCandidate := st.resolveKeptDefaultCandidates(candidates, isCandidate, used, functionalUsed)

	prunedURIs := make(map[string]bool)
	for _, a := range candidates {
		if !keptCandidate[a.uri] {
			a.suppressed = true
			st.suppressed[a.assetType]++
			prunedURIs[a.uri] = true
		}
	}
	st.dropEdgesTouching(prunedURIs)
}

func (st *extractState) collectCandidateDefaultAssets() ([]*ingestedAsset, map[string]bool) {
	var candidates []*ingestedAsset
	isCandidate := make(map[string]bool)
	for _, a := range st.assets {
		if !a.suppressed && isCandidateDefaultAsset(a) {
			candidates = append(candidates, a)
			isCandidate[a.uri] = true
		}
	}
	return candidates, isCandidate
}

func (st *extractState) resolveKeptDefaultCandidates(
	candidates []*ingestedAsset,
	isCandidate, used, functionalUsed map[string]bool,
) map[string]bool {
	kept := make(map[string]bool)
	isAlive := func(uri string) bool {
		if a := st.assetsByURI[uri]; a != nil && a.suppressed {
			return false
		}
		return !isCandidate[uri] || kept[uri]
	}
	for changed := true; changed; {
		changed = false
		for _, e := range st.edges {
			markDefaultEdgeUsage(e, isAlive, isCandidate, used, functionalUsed)
		}
		for _, a := range candidates {
			if kept[a.uri] || shouldPruneDefaultAsset(a, used, functionalUsed) {
				continue
			}
			kept[a.uri] = true
			st.markAssetRefsUsed(a, used)
			changed = true
		}
	}
	return kept
}

func markDefaultEdgeUsage(e FactEdge, isAlive func(string) bool, isCandidate, used, functionalUsed map[string]bool) {
	fromAlive := isAlive(e.FromURI)
	toAlive := isAlive(e.ToURI)
	if !fromAlive && !toAlive {
		return
	}
	functional := IsFunctionalFactEdge(e)
	if fromAlive && isCandidate[e.ToURI] {
		used[e.ToURI] = true
		if functional {
			functionalUsed[e.ToURI] = true
		}
	}
	if toAlive && isCandidate[e.FromURI] {
		used[e.FromURI] = true
		if functional {
			functionalUsed[e.FromURI] = true
		}
	}
}

func isCandidateDefaultAsset(a *ingestedAsset) bool {
	return isDefaultSandboxAsset(
		a.assetType,
		a.uri,
		a.displayName,
		getAttrString(a.attrs, "vpc"),
		getAttrString(a.attrs, "email"),
	)
}

func shouldPruneDefaultAsset(a *ingestedAsset, used, functionalUsed map[string]bool) bool {
	switch a.assetType {
	case assetTypeLogBucket:
		return true
	case assetTypeLogSink, assetTypeBucket:
		return !functionalUsed[a.uri]
	default:
		return !used[a.uri]
	}
}

func (st *extractState) dropEdgesTouching(prunedURIs map[string]bool) {
	if len(prunedURIs) == 0 {
		return
	}
	kept := st.edges[:0]
	usedStubs := make(map[string]bool)
	for _, e := range st.edges {
		if !prunedURIs[e.FromURI] && !prunedURIs[e.ToURI] {
			kept = append(kept, e)
			usedStubs[e.FromURI] = true
			usedStubs[e.ToURI] = true
		}
	}
	st.edges = kept

	for k, hint := range st.outOfScope {
		refs := hint.ReferencedByURIs[:0]
		for _, r := range hint.ReferencedByURIs {
			if !prunedURIs[r] {
				refs = append(refs, r)
			}
		}
		hint.ReferencedByURIs = refs
		if len(refs) == 0 && !usedStubs[hint.SyntheticURI] {
			delete(st.outOfScope, k)
			delete(st.externalResources, hint.SyntheticURI)
		}
	}
}

func (st *extractState) markAssetRefsUsed(a *ingestedAsset, used map[string]bool) {
	if a.parentURI != "" {
		used[a.parentURI] = true
		if vpc := st.subnetToVPC[a.parentURI]; vpc != "" {
			used[vpc] = true
		}
	}
	if vpc := getAttrString(a.attrs, "vpc"); vpc != "" {
		used[vpc] = true
	}
	if sub := getAttrString(a.attrs, "subnet"); sub != "" {
		used[sub] = true
		if vpc := st.subnetToVPC[sub]; vpc != "" {
			used[vpc] = true
		}
	}
	if sa := getAttrString(a.attrs, "service_account"); sa != "" {
		used[st.serviceAccountURI(sa, a.projectID)] = true
	}
}

func (st *extractState) buildFactsFile() *FactsFile {
	rt := st.readTime
	if rt.IsZero() {
		rt = time.Now().UTC()
	}

	resources, validURIs := st.collectFactResources()
	edges := st.filterFactEdges(&resources, validURIs)

	var hints []OutOfScopeHint
	for _, h := range st.outOfScope {
		hints = append(hints, *h)
	}

	out := &FactsFile{
		SchemaVersion:            FactsSchemaVersion,
		ReadTime:                 rt.Format(time.RFC3339),
		Scopes:                   st.scopes,
		Hierarchy:                st.collectFactHierarchy(),
		Resources:                resources,
		Edges:                    edges,
		SuppressedPlumbingCounts: st.suppressed,
		OutOfScopeTargets:        hints,
		CoverageLedger:           st.ledger,
	}
	normalizeFactsInPlace(out)
	return out
}

func (st *extractState) collectFactHierarchy() Hierarchy {
	orgs := make([]OrgNode, 0, len(st.orgs))
	for _, o := range st.orgs {
		orgs = append(orgs, o)
	}
	folders := make([]FolderNode, 0, len(st.folders))
	for _, f := range st.folders {
		folders = append(folders, f)
	}
	projects := make([]ProjectNode, 0, len(st.projects))
	for _, p := range st.projects {
		projects = append(projects, p)
	}
	return Hierarchy{
		Organizations: orgs,
		Folders:       folders,
		Projects:      projects,
	}
}

func (st *extractState) collectFactResources() ([]FactResource, map[string]bool) {
	resources := make([]FactResource, 0, len(st.assets)+len(st.externalResources))
	validURIs := make(map[string]bool, len(st.assets)+len(st.externalResources))
	for _, a := range st.assets {
		if a.suppressed || validURIs[a.uri] {
			continue
		}
		resources = append(resources, FactResource{
			URI:                 a.uri,
			AssetType:           a.assetType,
			ProjectID:           a.projectID,
			Location:            a.location,
			DisplayName:         a.displayName,
			ParentURI:           a.parentURI,
			Attributes:          a.attrs,
			ProjectCapabilities: a.capabilities,
		})
		validURIs[a.uri] = true
	}
	for _, ext := range st.externalResources {
		if validURIs[ext.URI] {
			continue
		}
		resources = append(resources, ext)
		validURIs[ext.URI] = true
	}
	return resources, validURIs
}

// filterFactEdges enforces edge closure: every emitted edge endpoint must exist in resources[].
// In-scope Project endpoints (triggerless builds, project-level refs) are materialized on demand;
// any remaining dangling edge is dropped and reported in the coverage ledger.
func (st *extractState) filterFactEdges(resources *[]FactResource, validURIs map[string]bool) []FactEdge {
	edges := make([]FactEdge, 0, len(st.edges))
	dropped := 0
	for _, e := range st.edges {
		st.maybeAddInScopeProjectResource(e.FromURI, resources, validURIs)
		st.maybeAddInScopeProjectResource(e.ToURI, resources, validURIs)
		if validURIs[e.FromURI] && validURIs[e.ToURI] {
			edges = append(edges, e)
		} else {
			dropped++
		}
	}
	if dropped > 0 {
		st.addCoverage(CoverageEntry{
			Scope:  "facts",
			Source: "edge_closure",
			State:  CoverageDanglingEdges,
			Detail: fmt.Sprintf("dropped %d edge(s) whose endpoint is missing from resources[]", dropped),
		})
	}
	return edges
}

func (st *extractState) maybeAddInScopeProjectResource(uri string, resources *[]FactResource, validURIs map[string]bool) {
	if validURIs[uri] || !strings.HasPrefix(uri, prefixCRMProjects) {
		return
	}
	proj := ShortResourceName(uri)
	if !st.inScopeProjects[proj] {
		return
	}
	var attrs map[string]any
	if runs := st.cbTriggerless[proj]; runs > 0 {
		attrs = map[string]any{"triggerless_builds": runs}
	}
	*resources = append(*resources, FactResource{
		URI:         uri,
		AssetType:   assetTypeProject,
		ProjectID:   proj,
		DisplayName: proj,
		Attributes:  attrs,
	})
	validURIs[uri] = true
}

func recanonicalizeAttrURIs(attrs map[string]any, projIdx map[string]string) {
	if attrs == nil {
		return
	}
	for _, k := range []string{"vpc", "subnet", "kms_key_uri", "vpc_connector", "target"} {
		if v, ok := attrs[k].(string); ok && v != "" && strings.HasPrefix(v, "//") {
			attrs[k] = CanonicalizeAIP122(v, projIdx)
		}
	}
	if v, ok := attrs["subnet_project"].(string); ok && v != "" {
		attrs["subnet_project"] = mapProject(v, projIdx)
	}
	if v, ok := attrs["default_database"].(string); ok && v != "" {
		attrs["default_database"] = mapProject(v, projIdx)
	}
}

func canonicalizeSlice(items []string, projIdx map[string]string) []string {
	if len(items) == 0 {
		return nil
	}
	var out []string
	for _, it := range items {
		v := it
		switch {
		case strings.HasPrefix(it, "//") || strings.HasPrefix(it, prefixProjects) || strings.HasPrefix(it, "apps/"):
			v = CanonicalizeAIP122(it, projIdx)
		case strings.HasPrefix(it, flagProjectPrefix):
			v = flagProjectPrefix + mapProject(strings.TrimPrefix(it, flagProjectPrefix), projIdx)
		case strings.HasPrefix(it, flagClusterPrefix) && strings.Contains(it, "/"):
			scope, name, _ := strings.Cut(strings.TrimPrefix(it, flagClusterPrefix), "/")
			projects := strings.Split(scope, ",")
			for i, p := range projects {
				projects[i] = mapProject(p, projIdx)
			}
			v = flagClusterPrefix + strings.Join(projects, ",") + "/" + name
		case strings.HasPrefix(it, prefixGCR):
			v = prefixGCR + mapProject(strings.TrimPrefix(it, prefixGCR), projIdx)
		}
		appendUnique(&out, v)
	}
	slices.Sort(out)
	return out
}
