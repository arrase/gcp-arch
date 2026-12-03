package extract

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"cloud.google.com/go/asset/apiv1/assetpb"
	"cloud.google.com/go/auth/credentials"
	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	htransport "google.golang.org/api/transport/http"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	sourceVertexModel = "vertex.model"
	svcAIPlatform     = "aiplatform.googleapis.com"
)

// ProbeStatus indicates the outcome of a lightweight preflight permission probe.
type ProbeStatus string

// Supported ProbeStatus outcomes.
const (
	ProbeGranted         ProbeStatus = "GRANTED"
	ProbeDenied          ProbeStatus = "DENIED"
	ProbeVPCSC           ProbeStatus = "VPC_SC_BLOCKED"
	ProbeServiceDisabled ProbeStatus = "SERVICE_DISABLED"
	ProbeQuotaError      ProbeStatus = "QUOTA_PROJECT_ERROR"
	ProbeError           ProbeStatus = "ERROR"
)

// PreflightProbe records the outcome and remediation guidance for one API/scope probe.
type PreflightProbe struct {
	Scope        string      `json:"scope"`
	Source       string      `json:"source"`
	RequiredRole string      `json:"required_role,omitempty"`
	Status       ProbeStatus `json:"status"`
	Detail       string      `json:"detail,omitempty"`
	VPCSCUUID    string      `json:"vpc_sc_uuid,omitempty"`
	Remediation  string      `json:"remediation,omitempty"`
}

// PreflightReport summarizes all permission and quota probes executed by RunPreflight.
type PreflightReport struct {
	QuotaProject string           `json:"quota_project,omitempty"`
	Scopes       []string         `json:"scopes"`
	Probes       []PreflightProbe `json:"probes"`
	FatalError   string           `json:"fatal_error,omitempty"`
}

// VertexPreflightOptions configures the optional zero-token Vertex AI readiness probe
// against --vertex-project using separate cloud-platform OAuth credentials.
type VertexPreflightOptions struct {
	Project        string
	Location       string
	Model          string
	HTTPClient     *http.Client
	CRMEndpoint    string
	VertexEndpoint string
	ModelProbe     func(ctx context.Context, project, location, model string) error
}

type preflightState struct {
	clients     *Clients
	report      *PreflightReport
	projNumbers map[string]string
	fatalErr    *QuotaProjectError
	unauthErr   error
	probeErr    error
}

func newPreflightState(clients *Clients, sortedScopes []string) *preflightState {
	projNumbers := make(map[string]string)
	for _, k := range slices.Sorted(maps.Keys(clients.ProjectAliases)) {
		if !IsAllDigits(k) {
			continue
		}
		if projID := strings.TrimSpace(clients.ProjectAliases[k]); projID != "" {
			if _, exists := projNumbers[projID]; !exists {
				projNumbers[projID] = k
			}
		}
	}
	return &preflightState{
		clients:     clients,
		projNumbers: projNumbers,
		report: &PreflightReport{
			QuotaProject: clients.QuotaProject,
			Scopes:       sortedScopes,
		},
	}
}

func (ps *preflightState) resolveTargetProject(targetProj string) (targetID, targetNum string) {
	if targetProj == "" {
		return "", ""
	}
	if IsAllDigits(targetProj) {
		targetNum = targetProj
		if mapped := mapProject(targetProj, ps.clients.ProjectAliases); mapped != targetProj {
			targetID = mapped
		}
		return targetID, targetNum
	}
	return targetProj, ps.projNumbers[targetProj]
}

func (ps *preflightState) recordProbe(scope, targetProj, source, role string, err error) {
	ps.recordProbeWithQuota(ps.clients.QuotaProject, scope, targetProj, source, role, err)
}

func (ps *preflightState) recordProbeWithQuota(quotaProject, scope, targetProj, source, role string, err error) {
	p := PreflightProbe{
		Scope:        scope,
		Source:       source,
		RequiredRole: role,
		Status:       ProbeGranted,
	}
	if err != nil {
		targetID, targetNum := ps.resolveTargetProject(targetProj)
		ce := ClassifyGCPError(err, quotaProject, targetID, targetNum)
		p.Detail = ce.Message
		p.VPCSCUUID = ce.VPCSCUUID
		ps.applyErrorClassification(&p, ce, quotaProject, scope, source, role, err)
	}
	ps.report.Probes = append(ps.report.Probes, p)
}

