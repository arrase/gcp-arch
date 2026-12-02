package extract

import (
	"encoding/json"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

type attrProjector struct {
	attrs   map[string]any
	projID  string
	projIdx map[string]string
	region  string
}

func (p *attrProjector) setStr(k, v string) {
	if v = strings.TrimSpace(v); v != "" {
		p.attrs[k] = v
	}
}

func (p *attrProjector) setBool(k string, v bool) {
	if v {
		p.attrs[k] = true
	}
}

func (p *attrProjector) setInt(k string, v int) {
	if v > 0 {
		p.attrs[k] = v
	}
}

func (p *attrProjector) setURI(k, raw, defaultSvc string) {
	if raw = strings.TrimSpace(raw); raw == "" {
		return
	}
	if defaultSvc == svcCompute && k == "subnet" {
		if uri := resolveComputeSubnetURI(raw, p.projID, p.region, p.projIdx); uri != "" {
			p.attrs[k] = uri
		} else {
			p.attrs[k] = raw
		}
		return
	}
	if defaultSvc == svcCompute && k == "vpc" {
		if uri := resolveComputeNetworkURI(raw, p.projID, p.projIdx); uri != "" {
			p.attrs[k] = uri
		}
		return
	}
	if defaultSvc == svcVPCAccess && k == "vpc_connector" {
		if uri := resolveVPCConnectorURI(raw, p.projID, p.region, p.projIdx); uri != "" {
			p.attrs[k] = uri
		}
		return
	}
	if canon := CanonicalizeAIP122WithService(raw, defaultSvc, p.projIdx); canon != "" {
		p.attrs[k] = canon
	}
}

func (p *attrProjector) setFirstNICNetwork(parent *structpb.Struct) {
	for _, nicVal := range getListField(parent, "networkInterfaces") {
		if nic := nicVal.GetStructValue(); nic != nil {
			p.setURI("vpc", getStringField(nic, "network"), svcCompute)
			p.setURI("subnet", getStringField(nic, "subnetwork"), svcCompute)
			return
		}
	}
}

func (p *attrProjector) setServiceAccount(raw string) {
	p.setStr("service_account", normalizeServiceAccountEmail(raw, p.projID, p.projIdx))
}

func (p *attrProjector) applyRunVPCAndAnnotations(vpc, ann *structpb.Struct) {
	if vpc != nil {
		p.setURI("vpc_connector", getStringField(vpc, "connector"), svcVPCAccess)
		p.setFirstNICNetwork(vpc)
	}
	if ann == nil {
		return
	}
	if _, has := p.attrs["vpc_connector"]; !has {
		p.setURI("vpc_connector", getStringField(ann, "run.googleapis.com/vpc-access-connector"), svcVPCAccess)
	}
	netRaw, subRaw := parseRunNetworkInterfacesAnnotation(getStringField(ann, "run.googleapis.com/network-interfaces"))
	if _, has := p.attrs["vpc"]; !has {
		p.setURI("vpc", netRaw, svcCompute)
	}
	if _, has := p.attrs["subnet"]; !has {
		p.setURI("subnet", subRaw, svcCompute)
	}
}

func parseRunNetworkInterfacesAnnotation(raw string) (network, subnetwork string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	var nics []struct {
		Network    string `json:"network"`
		Subnetwork string `json:"subnetwork"`
	}
	if err := json.Unmarshal([]byte(s), &nics); err != nil {
		return "", ""
	}
	for _, nic := range nics {
		netName := strings.TrimSpace(nic.Network)
		subName := strings.TrimSpace(nic.Subnetwork)
		if netName != "" || subName != "" {
			return netName, subName
		}
	}
	return "", ""
}

type attrProjectorFn func(p *attrProjector, data *structpb.Struct)

var assetAttrProjectors = map[string]attrProjectorFn{
	assetTypeNetwork:                                     projectComputeNetworkAttrs,
	assetTypeSubnetwork:                                  projectComputeSubnetworkAttrs,
	"compute.googleapis.com/Instance":                    projectComputeInstanceAttrs,
	"compute.googleapis.com/InstanceGroupManager":        projectComputeIGMAttrs,
	assetTypeForwardingRule:                              projectForwardingRuleAttrs,
	assetTypeGlobalForwardingRule:                        projectForwardingRuleAttrs,
	"compute.googleapis.com/Router":                      projectComputeRouterAttrs,
	"compute.googleapis.com/VpnGateway":                  projectComputeVPCOnlyAttr,
	"compute.googleapis.com/TargetVpnGateway":            projectTargetVpnGatewayAttrs,
	"compute.googleapis.com/InterconnectAttachment":      projectInterconnectAttrs,
	"compute.googleapis.com/ServiceAttachment":           projectServiceAttachmentAttrs,
	assetTypeNetworkAttachment:                           projectNetworkAttachmentAttrs,
	assetTypeGKECluster:                                  projectGKEClusterAttrs,
	"apps.k8s.io/Deployment":                             projectK8sWorkloadAttrs,
	"apps.k8s.io/StatefulSet":                            projectK8sWorkloadAttrs,
	"apps.k8s.io/DaemonSet":                              projectK8sWorkloadAttrs,
	"batch.k8s.io/CronJob":                               projectK8sCronJobAttrs,
	"batch.k8s.io/Job":                                   projectK8sJobAttrs,
	"k8s.io/Service":                                     projectK8sServiceAttrs,
	"networking.k8s.io/Ingress":                          projectK8sIngressAttrs,
	"sqladmin.googleapis.com/Instance":                   projectCloudSQLAttrs,
	"alloydb.googleapis.com/Cluster":                     projectAlloyDBAttrs,
	"spanner.googleapis.com/Instance":                    projectSpannerAttrs,
	"firestore.googleapis.com/Database":                  projectFirestoreAttrs,
	"bigtableadmin.googleapis.com/Instance":              projectBigtableAttrs,
	"redis.googleapis.com/Instance":                      projectRedisInstanceAttrs,
	"redis.googleapis.com/Cluster":                       projectRedisClusterAttrs,
	"memcache.googleapis.com/Instance":                   projectMemcacheAttrs,
	assetTypeBucket:                                      projectGCSBucketAttrs,
	"file.googleapis.com/Instance":                       projectFilestoreAttrs,
	"netapp.googleapis.com/StoragePool":                  projectNetAppAttrs,
	"bigquery.googleapis.com/Dataset":                    projectBQDatasetAttrs,
	"bigqueryconnection.googleapis.com/Connection":       projectBQConnectionAttrs,
	"bigquerydatatransfer.googleapis.com/TransferConfig": projectBQTransferAttrs,
	"artifactregistry.googleapis.com/Repository":         projectArtifactRegistryAttrs,
	assetTypeBuildTrigger:                                projectCloudBuildTriggerAttrs,
	"clouddeploy.googleapis.com/DeliveryPipeline":        projectCloudDeployAttrs,
	assetTypeRunService:                                  projectCloudRunServiceAttrs,
	assetTypeRunJob:                                      projectCloudRunJobAttrs,
	assetTypeRunWorkerPool:                               projectCloudRunTemplateAttrs,
	assetTypeCloudFunction:                               projectCloudFunctionAttrs,
	"appengine.googleapis.com/Service":                   projectAppEngineAttrs,
	"batch.googleapis.com/Job":                           projectBatchJobAttrs,
	"pubsub.googleapis.com/Topic":                        projectPubSubTopicAttrs,
	"pubsub.googleapis.com/Subscription":                 projectPubSubSubAttrs,
	"managedkafka.googleapis.com/Cluster":                projectManagedKafkaAttrs,
	"eventarc.googleapis.com/Trigger":                    projectEventarcTriggerAttrs,
	"cloudtasks.googleapis.com/Queue":                    projectCloudTasksQueueAttrs,
	"cloudscheduler.googleapis.com/Job":                  projectSchedulerJobAttrs,
	"workflows.googleapis.com/Workflow":                  projectWorkflowAttrs,
	"dataflow.googleapis.com/Job":                        projectDataflowJobAttrs,
	"datastream.googleapis.com/Stream":                   projectStateOnlyAttr,
	"dataproc.googleapis.com/Cluster":                    projectDataprocClusterAttrs,
	"dataproc.googleapis.com/Batch":                      projectDataprocBatchAttrs,
	"metastore.googleapis.com/Service":                   projectMetastoreAttrs,
	"composer.googleapis.com/Environment":                projectComposerAttrs,
	assetTypeDataformRepo:                                projectDataformAttrs,
	"dataplex.googleapis.com/Lake":                       projectStateOnlyAttr,
	"datafusion.googleapis.com/Instance":                 projectDataFusionAttrs,
	"looker.googleapis.com/Instance":                     projectLookerAttrs,
	"dns.googleapis.com/ManagedZone":                     projectDNSZoneAttrs,
	"vpcaccess.googleapis.com/Connector":                 projectVPCConnectorAttrs,
	"apigateway.googleapis.com/Gateway":                  projectAPIGatewayAttrs,
	"apigee.googleapis.com/Organization":                 projectApigeeAttrs,
	"aiplatform.googleapis.com/Endpoint":                 projectVertexEndpointAttrs,
	"aiplatform.googleapis.com/IndexEndpoint":            projectVertexIndexEndpointAttrs,
	"aiplatform.googleapis.com/ReasoningEngine":          projectVertexReasoningEngineAttrs,
	"aiplatform.googleapis.com/FeatureOnlineStore":       projectStateOnlyAttr,
	"discoveryengine.googleapis.com/Engine":              projectDiscoveryEngineAttrs,
	"discoveryengine.googleapis.com/DataStore":           projectDiscoveryDataStoreAttrs,
	"dialogflow.googleapis.com/Agent":                    projectDialogflowAttrs,
	"documentai.googleapis.com/Processor":                projectDocumentAIAttrs,
	assetTypeServiceAccount:                              projectServiceAccountAttrs,
	assetTypeSecret:                                      projectSecretAttrs,
	assetTypeCryptoKey:                                   projectCryptoKeyAttrs,
	assetTypeLogBucket:                                   projectLogBucketAttrs,
	"monitoring.googleapis.com/AlertPolicy":              projectAlertPolicyAttrs,
}

// ProjectAttributes constructs FactResource.Attributes strictly from a per-asset_type
// metadata allowlist. Raw CAI resource data maps are never forwarded, and sensitive keys
// (env, args, command, script, ConfigMap data, last-applied-configuration, etc.) can never appear.
func ProjectAttributes(assetType string, data *structpb.Struct, projID string, projIdx map[string]string) map[string]any {
	if data == nil {
		return nil
	}
	fn, ok := assetAttrProjectors[assetType]
	if !ok {
		return nil
	}
	region := RegionFromLocation(getStringField(data, "region"))
	if region == "" {
		region = RegionFromLocation(getStringField(data, "location"))
	}
	if region == "" {
		region = RegionFromLocation(getStringField(data, "zone"))
	}
	p := &attrProjector{
		attrs:   make(map[string]any),
		projID:  projID,
		projIdx: projIdx,
		region:  region,
	}
	fn(p, data)
	if len(p.attrs) == 0 {
		return nil
	}
	return p.attrs
}

func projectComputeNetworkAttrs(p *attrProjector, data *structpb.Struct) {
	if rc := getStructField(data, "routingConfig"); rc != nil {
		p.setStr("routing_mode", getStringField(rc, "routingMode"))
	}
	if v, ok := getBoolField(data, "autoCreateSubnetworks"); ok {
		p.attrs["auto_create_subnetworks"] = v
	}
}

func projectComputeSubnetworkAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("cidr", getStringField(data, "ipCidrRange"))
	p.setStr("purpose", getStringField(data, "purpose"))
	p.setBool("private_ip_google_access", getBoolValue(data, "privateIpGoogleAccess"))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
}

func projectComputeInstanceAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("machine_type", ShortResourceName(getStringField(data, "machineType")))
	p.setStr("zone", ShortResourceName(getStringField(data, "zone")))
	for _, nicVal := range getListField(data, "networkInterfaces") {
		if nic := nicVal.GetStructValue(); nic != nil {
			p.setStr("private_ip", getStringField(nic, "networkIP"))
			p.setURI("vpc", getStringField(nic, "network"), svcCompute)
			p.setURI("subnet", getStringField(nic, "subnetwork"), svcCompute)
			break
		}
	}
	for _, saVal := range getListField(data, "serviceAccounts") {
		if sa := saVal.GetStructValue(); sa != nil {
			if email := getStringField(sa, "email"); email != "" {
				p.setServiceAccount(email)
				break
			}
		}
	}
	for _, dVal := range getListField(data, "disks") {
		if d := dVal.GetStructValue(); d != nil {
			if kms := getStringField(getStructField(d, "diskEncryptionKey"), "kmsKeyName"); kms != "" {
				p.setURI("kms_key_uri", kms, svcCloudKMS)
				break
			}
		}
	}
}

func projectComputeIGMAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("target_size", getIntField(data, "targetSize"))
	p.setStr("base_instance_name", getStringField(data, "baseInstanceName"))
}

func projectForwardingRuleAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("ip_address", getStringField(data, "IPAddress"))
	p.setStr("port_range", getStringField(data, "portRange"))
	p.setStr("ip_protocol", getStringField(data, "IPProtocol"))
	p.setStr("load_balancing_scheme", getStringField(data, "loadBalancingScheme"))
	if tgt := strings.TrimSpace(getStringField(data, "target")); tgt != "" {
		if strings.Contains(tgt, "/") {
			p.setURI("target", tgt, svcCompute)
		} else {
			p.setStr("target", tgt)
		}
	}
	if ports := getStringListField(data, "ports"); len(ports) > 0 {
		slices.Sort(ports)
		p.attrs["ports"] = ports
	}
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	p.setURI("subnet", getStringField(data, "subnetwork"), svcCompute)
}

func projectComputeRouterAttrs(p *attrProjector, data *structpb.Struct) {
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	p.setInt("nat_count", len(getListField(data, "nats")))
	if bgp := getStructField(data, "bgp"); bgp != nil {
		p.setInt("bgp_asn", getIntField(bgp, "asn"))
	}
}

func projectComputeVPCOnlyAttr(p *attrProjector, data *structpb.Struct) {
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
}

func projectTargetVpnGatewayAttrs(p *attrProjector, data *structpb.Struct) {
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	p.setStr("region", ShortResourceName(getStringField(data, "region")))
}

func projectInterconnectAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("type", getStringField(data, "type"))
	p.setStr("bandwidth", getStringField(data, "bandwidth"))
	p.setInt("vlan_tag", getIntField(data, "vlanTag8021q"))
}

func projectServiceAttachmentAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("connection_preference", getStringField(data, "connectionPreference"))
	p.setBool("enable_proxy_protocol", getBoolValue(data, "enableProxyProtocol"))
}

func projectNetworkAttachmentAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("connection_preference", getStringField(data, "connectionPreference"))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	if subs := getStringListField(data, "subnetworks"); len(subs) > 0 {
		p.setURI("subnet", subs[0], svcCompute)
	} else {
		p.setURI("subnet", getStringField(data, "subnetwork"), svcCompute)
	}
}

func projectGKEClusterAttrs(p *attrProjector, data *structpb.Struct) {
	if getBoolValue(getStructField(data, "autopilot"), "enabled") {
		p.attrs["mode"] = "Autopilot"
	} else {
		p.attrs["mode"] = "Standard"
	}
	p.setBool("private_nodes", getBoolValue(getStructField(data, "privateClusterConfig"), "enablePrivateNodes"))
	p.setStr("release_channel", getStringField(getStructField(data, "releaseChannel"), "channel"))
	nc := getStructField(data, "networkConfig")
	netRaw := getStringField(nc, "network")
	if netRaw == "" {
		netRaw = getStringField(data, "network")
	}
	subRaw := getStringField(nc, "subnetwork")
	if subRaw == "" {
		subRaw = getStringField(data, "subnetwork")
	}
	p.setURI("vpc", netRaw, svcCompute)
	p.setURI("subnet", subRaw, svcCompute)
	p.setURI("kms_key_uri", getStringField(getStructField(data, "databaseEncryption"), "keyName"), svcCloudKMS)
	p.setStr("workload_pool", getStringField(getStructField(data, "workloadIdentityConfig"), "workloadPool"))
	p.setInt("node_pool_count", len(getListField(data, "nodePools")))
}

