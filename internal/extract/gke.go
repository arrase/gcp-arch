package extract

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

type k8sObjKey struct {
	clusterURI string
	namespace  string
	name       string
}

type k8sNamespaceKey struct {
	clusterURI string
	namespace  string
}

type k8sWorkloadMeta struct {
	uri                string
	clusterURI         string
	namespace          string
	podLabels          map[string]string
	serviceAccountName string
	configMapNames     []string
}

type k8sServiceMeta struct {
	uri        string
	clusterURI string
	namespace  string
	name       string
	projectID  string
	selector   map[string]string
	negPorts   map[string]string // negName -> port string
	lbIPs      []string
}

type k8sIngressBackend struct {
	serviceName string
	host        string
	path        string
}

type k8sIngressMeta struct {
	clusterURI          string
	namespace           string
	projectID           string
	hosts               []string
	paths               []string
	backends            []k8sIngressBackend
	forwardingRuleNames []string
}

type gkeState struct {
	serviceAccounts  map[k8sObjKey]string
	configMapEnvRefs map[k8sObjKey][]string
	configMapSecRefs map[k8sObjKey][]string
	workloads        map[string]*k8sWorkloadMeta
	services         map[string]*k8sServiceMeta
	ingresses        map[string]*k8sIngressMeta
	clusterIGURLs    map[string][]string
}

func newGKEState() *gkeState {
	return &gkeState{
		serviceAccounts:  make(map[k8sObjKey]string),
		configMapEnvRefs: make(map[k8sObjKey][]string),
		configMapSecRefs: make(map[k8sObjKey][]string),
		workloads:        make(map[string]*k8sWorkloadMeta),
		services:         make(map[string]*k8sServiceMeta),
		ingresses:        make(map[string]*k8sIngressMeta),
		clusterIGURLs:    make(map[string][]string),
	}
}

func isSystemK8sNamespace(ns string) bool {
	s := strings.ToLower(strings.TrimSpace(ns))
	return s == "kube-system" || s == "gmp-system" || strings.HasPrefix(s, "gke-managed-")
}

func isRetainedK8sAssetType(assetType string) bool {
	switch assetType {
	case "apps.k8s.io/Deployment",
		"apps.k8s.io/StatefulSet",
		"apps.k8s.io/DaemonSet",
		"batch.k8s.io/CronJob",
		"batch.k8s.io/Job",
		"k8s.io/Service",
		"networking.k8s.io/Ingress":
		return true
	}
	return false
}

func extractK8sNamespace(canonURI string, data *structpb.Struct) string {
	if ns := strings.TrimSpace(getStringField(getStructField(data, "metadata"), "namespace")); ns != "" {
		return ns
	}
	return extractSegmentAfter(canonURI, "namespaces")
}

func extractK8sName(canonURI string, data *structpb.Struct) string {
	if name := strings.TrimSpace(getStringField(getStructField(data, "metadata"), "name")); name != "" {
		return name
	}
	return ShortResourceName(canonURI)
}

func (g *gkeState) indexK8sServiceAccount(clusterURI, ns, name string, data *structpb.Struct) {
	if clusterURI == "" || ns == "" || name == "" || isSystemK8sNamespace(ns) {
		return
	}
	ann := getStructField(getStructField(data, "metadata"), "annotations")
	gsa := strings.TrimSpace(getStringField(ann, "iam.gke.io/gcp-service-account"))
	if gsa != "" {
		g.serviceAccounts[k8sObjKey{clusterURI: clusterURI, namespace: ns, name: name}] = gsa
	}
}

func (g *gkeState) indexK8sConfigMap(clusterURI, ns, name string, data *structpb.Struct, projIdx map[string]string) {
	if clusterURI == "" || ns == "" || name == "" || isSystemK8sNamespace(ns) || data == nil {
		return
	}
	var envRefs, secRefs []string
	extractEnvMapRefs(getStructField(data, "data"), projIdx, &envRefs, &secRefs)
	if len(envRefs) == 0 && len(secRefs) == 0 {
		return
	}
	key := k8sObjKey{clusterURI: clusterURI, namespace: ns, name: name}
	for _, r := range envRefs {
		appendUniqueMap(g.configMapEnvRefs, key, r)
	}
	for _, r := range secRefs {
		appendUniqueMap(g.configMapSecRefs, key, r)
	}
}