func (ps *preflightState) applyErrorClassification(p *PreflightProbe, ce ClassifiedError, quotaProject, scope, source, role string, rawErr error) {
	switch {
	case ce.IsFatalQuota():
		ps.applyQuotaClassification(p, ce, quotaProject, source)
	case ce.Kind == ErrorKindUnauthenticated:
		p.Status = ProbeError
		p.Remediation = "Run `gcloud auth application-default login` to refresh Application Default Credentials"
		ps.recordProbeError(&ps.unauthErr, fmt.Errorf("authentication failed (%s on %s): %w", source, scope, rawErr))
	case ce.Kind == ErrorKindTargetServiceDisabled:
		p.Status = ProbeServiceDisabled
	case ce.Kind == ErrorKindVPCSCBlocked:
		p.Status = ProbeVPCSC
		p.Remediation = fmt.Sprintf("Allow caller egress/ingress in VPC-SC perimeter (audit UUID: %s)", ce.VPCSCUUID)
	case ce.Kind == ErrorKindIAMDenied:
		p.Status = ProbeDenied
		p.Remediation = iamRemediation(scope, role)
	default:
		p.Status = ProbeError
		ps.recordProbeError(&ps.probeErr, fmt.Errorf("probe failed (%s on %s): %w", source, scope, rawErr))
	}
}

func (ps *preflightState) applyQuotaClassification(p *PreflightProbe, ce ClassifiedError, quotaProject, source string) {
	p.Status = ProbeQuotaError
	if source == sourceVertexIAM || source == sourceVertexModel {
		p.Remediation = vertexQuotaRemediation(quotaProject, ce.Reason, ce.Metadata["service"])
	} else {
		p.Remediation = quotaRemediation(quotaProject, ce.Reason)
	}
	if ps.fatalErr == nil {
		ps.fatalErr = &QuotaProjectError{Classified: ce}
		ps.report.FatalError = ps.fatalErr.Error()
	}
}

func (ps *preflightState) recordProbeError(dst *error, err error) {
	if *dst != nil {
		return
	}
	*dst = err
	if ps.report.FatalError == "" {
		ps.report.FatalError = err.Error()
	}
}

func (ps *preflightState) probeCAIScopes(ctx context.Context, sortedScopes []string) ([]string, error) {
	var projectIDs []string
	hasExplicitProjects := false
	for _, scope := range sortedScopes {
		if _, ok := strings.CutPrefix(scope, prefixProjects); ok {
			hasExplicitProjects = true
			break
		}
	}

	var sampleProject string
	for _, scope := range sortedScopes {
		targetProj := ""
		if proj, ok := strings.CutPrefix(scope, prefixProjects); ok {
			projectIDs = append(projectIDs, proj)
			targetProj = proj
		}
		if ps.clients.Asset == nil {
			continue
		}
		needSample := !hasExplicitProjects && sampleProject == ""
		sampled, err := ps.probeCAIScope(ctx, scope, targetProj, needSample)
		if err != nil {
			return nil, err
		}
		if sampled != "" {
			sampleProject = sampled
		}
	}
	if len(projectIDs) == 0 && sampleProject != "" {
		projectIDs = append(projectIDs, sampleProject)
	}
	return projectIDs, nil
}

