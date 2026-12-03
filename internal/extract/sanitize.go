package extract

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

var (
	psaTenantRe = regexp.MustCompile(`^p[0-9a-f]{10,}-tp$`)

	// suppressedPlumbingServices salvaged from base_catalog.yaml control-plane/plumbing APIs.
	suppressedPlumbingServices = map[string]bool{
		"sts.googleapis.com":               true,
		"iamcredentials.googleapis.com":    true,
		svcIAM:                             true,
		"oauth2.googleapis.com":            true,
		"oslogin.googleapis.com":           true,
		"serviceusage.googleapis.com":      true,
		"servicemanagement.googleapis.com": true,
		"servicecontrol.googleapis.com":    true,
		svcCRM:                             true,
		svcCompute:                         true,
		svcContainer:                       true,
		"cloudasset.googleapis.com":        true,
		"orgpolicy.googleapis.com":         true,
		"cloudbilling.googleapis.com":      true,
		"recommender.googleapis.com":       true,
		"cloudapis.googleapis.com":         true,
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
		host != svcContainer &&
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

// SanitizeURL removes userinfo (credentials), query strings, and fragments from a URL,
// ensuring embedded credentials are never leaked even on unparseable or schemeless inputs.
func SanitizeURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) >= 5 && strings.EqualFold(s[:5], "jdbc:") {
		s = s[5:]
	}
	cleaned := stripRawURLCredentials(s)
	u, err := url.Parse(cleaned)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return sanitizeUnparsedURL(cleaned)
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func splitURLAuthorityPrefix(s string) (prefix, rest string, hasPrefix bool) {
	if strings.HasPrefix(s, "//") {
		return "//", s[2:], true
	}
	if scheme, after, ok := strings.Cut(s, "://"); ok && isValidURLScheme(scheme) {
		return scheme + "://", after, true
	}
	return "", s, false
}

func isValidURLScheme(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && (c < '0' || c > '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func stripRawURLCredentials(s string) string {
	prefix, rest, hasPrefix := splitURLAuthorityPrefix(s)
	head, tail, hasSlash := strings.Cut(rest, "/")
	at := strings.LastIndexByte(head, '@')
	if at < 0 || !shouldStripAuthorityUserinfo(head, at, hasPrefix, hasSlash) {
		return s
	}
	stripped := head[at+1:]
	if hasSlash {
		stripped += "/" + tail
	}
	return prefix + stripped
}

func shouldStripAuthorityUserinfo(head string, at int, hasPrefix, hasSlash bool) bool {
	sepIdx := strings.IndexAny(head[:at], "?#")
	if sepIdx < 0 {
		return hasPrefix || hasSlash || strings.ContainsRune(head[:at], ':')
	}
	beforeSep := head[:sepIdx]
	hostPart, portPart, hasColon := strings.Cut(beforeSep, ":")
	if hasColon {
		if !IsAllDigits(portPart) || head[sepIdx] == '#' || hasSlash || hostPart == "" {
			return true
		}
		return !strings.ContainsRune(head[sepIdx:at], '=')
	}
	return hasSlash && head[sepIdx] == '#' && !strings.ContainsRune(head[at+1:], '=')
}

func sanitizeUnparsedURL(s string) string {
	prefix, rest, _ := splitURLAuthorityPrefix(s)
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		beforeAt := rest[:at]
		sepIdx := strings.IndexAny(beforeAt, "?#")
		if sepIdx < 0 {
			if !strings.ContainsRune(beforeAt, '/') || hasNonPortColon(beforeAt) {
				rest = rest[at+1:]
			}
		} else if hasNonPortColon(beforeAt[:sepIdx]) {
			rest = rest[at+1:]
		}
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" {
		return ""
	}
	if prefix != "" {
		return prefix + strings.TrimRight(rest, "/")
	}
	return rest
}

func hasNonPortColon(s string) bool {
	head, _, _ := strings.Cut(s, "/")
	_, after, ok := strings.Cut(head, ":")
	return ok && !IsAllDigits(after)
}

func resolveComputeNetworkURI(raw, projID string, projIdx map[string]string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "/") {
		if projID != "" {
			return prefixComputeProjects + mapProject(projID, projIdx) + "/global/networks/" + s
		}
		return s
	}
	trimmed := strings.TrimLeft(s, "/")
	if strings.HasPrefix(trimmed, "global/networks/") && projID != "" {
		s = prefixProjects + mapProject(projID, projIdx) + "/" + trimmed
	}
	return CanonicalizeAIP122WithService(s, svcCompute, projIdx)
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
	reg := RegionFromLocation(location)
	if reg == "" || projID == "" {
		return ""
	}
	return prefixComputeProjects + mapProject(projID, projIdx) + "/regions/" + reg + "/subnetworks/" + s
}

