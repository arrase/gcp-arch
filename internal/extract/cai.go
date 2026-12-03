package extract

import (
	"container/heap"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/asset/apiv1/assetpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	caiPageSize = 1000
	// DefaultCloudBuildRuns is the default number of recent successful Cloud Build runs folded per trigger.
	DefaultCloudBuildRuns        = 3
	maxTriggerlessCloudBuildRuns = 5
)

// ExtractOptions configures a multi-project Stage 1 extraction run.
type ExtractOptions struct {
	Scopes         []string
	CloudBuildRuns int // <= 0 defaults to DefaultCloudBuildRuns (3)
}

// iamPolicyAssetTypes restricts CAI IAM_POLICY listing to organizational hierarchy and
// architectural resource types relevant for workload identity and resource-level edge attribution.
var iamPolicyAssetTypes = []string{
	assetTypeOrganization,
	assetTypeFolder,
	assetTypeProject,
	assetTypeServiceAccount,
	assetTypeSubnetwork,
	assetTypeBucket,
	"bigquery.googleapis.com/Dataset",
	"pubsub.googleapis.com/Topic",
	"pubsub.googleapis.com/Subscription",
	assetTypeSecret,
	assetTypeRunService,
	assetTypeRunJob,
	assetTypeRunWorkerPool,
	assetTypeCloudFunction,
	"aiplatform.googleapis.com/Endpoint",
	"aiplatform.googleapis.com/ReasoningEngine",
	"spanner.googleapis.com/Instance",
	"bigtableadmin.googleapis.com/Instance",
	"cloudtasks.googleapis.com/Queue",
	"workflows.googleapis.com/Workflow",
	assetTypeDataformRepo,
	assetTypeCryptoKey,
	"artifactregistry.googleapis.com/Repository",
}

type foldedCounterSpec struct {
	markers []string
	attrKey string
}

var (
	bqFoldedChildCounts = map[string]string{
		"bigquery.googleapis.com/Table":   "table_count",
		"bigquery.googleapis.com/Routine": "routine_count",
		"bigquery.googleapis.com/Model":   "model_count",
	}

	simpleFoldedCounters = map[string]foldedCounterSpec{
		"artifactregistry.googleapis.com/DockerImage": {markers: []string{segDockerImages, segPackages}, attrKey: "image_count"},
		"artifactregistry.googleapis.com/Package":     {markers: []string{segDockerImages, segPackages}, attrKey: "package_count"},
		"artifactregistry.googleapis.com/Version":     {markers: []string{segDockerImages, segPackages}, attrKey: "version_count"},
		"spanner.googleapis.com/Database":             {markers: []string{"/databases/"}, attrKey: "database_count"},
		"bigtableadmin.googleapis.com/Cluster":        {markers: []string{segClusters}, attrKey: "cluster_count"},
		"bigtableadmin.googleapis.com/Table":          {markers: []string{"/tables/"}, attrKey: "table_count"},
	}
)

type structuralRef struct {
	targetURI  string
	defaultSvc string
	direction  string // "out" (asset -> target) or "in" (target -> asset)
	detail     string
	kind       string // "", "http", "bucket", "bq_dataset", "cloudsql", "datastore_id"
}

type vpcPeeringInfo struct {
	name    string
	network string
	state   string
}

type runTrafficEntry struct {
	revisionName string
	latest       bool
}

type nicPrivateIP struct {
	ip         string
	network    string
	subnetwork string
}

type ingestedAsset struct {
	uri             string
	assetType       string
	projectID       string
	location        string
	displayName     string
	parentURI       string
	attrs           map[string]any
	capabilities    []string
	envRefs         []string
	secretRefs      []string
	labels          map[string]string
	computeMetadata map[string]string
	outboundRefs    []structuralRef
	vpcPeerings     []vpcPeeringInfo
	privateIPs      []string
	nicPrivateIPs   []nicPrivateIP
	runURLs         []string
	runTraffic      []runTrafficEntry
	runLatestReady  string
	aeSplit         map[string]float64
	frTarget        string
	frBackendSvc    string
	cbTriggerID     string
	cbRepoHost      string
	cbRepoOwner     string
	cbRepoName      string
	cbTriggerFilter string
	cbInlineRefs    []string
	cbInlineSecs    []string
	saUniqueID      string
	saEmail         string
	suppressed      bool
}

type urlMapBackendEntry struct {
	backendURI string
	paths      []string
}

type lbIntermediate struct {
	uri             string
	assetType       string
	projectID       string
	location        string
	urlMap          string
	service         string
	isTLS           bool
	defaultService  string
	urlMapHosts     []string
	urlMapBackends  []urlMapBackendEntry
	backendGroups   []string
	bucketName      string
	negCloudRunSvc  string
	negCloudFn      string
	negAppEngineSvc string
	negPSCTarget    string
}

type absorbedRecord struct {
	uri                 string
	assetType           string
	projectID           string
	router              string
	vpnGateway          string
	peerVpnGateway      string
	hub                 string
	linkedVPC           string
	linkedVPNs          []string
	linkedInterconnects []string
	gcsBucket           string
	privateConnection   string
	hostnames           []string
	vpc                 string
	parentURI           string
	privateIP           string
	bqSourceURI         string
	resourceSpecName    string
}

type revisionSummary struct {
	uri               string
	serviceAccount    string
	vpcConnector      string
	networkURI        string
	subnetURI         string
	envRefs           []string
	secretRefs        []string
	cloudSQLInstances []string
}

type iamBindingRecord struct {
	resourceURI   string
	assetType     string
	projectID     string
	role          string
	saEmails      []string
	conditionExpr string
}

type cbHeapKey struct {
	projectID string
	triggerID string
}

type cbBuildItem struct {
	uri            string
	createTime     time.Time
	refs           []string
	secretRefs     []string
	serviceAccount string
}

type cbBuildMinHeap []*cbBuildItem

func (h cbBuildMinHeap) Len() int { return len(h) }
func (h cbBuildMinHeap) Less(i, j int) bool {
	if !h[i].createTime.Equal(h[j].createTime) {
		return h[i].createTime.Before(h[j].createTime)
	}
	return h[i].uri < h[j].uri
}
func (h cbBuildMinHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *cbBuildMinHeap) Push(x any)   { *h = append(*h, x.(*cbBuildItem)) }
func (h *cbBuildMinHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	return item
}

type oosKey struct {
	targetProjectID string
	sourceKind      string
}