func (ps *preflightState) probeCAIScope(ctx context.Context, scope, targetProj string, needSample bool) (string, error) {
	isOrgOrFolder := strings.HasPrefix(scope, prefixOrganizations) || strings.HasPrefix(scope, prefixFolders)
	if err := waitLimiter(ctx, ps.clients.CAILimiter); err != nil {
		return "", err
	}
	req := &assetpb.ListAssetsRequest{
		Parent:      scope,
		ContentType: assetpb.ContentType_RESOURCE,
		PageSize:    1,
	}
	if isOrgOrFolder {
		req.AssetTypes = []string{assetTypeProject}
	}
	resp, err := ps.clients.Asset.ListAssets(ctx, req)
	ps.recordProbe(scope, targetProj, "cloudasset.googleapis.com", "roles/cloudasset.viewer", err)

	var sampleProject string
	if err == nil {
		ps.recordAssetProjectNumbers(resp.GetAssets())
		if needSample {
			sampleProject, err = ps.sampleProjectFromScope(ctx, scope, isOrgOrFolder, resp.GetAssets())
			if err != nil {
				return "", err
			}
		}
	}
	if isOrgOrFolder {
		if err := ps.probeCAIFolderAccess(ctx, scope); err != nil {
			return "", err
		}
	}
	return sampleProject, nil
}

func (ps *preflightState) sampleProjectFromScope(ctx context.Context, scope string, isOrgOrFolder bool, assets []*assetpb.Asset) (string, error) {
	if proj := firstProjectFromAssets(assets, ps.clients.ProjectAliases); proj != "" || !isOrgOrFolder {
		return proj, nil
	}
	if err := waitLimiter(ctx, ps.clients.CAILimiter); err != nil {
		return "", err
	}
	fallbackResp, fbErr := ps.clients.Asset.ListAssets(ctx, &assetpb.ListAssetsRequest{
		Parent:      scope,
		ContentType: assetpb.ContentType_RESOURCE,
		PageSize:    1,
	})
	if fbErr != nil {
		return "", nil
	}
	fbAssets := fallbackResp.GetAssets()
	ps.recordAssetProjectNumbers(fbAssets)
	return firstProjectFromAssets(fbAssets, ps.clients.ProjectAliases), nil
}

func (ps *preflightState) recordAssetProjectNumbers(assets []*assetpb.Asset) {
	for _, a := range assets {
		projID, projNum := extractAssetProjectIdentity(a, ps.clients.ProjectAliases)
		if projID != "" && IsAllDigits(projNum) {
			if _, exists := ps.projNumbers[projID]; !exists {
				ps.projNumbers[projID] = projNum
			}
		}
	}
}

func firstProjectFromAssets(assets []*assetpb.Asset, aliases map[string]string) string {
	for _, a := range assets {
		if proj := projectFromAsset(a, aliases); proj != "" {
			return proj
		}
	}
	return ""
}

func projectFromAsset(a *assetpb.Asset, aliases map[string]string) string {
	proj, _ := extractAssetProjectIdentity(a, aliases)
	if proj == "" || IsPSATenantProject(proj) {
		return ""
	}
	return proj
}

func extractAssetProjectIdentity(a *assetpb.Asset, aliases map[string]string) (projID, projNum string) {
	if a == nil {
		return "", ""
	}
	if a.GetAssetType() == assetTypeProject {
		projID, projNum = projectIdentityFromResource(a, aliases)
	}
	projID, projNum = fillProjectIdentityFromAncestors(a.GetAncestors(), aliases, projID, projNum)
	if projID == "" && projNum != "" {
		projID = mapProject(projNum, aliases)
	}
	return projID, projNum
}

func projectIdentityFromResource(a *assetpb.Asset, aliases map[string]string) (projID, projNum string) {
	data := a.GetResource().GetData()
	projID = strings.TrimSpace(getStringField(data, "projectId"))
	if pn := strings.TrimSpace(getStringField(data, "projectNumber")); IsAllDigits(pn) {
		projNum = pn
	}
	if last := ShortResourceName(a.GetName()); last != "" {
		if IsAllDigits(last) && projNum == "" {
			projNum = last
		} else if projID == "" {
			projID = mapProject(last, aliases)
		}
	}
	return projID, projNum
}

func fillProjectIdentityFromAncestors(ancestors []string, aliases map[string]string, projID, projNum string) (string, string) {
	for _, anc := range ancestors {
		raw, ok := strings.CutPrefix(anc, prefixProjects)
		if !ok || raw == "" {
			continue
		}
		if IsAllDigits(raw) && projNum == "" {
			projNum = raw
		}
		if projID == "" {
			projID = mapProject(raw, aliases)
		}
		break
	}
	return projID, projNum
}