func (g *gkeState) indexK8sWorkload(uri, assetType, clusterURI, ns, projID string, data *structpb.Struct, projIdx map[string]string) (envRefs, secRefs []string) {
	spec := getStructField(data, "spec")
	var podTemplate *structpb.Struct
	if assetType == "batch.k8s.io/CronJob" {
		podTemplate = getStructField(getStructField(getStructField(spec, "jobTemplate"), "spec"), "template")
	} else {
		podTemplate = getStructField(spec, "template")
	}
	podMeta := getStructField(podTemplate, "metadata")
	podSpec := getStructField(podTemplate, "spec")

	var csql, cmNames []string
	extractContainerAndInitRefs(podSpec, podRefTargets{
		projID:     projID,
		projIdx:    projIdx,
		envRefs:    &envRefs,
		secretRefs: &secRefs,
		cloudSQL:   &csql,
		configMaps: &cmNames,
	})
	for _, u := range csql {
		appendUnique(&envRefs, u)
	}

	g.workloads[uri] = &k8sWorkloadMeta{
		uri:                uri,
		clusterURI:         clusterURI,
		namespace:          ns,
		podLabels:          extractStringMap(getStructField(podMeta, "labels")),
		serviceAccountName: strings.TrimSpace(getStringField(podSpec, "serviceAccountName")),
		configMapNames:     cmNames,
	}
	return envRefs, secRefs
}

func (g *gkeState) indexK8sService(uri, clusterURI, ns, name, projID string, data *structpb.Struct) {
	meta := getStructField(data, "metadata")
	spec := getStructField(data, "spec")
	status := getStructField(data, "status")

	negPorts := parseNEGStatusAnnotation(getStringField(getStructField(meta, "annotations"), "cloud.google.com/neg-status"))
	var lbIPs []string
	if lb := getStructField(status, "loadBalancer"); lb != nil {
		for _, ingVal := range getListField(lb, "ingress") {
			if ing := ingVal.GetStructValue(); ing != nil {
				if ip := strings.TrimSpace(getStringField(ing, "ip")); ip != "" {
					appendUnique(&lbIPs, ip)
				}
			}
		}
	}
	slices.Sort(lbIPs)

	g.services[uri] = &k8sServiceMeta{
		uri:        uri,
		clusterURI: clusterURI,
		namespace:  ns,
		name:       name,
		projectID:  projID,
		selector:   extractStringMap(getStructField(spec, "selector")),
		negPorts:   negPorts,
		lbIPs:      lbIPs,
	}
}

func (g *gkeState) indexK8sIngress(uri, clusterURI, ns, projID string, data *structpb.Struct) {
	meta := getStructField(data, "metadata")
	ann := getStructField(meta, "annotations")
	spec := getStructField(data, "spec")

	im := &k8sIngressMeta{
		clusterURI: clusterURI,
		namespace:  ns,
		projectID:  projID,
	}
	for _, key := range []string{
		"ingress.kubernetes.io/forwarding-rule",
		"ingress.kubernetes.io/https-forwarding-rule",
	} {
		appendUnique(&im.forwardingRuleNames, strings.TrimSpace(getStringField(ann, key)))
	}

	for _, tlsVal := range getListField(spec, "tls") {
		for _, h := range getStringListField(tlsVal.GetStructValue(), "hosts") {
			appendUnique(&im.hosts, h)
		}
	}

	im.collectRules(spec)

	// Default backend (v1 defaultBackend or v1beta1 backend).
	for _, key := range []string{"defaultBackend", "backend"} {
		if svcName := extractIngressBackendServiceName(getStructField(spec, key)); svcName != "" {
			im.backends = append(im.backends, k8sIngressBackend{serviceName: svcName, path: "/*"})
		}
	}

	slices.Sort(im.hosts)
	slices.Sort(im.paths)
	slices.Sort(im.forwardingRuleNames)
	g.ingresses[uri] = im
}