type extractState struct {
	scopes          []string
	readTime        time.Time
	cloudBuildRuns  int
	projIdx         map[string]string
	inScopeProjects map[string]bool

	orgs            map[string]OrgNode
	folders         map[string]FolderNode
	projects        map[string]ProjectNode
	enabledServices map[string]map[string]bool

	seenAssets         map[string]struct{}
	suppressed         map[string]int
	foldedCounts       map[string]map[string]int
	foldedExternalURIs map[string][]string

	assets       []*ingestedAsset
	assetsByURI  map[string]*ingestedAsset
	lbAssets     map[string]*lbIntermediate
	absorbed     map[string]*absorbedRecord
	revisions    map[string]*revisionSummary
	iamBindings  []*iamBindingRecord
	saByUniqueID map[string]string
	saByEmail    map[string]*ingestedAsset

	gke             *gkeState
	cbHeaps         map[cbHeapKey]*cbBuildMinHeap
	cbTriggers      map[cbHeapKey]string
	cbTriggerless   map[string]int
	gkeResolvedNEGs map[string]bool

	vpcPeers         map[string]map[string]bool
	psaTenants       map[string][]string // consumer VPC URI -> PSA tenant project IDs
	psaProjectSet    map[string]bool
	subnetToVPC      map[string]string
	connectorToVPC   map[string]string
	privateIPTargets map[netIPKey][]string
	runHostToURI     map[string]string
	runNameToURIs    map[string][]string

	edges             []FactEdge
	edgeIdx           map[string]int
	externalResources map[string]FactResource
	outOfScope        map[oosKey]*OutOfScopeHint
	referencedURIs    map[string]bool

	ledgerMu sync.Mutex
	ledger   []CoverageEntry
}

func newExtractState(scopes []string, aliases map[string]string, cbRuns int) *extractState {
	if cbRuns <= 0 {
		cbRuns = DefaultCloudBuildRuns
	}
	projIdx := make(map[string]string, len(aliases))
	for k, v := range aliases {
		if k != "" && v != "" {
			projIdx[k] = v
		}
	}
	return &extractState{
		scopes:             UniqueSortedStrings(scopes),
		cloudBuildRuns:     cbRuns,
		projIdx:            projIdx,
		inScopeProjects:    make(map[string]bool),
		orgs:               make(map[string]OrgNode),
		folders:            make(map[string]FolderNode),
		projects:           make(map[string]ProjectNode),
		enabledServices:    make(map[string]map[string]bool),
		seenAssets:         make(map[string]struct{}),
		suppressed:         make(map[string]int),
		foldedCounts:       make(map[string]map[string]int),
		foldedExternalURIs: make(map[string][]string),
		assetsByURI:        make(map[string]*ingestedAsset),
		lbAssets:           make(map[string]*lbIntermediate),
		absorbed:           make(map[string]*absorbedRecord),
		revisions:          make(map[string]*revisionSummary),
		saByUniqueID:       make(map[string]string),
		saByEmail:          make(map[string]*ingestedAsset),
		gke:                newGKEState(),
		cbHeaps:            make(map[cbHeapKey]*cbBuildMinHeap),
		cbTriggers:         make(map[cbHeapKey]string),
		cbTriggerless:      make(map[string]int),
		gkeResolvedNEGs:    make(map[string]bool),
		vpcPeers:           make(map[string]map[string]bool),
		psaTenants:         make(map[string][]string),
		psaProjectSet:      make(map[string]bool),
		subnetToVPC:        make(map[string]string),
		connectorToVPC:     make(map[string]string),
		privateIPTargets:   make(map[netIPKey][]string),
		runHostToURI:       make(map[string]string),
		runNameToURIs:      make(map[string][]string),
		edgeIdx:            make(map[string]int),
		externalResources:  make(map[string]FactResource),
		outOfScope:         make(map[oosKey]*OutOfScopeHint),
		referencedURIs:     make(map[string]bool),
	}
}

// Extract orchestrates Stage 1 multi-project read-only extraction across CAI (RESOURCE & IAM_POLICY),
// GKE Ingress/Service/Workload/Workload-Identity joins, in-stream Cloud Build Build folding,
// structural/private-IP/PSA/IAM edge resolution, and concurrent BigQuery/Dataflow/Monitoring enrichers,
// producing a deterministic, credential-scrubbed v3 FactsFile.
func Extract(ctx context.Context, clients *Clients, opts ExtractOptions) (*FactsFile, error) {
	if clients == nil || clients.Asset == nil {
		return nil, fmt.Errorf("extract requires initialized Clients with Asset service")
	}
	if len(opts.Scopes) == 0 {
		return nil, fmt.Errorf("at least one CAI scope (projects/..., folders/..., or organizations/...) is required")
	}

	st := newExtractState(opts.Scopes, clients.ProjectAliases, opts.CloudBuildRuns)

	// 1. ReadTime-pinned CAI RESOURCE & IAM_POLICY streaming.
	if err := st.collectCAI(ctx, clients); err != nil {
		return nil, err
	}
	st.seenAssets = nil

	// 2. Re-canonicalize with complete projIdx, reconcile active revisions, fold counts.
	st.reconcilePostCAI()
	st.revisions = nil
	st.foldedCounts = nil

	// 3. Suppress GKE node infra and index VPC/PSA peering, private IPs, and Cloud Run hosts.
	st.suppressGKENodeInfra()
	st.indexVPCAndPrivateIPs()
	st.backfillSubnetVPC()
	st.indexCloudRunHosts()

	// 4. Resolve GKE (ConfigMap refs, Workload Identity, Service->Workload, LB->NEG->Service, Ingress).
	st.resolveGKE()
	st.gke = nil

	// 5. Resolve Cloud Build triggers, synthetic GitHub/GitLab repos, and min-heap succeeded builds.
	st.resolveCloudBuild()
	st.cbHeaps = nil
	st.cbTriggers = nil

	// 6. Resolve remaining LB/structural pointers, env/ConfigMap refs, and IAM bindings.
	st.resolveStructuralAndIAM()
	st.iamBindings = nil
	st.lbAssets = nil
	st.absorbed = nil
	st.foldedExternalURIs = nil
	st.gkeResolvedNEGs = nil

	// 7. Run bounded concurrent enrichers (BigQuery SQL lineage, active Dataflow jobs, Cloud Monitoring).
	if err := st.runEnrichers(ctx, clients); err != nil {
		return nil, err
	}

	// 8. Prune unused default sandbox assets & assemble deterministic v3 FactsFile.
	st.pruneDefaultSandboxAssets()
	return st.buildFactsFile(), nil
}

func (st *extractState) addCoverage(entry CoverageEntry) {
	st.ledgerMu.Lock()
	defer st.ledgerMu.Unlock()
	st.ledger = append(st.ledger, entry)
}

func (st *extractState) addEdge(fromURI, toURI string, kind FactEdgeKind, detail string) {
	st.putEdge(FactEdge{FromURI: fromURI, ToURI: toURI, Kind: kind, Detail: detail})
}