func (ps *preflightState) probeCAIFolderAccess(ctx context.Context, scope string) error {
	if err := waitLimiter(ctx, ps.clients.CAILimiter); err != nil {
		return err
	}
	folderResp, folderErr := ps.clients.Asset.ListAssets(ctx, &assetpb.ListAssetsRequest{
		Parent:      scope,
		AssetTypes:  []string{assetTypeFolder},
		ContentType: assetpb.ContentType_RESOURCE,
		PageSize:    1,
	})
	if folderErr != nil {
		ps.recordProbe(scope, "", sourceCAIFolders, roleFolderViewer, folderErr)
		return nil
	}
	assets := folderResp.GetAssets()
	if len(assets) > 0 && strings.TrimSpace(getStringField(assets[0].GetResource().GetData(), "displayName")) == "" {
		ps.report.Probes = append(ps.report.Probes, PreflightProbe{
			Scope:        scope,
			Source:       sourceCAIFolders,
			RequiredRole: roleFolderViewer,
			Status:       ProbeDenied,
			Detail:       "Folder displayName is empty; grant roles/resourcemanager.folderViewer to resolve folder names",
			Remediation:  iamRemediation(scope, roleFolderViewer),
		})
		return nil
	}
	ps.report.Probes = append(ps.report.Probes, PreflightProbe{
		Scope:        scope,
		Source:       sourceCAIFolders,
		RequiredRole: roleFolderViewer,
		Status:       ProbeGranted,
	})
	return nil
}

func (ps *preflightState) probeProjectEnrichers(ctx context.Context, projectIDs []string) error {
	now := time.Now().UTC()
	for _, proj := range projectIDs {
		if err := ps.probeSingleProjectEnrichers(ctx, proj, now); err != nil {
			return err
		}
	}
	return nil
}

func (ps *preflightState) probeSingleProjectEnrichers(ctx context.Context, proj string, now time.Time) error {
	scope := prefixProjects + proj
	if ps.clients.Monitoring != nil {
		if err := waitLimiter(ctx, ps.clients.MonitoringLimiter); err != nil {
			return err
		}
		_, err := ps.clients.Monitoring.ListTimeSeries(ctx, &monitoringpb.ListTimeSeriesRequest{
			Name:   scope,
			Filter: `metric.type = "serviceruntime.googleapis.com/api/request_count"`,
			Interval: &monitoringpb.TimeInterval{
				StartTime: timestamppb.New(now.Add(-time.Hour)),
				EndTime:   timestamppb.New(now),
			},
			View:     monitoringpb.ListTimeSeriesRequest_HEADERS,
			PageSize: 1,
		})
		ps.recordProbe(scope, proj, "monitoring.googleapis.com", "roles/monitoring.viewer", err)
	}

	if ps.clients.BigQuery != nil {
		if err := waitLimiter(ctx, ps.clients.BQLimiter); err != nil {
			return err
		}
		_, err := ps.clients.BigQuery.Jobs.List(proj).AllUsers(true).MaxResults(1).Context(ctx).Do()
		ps.recordProbe(scope, proj, svcBigQuery, "roles/bigquery.resourceViewer", err)
	}

	if ps.clients.Dataflow != nil {
		if err := waitLimiter(ctx, ps.clients.DataflowLimiter); err != nil {
			return err
		}
		_, err := ps.clients.Dataflow.Projects.Locations.Jobs.List(proj, "-").Filter("ACTIVE").PageSize(1).Context(ctx).Do()
		ps.recordProbe(scope, proj, "dataflow.googleapis.com", "roles/dataflow.viewer", err)
	}
	return nil
}

