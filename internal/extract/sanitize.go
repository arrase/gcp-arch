package extract

import (
	"encoding/json"
	"maps"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

var (
	secretRefRe        = regexp.MustCompile(`(?://secretmanager\.googleapis\.com/)?projects/[^/\s"',]+/secrets/[^/\s"',?#)};` + "`" + `]+(?:/versions/[^/\s"',?#)};` + "`" + `]+)?`)
	aip122URIRe        = regexp.MustCompile(`//[a-z0-9.-]+\.googleapis\.com/[^\s"',?#)};` + "`" + `]+`)
	googleapisURLRe    = regexp.MustCompile(`https?://(?:www\.|[a-z0-9-]+\.)?googleapis\.com/[^\s"',?#)};` + "`" + `]+`)
	gcsBucketRe        = regexp.MustCompile(`gs://([a-z0-9][a-z0-9._-]{1,220}[a-z0-9])`)
	runAppURLRe        = regexp.MustCompile(`https?://(?:[^\s/@"',]+@)?([a-z0-9.-]+\.run\.app)(?::\d+)?(?:/[^\s"',]*)?`)
	cloudFuncURLRe     = regexp.MustCompile(`https?://(?:[^\s/@"',]+@)?([a-z0-9.-]+\.cloudfunctions\.net)(?::\d+)?(?:/([a-zA-Z0-9_-]+))?`)
	connURLRe          = regexp.MustCompile(`(?:jdbc:)?[a-z][a-z0-9+.-]*://[^\s"',]+`)
	cloudSQLPathRe     = regexp.MustCompile(`/cloudsql/([a-z0-9-]+):([a-z0-9-]+):([a-zA-Z0-9_-]+)`)
	bareCloudSQLRe     = regexp.MustCompile(`(?:^|[\s"',=;(:/])([a-z][a-z0-9-]{1,29}|[0-9]{3,}):((?:us|europe|asia|australia|northamerica|southamerica|me|africa)-[a-z]+\d+):([a-zA-Z0-9][a-zA-Z0-9_-]{0,97})(?:$|[\s"',;)/?=])`)
	artifactRegistryRe = regexp.MustCompile(`(?:^|[\s"',=;(/])([a-z0-9-]+)-(?:docker|python|maven|npm|apt|yum|go|generic|kfp)\.pkg\.dev/([a-z][a-z0-9-]{1,29}|[0-9]{3,})/([a-zA-Z0-9][a-zA-Z0-9._-]*)`)
	gcrImageRe         = regexp.MustCompile(`(?:^|[\s"',=;(/])((?:(?:us|eu|asia)\.)?gcr\.io)/([a-z][a-z0-9-]{1,29}|[0-9]{3,})/[^\s"',;)]+`)
	flagProjectRe      = regexp.MustCompile(`(?:^|[\s"'])--project(?:=|\s+)([a-z][a-z0-9-]{1,29}|[0-9]{3,})\b`)
	flagClusterRe      = regexp.MustCompile(`(?:^|[\s"'])--cluster(?:=|\s+)([a-zA-Z0-9][a-zA-Z0-9._-]{0,62})\b`)
	gcloudRunDeployRe  = regexp.MustCompile(`\bgcloud(?:\s+(?:beta|alpha))?\s+run\s+deploy\s+([a-z][a-z0-9-]{0,62})\b`)
	relResourceRe      = regexp.MustCompile(`\bprojects/[a-z0-9-]+/(?:topics|subscriptions|datasets|global|regions|zones|locations|instances)/[^\s"',?#]+`)
	projDatasetRe      = regexp.MustCompile(`^([a-z][a-z0-9-]{4,28}[a-z0-9])[.:]([a-zA-Z_][a-zA-Z0-9_]*)(?:\.[a-zA-Z0-9_-]+)?$`)
	ipv4Re             = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	psaTenantRe        = regexp.MustCompile(`^p[0-9a-f]{10,}-tp$`)

	excludedDatasetSuffixes = map[string]bool{
		"com": true, "net": true, "org": true, "io": true, "gov": true, "edu": true,
		"dev": true, "app": true, "internal": true, "local": true, "svc": true,
		"cluster": true, "json": true, "yaml": true, "yml": true, "txt": true,
		"csv": true, "parquet": true, "sql": true, "py": true, "go": true, "sh": true,
		"googleapis": true,
	}

	// suppressedPlumbingServices salvaged from base_catalog.yaml control-plane/plumbing APIs.
	suppressedPlumbingServices = map[string]bool{
		"sts.googleapis.com":                  true,
		"iamcredentials.googleapis.com":       true,
		svcIAM:                                true,
		"oauth2.googleapis.com":               true,
		"oslogin.googleapis.com":              true,
		"serviceusage.googleapis.com":         true,
		"servicemanagement.googleapis.com":    true,
		"servicecontrol.googleapis.com":       true,
		"cloudresourcemanager.googleapis.com": true,
		svcCompute:                            true,
		"container.googleapis.com":            true,
		"cloudasset.googleapis.com":           true,
		"orgpolicy.googleapis.com":            true,
		"cloudbilling.googleapis.com":         true,
		"recommender.googleapis.com":          true,
		"cloudapis.googleapis.com":            true,
	}

	// plumbingAssetTypes lists CAI asset types dropped into SuppressedPlumbingCounts
	// (after any structural/GKE/Cloud Build folding or edge extraction).
	plumbingAssetTypes = map[string]bool{
		// Compute / VPC / LB plumbing & absorbed children
		"compute.googleapis.com/Route":                true,
		"compute.googleapis.com/Firewall":             true,
		"compute.googleapis.com/Policy":               true,
		"compute.googleapis.com/Project":              true,
		"compute.googleapis.com/InstanceTemplate":     true,
		"compute.googleapis.com/Autoscaler":           true,
		"compute.googleapis.com/HealthCheck":          true,
		"compute.googleapis.com/Disk":                 true,
		"compute.googleapis.com/Address":              true,
		"compute.googleapis.com/GlobalAddress":        true,
		"compute.googleapis.com/TargetHttpProxy":      true,
		"compute.googleapis.com/TargetHttpsProxy":     true,
		"compute.googleapis.com/TargetGrpcProxy":      true,
		"compute.googleapis.com/TargetTcpProxy":       true,
		"compute.googleapis.com/TargetSslProxy":       true,
		"compute.googleapis.com/SslCertificate":       true,
		"compute.googleapis.com/UrlMap":               true,
		"compute.googleapis.com/BackendService":       true,
		"compute.googleapis.com/BackendBucket":        true,
		"compute.googleapis.com/SecurityPolicy":       true,
		"compute.googleapis.com/NetworkEndpointGroup": true,
		"compute.googleapis.com/ExternalVpnGateway":   true,
		"compute.googleapis.com/VpnTunnel":            true,
		"compute.googleapis.com/InstanceSettings":     true,
		// Cloud Build historical builds
		"cloudbuild.googleapis.com/Build": true,
		// GKE / Kubernetes plumbing
		"container.googleapis.com/NodePool": true,
		"gkehub.googleapis.com/Membership":  true,
		"k8s.io/Namespace":                  true,
		"k8s.io/ServiceAccount":             true,
		"k8s.io/Secret":                     true,
		"k8s.io/ConfigMap":                  true,
		"k8s.io/Endpoints":                  true,
		"discovery.k8s.io/EndpointSlice":    true,
		"k8s.io/Pod":                        true,
		"apps.k8s.io/ReplicaSet":            true,
		"k8s.io/Event":                      true,
		"k8s.io/Node":                       true,
		"k8s.io/ResourceQuota":              true,
		"k8s.io/PersistentVolume":           true,
		"k8s.io/PersistentVolumeClaim":      true,
		"storage.k8s.io/StorageClass":       true,
		// SQL / DB / Storage / Analytics absorbed children & backups
		"sqladmin.googleapis.com/BackupRun":                true,
		"sqladmin.googleapis.com/Backup":                   true,
		"alloydb.googleapis.com/Instance":                  true,
		"spanner.googleapis.com/Database":                  true,
		"bigtableadmin.googleapis.com/Cluster":             true,
		"bigtableadmin.googleapis.com/AppProfile":          true,
		"bigtableadmin.googleapis.com/Table":               true,
		"netapp.googleapis.com/Volume":                     true,
		"bigquery.googleapis.com/Table":                    true,
		"bigquery.googleapis.com/Routine":                  true,
		"bigquery.googleapis.com/Model":                    true,
		"bigquery.googleapis.com/RowAccessPolicy":          true,
		"artifactregistry.googleapis.com/DockerImage":      true,
		"artifactregistry.googleapis.com/Package":          true,
		"artifactregistry.googleapis.com/Version":          true,
		"run.googleapis.com/Revision":                      true,
		"run.googleapis.com/Execution":                     true,
		"run.googleapis.com/Task":                          true,
		"appengine.googleapis.com/Application":             true,
		"appengine.googleapis.com/Version":                 true,
		"dns.googleapis.com/ResourceRecordSet":             true,
		"networkconnectivity.googleapis.com/Spoke":         true,
		"certificatemanager.googleapis.com/Certificate":    true,
		"certificatemanager.googleapis.com/CertificateMap": true,
		"apigateway.googleapis.com/Api":                    true,
		"apigateway.googleapis.com/ApiConfig":              true,
		"apigee.googleapis.com/Instance":                   true,
		"apigee.googleapis.com/EnvironmentGroup":           true,
		"apigee.googleapis.com/Environment":                true,
		"apigee.googleapis.com/EndpointAttachment":         true,
		"apigee.googleapis.com/ApiProxy":                   true,
		"datastream.googleapis.com/ConnectionProfile":      true,
		"datastream.googleapis.com/PrivateConnection":      true,
		"dataproc.googleapis.com/AutoscalingPolicy":        true,
		"dataform.googleapis.com/Workspace":                true,
		"dataform.googleapis.com/ReleaseConfig":            true,
		"dataform.googleapis.com/CompilationResult":        true,
		"dataform.googleapis.com/WorkflowInvocation":       true,
		"dataform.googleapis.com/WorkflowConfig":           true,
		"dataplex.googleapis.com/Zone":                     true,
		"dataplex.googleapis.com/Asset":                    true,
		"dataplex.googleapis.com/EntryGroup":               true,
		"dataplex.googleapis.com/AspectType":               true,
		"dataplex.googleapis.com/EntryType":                true,
		"dataplex.googleapis.com/Entry":                    true,
		"dataplex.googleapis.com/MetadataJob":              true,
		"dataplex.googleapis.com/Task":                     true,
		"dataplex.googleapis.com/Environment":              true,
		"dataplex.googleapis.com/Glossary":                 true,
		"dataplex.googleapis.com/GlossaryCategory":         true,
		"dataplex.googleapis.com/GlossaryTerm":             true,
		"analyticshub.googleapis.com/Listing":              true,
		"aiplatform.googleapis.com/Model":                  true,
		"aiplatform.googleapis.com/Index":                  true,
		"aiplatform.googleapis.com/FeatureGroup":           true,
		"aiplatform.googleapis.com/FeatureView":            true,
		"aiplatform.googleapis.com/BatchPredictionJob":     true,
		"documentai.googleapis.com/ProcessorVersion":       true,
		"workflows.googleapis.com/Execution":               true,
		"cloudtasks.googleapis.com/Task":                   true,
		// Control plane, IAM/Secrets sub-resources, Logging/Observability/Firebase & misc plumbing
		"secretmanager.googleapis.com/SecretVersion":           true,
		"iam.googleapis.com/ServiceAccountKey":                 true,
		"logging.googleapis.com/RecentQuery":                   true,
		"logging.googleapis.com/SavedQuery":                    true,
		"logging.googleapis.com/View":                          true,
		"logging.googleapis.com/Link":                          true,
		"logging.googleapis.com/Settings":                      true,
		"logging.googleapis.com/CmekSettings":                  true,
		"observability.googleapis.com/Dataset":                 true,
		"observability.googleapis.com/View":                    true,
		"observability.googleapis.com/Bucket":                  true,
		"firebaserules.googleapis.com/Ruleset":                 true,
		"firebaserules.googleapis.com/Release":                 true,
		"firebase.googleapis.com/FirebaseProject":              true,
		"cloudresourcemanager.googleapis.com/Organization":     true,
		"cloudresourcemanager.googleapis.com/Folder":           true,
		"cloudresourcemanager.googleapis.com/Project":          true,
		"serviceusage.googleapis.com/Service":                  true,
		"accesscontextmanager.googleapis.com/AccessPolicy":     true,
		"accesscontextmanager.googleapis.com/ServicePerimeter": true,
		"servicenetworking.googleapis.com/Connection":          true,
		"containeranalysis.googleapis.com/Occurrence":          true,
	}

	plumbingAssetPrefixes = []string{
		"admissionregistration.k8s.io/",
		"rbac.authorization.k8s.io/",
		"gateway.networking.k8s.io/",
		"autoscaling.k8s.io/",
		"servicedirectory.googleapis.com/",
	}
)

// IsPlumbingAssetType reports whether assetType is classified as plumbing or an absorbed
// sub-resource that belongs in SuppressedPlumbingCounts rather than active FactResources.
func IsPlumbingAssetType(assetType string) bool {
	if plumbingAssetTypes[assetType] {
		return true
	}
	for _, pfx := range plumbingAssetPrefixes {
		if strings.HasPrefix(assetType, pfx) {
			return true
		}
	}
	host, _, _ := strings.Cut(assetType, "/")
	if suppressedPlumbingServices[host] &&
		host != svcCompute &&
		host != "container.googleapis.com" &&
		host != svcIAM {
		return true
	}
	return false
}

// IsPSATenantProject reports whether projectID matches Google's Private Services Access managed
// tenant project convention (^p[0-9a-f]{10,}-tp$). It is only a hint: servicenetworking VPC peerings
// are the authoritative signal, recorded per extraction run.
func IsPSATenantProject(projectID string) bool {
	return psaTenantRe.MatchString(strings.ToLower(strings.TrimSpace(projectID)))
}

// SanitizeURL removes userinfo (credentials), query strings, and fragments from a URL.
func SanitizeURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "jdbc:") {
		s = s[5:]
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if i := strings.IndexAny(s, "?#"); i >= 0 {
			s = s[:i]
		}
		return s
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

type refCollector struct {
	seenEnv    map[string]struct{}
	seenSec    map[string]struct{}
	envRefs    []string
	secretRefs []string
}

func (c *refCollector) addEnv(v string) {
	if v == "" {
		return
	}
	if c.seenEnv == nil {
		c.seenEnv = make(map[string]struct{}, 4)
	}
	if _, dup := c.seenEnv[v]; !dup {
		c.seenEnv[v] = struct{}{}
		c.envRefs = append(c.envRefs, v)
	}
}

func (c *refCollector) addSec(v string) {
	if v == "" {
		return
	}
	if c.seenSec == nil {
		c.seenSec = make(map[string]struct{}, 2)
	}
	if _, dup := c.seenSec[v]; !dup {
		c.seenSec[v] = struct{}{}
		c.secretRefs = append(c.secretRefs, v)
	}
}

func (c *refCollector) addCanonical(canon string) {
	if strings.HasPrefix(canon, "//secretmanager.googleapis.com/") {
		c.addSec(canon)
	} else if strings.HasPrefix(canon, "//") {
		c.addEnv(canon)
	}
}

// ExtractSanitizedRefs scans raw config/env/arg/command/script/ConfigMap strings and retains
// ONLY recognized sanitized references (AIP-122 URIs, Artifact Registry repos, GCR projects,
// gs://<bucket>, Cloud SQL Unix/bare connection names, --project/--cluster/gcloud run deploy,
// *.run.app, *.cloudfunctions.net, <project>.<dataset>, private IPv4s, and Secret Manager names),
// unconditionally discarding raw secrets, credentials, and scripts.
func ExtractSanitizedRefs(raw string, projIdx map[string]string) (envRefs []string, secretRefs []string) {
	s := strings.TrimSpace(raw)
	if s == "" || (!strings.ContainsAny(s, "/:.-") && !strings.Contains(s, "gcloud")) {
		return nil, nil
	}
	var c refCollector
	scanSecretAndSQLRefs(s, projIdx, &c)
	scanRegistryAndCLIFlagRefs(s, projIdx, &c)
	scanURIAndEndpointRefs(s, projIdx, &c)
	scanNetworkAndDatasetRefs(s, projIdx, &c)
	return c.envRefs, c.secretRefs
}

func scanSecretAndSQLRefs(s string, projIdx map[string]string, c *refCollector) {
	if strings.Contains(s, "/secrets/") {
		for _, m := range secretRefRe.FindAllString(s, -1) {
			c.addSec(CanonicalizeAIP122(m, projIdx))
		}
	}
	if strings.Contains(s, "/cloudsql/") {
		for _, m := range cloudSQLPathRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixSQLProjects + mapProject(m[1], projIdx) + segInstances + m[3])
		}
	}
	if strings.ContainsRune(s, ':') {
		for _, m := range bareCloudSQLRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixSQLProjects + mapProject(m[1], projIdx) + segInstances + m[3])
		}
	}
}