// putEdge records e once per EdgeID; when the same edge is emitted both structurally and
// heuristically, the structural (non-heuristic) version wins.
func (st *extractState) putEdge(e FactEdge) {
	if e.FromURI == "" || e.ToURI == "" || e.FromURI == e.ToURI {
		return
	}
	e.ID = EdgeID(e.Kind, e.FromURI, e.ToURI, e.Detail)
	if i, seen := st.edgeIdx[e.ID]; seen {
		st.edges[i].Heuristic = st.edges[i].Heuristic && e.Heuristic
		return
	}
	st.edgeIdx[e.ID] = len(st.edges)
	st.edges = append(st.edges, e)
}

func (st *extractState) collectCAI(ctx context.Context, clients *Clients) error {
	pinnedReadTime, err := st.collectCAIResources(ctx, clients)
	if err != nil {
		return err
	}
	st.ensureExplicitProjectScopes()
	return st.collectCAIIAMPolicies(ctx, clients, pinnedReadTime)
}

func (st *extractState) collectCAIResources(ctx context.Context, clients *Clients) (*timestamppb.Timestamp, error) {
	var pinnedReadTime *timestamppb.Timestamp
	for _, scope := range st.scopes {
		if err := st.collectCAIResourceScope(ctx, clients, scope, &pinnedReadTime); err != nil {
			return nil, err
		}
	}
	return pinnedReadTime, nil
}

func (st *extractState) collectCAIResourceScope(ctx context.Context, clients *Clients, scope string, pinnedReadTime **timestamppb.Timestamp) error {
	pageToken := ""
	page := 0
	scanned := 0
	for {
		resp, err := listCAIPage(ctx, clients, &assetpb.ListAssetsRequest{
			Parent:      scope,
			ContentType: assetpb.ContentType_RESOURCE,
			PageSize:    caiPageSize,
			PageToken:   pageToken,
			ReadTime:    *pinnedReadTime,
		})
		if err != nil {
			handled, fatalErr := st.handleCAIScopeError(err, clients.QuotaProject, scope, "cai_resource", "RESOURCE")
			if handled {
				return nil
			}
			return fatalErr
		}

		page++
		if *pinnedReadTime == nil && resp.GetReadTime() != nil {
			*pinnedReadTime = resp.GetReadTime()
			st.readTime = (*pinnedReadTime).AsTime().UTC()
		}
		for _, a := range resp.GetAssets() {
			st.ingestAsset(a)
		}
		scanned += len(resp.GetAssets())
		clients.ReportProgress(false, "CAI RESOURCE %s: page %d (%d scanned, %d retained)", scope, page, scanned, len(st.assets))

		pageToken = resp.GetNextPageToken()
		if pageToken == "" {
			break
		}
	}
	clients.ReportProgress(true, "CAI RESOURCE %s: complete (%d pages, %d scanned, %d retained)", scope, page, scanned, len(st.assets))
	st.addCoverage(CoverageEntry{Scope: scope, Source: "cai_resource", State: CoverageOK})
	return nil
}

func (st *extractState) ensureExplicitProjectScopes() {
	for _, scope := range st.scopes {
		if !strings.HasPrefix(scope, prefixProjects) {
			continue
		}
		p := mapProject(strings.TrimPrefix(scope, prefixProjects), st.projIdx)
		if _, ok := st.projects[p]; !ok {
			st.projects[p] = ProjectNode{ProjectID: p, DisplayName: p}
		}
		st.inScopeProjects[p] = true
	}
}

func (st *extractState) collectCAIIAMPolicies(ctx context.Context, clients *Clients, pinnedReadTime *timestamppb.Timestamp) error {
	for _, scope := range st.scopes {
		if err := st.collectCAIIAMPolicyScope(ctx, clients, scope, pinnedReadTime); err != nil {
			return err
		}
	}
	return nil
}

func (st *extractState) collectCAIIAMPolicyScope(ctx context.Context, clients *Clients, scope string, pinnedReadTime *timestamppb.Timestamp) error {
	pageToken := ""
	page := 0
	for {
		resp, err := listCAIPage(ctx, clients, &assetpb.ListAssetsRequest{
			Parent:      scope,
			ContentType: assetpb.ContentType_IAM_POLICY,
			AssetTypes:  iamPolicyAssetTypes,
			PageSize:    caiPageSize,
			PageToken:   pageToken,
			ReadTime:    pinnedReadTime,
		})
		if err != nil {
			handled, fatalErr := st.handleCAIScopeError(err, clients.QuotaProject, scope, "cai_iam_policy", "IAM_POLICY")
			if handled {
				return nil
			}
			return fatalErr
		}

		page++
		for _, a := range resp.GetAssets() {
			st.ingestIAMPolicyAsset(a)
		}
		clients.ReportProgress(false, "CAI IAM_POLICY %s: page %d (%d bindings)", scope, page, len(st.iamBindings))

		pageToken = resp.GetNextPageToken()
		if pageToken == "" {
			break
		}
	}
	st.addCoverage(CoverageEntry{Scope: scope, Source: "cai_iam_policy", State: CoverageOK})
	return nil
}

func listCAIPage(ctx context.Context, clients *Clients, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
	return doRateLimited(ctx, clients.CAILimiter, clients.retryBackoff, func() (*assetpb.ListAssetsResponse, error) {
		return clients.Asset.ListAssets(ctx, req)
	})
}

func (st *extractState) handleCAIScopeError(err error, quotaProject, scope, source, contentLabel string) (degraded bool, fatalErr error) {
	var targetID, targetNum string
	if rawProj, ok := strings.CutPrefix(scope, prefixProjects); ok {
		if IsAllDigits(rawProj) {
			targetNum = rawProj
			if mapped := mapProject(rawProj, st.projIdx); mapped != rawProj {
				targetID = mapped
			}
		} else {
			targetID = rawProj
			targetNum = st.projectNumberFor(rawProj)
		}
	}
	ce := ClassifyGCPError(err, quotaProject, targetID, targetNum)
	if ce.IsFatalQuota() {
		return false, &QuotaProjectError{Classified: ce}
	}
	if ce.IsDegraded() {
		st.addCoverage(CoverageEntry{
			Scope:  scope,
			Source: source,
			State:  ce.CoverageState(),
			Detail: ce.Message,
		})
		return true, nil
	}
	return false, fmt.Errorf("CAI ListAssets(%s, %s): %w", contentLabel, scope, err)
}