func (im *k8sIngressMeta) collectRules(spec *structpb.Struct) {
	for _, ruleVal := range getListField(spec, "rules") {
		rule := ruleVal.GetStructValue()
		if rule == nil {
			continue
		}
		host := strings.TrimSpace(getStringField(rule, "host"))
		appendUnique(&im.hosts, host)
		im.collectRulePaths(getStructField(rule, "http"), host)
	}
}

func (im *k8sIngressMeta) collectRulePaths(httpBlock *structpb.Struct, host string) {
	for _, pVal := range getListField(httpBlock, "paths") {
		p := pVal.GetStructValue()
		if p == nil {
			continue
		}
		pathStr := strings.TrimSpace(getStringField(p, "path"))
		appendUnique(&im.paths, pathStr)
		if svcName := extractIngressBackendServiceName(getStructField(p, "backend")); svcName != "" {
			im.backends = append(im.backends, k8sIngressBackend{
				serviceName: svcName,
				host:        host,
				path:        pathStr,
			})
		}
	}
}

func extractIngressBackendServiceName(backend *structpb.Struct) string {
	if backend == nil {
		return ""
	}
	if svc := getStructField(backend, "service"); svc != nil {
		if name := strings.TrimSpace(getStringField(svc, "name")); name != "" {
			return name
		}
	}
	return strings.TrimSpace(getStringField(backend, "serviceName"))
}

func parseNEGStatusAnnotation(raw string) map[string]string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	var payload struct {
		NetworkEndpointGroups map[string]string `json:"network_endpoint_groups"`
	}
	if err := json.Unmarshal([]byte(s), &payload); err != nil || len(payload.NetworkEndpointGroups) == 0 {
		return nil
	}
	out := make(map[string]string, len(payload.NetworkEndpointGroups))
	for port, negName := range payload.NetworkEndpointGroups {
		if negName != "" {
			out[negName] = port
		}
	}
	return out
}

func sortedK8sObjKeys[V any](m map[k8sObjKey]V) []k8sObjKey {
	keys := slices.Collect(maps.Keys(m))
	slices.SortFunc(keys, func(a, b k8sObjKey) int {
		return cmp.Or(
			cmp.Compare(a.clusterURI, b.clusterURI),
			cmp.Compare(a.namespace, b.namespace),
			cmp.Compare(a.name, b.name),
		)
	})
	return keys
}

func (g *gkeState) rekey(projIdx map[string]string) {
	g.rekeyK8sConfigAndSAs(projIdx)
	g.rekeyK8sWorkloadsAndServices(projIdx)
	g.rekeyK8sIngressesAndIGs(projIdx)
}

func (g *gkeState) rekeyK8sConfigAndSAs(projIdx map[string]string) {
	rekeyKSA := make(map[k8sObjKey]string, len(g.serviceAccounts))
	for _, k := range sortedK8sObjKeys(g.serviceAccounts) {
		v := g.serviceAccounts[k]
		k.clusterURI = CanonicalizeAIP122(k.clusterURI, projIdx)
		if rekeyKSA[k] == "" && v != "" {
			rekeyKSA[k] = v
		}
	}
	g.serviceAccounts = rekeyKSA

	g.configMapEnvRefs = rekeyK8sRefMap(g.configMapEnvRefs, projIdx)
	g.configMapSecRefs = rekeyK8sRefMap(g.configMapSecRefs, projIdx)
}

func rekeyK8sRefMap(src map[k8sObjKey][]string, projIdx map[string]string) map[k8sObjKey][]string {
	dst := make(map[k8sObjKey][]string, len(src))
	for _, k := range sortedK8sObjKeys(src) {
		refs := canonicalizeSlice(src[k], projIdx)
		k.clusterURI = CanonicalizeAIP122(k.clusterURI, projIdx)
		for _, r := range refs {
			appendUniqueMap(dst, k, r)
		}
	}
	for k := range dst {
		slices.Sort(dst[k])
	}
	return dst
}

