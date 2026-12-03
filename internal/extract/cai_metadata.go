package extract

import (
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

var (
	wfLineURLHostRe      = regexp.MustCompile(`(?:https?:)?//([a-zA-Z0-9][a-zA-Z0-9.-]+\.[a-zA-Z]{2,})(?:[:/]|$)`)
	wfRunJobPathRe       = regexp.MustCompile(`(?:/(?:locations|namespaces)/[^/\s"']+|["'])/jobs/([a-zA-Z0-9][a-zA-Z0-9_-]*)`)
	wfRunJobFieldRe      = regexp.MustCompile(`(?im)(?:^|[\s,{])["']?job_?id["']?\s*:\s*["']?([a-zA-Z0-9][a-zA-Z0-9_-]*)["']?(?:\s|$|[,}#])`)
	wfRunSvcPathRe       = regexp.MustCompile(`(?:/(?:locations|namespaces)/[^/\s"']+|["'])/services/([a-zA-Z0-9][a-zA-Z0-9_-]*)`)
	wfDataformPathRe     = regexp.MustCompile(`/repositories/([a-zA-Z0-9][a-zA-Z0-9._-]*)`)
	wfDataformFieldRe    = regexp.MustCompile(`(?im)(?:^|[\s,{])["']?repository(?:_?id)?["']?\s*:\s*["']?([a-zA-Z0-9][a-zA-Z0-9._-]*)["']?(?:\s|$|[,}#])`)
	wfBQDatasetFieldRe   = regexp.MustCompile(`(?im)(?:^|[\s,{])["']?dataset_?id["']?\s*:\s*["']?([a-zA-Z_][a-zA-Z0-9_]*)["']?(?:\s|$|[,}#])`)
	wfBQBacktick3PartRe  = regexp.MustCompile("`([a-z0-9][a-z0-9-]*)[.:]([a-zA-Z_][a-zA-Z0-9_]*)\\.[a-zA-Z0-9_$*-]+`")
	wfBQBacktickColonRe  = regexp.MustCompile("`([a-z0-9][a-z0-9-]*):([a-zA-Z_][a-zA-Z0-9_]*)`")
	wfBQBacktick2PartRe  = regexp.MustCompile("`([a-zA-Z0-9_][a-zA-Z0-9_-]*)\\.([a-zA-Z_][a-zA-Z0-9_$*-]*)`")
	wfBQProjDatasetTblRe = regexp.MustCompile(`\b([a-z0-9][a-z0-9-]*[a-z0-9])\.([a-zA-Z_][a-zA-Z0-9_]*)\.(?:[a-zA-Z0-9_]+\*|[a-zA-Z0-9_]+\b)`)
)

func (rec *ingestedAsset) addRef(target, defaultSvc, direction, detail, kind string) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return
	}
	rec.outboundRefs = append(rec.outboundRefs, structuralRef{
		targetURI:  trimmed,
		defaultSvc: defaultSvc,
		direction:  direction,
		detail:     detail,
		kind:       kind,
	})
}

func (rec *ingestedAsset) addOutRef(target, defaultSvc, detail, kind string) {
	rec.addRef(target, defaultSvc, "out", detail, kind)
}

func (rec *ingestedAsset) addInRef(source, defaultSvc, detail, kind string) {
	rec.addRef(source, defaultSvc, "in", detail, kind)
}

type metadataExtractor func(*extractState, *ingestedAsset, *structpb.Struct)

var retainedMetadataExtractors = map[string]metadataExtractor{
	assetTypeNetwork:                                     extractNetworkMetadata,
	assetTypeSubnetwork:                                  extractVPCParentMetadata,
	"compute.googleapis.com/Instance":                    extractComputeInstanceMetadata,
	assetTypeForwardingRule:                              extractForwardingRuleMetadata,
	assetTypeGlobalForwardingRule:                        extractForwardingRuleMetadata,
	"compute.googleapis.com/Router":                      extractRouterMetadata,
	"compute.googleapis.com/VpnGateway":                  extractVPCParentMetadata,
	"compute.googleapis.com/TargetVpnGateway":            extractTargetVpnGatewayMetadata,
	"compute.googleapis.com/InterconnectAttachment":      extractInterconnectMetadata,
	"compute.googleapis.com/ServiceAttachment":           extractServiceAttachmentMetadata,
	assetTypeNetworkAttachment:                           extractNetworkAttachmentMetadata,
	assetTypeGKECluster:                                  extractGKEClusterMetadata,
	"sqladmin.googleapis.com/Instance":                   extractSQLInstanceMetadata,
	"alloydb.googleapis.com/Cluster":                     extractVPCParentMetadata,
	"redis.googleapis.com/Instance":                      extractRedisInstanceMetadata,
	"redis.googleapis.com/Cluster":                       extractRedisClusterMetadata,
	"memcache.googleapis.com/Instance":                   extractMemcacheMetadata,
	"file.googleapis.com/Instance":                       extractFilestoreMetadata,
	assetTypeBuildTrigger:                                extractBuildTriggerMetadata,
	assetTypeRunService:                                  extractCloudRunServiceMetadata,
	assetTypeRunJob:                                      extractCloudRunJobMetadata,
	assetTypeRunWorkerPool:                               extractCloudRunWorkerPoolMetadata,
	assetTypeCloudFunction:                               extractCloudFunctionMetadata,
	"appengine.googleapis.com/Service":                   extractAppEngineServiceMetadata,
	"pubsub.googleapis.com/Subscription":                 extractPubSubSubMetadata,
	"eventarc.googleapis.com/Trigger":                    extractEventarcTriggerMetadata,
	"cloudtasks.googleapis.com/Queue":                    extractCloudTasksQueueMetadata,
	"cloudscheduler.googleapis.com/Job":                  extractSchedulerJobMetadata,
	"workflows.googleapis.com/Workflow":                  extractWorkflowMetadata,
	"storagetransfer.googleapis.com/TransferJob":         extractStorageTransferMetadata,
	"bigquerydatatransfer.googleapis.com/TransferConfig": extractBQDTMetadata,
	"bigqueryconnection.googleapis.com/Connection":       extractBQConnectionMetadata,
	"datastream.googleapis.com/Stream":                   extractDatastreamStreamMetadata,
	"dataproc.googleapis.com/Cluster":                    extractDataprocClusterMetadata,
	"dataproc.googleapis.com/Batch":                      extractDataprocBatchMetadata,
	"metastore.googleapis.com/Service":                   extractMetastoreMetadata,
	"composer.googleapis.com/Environment":                extractComposerMetadata,
	assetTypeDataformRepo:                                extractDataformMetadata,
	"discoveryengine.googleapis.com/Engine":              extractDiscoveryEngineMetadata,
	"discoveryengine.googleapis.com/DataStore":           extractDiscoveryDataStoreMetadata,
	"dialogflow.googleapis.com/Agent":                    extractDialogflowMetadata,
	"aiplatform.googleapis.com/ReasoningEngine":          extractReasoningEngineMetadata,
	assetTypeSecret:                                      extractSecretMetadata,
	assetTypeServiceAccount:                              extractServiceAccountMetadata,
	assetTypeCryptoKey:                                   extractCryptoKeyMetadata,
}