func (st *extractState) ingestIAMPolicyAsset(a *assetpb.Asset) {
	pol := a.GetIamPolicy()
	if pol == nil {
		return
	}
	assetType := a.GetAssetType()
	isSubnetwork := assetType == assetTypeSubnetwork
	isOrgOrFolder := assetType == assetTypeOrganization || assetType == assetTypeFolder
	resURI := CanonicalizeAIP122(a.GetName(), st.projIdx)
	projID := extractProjectID(resURI, a.GetAncestors(), st.projIdx)
	for _, b := range pol.GetBindings() {
		role := b.GetRole()
		if role == "roles/iam.workloadIdentityUser" {
			continue
		}
		if isSubnetwork && !isSubnetAttachmentRole(role) {
			continue
		}
		if isOrgOrFolder && !broadAncestorRoles[role] {
			continue
		}
		saEmails := extractServiceAccountMembers(b.GetMembers())
		if len(saEmails) == 0 {
			continue
		}
		condExpr := ""
		if cond := b.GetCondition(); cond != nil {
			condExpr = cond.GetExpression()
		}
		st.iamBindings = append(st.iamBindings, &iamBindingRecord{
			resourceURI:   resURI,
			assetType:     assetType,
			projectID:     projID,
			role:          role,
			saEmails:      saEmails,
			conditionExpr: condExpr,
		})
	}
}

func extractServiceAccountMembers(members []string) []string {
	var out []string
	for _, m := range members {
		if email, ok := parseServiceAccountMember(m); ok {
			out = append(out, email)
		}
	}
	return UniqueSortedStrings(out)
}

func isSubnetAttachmentRole(role string) bool {
	return strings.Contains(role, "networkUser") ||
		strings.Contains(role, "compute.subnetworks.use")
}

func (st *extractState) isDuplicateAsset(assetType, rawName, canonURI string) bool {
	if rawName == "" && canonURI == "" {
		return false
	}
	if st.seenAssets == nil {
		st.seenAssets = make(map[string]struct{})
	}
	rawKey := ""
	if rawName != "" {
		rawKey = assetType + "\x00" + rawName
		if _, seen := st.seenAssets[rawKey]; seen {
			return true
		}
	}
	canonKey := ""
	if canonURI != "" {
		canonKey = assetType + "\x00" + canonURI
		if _, seen := st.seenAssets[canonKey]; seen {
			return true
		}
	}
	if rawKey != "" {
		st.seenAssets[rawKey] = struct{}{}
	}
	if canonKey != "" {
		st.seenAssets[canonKey] = struct{}{}
	}
	return false
}

func (st *extractState) ingestAsset(asset *assetpb.Asset) {
	if asset == nil {
		return
	}
	assetType := asset.GetAssetType()
	rawName := asset.GetName()
	res := asset.GetResource()
	var data *structpb.Struct
	if res != nil {
		data = res.GetData()
	}

	if st.ingestHierarchyAsset(assetType, rawName, res, data, asset.GetAncestors()) {
		return
	}

	canonURI := CanonicalizeAIP122(rawName, st.projIdx)
	if st.isDuplicateAsset(assetType, rawName, canonURI) {
		return
	}

	projID := extractProjectID(canonURI, asset.GetAncestors(), st.projIdx)
	location := ""
	if res != nil {
		location = res.GetLocation()
	}
	if location == "" {
		location = extractLocationFromURI(canonURI)
	}

	if st.ingestFoldedOrPlumbingAsset(canonURI, assetType, projID, location, res, data) {
		return
	}

	// Retained K8s workloads/services/ingresses: drop system namespaces into SuppressedPlumbingCounts.
	if isRetainedK8sAssetType(assetType) && isSystemK8sNamespace(extractK8sNamespace(canonURI, data)) {
		st.suppressed[assetType]++
		return
	}

	rec := &ingestedAsset{
		uri:         canonURI,
		assetType:   assetType,
		projectID:   projID,
		location:    location,
		displayName: extractDisplayName(canonURI, assetType, data),
		attrs:       ProjectAttributes(assetType, data, projID, st.projIdx),
		labels:      extractAssetLabels(data),
	}
	st.expandBareSubnetAttr(rec)
	st.expandBareVPCConnectorAttr(rec)

	if isRetainedK8sAssetType(assetType) {
		st.indexRetainedK8sAsset(rec, res, data)
	} else {
		st.extractRetainedMetadata(rec, data)
	}

	st.assets = append(st.assets, rec)
	st.assetsByURI[rec.uri] = rec
}

func (st *extractState) ingestHierarchyAsset(assetType, rawName string, res *assetpb.Resource, data *structpb.Struct, ancestors []string) bool {
	switch assetType {
	case assetTypeOrganization:
		st.ingestOrganization(rawName, data)
	case assetTypeFolder:
		st.ingestFolder(rawName, res, data, ancestors)
	case assetTypeProject:
		st.ingestProject(rawName, data, ancestors)
	case "serviceusage.googleapis.com/Service":
		st.ingestEnabledService(rawName, data, ancestors)
	default:
		return false
	}
	return true
}

func (st *extractState) ingestFoldedOrPlumbingAsset(canonURI, assetType, projID, location string, res *assetpb.Resource, data *structpb.Struct) bool {
	if countKey, ok := bqFoldedChildCounts[assetType]; ok {
		st.suppressed[assetType]++
		st.foldBigQueryChild(canonURI, countKey, data)
		return true
	}
	if spec, ok := simpleFoldedCounters[assetType]; ok {
		st.suppressed[assetType]++
		if parent, matched := truncateBeforeAny(canonURI, spec.markers...); matched {
			st.addFoldCount(parent, spec.attrKey)
		}
		return true
	}
	return st.ingestSpecializedFoldedOrPlumbing(canonURI, assetType, projID, location, res, data)
}