func (g *gkeState) rekeyK8sWorkloadsAndServices(projIdx map[string]string) {
	rekeyWL := make(map[string]*k8sWorkloadMeta, len(g.workloads))
	for _, rawURI := range slices.Sorted(maps.Keys(g.workloads)) {
		w := g.workloads[rawURI]
		w.uri = CanonicalizeAIP122(w.uri, projIdx)
		w.clusterURI = CanonicalizeAIP122(w.clusterURI, projIdx)
		if existing := rekeyWL[w.uri]; existing != nil {
			mergeK8sWorkload(existing, w)
			continue
		}
		rekeyWL[w.uri] = w
	}
	g.workloads = rekeyWL

	rekeySvc := make(map[string]*k8sServiceMeta, len(g.services))
	for _, rawURI := range slices.Sorted(maps.Keys(g.services)) {
		s := g.services[rawURI]
		s.uri = CanonicalizeAIP122(s.uri, projIdx)
		s.clusterURI = CanonicalizeAIP122(s.clusterURI, projIdx)
		s.projectID = mapProject(s.projectID, projIdx)
		if existing := rekeySvc[s.uri]; existing != nil {
			mergeK8sService(existing, s)
			continue
		}
		rekeySvc[s.uri] = s
	}
	g.services = rekeySvc
}

func mergeK8sWorkload(dst, src *k8sWorkloadMeta) {
	dst.serviceAccountName = cmp.Or(dst.serviceAccountName, src.serviceAccountName)
	if len(src.podLabels) > 0 {
		if dst.podLabels == nil {
			dst.podLabels = make(map[string]string, len(src.podLabels))
		}
		for k, v := range src.podLabels {
			if _, exists := dst.podLabels[k]; !exists {
				dst.podLabels[k] = v
			}
		}
	}
	for _, cm := range src.configMapNames {
		appendUnique(&dst.configMapNames, cm)
	}
}

func mergeMissingMapEntries(dst *map[string]string, src map[string]string) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = make(map[string]string, len(src))
	}
	for k, v := range src {
		if _, exists := (*dst)[k]; !exists {
			(*dst)[k] = v
		}
	}
}

func mergeK8sService(dst, src *k8sServiceMeta) {
	mergeMissingMapEntries(&dst.selector, src.selector)
	mergeMissingMapEntries(&dst.negPorts, src.negPorts)
	for _, ip := range src.lbIPs {
		appendUnique(&dst.lbIPs, ip)
	}
	slices.Sort(dst.lbIPs)
}

func (g *gkeState) rekeyK8sIngressesAndIGs(projIdx map[string]string) {
	rekeyIng := make(map[string]*k8sIngressMeta, len(g.ingresses))
	for _, rawURI := range slices.Sorted(maps.Keys(g.ingresses)) {
		im := g.ingresses[rawURI]
		canonURI := CanonicalizeAIP122(rawURI, projIdx)
		im.clusterURI = CanonicalizeAIP122(im.clusterURI, projIdx)
		im.projectID = mapProject(im.projectID, projIdx)
		if existing := rekeyIng[canonURI]; existing != nil {
			mergeK8sIngress(existing, im)
			continue
		}
		rekeyIng[canonURI] = im
	}
	g.ingresses = rekeyIng

	rekeyIG := make(map[string][]string, len(g.clusterIGURLs))
	for _, cURI := range slices.Sorted(maps.Keys(g.clusterIGURLs)) {
		canonC := CanonicalizeAIP122(cURI, projIdx)
		for _, u := range g.clusterIGURLs[cURI] {
			appendUniqueMap(rekeyIG, canonC, CanonicalizeAIP122WithService(u, svcCompute, projIdx))
		}
	}
	for k := range rekeyIG {
		slices.Sort(rekeyIG[k])
	}
	g.clusterIGURLs = rekeyIG
}