func (st *extractState) extractRetainedMetadata(rec *ingestedAsset, data *structpb.Struct) {
	if kms := getAttrString(rec.attrs, "kms_key_uri"); kms != "" {
		rec.addOutRef(kms, svcCloudKMS, "cmek", "")
	}
	fn, ok := retainedMetadataExtractors[rec.assetType]
	if !ok {
		return
	}
	if data == nil {
		switch rec.assetType {
		case assetTypeCryptoKey, assetTypeServiceAccount, assetTypeBuildTrigger:
			fn(st, rec, nil)
		}
		return
	}
	fn(st, rec, data)
}

func assignNetworkParentURI(rec *ingestedAsset, allowSubnet bool) {
	if allowSubnet {
		if sub := getAttrString(rec.attrs, "subnet"); strings.HasPrefix(sub, "//") {
			rec.parentURI = sub
			return
		}
	}
	if vpc := getAttrString(rec.attrs, "vpc"); strings.HasPrefix(vpc, "//") {
		if rec.parentURI == "" || strings.Contains(rec.parentURI, "/networks/") {
			rec.parentURI = vpc
		}
	}
}

func extractNetworkMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	for _, pVal := range getListField(data, "peerings") {
		if p := pVal.GetStructValue(); p != nil {
			rec.vpcPeerings = append(rec.vpcPeerings, vpcPeeringInfo{
				name:    getStringField(p, "name"),
				network: getStringField(p, "network"),
				state:   getStringField(p, "state"),
			})
		}
	}
}

func extractVPCParentMetadata(_ *extractState, rec *ingestedAsset, _ *structpb.Struct) {
	assignNetworkParentURI(rec, false)
}

func extractTargetVpnGatewayMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, false)
	for _, fr := range getStringListField(data, "forwardingRules") {
		rec.addInRef(fr, svcCompute, "forwarding_rule.target", "")
	}
}

func extractComputeInstanceMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	// Preserve only non-sensitive short structural VM metadata keys (cluster-name, created-by).
	for _, itVal := range getListField(getStructField(data, "metadata"), "items") {
		it := itVal.GetStructValue()
		k := getStringField(it, "key")
		if k == "cluster-name" || k == "created-by" {
			if rec.computeMetadata == nil {
				rec.computeMetadata = make(map[string]string)
			}
			rec.computeMetadata[k] = getStringField(it, "value")
		}
	}
	for _, nicVal := range getListField(data, "networkInterfaces") {
		nic := nicVal.GetStructValue()
		ip := parsePrivateIPv4(getStringField(nic, "networkIP"))
		if ip == "" {
			continue
		}
		netURI := resolveComputeNetworkURI(getStringField(nic, "network"), rec.projectID, st.projIdx)
		subURI := resolveComputeSubnetURI(getStringField(nic, "subnetwork"), rec.projectID, rec.location, st.projIdx)
		if netURI != "" || subURI != "" {
			rec.nicPrivateIPs = append(rec.nicPrivateIPs, nicPrivateIP{
				ip:         ip,
				network:    netURI,
				subnetwork: subURI,
			})
		} else {
			appendUnique(&rec.privateIPs, ip)
		}
	}
	assignNetworkParentURI(rec, true)
}

func extractForwardingRuleMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	if tgt := getStringField(data, "target"); tgt != "" {
		rec.frTarget = CanonicalizeAIP122WithService(tgt, svcCompute, st.projIdx)
	}
	if bs := getStringField(data, "backendService"); bs != "" {
		rec.frBackendSvc = CanonicalizeAIP122WithService(bs, svcCompute, st.projIdx)
	}
	if ip := parsePrivateIPv4(getStringField(data, "IPAddress")); ip != "" {
		scheme := strings.ToUpper(getStringField(data, "loadBalancingScheme"))
		if scheme == "" || strings.HasPrefix(scheme, "INTERNAL") {
			appendUnique(&rec.privateIPs, ip)
		}
	}
}

func extractRouterMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	for _, ifVal := range getListField(data, "interfaces") {
		iface := ifVal.GetStructValue()
		rec.addOutRef(getStringField(iface, "linkedVpnTunnel"), svcCompute, "vpn_tunnel", "")
		rec.addOutRef(getStringField(iface, "linkedInterconnectAttachment"), svcCompute, "router.interconnect", "")
	}
	assignNetworkParentURI(rec, false)
}

func extractInterconnectMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addInRef(getStringField(data, "router"), svcCompute, "router.interconnect", "")
}

func extractServiceAttachmentMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addOutRef(getStringField(data, "targetService"), svcCompute, "psc.target", "")
}

func extractNetworkAttachmentMetadata(_ *extractState, rec *ingestedAsset, _ *structpb.Struct) {
	assignNetworkParentURI(rec, true)
}

func extractGKEClusterMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, true)
	addIGURLs := func(src *structpb.Struct) {
		for _, ig := range getStringListField(src, "instanceGroupUrls") {
			appendUniqueMap(st.gke.clusterIGURLs, rec.uri, CanonicalizeAIP122WithService(ig, svcCompute, st.projIdx))
		}
	}
	addIGURLs(data)
	for _, npVal := range getListField(data, "nodePools") {
		addIGURLs(npVal.GetStructValue())
	}
}

func extractSQLInstanceMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, false)
	rec.addOutRef(getStringField(data, "masterInstanceName"), svcSQLAdmin, "replica_of", "cloudsql")
	for _, ipVal := range getListField(data, "ipAddresses") {
		m := ipVal.GetStructValue()
		typ := strings.ToUpper(getStringField(m, "type"))
		if typ != "" && typ != "PRIVATE" {
			continue
		}
		if ip := parsePrivateIPv4(getStringField(m, "ipAddress")); ip != "" {
			appendUnique(&rec.privateIPs, ip)
		}
	}
}

func extractRedisInstanceMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, false)
	if ip := parsePrivateIPv4(getStringField(data, "host")); ip != "" {
		appendUnique(&rec.privateIPs, ip)
	}
	if ip := parsePrivateIPv4(getStringField(data, "readEndpoint")); ip != "" {
		appendUnique(&rec.privateIPs, ip)
	}
}

func extractRedisClusterMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, false)
	for _, epVal := range getListField(data, "discoveryEndpoints") {
		if ip := parsePrivateIPv4(getStringField(epVal.GetStructValue(), "address")); ip != "" {
			appendUnique(&rec.privateIPs, ip)
		}
	}
}

func extractMemcacheMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, false)
	if ip := parsePrivateIPv4(getStringField(data, "discoveryEndpoint")); ip != "" {
		appendUnique(&rec.privateIPs, ip)
	}
	for _, nVal := range getListField(data, "memcacheNodes") {
		if ip := parsePrivateIPv4(getStringField(nVal.GetStructValue(), "host")); ip != "" {
			appendUnique(&rec.privateIPs, ip)
		}
	}
}

func extractFilestoreMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	assignNetworkParentURI(rec, false)
	for _, nVal := range getListField(data, "networks") {
		for _, rawIP := range getStringListField(nVal.GetStructValue(), "ipAddresses") {
			if ip := parsePrivateIPv4(rawIP); ip != "" {
				appendUnique(&rec.privateIPs, ip)
			}
		}
	}
}

func extractBuildTriggerMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.cbTriggerID = strings.TrimSpace(getStringField(data, "id"))
	if rec.cbTriggerID == "" {
		rec.cbTriggerID = ShortResourceName(rec.uri)
	}
	st.cbTriggers[cbHeapKey{projectID: rec.projectID, triggerID: rec.cbTriggerID}] = rec.uri
	extractCloudBuildTriggerStruct(rec, data, st.projIdx)
}

func extractCloudRunServiceMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	urls := append(
		[]string{getStringField(getStructField(data, "status"), "url"), getStringField(data, "uri")},
		getStringListField(data, "urls")...,
	)
	for _, u := range urls {
		if su := SanitizeURL(u); su != "" {
			appendUnique(&rec.runURLs, su)
		}
	}
	rec.runLatestReady = getStringField(getStructField(data, "status"), "latestReadyRevisionName")
	if rec.runLatestReady == "" {
		rec.runLatestReady = getStringField(data, "latestReadyRevision")
	}
	rec.runTraffic = extractCloudRunTraffic(data)
	extractCloudRunTemplateRefs(rec, getStructField(data, "template"), getStructField(getStructField(data, "spec"), "template"), st.projIdx)
	assignNetworkParentURI(rec, true)
}

func extractCloudRunTraffic(data *structpb.Struct) []runTrafficEntry {
	var trafficVals []*structpb.Value
	switch {
	case len(getListField(getStructField(data, "status"), "traffic")) > 0:
		trafficVals = getListField(getStructField(data, "status"), "traffic")
	case len(getListField(data, "trafficStatuses")) > 0:
		trafficVals = getListField(data, "trafficStatuses")
	default:
		trafficVals = getListField(data, "traffic")
	}
	var out []runTrafficEntry
	for _, tv := range trafficVals {
		tm := tv.GetStructValue()
		pct := getIntField(tm, "percent")
		if tm == nil || pct <= 0 {
			continue
		}
		rName := getStringField(tm, "revisionName")
		if rName == "" {
			rName = getStringField(tm, "revision")
		}
		latest := getBoolValue(tm, "latestRevision") || getStringField(tm, "type") == "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"
		out = append(out, runTrafficEntry{revisionName: rName, latest: latest})
	}
	return out
}