func (st *extractState) ingestSpecializedFoldedOrPlumbing(canonURI, assetType, projID, location string, res *assetpb.Resource, data *structpb.Struct) bool {
	switch assetType {
	case "cloudbuild.googleapis.com/Build":
		st.suppressed[assetType]++
		st.ingestCloudBuildRun(canonURI, projID, data)
		return true
	case "container.googleapis.com/NodePool":
		st.suppressed[assetType]++
		st.foldNodePool(canonURI, res.GetParent(), data)
		return true
	case "k8s.io/Namespace":
		st.suppressed[assetType]++
		st.addFoldCount(extractGKEClusterURI(canonURI, res.GetParent(), st.projIdx), "namespace_count")
		return true
	case "k8s.io/ServiceAccount":
		st.suppressed[assetType]++
		clusterURI := extractGKEClusterURI(canonURI, res.GetParent(), st.projIdx)
		st.gke.indexK8sServiceAccount(clusterURI, extractK8sNamespace(canonURI, data), extractK8sName(canonURI, data), data)
		return true
	case "k8s.io/ConfigMap":
		st.suppressed[assetType]++
		clusterURI := extractGKEClusterURI(canonURI, res.GetParent(), st.projIdx)
		st.gke.indexK8sConfigMap(clusterURI, extractK8sNamespace(canonURI, data), extractK8sName(canonURI, data), data, st.projIdx)
		return true
	case "run.googleapis.com/Revision":
		st.suppressed[assetType]++
		st.foldCloudRunRevision(canonURI, projID, data)
		return true
	case "appengine.googleapis.com/Version":
		st.suppressed[assetType]++
		st.foldAppEngineVersion(canonURI, data)
		return true
	case "compute.googleapis.com/TargetHttpProxy",
		"compute.googleapis.com/TargetHttpsProxy",
		"compute.googleapis.com/TargetGrpcProxy",
		"compute.googleapis.com/TargetTcpProxy",
		"compute.googleapis.com/TargetSslProxy",
		"compute.googleapis.com/UrlMap",
		"compute.googleapis.com/BackendService",
		"compute.googleapis.com/BackendBucket",
		"compute.googleapis.com/NetworkEndpointGroup":
		st.suppressed[assetType]++
		st.ingestLBIntermediate(canonURI, assetType, projID, location, data)
		return true
	case "compute.googleapis.com/VpnTunnel",
		"networkconnectivity.googleapis.com/Spoke",
		"datastream.googleapis.com/ConnectionProfile",
		"datastream.googleapis.com/PrivateConnection",
		"alloydb.googleapis.com/Instance",
		"aiplatform.googleapis.com/FeatureView",
		"analyticshub.googleapis.com/Listing",
		"dataplex.googleapis.com/Asset":
		st.suppressed[assetType]++
		st.ingestAbsorbedRecord(canonURI, assetType, projID, data)
		return true
	}
	if IsPlumbingAssetType(assetType) {
		st.suppressed[assetType]++
		return true
	}
	return false
}

func (st *extractState) foldNodePool(canonURI, resParent string, data *structpb.Struct) {
	clusterURI := extractGKEClusterURI(canonURI, resParent, st.projIdx)
	st.addFoldCount(clusterURI, "node_pool_count")
	if clusterURI == "" {
		return
	}
	for _, ig := range getStringListField(data, "instanceGroupUrls") {
		appendUniqueMap(st.gke.clusterIGURLs, clusterURI, CanonicalizeAIP122WithService(ig, svcCompute, st.projIdx))
	}
}

func (st *extractState) expandBareSubnetAttr(rec *ingestedAsset) {
	sub := getAttrString(rec.attrs, "subnet")
	if sub == "" || strings.Contains(sub, "/") {
		return
	}
	subProj := getAttrString(rec.attrs, "subnet_project")
	if subProj == "" {
		subProj = rec.projectID
	}
	if expanded := resolveComputeSubnetURI(sub, subProj, rec.location, st.projIdx); expanded != "" {
		rec.attrs["subnet"] = expanded
	}
}

func (st *extractState) expandBareVPCConnectorAttr(rec *ingestedAsset) {
	conn := getAttrString(rec.attrs, "vpc_connector")
	if conn == "" || strings.Contains(conn, "/") {
		return
	}
	if expanded := resolveVPCConnectorURI(conn, rec.projectID, rec.location, st.projIdx); expanded != "" {
		rec.attrs["vpc_connector"] = expanded
	}
}

func (st *extractState) indexRetainedK8sAsset(rec *ingestedAsset, res *assetpb.Resource, data *structpb.Struct) {
	clusterURI := extractGKEClusterURI(rec.uri, res.GetParent(), st.projIdx)
	ns := extractK8sNamespace(rec.uri, data)
	name := extractK8sName(rec.uri, data)
	rec.parentURI = clusterURI
	if ns != "" {
		rec.setAttr("namespace", ns)
	}
	switch rec.assetType {
	case "apps.k8s.io/Deployment", "apps.k8s.io/StatefulSet", "apps.k8s.io/DaemonSet",
		"batch.k8s.io/CronJob", "batch.k8s.io/Job":
		rec.envRefs, rec.secretRefs = st.gke.indexK8sWorkload(rec.uri, rec.assetType, clusterURI, ns, rec.projectID, data, st.projIdx)
	case "k8s.io/Service":
		st.gke.indexK8sService(rec.uri, clusterURI, ns, name, rec.projectID, data)
	case "networking.k8s.io/Ingress":
		st.gke.indexK8sIngress(rec.uri, clusterURI, ns, rec.projectID, data)
	}
}

func (st *extractState) ingestCloudBuildRun(canonURI, projID string, data *structpb.Struct) {
	if data == nil || !strings.EqualFold(strings.TrimSpace(getStringField(data, "status")), "SUCCESS") {
		return
	}
	triggerID := strings.TrimSpace(getStringField(data, "buildTriggerId"))
	ts := parseBuildTime(data)
	refs, secRefs := extractCloudBuildPayloadRefs(data, st.projIdx)
	sa := strings.TrimSpace(getStringField(data, "serviceAccount"))

	item := &cbBuildItem{
		uri:            canonURI,
		createTime:     ts,
		refs:           refs,
		secretRefs:     secRefs,
		serviceAccount: sa,
	}
	key := cbHeapKey{projectID: projID, triggerID: triggerID}
	h, ok := st.cbHeaps[key]
	if !ok {
		h = &cbBuildMinHeap{}
		heap.Init(h)
		st.cbHeaps[key] = h
	}
	for _, existing := range *h {
		if existing.uri == item.uri {
			return
		}
	}
	limit := st.cloudBuildRuns
	if triggerID == "" {
		limit = maxTriggerlessCloudBuildRuns
	}
	if h.Len() < limit {
		heap.Push(h, item)
		return
	}
	oldest := (*h)[0]
	if item.createTime.After(oldest.createTime) || (item.createTime.Equal(oldest.createTime) && item.uri > oldest.uri) {
		(*h)[0] = item
		heap.Fix(h, 0)
	}
}

func parseBuildTime(data *structpb.Struct) time.Time {
	for _, field := range []string{"createTime", "startTime", "finishTime"} {
		if raw := strings.TrimSpace(getStringField(data, field)); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				return t.UTC()
			}
		}
	}
	return time.Time{}
}

func (st *extractState) ingestOrganization(rawName string, data *structpb.Struct) {
	orgID := ShortResourceName(rawName)
	if orgID == "" {
		orgID = ShortResourceName(getStringField(data, "name"))
	}
	if orgID == "" {
		return
	}
	dn := strings.TrimSpace(getStringField(data, "displayName"))
	existing := st.orgs[orgID]
	if dn == "" {
		dn = existing.DisplayName
	}
	st.orgs[orgID] = OrgNode{OrgID: orgID, DisplayName: dn}
}