func mergeK8sIngress(dst, src *k8sIngressMeta) {
	for _, h := range src.hosts {
		appendUnique(&dst.hosts, h)
	}
	for _, p := range src.paths {
		appendUnique(&dst.paths, p)
	}
	for _, fr := range src.forwardingRuleNames {
		appendUnique(&dst.forwardingRuleNames, fr)
	}
	for _, be := range src.backends {
		if !slices.Contains(dst.backends, be) {
			dst.backends = append(dst.backends, be)
		}
	}
	slices.Sort(dst.hosts)
	slices.Sort(dst.paths)
	slices.Sort(dst.forwardingRuleNames)
}

type gkeNEGTarget struct {
	svcURI string
	port   string
}

type gkeIngressBackendRef struct {
	svcURI string
	detail string
}

type gkeIngressRef struct {
	uri      string
	meta     *k8sIngressMeta
	backends []gkeIngressBackendRef
}

type gkeLBIPIndex struct {
	byVPC       map[string][]string // vpcURI|ip -> svcURIs
	noVPCByProj map[string][]string // projectID|ip -> svcURIs whose cluster VPC is unknown
	allByProj   map[string][]string // projectID|ip -> all svcURIs in project (for external LBs)
}

func newGKELBIPIndex() *gkeLBIPIndex {
	return &gkeLBIPIndex{
		byVPC:       make(map[string][]string),
		noVPCByProj: make(map[string][]string),
		allByProj:   make(map[string][]string),
	}
}

func (st *extractState) resolveGKE() {
	wlURIs := slices.Sorted(maps.Keys(st.gke.workloads))
	st.resolveGKEWorkloads(wlURIs)
	svcByObjKey, negTargetsByProj, lbIPs := st.resolveGKEServices(wlURIs)
	ingressesBySvc, ingressesByFRName := st.resolveGKEIngresses(svcByObjKey)
	st.resolveGKEForwardingRules(negTargetsByProj, lbIPs, ingressesBySvc, ingressesByFRName)
}

func (st *extractState) resolveGKEWorkloads(wlURIs []string) {
	g := st.gke
	for _, uri := range wlURIs {
		w := g.workloads[uri]
		asset := st.assetsByURI[uri]
		if asset == nil {
			continue
		}
		for _, cmName := range w.configMapNames {
			key := k8sObjKey{clusterURI: w.clusterURI, namespace: w.namespace, name: cmName}
			for _, r := range g.configMapEnvRefs[key] {
				appendUnique(&asset.envRefs, r)
			}
			for _, r := range g.configMapSecRefs[key] {
				appendUnique(&asset.secretRefs, r)
			}
		}
		st.resolveGKEWorkloadIdentity(uri, w, asset)
	}
}

func (st *extractState) resolveGKEWorkloadIdentity(uri string, w *k8sWorkloadMeta, asset *ingestedAsset) {
	ksaName := w.serviceAccountName
	if ksaName == "" {
		ksaName = "default"
	}
	gsaEmail := st.gke.serviceAccounts[k8sObjKey{clusterURI: w.clusterURI, namespace: w.namespace, name: ksaName}]
	if gsaEmail == "" {
		return
	}
	normEmail := normalizeServiceAccountEmail(gsaEmail, asset.projectID, st.projIdx)
	gsaURI := st.serviceAccountURI(normEmail, asset.projectID)
	asset.setAttr("service_account", normEmail)
	st.referencedURIs[gsaURI] = true

	if st.assetsByURI[gsaURI] != nil {
		st.addEdge(uri, gsaURI, EdgeWorkloadIdentity, "ksa:"+w.namespace+"/"+ksaName)
		return
	}
	saProj := extractProjectID(gsaURI, nil, st.projIdx)
	if saProj != "" && !st.inScopeProjects[saProj] {
		if stubURI := st.registerOutOfScopeProject(saProj, uri, "iam_cross_project"); stubURI != "" {
			st.addEdge(uri, stubURI, EdgeWorkloadIdentity, "ksa:"+w.namespace+"/"+ksaName+"->"+normEmail)
		}
		return
	}
	st.ensureInScopeServiceAccount(gsaURI, saProj, normEmail)
	st.addEdge(uri, gsaURI, EdgeWorkloadIdentity, "ksa:"+w.namespace+"/"+ksaName)
}