func projectK8sWorkloadAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("namespace", getStringField(getStructField(data, "metadata"), "namespace"))
	spec := getStructField(data, "spec")
	p.setInt("replicas", getIntField(spec, "replicas"))
	if podSpec := getStructField(getStructField(spec, "template"), "spec"); podSpec != nil {
		p.setStr("k8s_service_account", getStringField(podSpec, "serviceAccountName"))
	}
}

func projectK8sCronJobAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("namespace", getStringField(getStructField(data, "metadata"), "namespace"))
	spec := getStructField(data, "spec")
	p.setStr("schedule", getStringField(spec, "schedule"))
	if jt := getStructField(spec, "jobTemplate"); jt != nil {
		if podSpec := getStructField(getStructField(getStructField(jt, "spec"), "template"), "spec"); podSpec != nil {
			p.setStr("k8s_service_account", getStringField(podSpec, "serviceAccountName"))
		}
	}
}

func projectK8sJobAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("namespace", getStringField(getStructField(data, "metadata"), "namespace"))
	spec := getStructField(data, "spec")
	p.setInt("completions", getIntField(spec, "completions"))
	if podSpec := getStructField(getStructField(spec, "template"), "spec"); podSpec != nil {
		p.setStr("k8s_service_account", getStringField(podSpec, "serviceAccountName"))
	}
}

func projectK8sServiceAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("namespace", getStringField(getStructField(data, "metadata"), "namespace"))
	spec := getStructField(data, "spec")
	p.setStr("service_type", getStringField(spec, "type"))
	p.setStr("cluster_ip", getStringField(spec, "clusterIP"))
	var ports []int
	for _, pVal := range getListField(spec, "ports") {
		if portObj := pVal.GetStructValue(); portObj != nil {
			if port := getIntField(portObj, "port"); port > 0 {
				ports = append(ports, port)
			}
		}
	}
	if len(ports) > 0 {
		slices.Sort(ports)
		p.attrs["ports"] = ports
	}
}

func projectK8sIngressAttrs(p *attrProjector, data *structpb.Struct) {
	meta := getStructField(data, "metadata")
	p.setStr("namespace", getStringField(meta, "namespace"))
	ic := getStringField(getStructField(data, "spec"), "ingressClassName")
	if ic == "" {
		ic = getStringField(getStructField(meta, "annotations"), "kubernetes.io/ingress.class")
	}
	p.setStr("ingress_class", ic)
}

func projectCloudSQLAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("database_version", getStringField(data, "databaseVersion"))
	settings := getStructField(data, "settings")
	p.setStr("tier", getStringField(settings, "tier"))
	p.setStr("availability_type", getStringField(settings, "availabilityType"))
	ipCfg := getStructField(settings, "ipConfiguration")
	p.setURI("vpc", getStringField(ipCfg, "privateNetwork"), svcCompute)
	if v, ok := getBoolField(ipCfg, "ipv4Enabled"); ok && v {
		p.attrs["public_ip_enabled"] = true
	}
	for _, ipVal := range getListField(data, "ipAddresses") {
		m := ipVal.GetStructValue()
		if m == nil {
			continue
		}
		typ := strings.ToUpper(getStringField(m, "type"))
		if typ == "" || typ == "PRIVATE" {
			if ip := parsePrivateIPv4(getStringField(m, "ipAddress")); ip != "" {
				p.attrs["private_ip"] = ip
				break
			}
		}
	}
	p.setURI("kms_key_uri", getStringField(getStructField(data, "diskEncryptionConfiguration"), "kmsKeyName"), svcCloudKMS)
}

func projectAlloyDBAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("database_version", getStringField(data, "databaseVersion"))
	netRaw := getStringField(getStructField(data, "networkConfig"), "network")
	if netRaw == "" {
		netRaw = getStringField(data, "network")
	}
	p.setURI("vpc", netRaw, svcCompute)
	p.setURI("kms_key_uri", getStringField(getStructField(data, "encryptionConfig"), "kmsKeyName"), svcCloudKMS)
}

func projectSpannerAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("node_count", getIntField(data, "nodeCount"))
	p.setInt("processing_units", getIntField(data, "processingUnits"))
	p.setStr("config", ShortResourceName(getStringField(data, "config")))
}

func projectFirestoreAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("database_type", getStringField(data, "type"))
	p.setStr("concurrency_mode", getStringField(data, "concurrencyMode"))
	p.setURI("kms_key_uri", getStringField(getStructField(data, "cmekConfig"), "kmsKeyName"), svcCloudKMS)
}

func projectBigtableAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("instance_type", getStringField(data, "type"))
}

func projectRedisInstanceAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("tier", getStringField(data, "tier"))
	p.setInt("memory_size_gb", getIntField(data, "memorySizeGb"))
	p.setStr("redis_version", getStringField(data, "redisVersion"))
	p.setStr("private_ip", parsePrivateIPv4(getStringField(data, "host")))
	p.setInt("port", getIntField(data, "port"))
	p.setURI("vpc", getStringField(data, "authorizedNetwork"), svcCompute)
	p.setURI("kms_key_uri", getStringField(data, "customerManagedKey"), svcCloudKMS)
}

func projectRedisClusterAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("shard_count", getIntField(data, "shardCount"))
	p.setStr("node_type", getStringField(data, "nodeType"))
	for _, pcVal := range getListField(data, "pscConfigs") {
		if pc := pcVal.GetStructValue(); pc != nil {
			p.setURI("vpc", getStringField(pc, "network"), svcCompute)
			return
		}
	}
}

func projectMemcacheAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("node_count", getIntField(data, "nodeCount"))
	if nc := getStructField(data, "nodeConfig"); nc != nil {
		p.setInt("memory_size_mb", getIntField(nc, "memorySizeMb"))
	}
	p.setURI("vpc", getStringField(data, "authorizedNetwork"), svcCompute)
}

func projectGCSBucketAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("storage_class", getStringField(data, "storageClass"))
	p.setStr("location_type", getStringField(data, "locationType"))
	if iamCfg := getStructField(data, "iamConfiguration"); iamCfg != nil {
		p.setBool("uniform_bucket_level_access", getBoolValue(getStructField(iamCfg, "uniformBucketLevelAccess"), "enabled"))
	}
	p.setURI("kms_key_uri", getStringField(getStructField(data, "encryption"), "defaultKmsKeyName"), svcCloudKMS)
}

func projectFilestoreAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("tier", getStringField(data, "tier"))
	for _, nVal := range getListField(data, "networks") {
		if n := nVal.GetStructValue(); n != nil {
			p.setURI("vpc", getStringField(n, "network"), svcCompute)
			if ips := getStringListField(n, "ipAddresses"); len(ips) > 0 {
				p.setStr("private_ip", parsePrivateIPv4(ips[0]))
			}
			break
		}
	}
	p.setURI("kms_key_uri", getStringField(data, "kmsKeyName"), svcCloudKMS)
}

func projectNetAppAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("service_level", getStringField(data, "serviceLevel"))
	p.setInt("capacity_gib", getIntField(data, "capacityGib"))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	p.setURI("kms_key_uri", getStringField(data, "kmsConfig"), svcNetApp)
}

func projectBQDatasetAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("location", getStringField(data, "location"))
	p.setURI("kms_key_uri", getStringField(getStructField(data, "defaultEncryptionConfiguration"), "kmsKeyName"), svcCloudKMS)
}

func projectBQConnectionAttrs(p *attrProjector, data *structpb.Struct) {
	switch {
	case getStructField(data, "cloudSql") != nil:
		p.attrs["connection_type"] = "cloud_sql"
	case getStructField(data, "cloudSpanner") != nil:
		p.attrs["connection_type"] = "cloud_spanner"
	case getStructField(data, "cloudResource") != nil:
		p.attrs["connection_type"] = "cloud_resource"
	}
}

func projectBQTransferAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("data_source_id", getStringField(data, "dataSourceId"))
	p.setStr("schedule", getStringField(data, "schedule"))
}

func projectArtifactRegistryAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("format", getStringField(data, "format"))
	p.setStr("mode", getStringField(data, "mode"))
	p.setURI("kms_key_uri", getStringField(data, "kmsKeyName"), svcCloudKMS)
}

func projectCloudBuildTriggerAttrs(p *attrProjector, data *structpb.Struct) {
	src := parseCloudBuildTriggerSource(data)
	p.setStr("repo_url", src.repoURL)
	p.setStr("trigger_filter", src.triggerFilter)
	p.setStr("filename", getStringField(data, "filename"))
	p.setServiceAccount(getStringField(data, "serviceAccount"))
	p.setBool("disabled", getBoolValue(data, "disabled"))
}

func projectCloudDeployAttrs(p *attrProjector, data *structpb.Struct) {
	p.setBool("suspended", getBoolValue(data, "suspended"))
}

func projectCloudRunTemplateAttrs(p *attrProjector, data *structpb.Struct) {
	tpl := getStructField(data, "template")
	specTpl := getStructField(getStructField(data, "spec"), "template")
	sa := getStringField(tpl, "serviceAccount")
	if sa == "" {
		sa = getStringField(getStructField(specTpl, "spec"), "serviceAccountName")
	}
	p.setServiceAccount(sa)
	p.setURI("kms_key_uri", getStringField(tpl, "encryptionKey"), svcCloudKMS)
	p.applyRunVPCAndAnnotations(getStructField(tpl, "vpcAccess"), getStructField(tpl, "annotations"))
	p.applyRunVPCAndAnnotations(nil, getStructField(getStructField(specTpl, "metadata"), "annotations"))
}

func projectCloudRunServiceAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("ingress", getStringField(data, "ingress"))
	u := getStringField(data, "uri")
	if u == "" {
		u = getStringField(getStructField(data, "status"), "url")
	}
	p.setStr("url", SanitizeURL(u))
	projectCloudRunTemplateAttrs(p, data)
}

func projectCloudRunJobAttrs(p *attrProjector, data *structpb.Struct) {
	outer := getStructField(data, "template")
	inner := getStructField(outer, "template")
	execTpl := getStructField(getStructField(data, "spec"), "template")
	taskTpl := getStructField(getStructField(execTpl, "spec"), "template")
	sa := getStringField(inner, "serviceAccount")
	if sa == "" {
		sa = getStringField(getStructField(taskTpl, "spec"), "serviceAccountName")
	}
	p.setServiceAccount(sa)
	p.setURI("kms_key_uri", getStringField(inner, "encryptionKey"), svcCloudKMS)
	p.applyRunVPCAndAnnotations(getStructField(inner, "vpcAccess"), getStructField(outer, "annotations"))
	p.applyRunVPCAndAnnotations(nil, getStructField(getStructField(execTpl, "metadata"), "annotations"))
	p.applyRunVPCAndAnnotations(nil, getStructField(getStructField(taskTpl, "metadata"), "annotations"))
}