func (st *extractState) ingestFolder(rawName string, res *assetpb.Resource, data *structpb.Struct, ancestors []string) {
	folderID := ShortResourceName(rawName)
	if folderID == "" {
		folderID = ShortResourceName(getStringField(data, "name"))
	}
	if folderID == "" {
		return
	}
	dn := strings.TrimSpace(getStringField(data, "displayName"))
	parent := strings.TrimSpace(getStringField(data, "parent"))
	if parent == "" && res != nil {
		parent = strings.TrimSpace(res.GetParent())
	}
	if parent == "" && len(ancestors) >= 2 {
		parent = ancestors[1]
	}
	parent = strings.TrimPrefix(parent, "//cloudresourcemanager.googleapis.com/")
	existing := st.folders[folderID]
	if dn == "" {
		dn = existing.DisplayName
	}
	if parent == "" {
		parent = existing.Parent
	}
	st.folders[folderID] = FolderNode{FolderID: folderID, DisplayName: dn, Parent: parent}
}

func (st *extractState) ingestProject(rawName string, data *structpb.Struct, ancestors []string) {
	p := ProjectNode{
		ProjectID:     strings.TrimSpace(getStringField(data, "projectId")),
		ProjectNumber: strings.TrimSpace(getStringField(data, "projectNumber")),
		DisplayName:   strings.TrimSpace(getStringField(data, "name")),
		Parent:        resolveProjectParent(data, ancestors),
	}
	populateProjectIdentity(&p, rawName, st.projIdx)
	if p.ProjectID == "" {
		return
	}
	if IsPSATenantProject(p.ProjectID) {
		p.IsPSATenant = true
		st.psaProjectSet[p.ProjectID] = true
	}
	if existing, ok := st.projects[p.ProjectID]; ok {
		p = mergeProjectNodes(p, existing)
	}
	st.projects[p.ProjectID] = p
	st.inScopeProjects[p.ProjectID] = true
	if p.ProjectNumber != "" {
		st.projIdx[p.ProjectNumber] = p.ProjectID
	}
}

func populateProjectIdentity(p *ProjectNode, rawName string, projIdx map[string]string) {
	if p.ProjectNumber == "" {
		if last := ShortResourceName(rawName); IsAllDigits(last) {
			p.ProjectNumber = last
		} else if p.ProjectID == "" {
			p.ProjectID = last
		}
	}
	if p.ProjectID == "" {
		p.ProjectID = mapProject(p.ProjectNumber, projIdx)
	}
	if p.DisplayName == "" {
		p.DisplayName = p.ProjectID
	}
}

func resolveProjectParent(data *structpb.Struct, ancestors []string) string {
	if len(ancestors) >= 2 {
		return ancestors[1]
	}
	parent := getStructField(data, "parent")
	if parent == nil {
		return ""
	}
	pt := strings.TrimSpace(getStringField(parent, "type"))
	pid := strings.TrimSpace(getStringField(parent, "id"))
	if pt != "" && pid != "" {
		return pt + "s/" + pid
	}
	return ""
}

func (st *extractState) ingestEnabledService(rawName string, data *structpb.Struct, ancestors []string) {
	if state := getStringField(data, "state"); state != "" && state != "ENABLED" {
		return
	}
	canon := CanonicalizeAIP122(rawName, st.projIdx)
	projID := extractProjectID(canon, ancestors, st.projIdx)
	svcName := ShortResourceName(canon)
	if cfg := getStructField(data, "config"); cfg != nil {
		if n := getStringField(cfg, "name"); n != "" {
			svcName = n
		}
	}
	if projID == "" || svcName == "" {
		return
	}
	set, ok := st.enabledServices[projID]
	if !ok {
		set = make(map[string]bool)
		st.enabledServices[projID] = set
	}
	set[strings.ToLower(svcName)] = true
}

func (st *extractState) addFoldCount(parentURI, attrKey string) {
	if parentURI == "" || attrKey == "" {
		return
	}
	m, ok := st.foldedCounts[parentURI]
	if !ok {
		m = make(map[string]int)
		st.foldedCounts[parentURI] = m
	}
	m[attrKey]++
}

func (st *extractState) addFoldedExternalURI(dsURI, u string) {
	appendUniqueMap(st.foldedExternalURIs, dsURI, u)
}

func (st *extractState) foldBigQueryChild(canonURI, countKey string, data *structpb.Struct) {
	dsURI, ok := truncateBeforeAny(canonURI, "/tables/", "/routines/", "/models/")
	if !ok {
		return
	}
	st.addFoldCount(dsURI, countKey)
	if data == nil {
		return
	}
	switch countKey {
	case "table_count":
		st.foldBigQueryExternalTable(dsURI, getStructField(data, "externalDataConfiguration"))
	case "routine_count":
		st.foldBigQueryRemoteConnEndpoint(dsURI, getStructField(data, "remoteFunctionOptions"))
	case "model_count":
		st.foldBigQueryRemoteConnEndpoint(dsURI, getStructField(data, "remoteModelInfo"))
	}
}

func (st *extractState) foldBigQueryExternalTable(dsURI string, ext *structpb.Struct) {
	if ext == nil {
		return
	}
	for _, u := range getStringListField(ext, "sourceUris") {
		st.addFoldedExternalURI(dsURI, CanonicalizeAIP122(SanitizeURL(u), st.projIdx))
	}
	if conn := getStringField(ext, "connectionId"); conn != "" {
		st.addFoldedExternalURI(dsURI, normalizeBigQueryConnectionURI(conn, st.projIdx))
	}
}

func (st *extractState) foldBigQueryRemoteConnEndpoint(dsURI string, remote *structpb.Struct) {
	if remote == nil {
		return
	}
	if conn := getStringField(remote, "connection"); conn != "" {
		st.addFoldedExternalURI(dsURI, normalizeBigQueryConnectionURI(conn, st.projIdx))
	}
	if ep := getStringField(remote, "endpoint"); ep != "" {
		st.addFoldedExternalURI(dsURI, CanonicalizeAIP122(SanitizeURL(ep), st.projIdx))
	}
}

func normalizeBigQueryConnectionURI(conn string, projIdx map[string]string) string {
	s := strings.TrimSpace(conn)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "/") {
		parts := strings.SplitN(s, ".", 3)
		if len(parts) == 3 && parts[0] != "" && parts[1] != "" && parts[2] != "" {
			return "//bigqueryconnection.googleapis.com/projects/" + mapProject(parts[0], projIdx) + segLocations + parts[1] + "/connections/" + parts[2]
		}
	}
	return CanonicalizeAIP122WithService(s, svcBigQueryConnection, projIdx)
}