func (st *extractState) resolveGKEServices(wlURIs []string) (
	map[k8sObjKey]*k8sServiceMeta,
	map[string][]gkeNEGTarget,
	*gkeLBIPIndex,
) {
	g := st.gke
	wlByNS := make(map[k8sNamespaceKey][]*k8sWorkloadMeta)
	for _, wURI := range wlURIs {
		w := g.workloads[wURI]
		k := k8sNamespaceKey{clusterURI: w.clusterURI, namespace: w.namespace}
		wlByNS[k] = append(wlByNS[k], w)
	}

	svcByObjKey := make(map[k8sObjKey]*k8sServiceMeta, len(g.services))
	negTargetsByProj := make(map[string][]gkeNEGTarget)
	lbIPs := newGKELBIPIndex()

	for _, uri := range slices.Sorted(maps.Keys(g.services)) {
		svc := g.services[uri]
		svcByObjKey[k8sObjKey{clusterURI: svc.clusterURI, namespace: svc.namespace, name: svc.name}] = svc

		if len(svc.lbIPs) > 0 {
			st.recordServiceLBIPs(uri, svc, lbIPs)
		}
		for negName, port := range svc.negPorts {
			k := svc.projectID + "|" + negName
			negTargetsByProj[k] = append(negTargetsByProj[k], gkeNEGTarget{svcURI: uri, port: port})
		}
		st.matchServiceSelectorWorkloads(uri, svc, wlByNS[k8sNamespaceKey{clusterURI: svc.clusterURI, namespace: svc.namespace}])
	}
	return svcByObjKey, negTargetsByProj, lbIPs
}

func (st *extractState) recordServiceLBIPs(uri string, svc *k8sServiceMeta, lbIPs *gkeLBIPIndex) {
	svcAsset := st.assetsByURI[uri]
	if svcAsset != nil {
		svcAsset.setAttr("load_balancer_ips", svc.lbIPs)
	}
	svcVPC := st.assetNetworkURI(svcAsset)
	if svcVPC == "" && svc.clusterURI != "" {
		svcVPC = st.assetNetworkURI(st.assetsByURI[svc.clusterURI])
	}
	for _, ip := range svc.lbIPs {
		appendUniqueMap(lbIPs.allByProj, svc.projectID+"|"+ip, uri)
		if svcVPC != "" {
			appendUniqueMap(lbIPs.byVPC, svcVPC+"|"+ip, uri)
		} else {
			appendUniqueMap(lbIPs.noVPCByProj, svc.projectID+"|"+ip, uri)
		}
	}
}

func (st *extractState) matchServiceSelectorWorkloads(uri string, svc *k8sServiceMeta, workloads []*k8sWorkloadMeta) {
	// GUARD: require non-empty selector so headless/ExternalName Services never match every workload!
	if len(svc.selector) == 0 || len(workloads) == 0 {
		return
	}
	detail := formatSelector(svc.selector)
	for _, w := range workloads {
		if labelsMatchSelector(svc.selector, w.podLabels) {
			st.addEdge(uri, w.uri, EdgeK8sServiceSelector, detail)
		}
	}
}