func projectCloudFunctionAttrs(p *attrProjector, data *structpb.Struct) {
	bc := getStructField(data, "buildConfig")
	sc := getStructField(data, "serviceConfig")
	rt := getStringField(bc, "runtime")
	if rt == "" {
		rt = getStringField(data, "runtime")
	}
	p.setStr("runtime", rt)
	ep := getStringField(bc, "entryPoint")
	if ep == "" {
		ep = getStringField(data, "entryPoint")
	}
	p.setStr("entry_point", ep)
	u := getStringField(sc, "uri")
	if u == "" {
		u = getStringField(getStructField(data, "httpsTrigger"), "url")
	}
	p.setStr("url", SanitizeURL(u))
	ingress := getStringField(sc, "ingressSettings")
	if ingress == "" {
		ingress = getStringField(data, "ingressSettings")
	}
	p.setStr("ingress", ingress)
	sa := getStringField(sc, "serviceAccountEmail")
	if sa == "" {
		sa = getStringField(data, "serviceAccountEmail")
	}
	p.setServiceAccount(sa)
	vpcConn := getStringField(sc, "vpcConnector")
	if vpcConn == "" {
		vpcConn = getStringField(data, "vpcConnector")
	}
	p.setURI("vpc_connector", vpcConn, svcVPCAccess)
	p.setURI("kms_key_uri", getStringField(data, "kmsKeyName"), svcCloudKMS)
}

func projectAppEngineAttrs(p *attrProjector, data *structpb.Struct) {
	p.setServiceAccount(getStringField(data, "serviceAccount"))
}

func projectBatchJobAttrs(p *attrProjector, data *structpb.Struct) {
	ap := getStructField(data, "allocationPolicy")
	p.setServiceAccount(getStringField(getStructField(ap, "serviceAccount"), "email"))
	if net := getStructField(ap, "network"); net != nil {
		p.setFirstNICNetwork(net)
	}
}

func projectPubSubTopicAttrs(p *attrProjector, data *structpb.Struct) {
	p.setURI("kms_key_uri", getStringField(data, "kmsKeyName"), svcCloudKMS)
}

func projectPubSubSubAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("push_endpoint", SanitizeURL(getStringField(getStructField(data, "pushConfig"), "pushEndpoint")))
	p.setInt("ack_deadline_seconds", getIntField(data, "ackDeadlineSeconds"))
}

func projectManagedKafkaAttrs(p *attrProjector, data *structpb.Struct) {
	if capCfg := getStructField(data, "capacityConfig"); capCfg != nil {
		p.setInt("vcpu_count", getIntField(capCfg, "vcpuCount"))
	}
	p.setURI("kms_key_uri", getStringField(getStructField(data, "gcpConfig"), "kmsKey"), svcCloudKMS)
}

func projectEventarcTriggerAttrs(p *attrProjector, data *structpb.Struct) {
	p.setServiceAccount(getStringField(data, "serviceAccount"))
	for _, efVal := range getListField(data, "eventFilters") {
		if ef := efVal.GetStructValue(); ef != nil && getStringField(ef, "attribute") == "type" {
			p.setStr("event_type", getStringField(ef, "value"))
			return
		}
	}
}

func projectStateOnlyAttr(p *attrProjector, data *structpb.Struct) {
	p.setStr("state", getStringField(data, "state"))
}

func projectCloudTasksQueueAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("state", getStringField(data, "state"))
	projectHTTPTargetServiceAccount(p, data)
}

func projectSchedulerJobAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("schedule", getStringField(data, "schedule"))
	p.setStr("state", getStringField(data, "state"))
	projectHTTPTargetServiceAccount(p, data)
}

func projectHTTPTargetServiceAccount(p *attrProjector, data *structpb.Struct) {
	ht := getStructField(data, "httpTarget")
	if ht == nil {
		return
	}
	sa := getStringField(getStructField(ht, "oidcToken"), "serviceAccountEmail")
	if sa == "" {
		sa = getStringField(getStructField(ht, "oauthToken"), "serviceAccountEmail")
	}
	p.setServiceAccount(sa)
}

func projectWorkflowAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("state", getStringField(data, "state"))
	p.setServiceAccount(getStringField(data, "serviceAccount"))
	p.setURI("kms_key_uri", getStringField(data, "cryptoKeyName"), svcCloudKMS)
}

func projectDataflowJobAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("job_type", getStringField(data, "type"))
	p.setStr("state", getStringField(data, "currentState"))
	p.setServiceAccount(getStringField(getStructField(data, "environment"), "serviceAccountEmail"))
}

func projectDataprocClusterAttrs(p *attrProjector, data *structpb.Struct) {
	cfg := getStructField(data, "config")
	gce := getStructField(cfg, "gceClusterConfig")
	p.setURI("vpc", getStringField(gce, "networkUri"), svcCompute)
	p.setURI("subnet", getStringField(gce, "subnetworkUri"), svcCompute)
	p.setServiceAccount(getStringField(gce, "serviceAccount"))
	p.setURI("kms_key_uri", getStringField(getStructField(cfg, "encryptionConfig"), "gcePdKmsKeyName"), svcCloudKMS)
}

func projectDataprocBatchAttrs(p *attrProjector, data *structpb.Struct) {
	ec := getStructField(getStructField(data, "environmentConfig"), "executionConfig")
	p.setURI("vpc", getStringField(ec, "networkUri"), svcCompute)
	p.setURI("subnet", getStringField(ec, "subnetworkUri"), svcCompute)
	p.setServiceAccount(getStringField(ec, "serviceAccount"))
}

func projectMetastoreAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("tier", getStringField(data, "tier"))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
}

func projectComposerAttrs(p *attrProjector, data *structpb.Struct) {
	cfg := getStructField(data, "config")
	p.setStr("image_version", getStringField(getStructField(cfg, "softwareConfig"), "imageVersion"))
	nc := getStructField(cfg, "nodeConfig")
	p.setURI("vpc", getStringField(nc, "network"), svcCompute)
	p.setURI("subnet", getStringField(nc, "subnetwork"), svcCompute)
	p.setServiceAccount(getStringField(nc, "serviceAccount"))
	p.setURI("kms_key_uri", getStringField(getStructField(cfg, "encryptionConfig"), "kmsKeyName"), svcCloudKMS)
}

func projectDataformAttrs(p *attrProjector, data *structpb.Struct) {
	p.setServiceAccount(getStringField(data, "serviceAccount"))
	if grs := getStructField(data, "gitRemoteSettings"); grs != nil {
		p.setStr("repo_url", SanitizeURL(getStringField(grs, "url")))
	}
	if wco := getStructField(data, "workspaceCompilationOverrides"); wco != nil {
		if db := strings.TrimSpace(getStringField(wco, "defaultDatabase")); db != "" {
			p.setStr("default_database", mapProject(db, p.projIdx))
		}
		p.setStr("default_schema", getStringField(wco, "defaultSchema"))
	}
	p.setURI("kms_key_uri", getStringField(data, "kmsKeyName"), svcCloudKMS)
}

func projectDataFusionAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("type", getStringField(data, "type"))
	p.setStr("version", getStringField(data, "version"))
	p.setURI("vpc", getStringField(getStructField(data, "networkConfig"), "network"), svcCompute)
}

func projectLookerAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("platform_edition", getStringField(data, "platformEdition"))
	p.setURI("vpc", getStringField(data, "consumerNetwork"), svcCompute)
}

func projectDNSZoneAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("dns_name", getStringField(data, "dnsName"))
	p.setStr("visibility", getStringField(data, "visibility"))
}

func projectVPCConnectorAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("cidr", getStringField(data, "ipCidrRange"))
	p.setStr("machine_type", getStringField(data, "machineType"))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	sub := getStructField(data, "subnet")
	if sub == nil {
		return
	}
	subName := strings.TrimSpace(getStringField(sub, "name"))
	subProj := strings.TrimSpace(getStringField(sub, "projectId"))
	if subProj != "" {
		p.setStr("subnet_project", mapProject(subProj, p.projIdx))
	}
	if subName == "" {
		return
	}
	if subProj != "" {
		if uri := resolveComputeSubnetURI(subName, subProj, p.region, p.projIdx); uri != "" {
			p.attrs["subnet"] = uri
			return
		}
	}
	p.setStr("subnet", subName)
}

func projectAPIGatewayAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("default_hostname", getStringField(data, "defaultHostname"))
	p.setStr("state", getStringField(data, "state"))
}

func projectApigeeAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("runtime_type", getStringField(data, "runtimeType"))
	p.setURI("vpc", getStringField(data, "authorizedNetwork"), svcCompute)
}

func projectVertexEndpointAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("deployed_model_count", len(getListField(data, "deployedModels")))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
	p.setURI("kms_key_uri", getStringField(getStructField(data, "encryptionSpec"), "kmsKeyName"), svcCloudKMS)
}

func projectVertexIndexEndpointAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("deployed_index_count", len(getListField(data, "deployedIndexes")))
	p.setURI("vpc", getStringField(data, "network"), svcCompute)
}

func projectVertexReasoningEngineAttrs(p *attrProjector, data *structpb.Struct) {
	p.setServiceAccount(getStringField(getStructField(data, "spec"), "serviceAccount"))
}

func projectDiscoveryEngineAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("solution_type", getStringField(data, "solutionType"))
}

func projectDiscoveryDataStoreAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("industry_vertical", getStringField(data, "industryVertical"))
	p.setStr("content_config", getStringField(data, "contentConfig"))
}

func projectDialogflowAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("default_language_code", getStringField(data, "defaultLanguageCode"))
}

func projectDocumentAIAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("processor_type", getStringField(data, "type"))
	p.setStr("state", getStringField(data, "state"))
}

func projectServiceAccountAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("email", getStringField(data, "email"))
	p.setBool("disabled", getBoolValue(data, "disabled"))
}

func projectSecretAttrs(p *attrProjector, data *structpb.Struct) {
	rep := getStructField(data, "replication")
	if rep == nil {
		return
	}
	if auto := getStructField(rep, "automatic"); auto != nil {
		p.attrs["replication"] = "automatic"
		if kms := getStringField(getStructField(auto, "customerManagedEncryption"), "kmsKeyName"); kms != "" {
			p.setURI("kms_key_uri", kms, svcCloudKMS)
		}
		return
	}
	if um := getStructField(rep, "userManaged"); um != nil {
		p.attrs["replication"] = "user_managed"
		for _, rVal := range getListField(um, "replicas") {
			if kms := getStringField(getStructField(rVal.GetStructValue(), "customerManagedEncryption"), "kmsKeyName"); kms != "" {
				p.setURI("kms_key_uri", kms, svcCloudKMS)
				return
			}
		}
	}
}

func projectCryptoKeyAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("purpose", getStringField(data, "purpose"))
}

func projectLogBucketAttrs(p *attrProjector, data *structpb.Struct) {
	p.setInt("retention_days", getIntField(data, "retentionDays"))
}