func (st *extractState) foldCloudRunRevision(canonURI, projID string, data *structpb.Struct) {
	rev := &revisionSummary{uri: canonURI}
	if data != nil {
		loc := extractLocationFromURI(canonURI)
		spec := getStructField(data, "spec")
		meta := getStructField(data, "metadata")
		st.extractCloudRunRevisionAnnotations(rev, projID, loc, getStructField(meta, "annotations"))
		st.extractCloudRunRevisionAnnotations(rev, projID, loc, getStructField(data, "annotations"))
		rev.serviceAccount = getStringField(data, "serviceAccount")
		if rev.serviceAccount == "" && spec != nil {
			rev.serviceAccount = getStringField(spec, "serviceAccountName")
		}
		st.extractCloudRunRevisionVPC(rev, projID, loc, getStructField(data, "vpcAccess"))
		targets := podRefTargets{
			projID:           projID,
			projIdx:          st.projIdx,
			allowBareSecrets: true,
			envRefs:          &rev.envRefs,
			secretRefs:       &rev.secretRefs,
			cloudSQL:         &rev.cloudSQLInstances,
		}
		extractContainerAndInitRefs(data, targets)
		if spec != nil {
			extractContainerAndInitRefs(spec, targets)
		}
	}
	st.revisions[canonURI] = rev
}

func (st *extractState) extractCloudRunRevisionAnnotations(rev *revisionSummary, projID, loc string, ann *structpb.Struct) {
	if ann == nil {
		return
	}
	if conn := getStringField(ann, "run.googleapis.com/vpc-access-connector"); conn != "" {
		rev.vpcConnector = resolveVPCConnectorURI(conn, projID, loc, st.projIdx)
	}
	netRaw, subRaw := parseRunNetworkInterfacesAnnotation(getStringField(ann, "run.googleapis.com/network-interfaces"))
	if rev.networkURI == "" && netRaw != "" {
		rev.networkURI = canonicalizeComputePathIfSlash(netRaw, st.projIdx)
	}
	if rev.subnetURI == "" && subRaw != "" {
		rev.subnetURI = canonicalizeComputePathIfSlash(subRaw, st.projIdx)
	}
	for _, inst := range strings.Split(getStringField(ann, "run.googleapis.com/cloudsql-instances"), ",") {
		appendUnique(&rev.cloudSQLInstances, cloudSQLConnNameToURI(inst, st.projIdx))
	}
}

func (st *extractState) extractCloudRunRevisionVPC(rev *revisionSummary, projID, loc string, vpc *structpb.Struct) {
	if vpc == nil {
		return
	}
	if conn := getStringField(vpc, "connector"); conn != "" {
		rev.vpcConnector = resolveVPCConnectorURI(conn, projID, loc, st.projIdx)
	}
	for _, nicVal := range getListField(vpc, "networkInterfaces") {
		nic := nicVal.GetStructValue()
		if nic == nil {
			continue
		}
		if n := getStringField(nic, "network"); n != "" {
			rev.networkURI = canonicalizeComputePathIfSlash(n, st.projIdx)
		}
		if s := getStringField(nic, "subnetwork"); s != "" {
			rev.subnetURI = canonicalizeComputePathIfSlash(s, st.projIdx)
		}
		break
	}
}

func canonicalizeComputePathIfSlash(raw string, projIdx map[string]string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.Contains(s, "/") {
		return s
	}
	return CanonicalizeAIP122WithService(s, svcCompute, projIdx)
}

func (st *extractState) foldAppEngineVersion(canonURI string, data *structpb.Struct) {
	rev := &revisionSummary{uri: canonURI}
	if data != nil {
		rev.serviceAccount = getStringField(data, "serviceAccount")
		if name := getStringField(getStructField(data, "vpcAccessConnector"), "name"); name != "" {
			rev.vpcConnector = CanonicalizeAIP122WithService(name, svcVPCAccess, st.projIdx)
		}
		extractEnvMapRefs(getStructField(data, "envVariables"), st.projIdx, &rev.envRefs, &rev.secretRefs)
	}
	st.revisions[canonURI] = rev
}

func (st *extractState) ingestLBIntermediate(canonURI, assetType, projID, location string, data *structpb.Struct) {
	lb := &lbIntermediate{
		uri:       canonURI,
		assetType: assetType,
		projectID: projID,
		location:  location,
	}
	switch assetType {
	case "compute.googleapis.com/TargetHttpProxy", "compute.googleapis.com/TargetGrpcProxy":
		lb.urlMap = CanonicalizeAIP122WithService(getStringField(data, "urlMap"), svcCompute, st.projIdx)
	case "compute.googleapis.com/TargetHttpsProxy":
		lb.isTLS = true
		lb.urlMap = CanonicalizeAIP122WithService(getStringField(data, "urlMap"), svcCompute, st.projIdx)
	case "compute.googleapis.com/TargetTcpProxy":
		lb.service = CanonicalizeAIP122WithService(getStringField(data, "service"), svcCompute, st.projIdx)
	case "compute.googleapis.com/TargetSslProxy":
		lb.isTLS = true
		lb.service = CanonicalizeAIP122WithService(getStringField(data, "service"), svcCompute, st.projIdx)
	case "compute.googleapis.com/UrlMap":
		st.ingestURLMap(lb, data)
	case "compute.googleapis.com/BackendService":
		for _, beVal := range getListField(data, "backends") {
			if grp := getStringField(beVal.GetStructValue(), "group"); grp != "" {
				appendUnique(&lb.backendGroups, CanonicalizeAIP122WithService(grp, svcCompute, st.projIdx))
			}
		}
	case "compute.googleapis.com/BackendBucket":
		lb.bucketName = strings.TrimSpace(getStringField(data, "bucketName"))
	case "compute.googleapis.com/NetworkEndpointGroup":
		lb.negCloudRunSvc = getStringField(getStructField(data, "cloudRun"), "service")
		lb.negCloudFn = getStringField(getStructField(data, "cloudFunction"), "function")
		lb.negAppEngineSvc = getStringField(getStructField(data, "appEngine"), "service")
		if psc := getStringField(data, "pscTargetService"); psc != "" {
			lb.negPSCTarget = CanonicalizeAIP122WithService(psc, svcCompute, st.projIdx)
		}
	}
	st.lbAssets[canonURI] = lb
}

func (st *extractState) ingestURLMap(lb *lbIntermediate, data *structpb.Struct) {
	lb.defaultService = CanonicalizeAIP122WithService(getStringField(data, "defaultService"), svcCompute, st.projIdx)
	for _, hrVal := range getListField(data, "hostRules") {
		for _, h := range getStringListField(hrVal.GetStructValue(), "hosts") {
			if h != "*" {
				appendUnique(&lb.urlMapHosts, h)
			}
		}
	}
	for _, pmVal := range getListField(data, "pathMatchers") {
		if pm := pmVal.GetStructValue(); pm != nil {
			st.ingestURLMapPathMatcher(lb, pm)
		}
	}
}