func scanRegistryAndCLIFlagRefs(s string, projIdx map[string]string, c *refCollector) {
	if strings.Contains(s, ".pkg.dev/") {
		for _, m := range artifactRegistryRe.FindAllStringSubmatch(s, -1) {
			loc := strings.ToLower(m[1])
			proj := mapProject(m[2], projIdx)
			c.addEnv("//artifactregistry.googleapis.com/projects/" + proj + segLocations + loc + "/repositories/" + m[3])
		}
	}
	if strings.Contains(s, "gcr.io/") {
		for _, m := range gcrImageRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixGCR + mapProject(m[2], projIdx))
		}
	}
	if strings.Contains(s, "--project") {
		for _, m := range flagProjectRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(flagProjectPrefix + mapProject(m[1], projIdx))
		}
	}
	if strings.Contains(s, "--cluster") {
		for _, m := range flagClusterRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(flagClusterPrefix + m[1])
		}
	}
	if strings.Contains(s, "gcloud") {
		for _, m := range gcloudRunDeployRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixRunDeploy + m[1])
		}
	}
}

func scanURIAndEndpointRefs(s string, projIdx map[string]string, c *refCollector) {
	scanGoogleAPIsRefs(s, projIdx, c)
	if strings.Contains(s, "gs://") {
		for _, m := range gcsBucketRe.FindAllStringSubmatch(s, -1) {
			c.addEnv("gs://" + m[1])
		}
	}
	if strings.Contains(s, ".run.app") {
		for _, m := range runAppURLRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixHTTPS + strings.ToLower(m[1]))
		}
	}
	scanCloudFuncRefs(s, c)
	if strings.Contains(s, prefixProjects) {
		for _, m := range relResourceRe.FindAllString(s, -1) {
			c.addCanonical(CanonicalizeAIP122(m, projIdx))
		}
	}
}