func (st *extractState) resolveGKEIngresses(svcByObjKey map[k8sObjKey]*k8sServiceMeta) (
	map[string][]*k8sIngressMeta,
	map[string][]gkeIngressRef,
) {
	ingressesBySvc := make(map[string][]*k8sIngressMeta)
	ingressesByFRName := make(map[string][]gkeIngressRef)
	for _, ingURI := range slices.Sorted(maps.Keys(st.gke.ingresses)) {
		im := st.gke.ingresses[ingURI]
		attachIngressAttrs(st.assetsByURI[ingURI], im.hosts, im.paths)
		var resolvedBackends []gkeIngressBackendRef
		for _, be := range im.backends {
			svc := svcByObjKey[k8sObjKey{clusterURI: im.clusterURI, namespace: im.namespace, name: be.serviceName}]
			if svc == nil {
				continue
			}
			detail := strings.TrimSpace(be.host + be.path)
			if detail == "" {
				detail = "/*"
			}
			st.addEdge(ingURI, svc.uri, EdgeK8sIngressBackend, detail)
			ingressesBySvc[svc.uri] = append(ingressesBySvc[svc.uri], im)
			resolvedBackends = append(resolvedBackends, gkeIngressBackendRef{svcURI: svc.uri, detail: detail})
		}
		ref := gkeIngressRef{uri: ingURI, meta: im, backends: resolvedBackends}
		for _, frName := range im.forwardingRuleNames {
			k := im.projectID + "|" + frName
			ingressesByFRName[k] = append(ingressesByFRName[k], ref)
		}
	}
	return ingressesBySvc, ingressesByFRName
}

func attachIngressAttrs(a *ingestedAsset, hosts, paths []string) {
	if a == nil || (len(hosts) == 0 && len(paths) == 0) {
		return
	}
	if len(hosts) > 0 {
		a.setAttr("ingress_hosts", hosts)
	}
	if len(paths) > 0 {
		a.setAttr("ingress_paths", paths)
	}
}

func (st *extractState) resolveGKEForwardingRules(
	negTargetsByProj map[string][]gkeNEGTarget,
	lbIPs *gkeLBIPIndex,
	ingressesBySvc map[string][]*k8sIngressMeta,
	ingressesByFRName map[string][]gkeIngressRef,
) {
	for _, a := range st.assets {
		if a.assetType != assetTypeForwardingRule && a.assetType != assetTypeGlobalForwardingRule {
			continue
		}
		st.resolveSingleForwardingRule(a, negTargetsByProj, lbIPs, ingressesBySvc, ingressesByFRName)
	}
}

func (st *extractState) resolveSingleForwardingRule(
	a *ingestedAsset,
	negTargetsByProj map[string][]gkeNEGTarget,
	lbIPs *gkeLBIPIndex,
	ingressesBySvc map[string][]*k8sIngressMeta,
	ingressesByFRName map[string][]gkeIngressRef,
) {
	tr := st.traceForwardingRule(a)
	if tr.tls {
		a.setAttr("tls", true)
	}

	var hosts, paths []string
	for _, h := range tr.hosts {
		appendUnique(&hosts, h)
	}
	for _, p := range tr.paths {
		appendUnique(&paths, p)
	}

	linkedSvcs := st.linkForwardingRuleNEGs(a, tr.backends, negTargetsByProj)
	st.linkForwardingRuleL4IP(a, lbIPs, linkedSvcs)
	st.linkAndCollectForwardingRuleIngresses(a, ingressesByFRName, ingressesBySvc, linkedSvcs, &hosts, &paths)

	slices.Sort(hosts)
	slices.Sort(paths)
	attachIngressAttrs(a, hosts, paths)
}

func (st *extractState) linkForwardingRuleNEGs(a *ingestedAsset, backends []tracedBackend, negTargetsByProj map[string][]gkeNEGTarget) map[string]bool {
	linkedSvcs := make(map[string]bool)
	for _, be := range backends {
		for _, grpURI := range be.backendGroups {
			st.linkForwardingRuleNEGGroup(a, grpURI, be.paths, negTargetsByProj, linkedSvcs)
		}
	}
	return linkedSvcs
}