func extractCloudRunTemplateRefs(rec *ingestedAsset, v2Tpl, v1SpecTpl *structpb.Struct, projIdx map[string]string) {
	var csql []string
	targets := podRefTargets{
		projID:           rec.projectID,
		projIdx:          projIdx,
		allowBareSecrets: true,
		envRefs:          &rec.envRefs,
		secretRefs:       &rec.secretRefs,
		cloudSQL:         &csql,
	}
	extractContainerAndInitRefs(v2Tpl, targets)
	collectRunAnnotationRefs(rec, getStructField(v2Tpl, "annotations"), projIdx, &csql)
	if v1SpecTpl != nil {
		extractContainerAndInitRefs(getStructField(v1SpecTpl, "spec"), targets)
		collectRunAnnotationRefs(rec, getStructField(getStructField(v1SpecTpl, "metadata"), "annotations"), projIdx, &csql)
	}
	for _, u := range csql {
		appendUnique(&rec.envRefs, u)
	}
	if conn := getAttrString(rec.attrs, "vpc_connector"); conn != "" {
		rec.addOutRef(resolveVPCConnectorURI(conn, rec.projectID, rec.location, projIdx), svcVPCAccess, "vpc_connector", "")
	}
}

func collectRunAnnotationRefs(rec *ingestedAsset, ann *structpb.Struct, projIdx map[string]string, csql *[]string) {
	if ann == nil {
		return
	}
	for _, inst := range strings.Split(getStringField(ann, "run.googleapis.com/cloudsql-instances"), ",") {
		if uri := cloudSQLConnNameToURI(inst, projIdx); uri != "" {
			appendUnique(csql, uri)
		}
	}
	if conn := getStringField(ann, "run.googleapis.com/vpc-access-connector"); conn != "" {
		rec.addOutRef(resolveVPCConnectorURI(conn, rec.projectID, rec.location, projIdx), svcVPCAccess, "vpc_connector", "")
	}
}

func extractCloudRunJobMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	outer := getStructField(data, "template")
	inner := getStructField(outer, "template")
	execTpl := getStructField(getStructField(data, "spec"), "template")
	taskTpl := getStructField(getStructField(execTpl, "spec"), "template")
	var csql []string
	targets := podRefTargets{
		projID:           rec.projectID,
		projIdx:          st.projIdx,
		allowBareSecrets: true,
		envRefs:          &rec.envRefs,
		secretRefs:       &rec.secretRefs,
		cloudSQL:         &csql,
	}
	extractContainerAndInitRefs(inner, targets)
	collectRunAnnotationRefs(rec, getStructField(outer, "annotations"), st.projIdx, &csql)
	if execTpl != nil {
		collectRunAnnotationRefs(rec, getStructField(getStructField(execTpl, "metadata"), "annotations"), st.projIdx, &csql)
	}
	if taskTpl != nil {
		extractContainerAndInitRefs(getStructField(taskTpl, "spec"), targets)
		collectRunAnnotationRefs(rec, getStructField(getStructField(taskTpl, "metadata"), "annotations"), st.projIdx, &csql)
	}
	for _, u := range csql {
		appendUnique(&rec.envRefs, u)
	}
	if conn := getAttrString(rec.attrs, "vpc_connector"); conn != "" {
		rec.addOutRef(resolveVPCConnectorURI(conn, rec.projectID, rec.location, st.projIdx), svcVPCAccess, "vpc_connector", "")
	}
	assignNetworkParentURI(rec, true)
}

func extractCloudRunWorkerPoolMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	extractCloudRunTemplateRefs(rec, getStructField(data, "template"), getStructField(getStructField(data, "spec"), "template"), st.projIdx)
	assignNetworkParentURI(rec, true)
}

func extractCloudFunctionMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	sc := getStructField(data, "serviceConfig")
	if u := SanitizeURL(getStringField(sc, "uri")); u != "" {
		appendUnique(&rec.runURLs, u)
	}
	if u := SanitizeURL(getStringField(getStructField(data, "httpsTrigger"), "url")); u != "" {
		appendUnique(&rec.runURLs, u)
	}
	extractCloudFunctionEventTrigger(rec, getStructField(data, "eventTrigger"))
	extractEnvMapRefs(getStructField(sc, "environmentVariables"), st.projIdx, &rec.envRefs, &rec.secretRefs)
	extractEnvMapRefs(getStructField(data, "environmentVariables"), st.projIdx, &rec.envRefs, &rec.secretRefs)
	extractCloudFunctionSecrets(rec, sc, st.projIdx)
	extractCloudFunctionSecrets(rec, data, st.projIdx)

	vpcConn := getStringField(sc, "vpcConnector")
	if vpcConn == "" {
		vpcConn = getStringField(data, "vpcConnector")
	}
	if vpcConn != "" {
		rec.addOutRef(resolveVPCConnectorURI(vpcConn, rec.projectID, rec.location, st.projIdx), svcVPCAccess, "vpc_connector", "")
	}
}