func (ps *preflightState) probeVertexReadiness(ctx context.Context, vertexOpts VertexPreflightOptions) {
	vertexProj := strings.TrimSpace(vertexOpts.Project)
	if vertexProj == "" {
		return
	}
	vertexScope := prefixProjects + vertexProj
	location := strings.TrimSpace(vertexOpts.Location)
	if location == "" {
		location = DefaultVertexLocation
	}
	model := strings.TrimSpace(vertexOpts.Model)
	if model == "" {
		model = DefaultVertexModel
	}

	vhc := vertexOpts.HTTPClient
	if vhc == nil {
		var authErr error
		vhc, authErr = newCloudPlatformHTTPClient(ctx, vertexProj)
		if authErr != nil {
			ps.recordProbeWithQuota(vertexProj, vertexScope, vertexProj, sourceVertexIAM, roleAIPlatformUser, authErr)
			return
		}
		defer vhc.CloseIdleConnections()
	}

	granted, err := probeVertexIAMPermission(ctx, vhc, vertexOpts.CRMEndpoint, vertexProj)
	switch {
	case err != nil:
		ps.recordProbeWithQuota(vertexProj, vertexScope, vertexProj, sourceVertexIAM, roleAIPlatformUser, err)
	case !granted:
		ps.report.Probes = append(ps.report.Probes, PreflightProbe{
			Scope:        vertexScope,
			Source:       sourceVertexIAM,
			RequiredRole: roleAIPlatformUser,
			Status:       ProbeDenied,
			Detail:       "missing aiplatform.endpoints.predict permission on Vertex AI project",
			Remediation:  iamRemediation(vertexScope, roleAIPlatformUser),
		})
	default:
		ps.report.Probes = append(ps.report.Probes, PreflightProbe{
			Scope:        vertexScope,
			Source:       sourceVertexIAM,
			RequiredRole: roleAIPlatformUser,
			Status:       ProbeGranted,
		})
	}

	var modelErr error
	if vertexOpts.ModelProbe != nil {
		modelErr = vertexOpts.ModelProbe(ctx, vertexProj, location, model)
	} else {
		modelErr = probeVertexModelREST(ctx, vhc, vertexOpts.VertexEndpoint, vertexProj, location, model)
	}
	ps.recordProbeWithQuota(vertexProj, vertexScope, vertexProj, sourceVertexModel, roleAIPlatformUser, modelErr)
}

func (ps *preflightState) firstError() error {
	if ps.fatalErr != nil {
		return ps.fatalErr
	}
	if ps.unauthErr != nil {
		return ps.unauthErr
	}
	return ps.probeErr
}

// RunPreflight executes lightweight read-only probes on target scopes (CAI, Folder displayName,
// Cloud Monitoring, BigQuery jobs.list, Dataflow jobs.list) and, when vertexOpts.Project is set,
// runs a zero-token Vertex AI IAM + Model readiness check using cloud-platform scope.
func RunPreflight(ctx context.Context, clients *Clients, scopes []string, vertexOpts VertexPreflightOptions) (*PreflightReport, error) {
	if clients == nil {
		return nil, fmt.Errorf("preflight requires initialized Clients")
	}
	sortedScopes := UniqueSortedStrings(scopes)
	ps := newPreflightState(clients, sortedScopes)

	projectIDs, err := ps.probeCAIScopes(ctx, sortedScopes)
	if err != nil {
		return ps.report, err
	}
	if err := ps.probeProjectEnrichers(ctx, projectIDs); err != nil {
		return ps.report, err
	}
	ps.probeVertexReadiness(ctx, vertexOpts)

	slices.SortFunc(ps.report.Probes, func(a, b PreflightProbe) int {
		return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Source, b.Source))
	})
	return ps.report, ps.firstError()
}

func newCloudPlatformHTTPClient(ctx context.Context, quotaProject string) (*http.Client, error) {
	creds, err := credentials.DetectDefault(&credentials.DetectOptions{
		Scopes: []string{cloudPlatformScope},
	})
	if err != nil {
		return nil, fmt.Errorf("load Vertex AI cloud-platform credentials: %w", err)
	}
	opts := []option.ClientOption{
		option.WithAuthCredentials(creds),
		option.WithTelemetryDisabled(),
	}
	if qp := ResolveQuotaProjectContext(ctx, creds, quotaProject); qp != "" {
		opts = append(opts, option.WithQuotaProject(qp))
	}
	hc, _, err := htransport.NewClient(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("create Vertex AI oauth2 HTTP client: %w", err)
	}
	hc.Timeout = defaultHTTPTimeout
	return hc, nil
}