func (st *extractState) linkForwardingRuleNEGGroup(
	a *ingestedAsset,
	grpURI string,
	paths []string,
	negTargetsByProj map[string][]gkeNEGTarget,
	linkedSvcs map[string]bool,
) {
	negProj := extractProjectID(grpURI, nil, st.projIdx)
	if negProj == "" {
		negProj = a.projectID
	}
	matches := negTargetsByProj[negProj+"|"+ShortResourceName(grpURI)]
	if len(matches) == 0 {
		return
	}
	st.gkeResolvedNEGs[a.uri+"|"+grpURI] = true
	slices.SortFunc(matches, func(a, b gkeNEGTarget) int {
		return cmp.Or(cmp.Compare(a.svcURI, b.svcURI), cmp.Compare(a.port, b.port))
	})
	for _, m := range matches {
		linkedSvcs[m.svcURI] = true
		st.addEdge(a.uri, m.svcURI, EdgeK8sNEGBackend, formatNEGDetail(paths, m.port))
	}
}

func (st *extractState) linkForwardingRuleL4IP(a *ingestedAsset, lbIPs *gkeLBIPIndex, linkedSvcs map[string]bool) {
	ip := getAttrString(a.attrs, "ip_address")
	if ip == "" {
		return
	}
	var candidates []string
	if frVPC := st.assetNetworkURI(a); frVPC != "" {
		candidates = append(candidates, lbIPs.byVPC[frVPC+"|"+ip]...)
		candidates = append(candidates, lbIPs.noVPCByProj[a.projectID+"|"+ip]...)
	} else {
		candidates = lbIPs.allByProj[a.projectID+"|"+ip]
	}
	for _, svcURI := range candidates {
		if !linkedSvcs[svcURI] {
			linkedSvcs[svcURI] = true
			st.addEdge(a.uri, svcURI, EdgeK8sIngressBackend, "L4:"+ip)
		}
	}
}

func appendIngressHostsAndPaths(im *k8sIngressMeta, hosts, paths *[]string) {
	for _, h := range im.hosts {
		appendUnique(hosts, h)
	}
	for _, p := range im.paths {
		appendUnique(paths, p)
	}
}

func (st *extractState) linkForwardingRuleIngressRef(frURI string, ref gkeIngressRef, linkedSvcs map[string]bool) {
	if len(ref.backends) == 0 {
		if len(linkedSvcs) == 0 && st.assetsByURI[ref.uri] != nil {
			st.addEdge(frURI, ref.uri, EdgeK8sIngressBackend, "ingress")
		}
		return
	}
	for _, be := range ref.backends {
		if !linkedSvcs[be.svcURI] {
			linkedSvcs[be.svcURI] = true
			st.addEdge(frURI, be.svcURI, EdgeK8sIngressBackend, be.detail)
		}
	}
}

func (st *extractState) linkAndCollectForwardingRuleIngresses(
	a *ingestedAsset,
	ingressesByFRName map[string][]gkeIngressRef,
	ingressesBySvc map[string][]*k8sIngressMeta,
	linkedSvcs map[string]bool,
	hosts, paths *[]string,
) {
	for _, ref := range ingressesByFRName[a.projectID+"|"+ShortResourceName(a.uri)] {
		appendIngressHostsAndPaths(ref.meta, hosts, paths)
		st.linkForwardingRuleIngressRef(a.uri, ref, linkedSvcs)
	}
	for _, svcURI := range slices.Sorted(maps.Keys(linkedSvcs)) {
		for _, im := range ingressesBySvc[svcURI] {
			appendIngressHostsAndPaths(im, hosts, paths)
		}
	}
}

func labelsMatchSelector(selector, labels map[string]string) bool {
	if len(selector) == 0 || len(labels) == 0 {
		return false
	}
	for k, want := range selector {
		if got, ok := labels[k]; !ok || got != want {
			return false
		}
	}
	return true
}

func formatSelector(selector map[string]string) string {
	keys := slices.Sorted(maps.Keys(selector))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+selector[k])
	}
	return strings.Join(parts, ",")
}

func formatNEGDetail(paths []string, port string) string {
	var parts []string
	if len(paths) > 0 {
		parts = append(parts, strings.Join(paths, ","))
	}
	if port != "" {
		parts = append(parts, "port:"+port)
	}
	if len(parts) == 0 {
		return "neg"
	}
	return strings.Join(parts, " ")
}