func scanGoogleAPIsRefs(s string, projIdx map[string]string, c *refCollector) {
	if !strings.Contains(s, "googleapis.com/") {
		return
	}
	for _, idx := range aip122URIRe.FindAllStringIndex(s, -1) {
		if idx[0] > 0 && s[idx[0]-1] == ':' {
			continue
		}
		c.addCanonical(CanonicalizeAIP122(s[idx[0]:idx[1]], projIdx))
	}
	for _, m := range googleapisURLRe.FindAllString(s, -1) {
		c.addCanonical(CanonicalizeAIP122(SanitizeURL(m), projIdx))
	}
}

func scanCloudFuncRefs(s string, c *refCollector) {
	if !strings.Contains(s, ".cloudfunctions.net") {
		return
	}
	for _, m := range cloudFuncURLRe.FindAllStringSubmatch(s, -1) {
		ref := prefixHTTPS + strings.ToLower(m[1])
		if m[2] != "" {
			ref += "/" + m[2]
		}
		c.addEnv(ref)
	}
}

func scanNetworkAndDatasetRefs(s string, projIdx map[string]string, c *refCollector) {
	scanConnURLPrivateIPs(s, c)
	if strings.ContainsRune(s, '.') {
		for _, m := range ipv4Re.FindAllString(s, -1) {
			c.addEnv(parsePrivateIPv4(m))
		}
	}
	if strings.ContainsAny(s, ".:") {
		if m := projDatasetRe.FindStringSubmatch(s); len(m) == 3 && !excludedDatasetSuffixes[strings.ToLower(m[2])] {
			c.addEnv(mapProject(m[1], projIdx) + "." + m[2])
		}
	}
}