func extractCloudFunctionEventTrigger(rec *ingestedAsset, et *structpb.Struct) {
	if et == nil {
		return
	}
	rec.addInRef(getStringField(et, "pubsubTopic"), svcPubSub, "event_trigger", "")
	for _, efVal := range getListField(et, "eventFilters") {
		if ef := efVal.GetStructValue(); ef != nil && getStringField(ef, "attribute") == "bucket" {
			rec.addInRef(getStringField(ef, "value"), svcStorage, "event_trigger", "bucket")
		}
	}
	res := strings.TrimSpace(getStringField(et, "resource"))
	if res == "" {
		return
	}
	eventType := strings.ToLower(getStringField(et, "eventType"))
	switch {
	case strings.Contains(res, "/buckets/") || strings.HasPrefix(eventType, "google.storage."):
		rec.addInRef(res, svcStorage, "event_trigger", "bucket")
	case strings.Contains(res, "/topics/"):
		rec.addInRef(res, svcPubSub, "event_trigger", "")
	case strings.Contains(res, "/databases/"):
		dbRes, _ := truncateBeforeAny(res, "/documents/")
		rec.addInRef(dbRes, svcFirestore, "event_trigger", "")
	default:
		rec.addInRef(res, "", "event_trigger", "")
	}
}

func extractCloudFunctionSecrets(rec *ingestedAsset, container *structpb.Struct, projIdx map[string]string) {
	if container == nil {
		return
	}
	for _, field := range []string{"secretEnvironmentVariables", "secretVolumes"} {
		for _, item := range getListField(container, field) {
			m := item.GetStructValue()
			sec := getStringField(m, "secret")
			if sec == "" {
				continue
			}
			secProj := strings.TrimSpace(getStringField(m, "projectId"))
			if secProj == "" {
				secProj = rec.projectID
			}
			appendUnique(&rec.secretRefs, normalizeSecretRef(sec, secProj, projIdx))
		}
	}
}

func extractAppEngineServiceMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	allocs := getStructField(getStructField(data, "split"), "allocations")
	if allocs == nil {
		return
	}
	rec.aeSplit = make(map[string]float64, len(allocs.GetFields()))
	for verID, v := range allocs.GetFields() {
		if frac := v.GetNumberValue(); frac > 0 {
			rec.aeSplit[verID] = frac
		}
	}
}

func extractPubSubSubMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	if topic := getStringField(data, "topic"); topic != "" && topic != "_deleted-topic_" {
		rec.addInRef(topic, svcPubSub, "subscription", "")
	}
	rec.addOutRef(SanitizeURL(getStringField(getStructField(data, "pushConfig"), "pushEndpoint")), "", "pubsub.push", "http")
	rec.addOutRef(getStringField(getStructField(data, "bigqueryConfig"), "table"), svcBigQuery, "pubsub.bigquery_sink", "bq_dataset")
	rec.addOutRef(getStringField(getStructField(data, "cloudStorageConfig"), "bucket"), svcStorage, "pubsub.gcs_sink", "bucket")
	rec.addOutRef(getStringField(getStructField(data, "deadLetterPolicy"), "deadLetterTopic"), svcPubSub, "dead_letter", "")
}

func extractEventarcTriggerMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addInRef(getStringField(getStructField(getStructField(data, "transport"), "pubsub"), "topic"), svcPubSub, "eventarc.transport", "")
	for _, efVal := range getListField(data, "eventFilters") {
		if ef := efVal.GetStructValue(); ef != nil && getStringField(ef, "attribute") == "bucket" {
			rec.addInRef(getStringField(ef, "value"), svcStorage, "eventarc.bucket", "bucket")
		}
	}
	dst := getStructField(data, "destination")
	if dst == nil {
		return
	}
	extractEventarcCloudRunDest(rec, getStructField(dst, "cloudRun"))
	rec.addOutRef(getStringField(dst, "cloudFunction"), svcCloudFunctions, detailEventarcDest, "")
	rec.addOutRef(getStringField(dst, "workflow"), svcWorkflows, detailEventarcDest, "")
	extractEventarcGKEDest(rec, getStructField(dst, "gke"))
}

func extractEventarcCloudRunDest(rec *ingestedAsset, cr *structpb.Struct) {
	svc := getStringField(cr, "service")
	if svc == "" {
		return
	}
	reg := getStringField(cr, "region")
	if reg == "" {
		reg = rec.location
	}
	if !strings.Contains(svc, "/") && rec.projectID != "" && reg != "" {
		svc = prefixRunProjects + rec.projectID + segLocations + reg + segServices + svc
	}
	rec.addOutRef(svc, svcRun, detailEventarcDest, "")
}

func extractEventarcGKEDest(rec *ingestedAsset, gke *structpb.Struct) {
	cluster := strings.TrimSpace(getStringField(gke, "cluster"))
	if cluster == "" {
		return
	}
	if !strings.Contains(cluster, "/") {
		loc := strings.TrimSpace(getStringField(gke, "location"))
		if loc == "" {
			loc = rec.location
		}
		if rec.projectID != "" && loc != "" {
			cluster = "//container.googleapis.com/projects/" + rec.projectID + segLocations + loc + segClusters + cluster
		}
	}
	rec.addOutRef(cluster, svcContainer, detailEventarcDest, "")
}

func extractCloudTasksQueueMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	if uri := buildCloudTasksHTTPTargetURI(getStructField(getStructField(data, "httpTarget"), "uriOverride")); uri != "" {
		rec.addOutRef(uri, "", "cloudtasks.http", "http")
	}
	aeSvc := strings.TrimSpace(getStringField(getStructField(data, "appEngineRoutingOverride"), "service"))
	if aeSvc == "" {
		aeSvc = strings.TrimSpace(getStringField(getStructField(getStructField(data, "appEngineHttpQueue"), "appEngineRoutingOverride"), "service"))
	}
	if aeSvc != "" && rec.projectID != "" {
		rec.addOutRef("//appengine.googleapis.com/apps/"+rec.projectID+segServices+aeSvc, svcAppEngine, "cloudtasks.appengine", "")
	}
}

func buildCloudTasksHTTPTargetURI(uo *structpb.Struct) string {
	host := strings.TrimSpace(getStringField(uo, "host"))
	if host == "" {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(getStringField(uo, "scheme")))
	if scheme != "http" && scheme != "https" {
		scheme = "https"
	}
	path := strings.TrimSpace(getStringField(getStructField(uo, "pathOverride"), "path"))
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return SanitizeURL(scheme + "://" + host + path)
}

func extractSchedulerJobMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addOutRef(getStringField(getStructField(data, "pubsubTarget"), "topicName"), svcPubSub, "scheduler.pubsub", "")
	rec.addOutRef(SanitizeURL(getStringField(getStructField(data, "httpTarget"), "uri")), "", "scheduler.http", "http")
}

func extractWorkflowMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	sc := getStringField(data, "sourceContents")
	if sc == "" {
		sc = getStringField(data, "source_contents")
	}
	cleanSC := stripYAMLCommentLines(sc)
	if strings.TrimSpace(cleanSC) == "" {
		return
	}
	addExtractedRefs(cleanSC, st.projIdx, &rec.envRefs, &rec.secretRefs)
	extractWorkflowRunRefs(rec, cleanSC)
	extractWorkflowDataformRefs(rec, cleanSC)
	extractWorkflowBQRefs(rec, cleanSC, st.projIdx)
}

func stripYAMLCommentLines(s string) string {
	lines := strings.Split(s, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func lineHasForeignHost(line, expectedSvc string) bool {
	for _, m := range wfLineURLHostRe.FindAllStringSubmatch(line, -1) {
		if normalizeServiceHost(m[1]) != expectedSvc {
			return true
		}
	}
	return false
}

func extractWorkflowRunRefs(rec *ingestedAsset, sc string) {
	if !strings.Contains(sc, "googleapis.run.") && !strings.Contains(sc, svcRun) {
		return
	}
	seenJobs := make(map[string]bool)
	seenSvcs := make(map[string]bool)
	for _, line := range strings.Split(sc, "\n") {
		if lineHasForeignHost(line, svcRun) {
			continue
		}
		for _, m := range wfRunJobPathRe.FindAllStringSubmatch(line, -1) {
			addWorkflowNamedTarget(rec, seenJobs, m[1], "/jobs/", svcRun, "workflow.run_job", "run_job")
		}
		for _, m := range wfRunJobFieldRe.FindAllStringSubmatch(line, -1) {
			addWorkflowNamedTarget(rec, seenJobs, m[1], "/jobs/", svcRun, "workflow.run_job", "run_job")
		}
		for _, m := range wfRunSvcPathRe.FindAllStringSubmatch(line, -1) {
			addWorkflowNamedTarget(rec, seenSvcs, m[1], segServices, svcRun, "workflow.run_service", "run_service")
		}
	}
}

func extractWorkflowDataformRefs(rec *ingestedAsset, sc string) {
	if !strings.Contains(strings.ToLower(sc), "dataform") {
		return
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(sc, "\n") {
		if lineHasForeignHost(line, svcDataform) {
			continue
		}
		for _, m := range wfDataformPathRe.FindAllStringSubmatch(line, -1) {
			addWorkflowNamedTarget(rec, seen, m[1], segRepositories, svcDataform, "workflow.dataform", "dataform_repo")
		}
		for _, m := range wfDataformFieldRe.FindAllStringSubmatch(line, -1) {
			addWorkflowNamedTarget(rec, seen, m[1], segRepositories, svcDataform, "workflow.dataform", "dataform_repo")
		}
	}
}

func addWorkflowNamedTarget(rec *ingestedAsset, seen map[string]bool, name, uriMarker, svc, detail, kind string) {
	if name == "" || seen[name] {
		return
	}
	seen[name] = true
	svcPrefix := "//" + svc + "/"
	suffix := uriMarker + name
	if slices.ContainsFunc(rec.envRefs, func(r string) bool {
		return strings.HasPrefix(r, svcPrefix) && strings.HasSuffix(r, suffix)
	}) {
		return
	}
	rec.addOutRef(name, svc, detail, kind)
}

func extractWorkflowBQRefs(rec *ingestedAsset, sc string, projIdx map[string]string) {
	seen := make(map[string]bool)
	addDS := func(target string) {
		if target == "" || seen[target] {
			return
		}
		seen[target] = true
		rec.addOutRef(target, svcBigQuery, "workflow.bigquery", "bq_dataset")
	}
	addEnv := func(target string) { appendUnique(&rec.envRefs, target) }

	addBQProjDatasetMatches(wfBQBacktick3PartRe, sc, projIdx, addDS)
	addBQProjDatasetMatches(wfBQBacktickColonRe, sc, projIdx, addDS)
	addBQProjDatasetMatches(wfBQProjDatasetTblRe, sc, projIdx, addEnv)
	extractWorkflowBQ2PartAndFieldRefs(sc, projIdx, addDS, addEnv)
}

func addBQProjDatasetMatches(re *regexp.Regexp, sc string, projIdx map[string]string, add func(string)) {
	for _, m := range re.FindAllStringSubmatch(sc, -1) {
		if isValidExtractedBQDataset(m[1], m[2]) {
			add(mapProject(m[1], projIdx) + "." + m[2])
		}
	}
}

func extractWorkflowBQ2PartAndFieldRefs(sc string, projIdx map[string]string, addDS, addEnv func(string)) {
	for _, m := range wfBQBacktick2PartRe.FindAllStringSubmatch(sc, -1) {
		if !strings.ContainsRune(m[1], '-') && isValidExtractedBQDataset("", m[1]) {
			addDS(m[1])
		}
		if !strings.ContainsAny(m[2], "$-*") && isValidExtractedBQDataset(m[1], m[2]) {
			addEnv(mapProject(m[1], projIdx) + "." + m[2])
		}
	}
	for _, m := range wfBQDatasetFieldRe.FindAllStringSubmatch(sc, -1) {
		if isValidExtractedBQDataset("", m[1]) {
			addDS(m[1])
		}
	}
}

func isValidExtractedBQDataset(proj, ds string) bool {
	return proj != "googleapis" && ds != "" && !excludedDatasetSuffixes[strings.ToLower(ds)]
}

func extractDataformMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	if grs := getStructField(data, "gitRemoteSettings"); grs != nil {
		if sec := getStringField(grs, "authenticationTokenSecretVersion"); sec != "" {
			appendUnique(&rec.secretRefs, normalizeSecretRef(sec, rec.projectID, st.projIdx))
		}
		if sshSec := getStringField(getStructField(grs, "sshAuthenticationConfig"), "userPrivateKeySecretVersion"); sshSec != "" {
			appendUnique(&rec.secretRefs, normalizeSecretRef(sshSec, rec.projectID, st.projIdx))
		}
	}
	defDB := getAttrString(rec.attrs, "default_database")
	defSchema := getAttrString(rec.attrs, "default_schema")
	if defSchema != "" {
		dsRef := defSchema
		if defDB != "" {
			dsRef = defDB + "." + defSchema
		}
		rec.addOutRef(dsRef, svcBigQuery, "dataform.default_schema", "bq_dataset")
	} else if defDB != "" {
		appendUnique(&rec.envRefs, flagProjectPrefix+defDB)
	}
}

func extractStorageTransferMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	ts := getStructField(data, "transferSpec")
	rec.addInRef(getStringField(getStructField(ts, "gcsDataSource"), "bucketName"), svcStorage, "transfer.source", "bucket")
	rec.addOutRef(getStringField(getStructField(ts, "gcsDataSink"), "bucketName"), svcStorage, "transfer.sink", "bucket")
	rec.addOutRef(getStringField(getStructField(data, "notificationConfig"), "pubsubTopic"), svcPubSub, "transfer.notification", "")
}

func extractBQDTMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addOutRef(getStringField(data, "destinationDatasetId"), svcBigQuery, "bqdt.destination", "bq_dataset")
	rec.addOutRef(getStringField(data, "notificationPubsubTopic"), svcPubSub, "bqdt.notification", "")
}

func extractBQConnectionMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addOutRef(getStringField(getStructField(data, "cloudSql"), "instanceId"), svcSQLAdmin, "bqconnection.cloudsql", "cloudsql")
	if spDB := getStringField(getStructField(data, "cloudSpanner"), "database"); spDB != "" {
		spURI := CanonicalizeAIP122WithService(spDB, svcSpanner, st.projIdx)
		if parent, ok := truncateBeforeAny(spURI, "/databases/"); ok {
			spURI = parent
		}
		rec.addOutRef(spURI, svcSpanner, "bqconnection.spanner", "")
	}
}

func extractDatastreamStreamMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addInRef(getStringField(getStructField(data, "sourceConfig"), "sourceConnectionProfile"), svcDatastream, "datastream.source", "")
	rec.addOutRef(getStringField(getStructField(data, "destinationConfig"), "destinationConnectionProfile"), svcDatastream, "datastream.dest", "")
	bqDS := getStringField(getStructField(getStructField(getStructField(data, "destinationConfig"), "bigqueryDestinationConfig"), "singleTargetDataset"), "datasetId")
	rec.addOutRef(bqDS, svcBigQuery, "datastream.bigquery", "bq_dataset")
}

func extractDataprocClusterMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	cfg := getStructField(data, "config")
	rec.addOutRef(getStringField(cfg, "configBucket"), svcStorage, "dataproc.config_bucket", "bucket")
	rec.addOutRef(getStringField(cfg, "tempBucket"), svcStorage, "dataproc.temp_bucket", "bucket")
	rec.addOutRef(getStringField(getStructField(cfg, "metastoreConfig"), "dataprocMetastoreService"), "metastore.googleapis.com", "dataproc.metastore", "")
}

func extractDataprocBatchMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	ms := getStringField(getStructField(getStructField(data, "environmentConfig"), "peripheralsConfig"), "metastoreService")
	rec.addOutRef(ms, "metastore.googleapis.com", "dataproc.metastore", "")
}

func extractMetastoreMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.addOutRef(getStringField(data, "artifactGcsUri"), svcStorage, "metastore.artifacts", "bucket")
}

func extractComposerMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	cfg := getStructField(data, "config")
	rec.addOutRef(getStringField(cfg, "gkeCluster"), svcContainer, "composer.gke", "")
	rec.addOutRef(getStringField(cfg, "dagGcsPrefix"), svcStorage, "composer.dags", "bucket")
	extractEnvMapRefs(getStructField(getStructField(cfg, "softwareConfig"), "envVariables"), st.projIdx, &rec.envRefs, &rec.secretRefs)
}

func extractDiscoveryEngineMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	for _, dsID := range getStringListField(data, "dataStoreIds") {
		rec.addOutRef(dsID, svcDiscoveryEngine, "discovery.datastore", "datastore_id")
	}
}

func extractDiscoveryDataStoreMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	for _, u := range getStringListField(getStructField(data, "gcsSource"), "inputUris") {
		rec.addInRef(u, svcStorage, "discovery.source", "bucket")
	}
	if bq := getStructField(data, "bigquerySource"); bq != nil {
		if ds := getStringField(bq, "datasetId"); ds != "" {
			if p := getStringField(bq, "projectId"); p != "" {
				ds = p + "." + ds
			}
			rec.addInRef(ds, svcBigQuery, "discovery.source", "bq_dataset")
		}
	}
}

func extractDialogflowMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	for _, whVal := range getListField(data, "webhooks") {
		u := getStringField(getStructField(whVal.GetStructValue(), "genericWebService"), "uri")
		rec.addOutRef(SanitizeURL(u), "", "dialogflow.webhook", "http")
	}
}

func extractReasoningEngineMetadata(st *extractState, rec *ingestedAsset, data *structpb.Struct) {
	depSpec := getStructField(getStructField(data, "spec"), "deploymentSpec")
	if depSpec == nil {
		return
	}
	for _, eVal := range getListField(depSpec, "env") {
		addExtractedRefs(getStringField(eVal.GetStructValue(), "value"), st.projIdx, &rec.envRefs, &rec.secretRefs)
	}
	for _, seVal := range getListField(depSpec, "secretEnv") {
		if sec := getStringField(getStructField(seVal.GetStructValue(), "secretRef"), "secret"); sec != "" {
			appendUnique(&rec.secretRefs, normalizeSecretRef(sec, rec.projectID, st.projIdx))
		}
	}
}

func extractSecretMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	um := getStructField(getStructField(data, "replication"), "userManaged")
	for _, rVal := range getListField(um, "replicas") {
		if kms := getStringField(getStructField(rVal.GetStructValue(), "customerManagedEncryption"), "kmsKeyName"); kms != "" {
			rec.addOutRef(kms, svcCloudKMS, "cmek", "")
		}
	}
}

func extractServiceAccountMetadata(_ *extractState, rec *ingestedAsset, data *structpb.Struct) {
	rec.saEmail = strings.ToLower(strings.TrimSpace(getStringField(data, "email")))
	if rec.saEmail == "" {
		rec.saEmail = strings.ToLower(ShortResourceName(rec.uri))
	}
	rec.saUniqueID = strings.TrimSpace(getStringField(data, "uniqueId"))
	if rec.saUniqueID == "" {
		rec.saUniqueID = strings.TrimSpace(getStringField(data, "oauth2ClientId"))
	}
}

func extractCryptoKeyMetadata(st *extractState, rec *ingestedAsset, _ *structpb.Struct) {
	if parent, ok := truncateBeforeAny(rec.uri, "/cryptoKeys/"); ok {
		st.addFoldCount(parent, "key_count")
	}
}

func extractCloudBuildTriggerStruct(rec *ingestedAsset, data *structpb.Struct, projIdx map[string]string) {
	if data == nil {
		return
	}
	src := parseCloudBuildTriggerSource(data)
	rec.cbTriggerFilter = src.triggerFilter
	rec.cbRepoHost = src.host
	rec.cbRepoOwner = src.owner
	rec.cbRepoName = src.repo
	if build := getStructField(data, "build"); build != nil {
		rec.cbInlineRefs, rec.cbInlineSecs = extractCloudBuildPayloadRefs(build, projIdx)
	}
}

func extractDisplayName(canonURI, assetType string, data *structpb.Struct) string {
	if isRetainedK8sAssetType(assetType) {
		return extractK8sName(canonURI, data)
	}
	if dn := strings.TrimSpace(getStringField(data, "displayName")); dn != "" {
		return dn
	}
	if n := strings.TrimSpace(getStringField(data, "name")); n != "" {
		if strings.Contains(n, "/") {
			if short := ShortResourceName(n); short != "" {
				return short
			}
		} else {
			return n
		}
	}
	if assetType == assetTypeServiceAccount {
		if em := strings.TrimSpace(getStringField(data, "email")); em != "" {
			return em
		}
	}
	return ShortResourceName(canonURI)
}

func extractAssetLabels(data *structpb.Struct) map[string]string {
	if data == nil {
		return nil
	}
	if l := extractStringMap(getStructField(data, "labels")); len(l) > 0 {
		return l
	}
	if l := extractStringMap(getStructField(getStructField(data, "metadata"), "labels")); len(l) > 0 {
		return l
	}
	if l := extractStringMap(getStructField(data, "resourceLabels")); len(l) > 0 {
		return l
	}
	return extractStringMap(getStructField(getStructField(data, "settings"), "userLabels"))
}