func resolveVPCConnectorURI(raw, projID, location string, projIdx map[string]string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "/") {
		trimmed := strings.TrimLeft(s, "/")
		if strings.HasPrefix(trimmed, "locations/") && projID != "" {
			s = prefixProjects + mapProject(projID, projIdx) + "/" + trimmed
		}
		return CanonicalizeAIP122WithService(s, svcVPCAccess, projIdx)
	}
	reg := RegionFromLocation(location)
	if reg == "" || projID == "" {
		return s
	}
	return "//vpcaccess.googleapis.com/projects/" + mapProject(projID, projIdx) + segLocations + reg + "/connectors/" + s
}

func normalizeServiceAccountEmail(raw, defaultProject string, projIdx map[string]string) string {
	s := cleanServiceAccountRef(raw, projIdx)
	if s == "" {
		return ""
	}
	defProj := mapProject(strings.TrimSpace(defaultProject), projIdx)
	explicitProj, s := splitProjectServiceAccount(s, projIdx)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "@") {
		return s
	}
	if strings.EqualFold(s, "default") {
		return "default"
	}
	proj := defProj
	if explicitProj != "" {
		proj = explicitProj
	}
	return formatBareServiceAccount(s, proj, explicitProj, defProj)
}

func cleanServiceAccountRef(raw string, projIdx map[string]string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, segServiceAccounts) {
		s = mapProjectSegments(s, projIdx)
	}
	s = strings.TrimPrefix(stripHTTPURLScheme(s), "//")
	if rest, ok := strings.CutPrefix(s, "iam.googleapis.com/"); ok {
		s = stripLeadingAPIVersion(rest, svcIAM)
	}
	return strings.Trim(s, "/")
}

func splitProjectServiceAccount(s string, projIdx map[string]string) (explicitProj, account string) {
	rest, ok := strings.CutPrefix(s, prefixProjects)
	if !ok {
		return "", s
	}
	p, after, found := strings.Cut(rest, segServiceAccounts)
	if !found {
		return "", s
	}
	if p != "" && p != "-" {
		explicitProj = mapProject(p, projIdx)
	}
	return explicitProj, after
}

func formatBareServiceAccount(s, proj, explicitProj, defProj string) string {
	if strings.Contains(s, "/") || IsAllDigits(s) {
		return s
	}
	if proj != "" && !IsAllDigits(proj) {
		return s + "@" + proj + ".iam.gserviceaccount.com"
	}
	if explicitProj != "" && IsAllDigits(explicitProj) && explicitProj != defProj {
		return prefixProjects + explicitProj + segServiceAccounts + s
	}
	return s
}