func (st *extractState) ingestURLMapPathMatcher(lb *lbIntermediate, pm *structpb.Struct) {
	if ds := getStringField(pm, "defaultService"); ds != "" {
		lb.urlMapBackends = append(lb.urlMapBackends, urlMapBackendEntry{
			backendURI: CanonicalizeAIP122WithService(ds, svcCompute, st.projIdx),
		})
	}
	for _, prVal := range getListField(pm, "pathRules") {
		pr := prVal.GetStructValue()
		if svc := getStringField(pr, "service"); svc != "" {
			lb.urlMapBackends = append(lb.urlMapBackends, urlMapBackendEntry{
				backendURI: CanonicalizeAIP122WithService(svc, svcCompute, st.projIdx),
				paths:      getStringListField(pr, "paths"),
			})
		}
	}
	for _, rrVal := range getListField(pm, "routeRules") {
		if rr := rrVal.GetStructValue(); rr != nil {
			st.ingestURLMapRouteRule(lb, rr)
		}
	}
}

func (st *extractState) ingestURLMapRouteRule(lb *lbIntermediate, rr *structpb.Struct) {
	var paths []string
	for _, mrVal := range getListField(rr, "matchRules") {
		mr := mrVal.GetStructValue()
		if p := getStringField(mr, "prefixMatch"); p != "" {
			appendUnique(&paths, p)
		} else if p := getStringField(mr, "fullPathMatch"); p != "" {
			appendUnique(&paths, p)
		}
	}
	if svc := getStringField(rr, "service"); svc != "" {
		lb.urlMapBackends = append(lb.urlMapBackends, urlMapBackendEntry{
			backendURI: CanonicalizeAIP122WithService(svc, svcCompute, st.projIdx),
			paths:      paths,
		})
	}
	for _, wbVal := range getListField(getStructField(rr, "routeAction"), "weightedBackendServices") {
		if bs := getStringField(wbVal.GetStructValue(), "backendService"); bs != "" {
			lb.urlMapBackends = append(lb.urlMapBackends, urlMapBackendEntry{
				backendURI: CanonicalizeAIP122WithService(bs, svcCompute, st.projIdx),
				paths:      paths,
			})
		}
	}
}

func (st *extractState) ingestAbsorbedRecord(canonURI, assetType, projID string, data *structpb.Struct) {
	rec := &absorbedRecord{
		uri:       canonURI,
		assetType: assetType,
		projectID: projID,
	}
	switch assetType {
	case "compute.googleapis.com/VpnTunnel":
		rec.router = CanonicalizeAIP122WithService(getStringField(data, "router"), svcCompute, st.projIdx)
		gw := getStringField(data, "vpnGateway")
		if gw == "" {
			gw = getStringField(data, "targetVpnGateway")
		}
		rec.vpnGateway = CanonicalizeAIP122WithService(gw, svcCompute, st.projIdx)
		rec.peerVpnGateway = CanonicalizeAIP122WithService(getStringField(data, "peerGcpGateway"), svcCompute, st.projIdx)
	case "networkconnectivity.googleapis.com/Spoke":
		st.populateNCCSpokeRecord(rec, data)
	case "datastream.googleapis.com/ConnectionProfile":
		st.populateDatastreamProfileRecord(rec, data)
	case "datastream.googleapis.com/PrivateConnection":
		if vpc := getStringField(getStructField(data, "vpcPeeringConfig"), "vpc"); vpc != "" {
			rec.vpc = CanonicalizeAIP122WithService(vpc, svcCompute, st.projIdx)
		}
	case "alloydb.googleapis.com/Instance":
		if p, ok := truncateBeforeAny(canonURI, segInstances); ok {
			rec.parentURI = p
		}
		rec.privateIP = parsePrivateIPv4(getStringField(data, "ipAddress"))
	case "aiplatform.googleapis.com/FeatureView":
		if p, ok := truncateBeforeAny(canonURI, "/featureViews/"); ok {
			rec.parentURI = p
		}
		rec.bqSourceURI = getStringField(getStructField(data, "bigQuerySource"), "uri")
	case "analyticshub.googleapis.com/Listing":
		if p, ok := truncateBeforeAny(canonURI, "/listings/"); ok {
			rec.parentURI = p
		}
		rec.bqSourceURI = getStringField(getStructField(data, "bigqueryDataset"), "dataset")
	case "dataplex.googleapis.com/Asset":
		if p, ok := truncateBeforeAny(canonURI, "/zones/"); ok {
			rec.parentURI = p
		}
		rec.resourceSpecName = getStringField(getStructField(data, "resourceSpec"), "name")
	}
	st.absorbed[canonURI] = rec
}

func (st *extractState) populateNCCSpokeRecord(rec *absorbedRecord, data *structpb.Struct) {
	rec.hub = CanonicalizeAIP122WithService(getStringField(data, "hub"), svcNetworkConnectivity, st.projIdx)
	if rec.hub != "" {
		st.addFoldCount(rec.hub, "spoke_count")
	}
	if vpc := getStringField(getStructField(data, "linkedVpcNetwork"), "uri"); vpc != "" {
		rec.linkedVPC = CanonicalizeAIP122WithService(vpc, svcCompute, st.projIdx)
	}
	for _, u := range getStringListField(getStructField(data, "linkedVpnTunnels"), "uris") {
		rec.linkedVPNs = append(rec.linkedVPNs, CanonicalizeAIP122WithService(u, svcCompute, st.projIdx))
	}
	for _, u := range getStringListField(getStructField(data, "linkedInterconnectAttachments"), "uris") {
		rec.linkedInterconnects = append(rec.linkedInterconnects, CanonicalizeAIP122WithService(u, svcCompute, st.projIdx))
	}
}

func (st *extractState) populateDatastreamProfileRecord(rec *absorbedRecord, data *structpb.Struct) {
	rec.gcsBucket = getStringField(getStructField(data, "gcsProfile"), "bucket")
	if pc := getStringField(getStructField(data, "privateConnectivity"), "privateConnection"); pc != "" {
		rec.privateConnection = CanonicalizeAIP122WithService(pc, svcDatastream, st.projIdx)
	}
	for _, prof := range []string{"mysqlProfile", "postgresqlProfile", "oracleProfile", "sqlServerProfile"} {
		if h := strings.TrimSpace(getStringField(getStructField(data, prof), "hostname")); h != "" {
			appendUnique(&rec.hostnames, h)
		}
	}
}

func getAttrString(attrs map[string]any, key string) string {
	if attrs == nil {
		return ""
	}
	s, _ := attrs[key].(string)
	return s
}