func scanConnURLPrivateIPs(s string, c *refCollector) {
	if !strings.Contains(s, "://") {
		return
	}
	for _, m := range connURLRe.FindAllString(s, -1) {
		if u, err := url.Parse(SanitizeURL(m)); err == nil {
			c.addEnv(parsePrivateIPv4(u.Hostname()))
		}
	}
}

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
	if defaultSvc == svcCompute && !strings.Contains(raw, "/") && k == "vpc" {
		if p.projID != "" {
			p.attrs[k] = prefixComputeProjects + mapProject(p.projID, p.projIdx) + "/global/networks/" + raw
		} else {
			p.attrs[k] = raw
		}
		return
	}
	if canon := CanonicalizeAIP122WithService(raw, defaultSvc, p.projIdx); canon != "" {
		p.attrs[k] = canon
	}
}

func resolveComputeSubnetURI(raw, projID, location string, projIdx map[string]string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "/") {
		trimmed := strings.TrimLeft(s, "/")
		if strings.HasPrefix(trimmed, "regions/") && projID != "" {
			s = prefixProjects + mapProject(projID, projIdx) + "/" + trimmed
		}
		return CanonicalizeAIP122WithService(s, svcCompute, projIdx)
	}
	reg := regionFromLocation(location)
	if reg == "" || projID == "" {
		return ""
	}
	return prefixComputeProjects + mapProject(projID, projIdx) + "/regions/" + reg + "/subnetworks/" + s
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
	s := strings.TrimSpace(raw)
	if s == "" {
		return
	}
	if strings.Contains(s, "/serviceAccounts/") {
		s = mapProjectSegments(s, p.projIdx)
	}
	p.setStr("service_account", normalizeServiceAccountEmail(s, mapProject(p.projID, p.projIdx)))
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

func normalizeServiceAccountEmail(raw, defaultProject string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = stripHTTPURLScheme(s)
	s = strings.TrimPrefix(s, "//")
	if rest, ok := strings.CutPrefix(s, "iam.googleapis.com/"); ok {
		s = stripLeadingAPIVersion(rest, svcIAM)
	}
	s = strings.Trim(s, "/")

	proj := strings.TrimSpace(defaultProject)
	if rest, ok := strings.CutPrefix(s, prefixProjects); ok {
		if p, after, found := strings.Cut(rest, "/serviceAccounts/"); found {
			if p != "" && p != "-" {
				proj = p
			}
			s = after
		}
	}
	if s == "" {
		return ""
	}
	if strings.Contains(s, "@") {
		return s
	}
	if strings.EqualFold(s, "default") {
		return "default"
	}
	if !strings.Contains(s, "/") && !isNumeric(s) && proj != "" && !isNumeric(proj) {
		return s + "@" + proj + ".iam.gserviceaccount.com"
	}
	return s
}

type attrProjectorFn func(p *attrProjector, data *structpb.Struct)