// isDefaultSandboxAsset classifies GCP default/sandbox assets that should be suppressed
// when unreferenced (default VPC, default subnets, _Default/_Required LogBuckets/LogSinks,
// default Cloud Build buckets, default/Google-managed SAs, and auto-generated PSC DNS zones).
func isDefaultSandboxAsset(assetType, uri, displayName, networkAttr, emailAttr string) bool {
	switch assetType {
	case assetTypeNetwork:
		return ShortResourceName(uri) == "default" || displayName == "default"
	case assetTypeSubnetwork:
		if ShortResourceName(uri) != "default" && displayName != "default" {
			return false
		}
		return networkAttr == "" || strings.HasSuffix(strings.TrimRight(networkAttr, "/"), "/networks/default")
	case assetTypeLogBucket, assetTypeLogSink:
		name := ShortResourceName(uri)
		if name == "" {
			name = displayName
		}
		return name == "_Default" || name == "_Required"
	case assetTypeBucket:
		name := strings.ToLower(ShortResourceName(uri))
		if name == "" {
			name = strings.ToLower(displayName)
		}
		return strings.HasSuffix(name, "_cloudbuild") || strings.HasSuffix(name, "-cloudbuild-logs")
	case assetTypeServiceAccount:
		email := emailAttr
		if email == "" {
			email = ShortResourceName(uri)
		}
		return isDefaultServiceAccount(email)
	case "dns.googleapis.com/ManagedZone":
		return strings.HasPrefix(strings.ToLower(ShortResourceName(uri)), "goog-psc-vpc-") ||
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
		domain == "cloudbuild.gserviceaccount.com" ||
		domain == "system.gserviceaccount.com" {
		return true
	}
	projSeg, ok := strings.CutSuffix(domain, ".iam.gserviceaccount.com")
	if !ok {
		return false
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
		"compute-system",
		"gs-project-accounts",
		"dataflow-service-producer-prod",
		"containerregistry",
		"gcp-gae-service",
		"cloud-redis",
		"cloud-memcache-sa",
		"sourcerepo-service-accounts",
		"bigquery-encryption",
		"cloudservices",
		"cloudbuild",
		"appspot",
		"developer":
		return true
	}
	return strings.HasSuffix(p, ".gserviceaccount.com")
}

// RegionFromLocation extracts a GCP region from a location, zone, or resource path,
// stripping a trailing -[a-z] zone suffix and returning "" for empty or "global" inputs.
func RegionFromLocation(loc string) string {
	s := strings.TrimSpace(ShortResourceName(loc))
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
		return CanonicalizeAIP122WithService(raw, svcSecretManager, projIdx)
	}
	if projID != "" {
		return "//secretmanager.googleapis.com/projects/" + mapProject(projID, projIdx) + "/secrets/" + raw
	}
	return raw
}

func truncateBeforeAny(uri string, markers ...string) (string, bool) {
	for _, marker := range markers {
		if idx := strings.Index(uri, marker); idx > 0 {
			return uri[:idx], true
		}
	}
	return uri, false
}

func cloudSQLConnNameToURI(conn string, projIdx map[string]string) string {
	parts := strings.Split(strings.TrimSpace(conn), ":")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return ""
	}
	return prefixSQLProjects + mapProject(parts[0], projIdx) + segInstances + parts[2]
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

// ExtractProjectID extracts the GCP project ID or number from a canonical resource URI
// (ignoring wildcard "-" and "_" project segments), falling back to CAI ancestors.
func ExtractProjectID(uri string, ancestors []string) string {
	if p := extractSegmentAfter(uri, "projects"); p != "" && p != "-" && p != "_" {
		return p
	}
	if p := extractSegmentAfter(uri, "apps"); p != "" && p != "-" && p != "_" {
		return p
	}
	for _, anc := range ancestors {
		if p, ok := strings.CutPrefix(anc, prefixProjects); ok && p != "" && p != "-" && p != "_" {
			return p
		}
	}
	return ""
}

func extractProjectID(canonURI string, ancestors []string, projIdx map[string]string) string {
	return mapProject(ExtractProjectID(canonURI, ancestors), projIdx)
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

// ShortResourceName returns the final non-empty path segment of a GCP resource URI.
func ShortResourceName(uri string) string {
	s := strings.TrimRight(uri, "/")
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}

func shortResourceName(uri string) string {
	return ShortResourceName(uri)
}

// IsAllDigits reports whether s is non-empty and consists exclusively of ASCII digits 0-9.
func IsAllDigits(s string) bool {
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

// AppendUnique appends v to dst if v is non-empty and not already present.
func AppendUnique(dst []string, v string) []string {
	if v == "" || slices.Contains(dst, v) {
		return dst
	}
	return append(dst, v)
}

// UniqueSortedStrings returns a sorted, deduplicated copy of in (never nil).
func UniqueSortedStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

func appendUnique(slice *[]string, v string) {
	*slice = AppendUnique(*slice, v)
}

func appendUniqueMap[K comparable](m map[K][]string, key K, v string) {
	if v == "" {
		return
	}
	m[key] = AppendUnique(m[key], v)
}