func projectAlertPolicyAttrs(p *attrProjector, data *structpb.Struct) {
	if v, ok := getBoolField(data, "enabled"); ok {
		p.attrs["enabled"] = v
	}
}

type cloudBuildTriggerSource struct {
	repoURL       string
	triggerFilter string
	host          string
	owner         string
	repo          string
}

// parseCloudBuildTriggerSource parses repository coordinates, sanitized repo_url, and trigger_filter
// from a Cloud Build BuildTrigger using a single canonical precedence across attribute projection
// and external repository edge synthesis.
func parseCloudBuildTriggerSource(data *structpb.Struct) cloudBuildTriggerSource {
	if data == nil {
		return cloudBuildTriggerSource{}
	}
	if gh := getStructField(data, "github"); gh != nil {
		owner := strings.TrimSpace(getStringField(gh, "owner"))
		name := strings.TrimSpace(getStringField(gh, "name"))
		src := cloudBuildTriggerSource{triggerFilter: extractPushOrPRFilter(gh)}
		if owner != "" && name != "" {
			src.repoURL = "https://github.com/" + owner + "/" + name
			src.host, src.owner, src.repo = hostGitHub, owner, name
		}
		return src
	}
	if rec := getStructField(data, "repositoryEventConfig"); rec != nil {
		return parse2ndGenTriggerSource(rec)
	}
	if s2b := getStructField(data, "sourceToBuild"); s2b != nil {
		rawURI := getStringField(s2b, "uri")
		host, owner, repo := parseGitRepoURL(rawURI)
		return cloudBuildTriggerSource{
			repoURL:       SanitizeURL(rawURI),
			triggerFilter: getStringField(s2b, "ref"),
			host:          host,
			owner:         owner,
			repo:          repo,
		}
	}
	if tt := getStructField(data, "triggerTemplate"); tt != nil {
		return parseTriggerTemplateSource(tt)
	}
	return cloudBuildTriggerSource{}
}

func parse2ndGenTriggerSource(rec *structpb.Struct) cloudBuildTriggerSource {
	repoPath := strings.TrimSpace(getStringField(rec, "repository"))
	remoteURI := strings.TrimSpace(getStringField(rec, "remoteUri"))
	repoType := strings.TrimSpace(getStringField(rec, "repositoryType"))
	src := cloudBuildTriggerSource{
		repoURL:       repoPath,
		triggerFilter: extractPushOrPRFilter(rec),
	}
	if src.repoURL == "" && remoteURI != "" {
		src.repoURL = SanitizeURL(remoteURI)
	}
	if host, owner, repo := parseGitRepoURL(remoteURI); owner != "" {
		src.host, src.owner, src.repo = host, owner, repo
		return src
	}
	if seg := ShortResourceName(repoPath); seg != "" {
		src.host = infer2ndGenRepoHost(repoType, repoPath)
		src.owner = "repo"
		src.repo = seg
	}
	return src
}

func infer2ndGenRepoHost(repoType, repoPath string) string {
	lowType := strings.ToLower(repoType)
	lowPath := strings.ToLower(repoPath)
	switch {
	case strings.Contains(lowType, "gitlab") || strings.Contains(lowPath, "gitlab"):
		return hostGitLab
	case strings.Contains(lowType, "bitbucket") || strings.Contains(lowPath, "bitbucket"):
		return hostBitbucket
	default:
		return hostGitHub
	}
}

func parseTriggerTemplateSource(tt *structpb.Struct) cloudBuildTriggerSource {
	repoName := strings.TrimSpace(getStringField(tt, "repoName"))
	src := cloudBuildTriggerSource{repoURL: repoName}
	if br := getStringField(tt, "branchName"); br != "" {
		src.triggerFilter = "push:" + br
	} else if tag := getStringField(tt, "tagName"); tag != "" {
		src.triggerFilter = "tag:" + tag
	}
	// Mirror convention: github_<owner>_<repo> or gitlab_<owner>_<repo>.
	for _, mirror := range []struct{ prefix, host string }{
		{"github_", hostGitHub},
		{"gitlab_", hostGitLab},
	} {
		if rest, ok := strings.CutPrefix(repoName, mirror.prefix); ok {
			if owner, repo, found := strings.Cut(rest, "_"); found && owner != "" && repo != "" {
				src.host, src.owner, src.repo = mirror.host, owner, repo
			}
			break
		}
	}
	return src
}

func extractPushOrPRFilter(src *structpb.Struct) string {
	if push := getStructField(src, "push"); push != nil {
		if br := getStringField(push, "branch"); br != "" {
			return "push:" + br
		}
		if tag := getStringField(push, "tag"); tag != "" {
			return "tag:" + tag
		}
		return ""
	}
	if pr := getStructField(src, "pullRequest"); pr != nil {
		if br := getStringField(pr, "branch"); br != "" {
			return "pr:" + br
		}
	}
	return ""
}

func parseGitRepoURL(raw string) (host, owner, repo string) {
	s := SanitizeURL(raw)
	s = stripHTTPURLScheme(s)
	s = strings.TrimSuffix(s, ".git")
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 3 {
		return "", "", ""
	}
	h := strings.ToLower(parts[0])
	if h != hostGitHub && h != hostGitLab {
		return "", "", ""
	}
	if h == hostGitLab && len(parts) > 3 {
		return h, strings.Join(parts[1:len(parts)-1], "/"), parts[len(parts)-1]
	}
	return h, parts[1], parts[2]
}