var assetAttrProjectors = map[string]attrProjectorFn{
	"compute.googleapis.com/Network":                     projectComputeNetworkAttrs,
	"compute.googleapis.com/Subnetwork":                  projectComputeSubnetworkAttrs,
	"compute.googleapis.com/Instance":                    projectComputeInstanceAttrs,
	"compute.googleapis.com/InstanceGroupManager":        projectComputeIGMAttrs,
	"compute.googleapis.com/ForwardingRule":              projectForwardingRuleAttrs,
	"compute.googleapis.com/GlobalForwardingRule":        projectForwardingRuleAttrs,
	"compute.googleapis.com/Router":                      projectComputeRouterAttrs,
	"compute.googleapis.com/VpnGateway":                  projectComputeVPCOnlyAttr,
	"compute.googleapis.com/TargetVpnGateway":            projectTargetVpnGatewayAttrs,
	"compute.googleapis.com/InterconnectAttachment":      projectInterconnectAttrs,
	"compute.googleapis.com/ServiceAttachment":           projectServiceAttachmentAttrs,
	"compute.googleapis.com/NetworkAttachment":           projectNetworkAttachmentAttrs,
	"container.googleapis.com/Cluster":                   projectGKEClusterAttrs,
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
	"storage.googleapis.com/Bucket":                      projectGCSBucketAttrs,
	"file.googleapis.com/Instance":                       projectFilestoreAttrs,
	"netapp.googleapis.com/StoragePool":                  projectNetAppAttrs,
	"bigquery.googleapis.com/Dataset":                    projectBQDatasetAttrs,
	"bigqueryconnection.googleapis.com/Connection":       projectBQConnectionAttrs,
	"bigquerydatatransfer.googleapis.com/TransferConfig": projectBQTransferAttrs,
	"artifactregistry.googleapis.com/Repository":         projectArtifactRegistryAttrs,
	"cloudbuild.googleapis.com/BuildTrigger":             projectCloudBuildTriggerAttrs,
	"clouddeploy.googleapis.com/DeliveryPipeline":        projectCloudDeployAttrs,
	"run.googleapis.com/Service":                         projectCloudRunServiceAttrs,
	"run.googleapis.com/Job":                             projectCloudRunJobAttrs,
	"run.googleapis.com/WorkerPool":                      projectCloudRunWorkerPoolAttrs,
	"cloudfunctions.googleapis.com/CloudFunction":        projectCloudFunctionAttrs,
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
	"dataform.googleapis.com/Repository":                 projectDataformAttrs,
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
	"iam.googleapis.com/ServiceAccount":                  projectServiceAccountAttrs,
	"secretmanager.googleapis.com/Secret":                projectSecretAttrs,
	"cloudkms.googleapis.com/CryptoKey":                  projectCryptoKeyAttrs,
	"logging.googleapis.com/LogBucket":                   projectLogBucketAttrs,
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
	region := regionFromLocation(getStringField(data, "region"))
	if region == "" {
		region = regionFromLocation(getStringField(data, "location"))
	}
	if region == "" {
		region = regionFromLocation(getStringField(data, "zone"))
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
	p.setStr("machine_type", shortResourceName(getStringField(data, "machineType")))
	p.setStr("zone", shortResourceName(getStringField(data, "zone")))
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
	p.setStr("region", shortResourceName(getStringField(data, "region")))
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
	p.setStr("config", shortResourceName(getStringField(data, "config")))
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
	p.setURI("kms_key_uri", getStringField(data, "kmsConfig"), svcCloudKMS)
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
	repoURL, filter := extractCloudBuildTriggerRepo(data)
	p.setStr("repo_url", repoURL)
	p.setStr("trigger_filter", filter)
	p.setStr("filename", getStringField(data, "filename"))
	p.setServiceAccount(getStringField(data, "serviceAccount"))
	p.setBool("disabled", getBoolValue(data, "disabled"))
}

func projectCloudDeployAttrs(p *attrProjector, data *structpb.Struct) {
	p.setBool("suspended", getBoolValue(data, "suspended"))
}

func projectCloudRunServiceAttrs(p *attrProjector, data *structpb.Struct) {
	p.setStr("ingress", getStringField(data, "ingress"))
	u := getStringField(data, "uri")
	if u == "" {
		u = getStringField(getStructField(data, "status"), "url")
	}
	p.setStr("url", SanitizeURL(u))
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

func projectCloudRunWorkerPoolAttrs(p *attrProjector, data *structpb.Struct) {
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
	p.setStr("ingress", getStringField(sc, "ingressSettings"))
	sa := getStringField(sc, "serviceAccountEmail")
	if sa == "" {
		sa = getStringField(data, "serviceAccountEmail")
	}
	p.setServiceAccount(sa)
	p.setURI("vpc_connector", getStringField(sc, "vpcConnector"), svcVPCAccess)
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
	if getStructField(rep, "automatic") != nil {
		p.attrs["replication"] = "automatic"
	} else if getStructField(rep, "userManaged") != nil {
		p.attrs["replication"] = "user_managed"
	}
	if kms := getStringField(getStructField(getStructField(rep, "automatic"), "customerManagedEncryption"), "kmsKeyName"); kms != "" {
		p.setURI("kms_key_uri", kms, svcCloudKMS)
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

// extractCloudBuildTriggerRepo returns sanitized repo_url and trigger_filter from a BuildTrigger.
func extractCloudBuildTriggerRepo(data *structpb.Struct) (repoURL, triggerFilter string) {
	if data == nil {
		return "", ""
	}
	if gh := getStructField(data, "github"); gh != nil {
		owner := strings.TrimSpace(getStringField(gh, "owner"))
		name := strings.TrimSpace(getStringField(gh, "name"))
		if owner != "" && name != "" {
			repoURL = "https://github.com/" + owner + "/" + name
		}
		return repoURL, extractPushOrPRFilter(gh)
	}
	if rec := getStructField(data, "repositoryEventConfig"); rec != nil {
		return strings.TrimSpace(getStringField(rec, "repository")), extractPushOrPRFilter(rec)
	}
	if s2b := getStructField(data, "sourceToBuild"); s2b != nil {
		return SanitizeURL(getStringField(s2b, "uri")), getStringField(s2b, "ref")
	}
	if tt := getStructField(data, "triggerTemplate"); tt != nil {
		repoURL = strings.TrimSpace(getStringField(tt, "repoName"))
		if br := getStringField(tt, "branchName"); br != "" {
			triggerFilter = "push:" + br
		} else if tag := getStringField(tt, "tagName"); tag != "" {
			triggerFilter = "tag:" + tag
		}
	}
	return repoURL, triggerFilter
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

// extractContainerAndInitRefs scans BOTH containers[] and initContainers[] (command, args, env)
// plus volumes[] on any K8s pod spec or Cloud Run template BEFORE raw payloads are discarded.
func extractContainerAndInitRefs(parent *structpb.Struct, projID string, projIdx map[string]string, envRefs, secretRefs, cloudSQL, configMaps *[]string) {
	if parent == nil {
		return
	}
	for _, field := range []string{"containers", "initContainers"} {
		for _, cVal := range getListField(parent, field) {
			if c := cVal.GetStructValue(); c != nil {
				extractSingleContainerRefs(c, projID, projIdx, envRefs, secretRefs, configMaps)
			}
		}
	}
	extractPodVolumeRefs(parent, projID, projIdx, secretRefs, cloudSQL, configMaps)
}

func extractSingleContainerRefs(c *structpb.Struct, projID string, projIdx map[string]string, envRefs, secretRefs, configMaps *[]string) {
	for _, cmd := range getStringListField(c, "command") {
		addExtractedRefs(cmd, projIdx, envRefs, secretRefs)
	}
	for _, arg := range getStringListField(c, "args") {
		addExtractedRefs(arg, projIdx, envRefs, secretRefs)
	}
	for _, efVal := range getListField(c, "envFrom") {
		if ef := efVal.GetStructValue(); ef != nil {
			if cm := getStructField(ef, "configMapRef"); cm != nil && configMaps != nil {
				appendUnique(configMaps, getStringField(cm, "name"))
			}
		}
	}
	for _, eVal := range getListField(c, "env") {
		if e := eVal.GetStructValue(); e != nil {
			extractContainerEnvEntry(e, projID, projIdx, envRefs, secretRefs, configMaps)
		}
	}
}

func extractContainerEnvEntry(e *structpb.Struct, projID string, projIdx map[string]string, envRefs, secretRefs, configMaps *[]string) {
	if val := getStringField(e, "value"); val != "" {
		addExtractedRefs(val, projIdx, envRefs, secretRefs)
	}
	if vs := getStructField(e, "valueSource"); vs != nil {
		if sec := getStringField(getStructField(vs, "secretKeyRef"), "secret"); sec != "" {
			appendUnique(secretRefs, normalizeSecretRef(sec, projID, projIdx))
		}
	}
	vf := getStructField(e, "valueFrom")
	if vf == nil {
		return
	}
	if sec := getStringField(getStructField(vf, "secretKeyRef"), "name"); sec != "" {
		// Cloud Run v1 secretKeyRef references Secret Manager; K8s secretKeyRef is local.
		if strings.Contains(sec, "/") || configMaps == nil {
			appendUnique(secretRefs, normalizeSecretRef(sec, projID, projIdx))
		}
	}
	if cmr := getStructField(vf, "configMapKeyRef"); cmr != nil && configMaps != nil {
		appendUnique(configMaps, getStringField(cmr, "name"))
	}
}

func extractPodVolumeRefs(parent *structpb.Struct, projID string, projIdx map[string]string, secretRefs, cloudSQL, configMaps *[]string) {
	for _, vVal := range getListField(parent, "volumes") {
		if v := vVal.GetStructValue(); v != nil {
			extractSingleVolumeRefs(v, projID, projIdx, secretRefs, cloudSQL, configMaps)
		}
	}
}

func extractSingleVolumeRefs(v *structpb.Struct, projID string, projIdx map[string]string, secretRefs, cloudSQL, configMaps *[]string) {
	if cm := getStructField(v, "configMap"); cm != nil && configMaps != nil {
		appendUnique(configMaps, getStringField(cm, "name"))
	}
	if secRef := extractVolumeSecretRef(getStructField(v, "secret"), projID, projIdx, configMaps == nil); secRef != "" {
		appendUnique(secretRefs, secRef)
	}
	for _, inst := range getStringListField(getStructField(v, "cloudSqlInstance"), "instances") {
		appendUnique(cloudSQL, cloudSQLConnNameToURI(inst, projIdx))
	}
}

func extractVolumeSecretRef(sec *structpb.Struct, projID string, projIdx map[string]string, allowBareSecret bool) string {
	if sec == nil {
		return ""
	}
	name := getStringField(sec, "secret")
	if name == "" {
		name = getStringField(sec, "secretName")
	}
	if name == "" || (!allowBareSecret && !strings.Contains(name, "/")) {
		return ""
	}
	return normalizeSecretRef(name, projID, projIdx)
}

// extractCloudBuildPayloadRefs scans Cloud Build steps[] (name, entrypoint, args, script),
// images[], and artifacts.objects.location via ExtractSanitizedRefs before raw payloads are discarded.
func extractCloudBuildPayloadRefs(build *structpb.Struct, projIdx map[string]string) (refs, secretRefs []string) {
	if build == nil {
		return nil, nil
	}
	for _, sVal := range getListField(build, "steps") {
		if step := sVal.GetStructValue(); step != nil {
			extractCloudBuildStepRefs(step, projIdx, &refs, &secretRefs)
		}
	}
	for _, img := range getStringListField(build, "images") {
		addExtractedRefs(img, projIdx, &refs, &secretRefs)
	}
	if objs := getStructField(getStructField(build, "artifacts"), "objects"); objs != nil {
		addExtractedRefs(getStringField(objs, "location"), projIdx, &refs, &secretRefs)
	}
	slices.Sort(refs)
	slices.Sort(secretRefs)
	return refs, secretRefs
}

func extractCloudBuildStepRefs(step *structpb.Struct, projIdx map[string]string, refs, secretRefs *[]string) {
	var stepRefs []string
	addExtractedRefs(getStringField(step, "name"), projIdx, &stepRefs, secretRefs)
	addExtractedRefs(getStringField(step, "entrypoint"), projIdx, &stepRefs, secretRefs)
	addExtractedRefs(getStringField(step, "script"), projIdx, &stepRefs, secretRefs)
	args := getStringListField(step, "args")
	for _, a := range args {
		addExtractedRefs(a, projIdx, &stepRefs, secretRefs)
	}
	// Join args so multi-token invocations like ["run", "deploy", "my-svc", "--project", "target-p"] match.
	if len(args) > 1 {
		joined := strings.Join(args, " ")
		if prefix := cloudBuildStepCommandPrefix(step); prefix != "" {
			joined = prefix + " " + joined
		}
		addExtractedRefs(joined, projIdx, &stepRefs, secretRefs)
	}
	scopeStepClusterRefs(stepRefs)
	for _, r := range stepRefs {
		appendUnique(refs, r)
	}
}

// scopeStepClusterRefs rewrites --cluster=<name> to --cluster=<p1,p2>/<name> when the same step names
// --project targets, so the bare cluster name is resolved only within those projects.
func scopeStepClusterRefs(stepRefs []string) {
	projects := extractCloudBuildTargetProjects(stepRefs)
	if len(projects) == 0 {
		return
	}
	scope := strings.Join(projects, ",")
	for i, r := range stepRefs {
		if name, ok := strings.CutPrefix(r, flagClusterPrefix); ok {
			stepRefs[i] = flagClusterPrefix + scope + "/" + name
		}
	}
}

func cloudBuildStepCommandPrefix(step *structpb.Struct) string {
	if ep := getStringField(step, "entrypoint"); ep != "" {
		return ep
	}
	if name := getStringField(step, "name"); strings.Contains(name, "gcloud") || strings.Contains(name, "cloud-sdk") {
		return "gcloud"
	}
	return ""
}

func addExtractedRefs(raw string, projIdx map[string]string, envRefs, secretRefs *[]string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	eR, sR := ExtractSanitizedRefs(raw, projIdx)
	for _, r := range eR {
		appendUnique(envRefs, r)
	}
	for _, r := range sR {
		appendUnique(secretRefs, r)
	}
}

func extractEnvMapRefs(envMap *structpb.Struct, projIdx map[string]string, envRefs, secretRefs *[]string) {
	if envMap == nil {
		return
	}
	fields := envMap.GetFields()
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		addExtractedRefs(fields[k].GetStringValue(), projIdx, envRefs, secretRefs)
	}
}

// isDefaultSandboxAsset classifies GCP default/sandbox assets that should be suppressed
// when unreferenced (default VPC, default subnets, _Default/_Required LogBuckets/LogSinks,
// default Cloud Build buckets, default/Google-managed SAs, and auto-generated PSC DNS zones).
func isDefaultSandboxAsset(assetType, uri, displayName, networkAttr, emailAttr string) bool {
	switch assetType {
	case "compute.googleapis.com/Network":
		return shortResourceName(uri) == "default" || displayName == "default"
	case "compute.googleapis.com/Subnetwork":
		if shortResourceName(uri) != "default" && displayName != "default" {
			return false
		}
		return networkAttr == "" || strings.HasSuffix(strings.TrimRight(networkAttr, "/"), "/networks/default")
	case assetTypeLogBucket, assetTypeLogSink:
		name := shortResourceName(uri)
		if name == "" {
			name = displayName
		}
		return name == "_Default" || name == "_Required"
	case assetTypeBucket:
		name := strings.ToLower(shortResourceName(uri))
		if name == "" {
			name = strings.ToLower(displayName)
		}
		return strings.HasSuffix(name, "_cloudbuild") || strings.HasSuffix(name, "-cloudbuild-logs")
	case assetTypeServiceAccount:
		email := emailAttr
		if email == "" {
			email = shortResourceName(uri)
		}
		return isDefaultServiceAccount(email)
	case "dns.googleapis.com/ManagedZone":
		return strings.HasPrefix(strings.ToLower(shortResourceName(uri)), "goog-psc-vpc-") ||
			strings.HasPrefix(strings.ToLower(displayName), "goog-psc-vpc-")
	default:
		return false
	}
}

func isDefaultServiceAccount(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	local, domain, ok := strings.Cut(e, "@")
	if !ok || local == "" || domain == "" {
		return false
	}
	if (domain == "developer.gserviceaccount.com" && strings.HasSuffix(local, "-compute")) ||
		domain == "appspot.gserviceaccount.com" ||
		domain == "cloudservices.gserviceaccount.com" ||
		domain == "cloudbuild.gserviceaccount.com" {
		return true
	}
	projSeg, ok := strings.CutSuffix(domain, ".iam.gserviceaccount.com")
	if !ok {
		return false
	}
	if strings.HasPrefix(local, prefixServiceDash) && isNumeric(strings.TrimPrefix(local, prefixServiceDash)) {
		return true
	}
	return isGoogleManagedSAProject(projSeg)
}

func isGoogleManagedSAProject(proj string) bool {
	p := strings.ToLower(strings.TrimSpace(proj))
	if strings.HasPrefix(p, "gcp-sa-") {
		return true
	}
	switch p {
	case "serverless-robot-prod",
		"container-engine-robot",
		"cloudcomposer-accounts",
		"dataproc-accounts",
		"cloud-filer",
		"cloudservices",
		"cloudbuild",
		"appspot",
		"developer":
		return true
	}
	return strings.HasSuffix(p, ".gserviceaccount.com")
}

func regionFromLocation(loc string) string {
	s := strings.TrimSpace(shortResourceName(loc))
	if s == "" || s == "global" {
		return ""
	}
	if i := strings.LastIndexByte(s, '-'); i > 0 && len(s)-i == 2 && s[i+1] >= 'a' && s[i+1] <= 'z' {
		return s[:i]
	}
	return s
}

func parsePrivateIPv4(host string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil || !addr.Is4() {
		return ""
	}
	b := addr.As4()
	switch {
	case b[0] == 10:
		return addr.String()
	case b[0] == 172 && b[1] >= 16 && b[1] <= 31:
		return addr.String()
	case b[0] == 192 && b[1] == 168:
		return addr.String()
	case b[0] == 100 && b[1] >= 64 && b[1] <= 127:
		return addr.String()
	default:
		return ""
	}
}

func mapProject(id string, projIdx map[string]string) string {
	if mapped, ok := projIdx[id]; ok && mapped != "" {
		return mapped
	}
	return id
}

func getStructField(st *structpb.Struct, key string) *structpb.Struct {
	if st == nil {
		return nil
	}
	v, ok := st.Fields[key]
	if !ok || v == nil {
		return nil
	}
	return v.GetStructValue()
}

func getStringField(st *structpb.Struct, key string) string {
	if st == nil {
		return ""
	}
	v, ok := st.Fields[key]
	if !ok || v == nil {
		return ""
	}
	return v.GetStringValue()
}

func getBoolField(st *structpb.Struct, key string) (bool, bool) {
	if st == nil {
		return false, false
	}
	v, ok := st.Fields[key]
	if !ok || v == nil {
		return false, false
	}
	if bv, ok := v.Kind.(*structpb.Value_BoolValue); ok {
		return bv.BoolValue, true
	}
	return false, false
}

func getBoolValue(st *structpb.Struct, key string) bool {
	v, _ := getBoolField(st, key)
	return v
}

func getIntField(st *structpb.Struct, key string) int {
	if st == nil {
		return 0
	}
	v, ok := st.Fields[key]
	if !ok || v == nil {
		return 0
	}
	if nv, ok := v.Kind.(*structpb.Value_NumberValue); ok {
		return int(nv.NumberValue)
	}
	return 0
}

func getListField(st *structpb.Struct, key string) []*structpb.Value {
	if st == nil {
		return nil
	}
	v, ok := st.Fields[key]
	if !ok || v == nil || v.GetListValue() == nil {
		return nil
	}
	return v.GetListValue().GetValues()
}

func getStringListField(st *structpb.Struct, key string) []string {
	vals := getListField(st, key)
	if len(vals) == 0 {
		return nil
	}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s := v.GetStringValue(); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func extractStringMap(st *structpb.Struct) map[string]string {
	if st == nil || len(st.GetFields()) == 0 {
		return nil
	}
	out := make(map[string]string, len(st.GetFields()))
	for k, v := range st.GetFields() {
		out[k] = v.GetStringValue()
	}
	return out
}

func normalizeSecretRef(raw, projID string, projIdx map[string]string) string {
	if strings.Contains(raw, "/") {
		return CanonicalizeAIP122WithService(raw, "secretmanager.googleapis.com", projIdx)
	}
	if projID != "" {
		return "//secretmanager.googleapis.com/projects/" + mapProject(projID, projIdx) + "/secrets/" + raw
	}
	return raw
}

func stripSecretVersion(uri string) string {
	if idx := strings.Index(uri, "/versions/"); idx > 0 {
		return uri[:idx]
	}
	return uri
}

func cloudSQLConnNameToURI(conn string, projIdx map[string]string) string {
	parts := strings.Split(strings.TrimSpace(conn), ":")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return ""
	}
	return prefixSQLProjects + mapProject(parts[0], projIdx) + segInstances + parts[2]
}

func parentBigQueryDatasetURI(canonURI string) string {
	for _, marker := range []string{"/tables/", "/routines/", "/models/"} {
		if idx := strings.Index(canonURI, marker); idx > 0 {
			return canonURI[:idx]
		}
	}
	return ""
}

func parentArtifactRepoURI(canonURI string) string {
	for _, marker := range []string{"/dockerImages/", "/packages/"} {
		if idx := strings.Index(canonURI, marker); idx > 0 {
			return canonURI[:idx]
		}
	}
	return ""
}

func extractGKEClusterURI(rawName, parentURI string, projIdx map[string]string) string {
	for _, candidate := range []string{rawName, parentURI} {
		canon := CanonicalizeAIP122(candidate, projIdx)
		if idx := strings.Index(canon, segClusters); idx > 0 {
			rest := canon[idx+len(segClusters):]
			clusterName, _, _ := strings.Cut(rest, "/")
			if clusterName != "" {
				return canon[:idx+len(segClusters)] + clusterName
			}
		}
	}
	return ""
}

func extractProjectID(canonURI string, ancestors []string, projIdx map[string]string) string {
	if p := extractSegmentAfter(canonURI, "projects"); p != "" {
		return mapProject(p, projIdx)
	}
	if p := extractSegmentAfter(canonURI, "apps"); p != "" {
		return mapProject(p, projIdx)
	}
	for _, anc := range ancestors {
		if strings.HasPrefix(anc, prefixProjects) {
			return mapProject(strings.TrimPrefix(anc, prefixProjects), projIdx)
		}
	}
	return ""
}

func extractLocationFromURI(canonURI string) string {
	for _, key := range []string{"locations", "regions", "zones"} {
		if loc := extractSegmentAfter(canonURI, key); loc != "" {
			return loc
		}
	}
	if strings.Contains(canonURI, "/global/") {
		return "global"
	}
	return ""
}

func extractSegmentAfter(uri, key string) string {
	marker := "/" + key + "/"
	idx := strings.Index(uri, marker)
	if idx < 0 {
		return ""
	}
	rest := uri[idx+len(marker):]
	seg, _, _ := strings.Cut(rest, "/")
	return seg
}

func shortResourceName(uri string) string {
	s := strings.TrimRight(uri, "/")
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func appendUnique(slice *[]string, v string) {
	if v == "" || slices.Contains(*slice, v) {
		return
	}
	*slice = append(*slice, v)
}

func appendUniqueMap[K comparable](m map[K][]string, key K, v string) {
	if v == "" {
		return
	}
	list := m[key]
	appendUnique(&list, v)
	m[key] = list
}