func probeVertexIAMPermission(ctx context.Context, hc *http.Client, crmEndpoint, project string) (bool, error) {
	svc, err := cloudresourcemanager.NewService(ctx, restClientOptions(hc, crmEndpoint)...)
	if err != nil {
		return false, fmt.Errorf("init Cloud Resource Manager client: %w", err)
	}
	resp, err := svc.Projects.TestIamPermissions(project, &cloudresourcemanager.TestIamPermissionsRequest{
		Permissions: []string{"aiplatform.endpoints.predict"},
	}).Context(ctx).Do()
	if err != nil {
		return false, err
	}
	return slices.Contains(resp.Permissions, "aiplatform.endpoints.predict"), nil
}

func probeVertexModelREST(ctx context.Context, hc *http.Client, vertexEndpoint, project, location, model string) error {
	base := strings.TrimRight(strings.TrimSpace(vertexEndpoint), "/")
	if base == "" {
		if location == "global" {
			base = defaultGlobalVertexBase
		} else {
			base = fmt.Sprintf("https://%s-aiplatform.googleapis.com", location)
		}
	}
	endpoint := fmt.Sprintf("%s/v1/projects/%s/locations/%s/publishers/google/models/%s", base, project, location, model)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBodyBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxDrainBodyBytes))
	return googleapi.CheckResponseWithBody(resp, body)
}

func iamRemediation(scope, role string) string {
	switch {
	case strings.HasPrefix(scope, prefixProjects):
		id := strings.TrimPrefix(scope, prefixProjects)
		return fmt.Sprintf("gcloud projects add-iam-policy-binding %s --member=<PRINCIPAL> --role=%s", id, role)
	case strings.HasPrefix(scope, prefixFolders):
		id := strings.TrimPrefix(scope, prefixFolders)
		return fmt.Sprintf("gcloud resource-manager folders add-iam-policy-binding %s --member=<PRINCIPAL> --role=%s", id, role)
	case strings.HasPrefix(scope, prefixOrganizations):
		id := strings.TrimPrefix(scope, prefixOrganizations)
		return fmt.Sprintf("gcloud organizations add-iam-policy-binding %s --member=<PRINCIPAL> --role=%s", id, role)
	default:
		return fmt.Sprintf("Grant %s on %s", role, scope)
	}
}

func quotaRemediation(quotaProject, reason string) string {
	qp := quotaProject
	if qp == "" {
		qp = "<QUOTA_PROJECT>"
	}
	switch reason {
	case "SERVICE_DISABLED":
		return fmt.Sprintf("gcloud services enable cloudasset.googleapis.com monitoring.googleapis.com --project=%s", qp)
	case "USER_PROJECT_DENIED":
		return fmt.Sprintf("gcloud projects add-iam-policy-binding %s --member=<PRINCIPAL> --role=roles/serviceusage.serviceUsageConsumer", qp)
	case "BILLING_DISABLED":
		return fmt.Sprintf("Link an active billing account to quota project %s or pass --quota-project <PROJECT>", qp)
	default:
		return fmt.Sprintf("Verify quota project %s permissions and enabled APIs", qp)
	}
}

func vertexQuotaRemediation(vertexProject, reason, service string) string {
	vp := strings.TrimSpace(vertexProject)
	if vp == "" {
		vp = "<VERTEX_PROJECT>"
	}
	switch reason {
	case "SERVICE_DISABLED":
		svc := strings.ToLower(strings.TrimSpace(service))
		if svc != "" && svc != svcAIPlatform {
			return fmt.Sprintf("gcloud services enable %s %s --project=%s", svc, svcAIPlatform, vp)
		}
		return fmt.Sprintf("gcloud services enable %s --project=%s", svcAIPlatform, vp)
	case "USER_PROJECT_DENIED":
		return fmt.Sprintf("gcloud projects add-iam-policy-binding %s --member=<PRINCIPAL> --role=roles/serviceusage.serviceUsageConsumer", vp)
	case "BILLING_DISABLED":
		return fmt.Sprintf("Link an active billing account to Vertex AI project %s or pass --vertex-project <PROJECT>", vp)
	default:
		return fmt.Sprintf("Verify Vertex AI project %s permissions and enabled APIs (%s)", vp, svcAIPlatform)
	}
}
