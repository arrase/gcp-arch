package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/asset/apiv1/assetpb"
	"cloud.google.com/go/auth"
	"cloud.google.com/go/iam/apiv1/iampb"
	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"google.golang.org/api/bigquery/v2"
	"google.golang.org/api/dataflow/v1b3"
	"google.golang.org/api/googleapi"
	"google.golang.org/genai"
	"google.golang.org/genproto/googleapis/api/metric"
	"google.golang.org/genproto/googleapis/api/monitoredres"
	"google.golang.org/genproto/googleapis/type/expr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestClassifyGCPErrorGenAIAndRateLimit(t *testing.T) {
	valErr := fmt.Errorf("probe vertex model: %w", genai.APIError{
		Code:    http.StatusForbidden,
		Message: "Vertex AI API has not been used in project ai-proj",
		Details: []map[string]any{{
			"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
			"reason": "SERVICE_DISABLED",
			"domain": "googleapis.com",
			"metadata": map[string]any{
				"consumer": "projects/ai-proj",
				"service":  "aiplatform.googleapis.com",
			},
		}},
	})
	ce := ClassifyGCPError(valErr, "ai-proj", "ai-proj", "")
	if !ce.IsFatalQuota() || ce.Reason != "SERVICE_DISABLED" || ce.Metadata["service"] != "aiplatform.googleapis.com" {
		t.Fatalf("genai SERVICE_DISABLED = %+v, want QUOTA_FATAL", ce)
	}

	ptrErr := &genai.APIError{
		Code:    http.StatusForbidden,
		Message: "blocked by perimeter",
		Details: []map[string]any{{
			"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
			"reason": "VPC_SERVICE_CONTROLS",
			"metadata": map[string]any{
				"vpcServiceControlsUniqueIdentifier": "genai-vpcsc-uuid",
			},
		}},
	}
	if got := ClassifyGCPError(ptrErr, "ai-proj", "ai-proj", ""); got.Kind != ErrorKindVPCSCBlocked || got.VPCSCUUID != "genai-vpcsc-uuid" {
		t.Fatalf("genai VPC_SERVICE_CONTROLS = %+v, want VPC_SC_BLOCKED", got)
	}
	if got := ClassifyGCPError(genai.APIError{Code: http.StatusUnauthorized, Message: "expired"}, "ai-proj", "ai-proj", ""); got.Kind != ErrorKindUnauthenticated {
		t.Fatalf("genai 401 = %+v, want UNAUTHENTICATED", got)
	}
	if got := ClassifyGCPError(genai.APIError{Code: http.StatusForbidden, Message: "denied"}, "ai-proj", "ai-proj", ""); got.Kind != ErrorKindIAMDenied {
		t.Fatalf("genai 403 = %+v, want IAM_DENIED", got)
	}

	bqRateErr := &googleapi.Error{
		Code: http.StatusForbidden,
		Errors: []googleapi.ErrorItem{
			{Reason: "other"},
			{Reason: "userRateLimitExceeded"},
		},
	}
	if !isRateLimitError(bqRateErr) {
		t.Fatal("expected userRateLimitExceeded to be detected as rate limit error")
	}
	if !isRateLimitError(genai.APIError{Code: http.StatusTooManyRequests, Message: "429"}) {
		t.Fatal("expected genai 429 to be detected as rate limit error")
	}
}

func TestRetryJitterCloseNilAndQuotaContext(t *testing.T) {
	base := 100 * time.Millisecond
	for range 50 {
		if got := jitterBackoff(base); got < 75*time.Millisecond || got > 125*time.Millisecond {
			t.Fatalf("jitterBackoff(%v) = %v, out of [75ms, 125ms]", base, got)
		}
	}

	var nilClients *Clients
	if err := nilClients.Close(); err != nil {
		t.Fatalf("nil Clients.Close() = %v, want nil", err)
	}

	t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "")
	creds := auth.NewCredentials(&auth.CredentialsOptions{
		JSON: []byte(`{"type":"authorized_user","quota_project_id":"ctx-qp"}`),
	})
	if got := ResolveQuotaProjectContext(context.Background(), creds, ""); got != "ctx-qp" {
		t.Fatalf("ResolveQuotaProjectContext = %q, want ctx-qp", got)
	}
	if got := ResolveQuotaProjectContext(context.Background(), creds, "explicit-qp"); got != "explicit-qp" {
		t.Fatalf("ResolveQuotaProjectContext explicit = %q, want explicit-qp", got)
	}
}

func TestPreflightNilSafetyAndTargetProjectNumber(t *testing.T) {
	if _, err := RunPreflight(context.Background(), nil, []string{"projects/p1"}, VertexPreflightOptions{}); err == nil {
		t.Fatal("expected error for nil Clients")
	}
	repEmpty, err := RunPreflight(context.Background(), &Clients{QuotaProject: "qp"}, []string{"projects/p1"}, VertexPreflightOptions{})
	if err != nil || len(repEmpty.Probes) != 0 {
		t.Fatalf("partial nil Clients RunPreflight = (%+v, %v), want 0 probes and nil err", repEmpty, err)
	}

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if slices.Contains(req.AssetTypes, assetTypeProject) {
			return &assetpb.ListAssetsResponse{
				Assets: []*assetpb.Asset{{
					Name:      "//cloudresourcemanager.googleapis.com/projects/777001",
					AssetType: assetTypeProject,
					Resource:  &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "target-p", "projectNumber": "777001"})},
				}},
			}, nil
		}
		return &assetpb.ListAssetsResponse{}, nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/projects/target-p/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"BQ API disabled","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED","domain":"googleapis.com","metadata":{"consumer":"projects/777001","service":"bigquery.googleapis.com"}}]}}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})

	clients, _ := newTestClients(t, assetHandler, nil, mux, nil)
	clients.QuotaProject = "caller-qp"
	rep, err := RunPreflight(context.Background(), clients, []string{"organizations/999"}, VertexPreflightOptions{})
	if err != nil {
		t.Fatalf("target numeric SERVICE_DISABLED must degrade, not fail fatally: %v", err)
	}
	if !hasPreflightProbeStatus(rep.Probes, svcBigQuery, ProbeServiceDisabled) {
		t.Fatalf("expected bigquery ProbeServiceDisabled, got %+v", rep.Probes)
	}
}

func TestPreflightVertexQuotaAndRemediation(t *testing.T) {
	crmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"permissions":["aiplatform.endpoints.predict"]}`))
	}))
	t.Cleanup(crmSrv.Close)

	clients, _ := newTestClients(t, nil, nil, nil, nil)
	clients.QuotaProject = "caller-qp"

	rep, err := RunPreflight(context.Background(), clients, []string{"projects/target-p"}, VertexPreflightOptions{
		Project:     "ai-proj",
		HTTPClient:  crmSrv.Client(),
		CRMEndpoint: crmSrv.URL,
		ModelProbe: func(context.Context, string, string, string) error {
			return fmt.Errorf("probe vertex model: %w", genai.APIError{
				Code:    http.StatusForbidden,
				Message: "Vertex AI API disabled on ai-proj",
				Details: []map[string]any{{
					"@type":    "type.googleapis.com/google.rpc.ErrorInfo",
					"reason":   "SERVICE_DISABLED",
					"domain":   "googleapis.com",
					"metadata": map[string]any{"consumer": "projects/ai-proj", "service": "aiplatform.googleapis.com"},
				}},
			})
		},
	})
	var qErr *QuotaProjectError
	if !errors.As(err, &qErr) {
		t.Fatalf("expected fatal *QuotaProjectError when aiplatform disabled on vertexProj, got %v", err)
	}
	p, ok := findPreflightProbe(rep.Probes, sourceVertexModel)
	if !ok || p.Status != ProbeQuotaError || !strings.Contains(p.Remediation, "aiplatform.googleapis.com") ||
		!strings.Contains(p.Remediation, "ai-proj") || strings.Contains(p.Remediation, "cloudasset.googleapis.com") {
		t.Fatalf("unexpected vertex.model probe: %+v", p)
	}

	repBill, errBill := RunPreflight(context.Background(), clients, []string{"projects/target-p"}, VertexPreflightOptions{
		Project:     "ai-proj",
		HTTPClient:  crmSrv.Client(),
		CRMEndpoint: crmSrv.URL,
		ModelProbe: func(context.Context, string, string, string) error {
			return genai.APIError{
				Code:    http.StatusForbidden,
				Message: "billing disabled",
				Details: []map[string]any{{
					"@type":    "type.googleapis.com/google.rpc.ErrorInfo",
					"reason":   "BILLING_DISABLED",
					"metadata": map[string]any{"consumer": "projects/ai-proj"},
				}},
			}
		},
	})
	if !errors.As(errBill, &qErr) {
		t.Fatalf("expected *QuotaProjectError for Vertex BILLING_DISABLED, got %v", errBill)
	}
	pb, ok := findPreflightProbe(repBill.Probes, sourceVertexModel)
	if !ok || pb.Status != ProbeQuotaError || !strings.Contains(pb.Remediation, "Vertex AI project ai-proj") {
		t.Fatalf("unexpected billing remediation: %+v", pb)
	}
}

func TestPreflightPSASkipAndExplicitScopeNoFallback(t *testing.T) {
	var sawPSABQ, sawRealBQ atomic.Bool
	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if slices.Contains(req.AssetTypes, assetTypeProject) {
			return &assetpb.ListAssetsResponse{
				Assets: []*assetpb.Asset{
					{
						Name:      "//cloudresourcemanager.googleapis.com/projects/9001",
						AssetType: assetTypeProject,
						Resource:  &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p001122334455-tp"})},
					},
					{
						Name:      "//cloudresourcemanager.googleapis.com/projects/9002",
						AssetType: assetTypeProject,
						Resource:  &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "real-app"})},
					},
				},
			}, nil
		}
		return &assetpb.ListAssetsResponse{}, nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/projects/p001122334455-tp/jobs", func(w http.ResponseWriter, _ *http.Request) {
		sawPSABQ.Store(true)
		_, _ = w.Write([]byte(`{"jobs":[]}`))
	})
	mux.HandleFunc("/projects/real-app/jobs", func(w http.ResponseWriter, _ *http.Request) {
		sawRealBQ.Store(true)
		_, _ = w.Write([]byte(`{"jobs":[]}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})

	clients, _ := newTestClients(t, assetHandler, nil, mux, nil)
	if _, err := RunPreflight(context.Background(), clients, []string{"organizations/999"}, VertexPreflightOptions{}); err != nil {
		t.Fatalf("RunPreflight PSA skip: %v", err)
	}
	if sawPSABQ.Load() || !sawRealBQ.Load() {
		t.Fatalf("expected PSA tenant skipped (sawPSA=%v) and real-app probed (sawReal=%v)", sawPSABQ.Load(), sawRealBQ.Load())
	}

	var sawWastedFallback atomic.Bool
	mixedAssets := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.Parent == "folders/444" && len(req.AssetTypes) == 0 {
			sawWastedFallback.Store(true)
		}
		return &assetpb.ListAssetsResponse{}, nil
	}
	mixedClients, _ := newTestClients(t, mixedAssets, nil, nil, nil)
	if _, err := RunPreflight(context.Background(), mixedClients, []string{"folders/444", "projects/explicit-p"}, VertexPreflightOptions{}); err != nil {
		t.Fatalf("RunPreflight mixed scopes: %v", err)
	}
	if sawWastedFallback.Load() {
		t.Fatal("wasted fallback CAI ListAssets called on folders/444 despite explicit projects/ scope")
	}
}

func TestEdgesCrossProjectForwardingRuleCloudSQLAndHTTPTargets(t *testing.T) {
	const (
		frPSC   = "//compute.googleapis.com/projects/p1/regions/us-central1/forwardingRules/fr-psc"
		sqlPrim = "//sqladmin.googleapis.com/projects/p1/instances/primary-db"
		sqlRepl = "//sqladmin.googleapis.com/projects/p1/instances/replica-db"
		sqlExtR = "//sqladmin.googleapis.com/projects/p1/instances/ext-replica"
		runAPI  = "//run.googleapis.com/projects/p1/locations/us-central1/services/api"
		runWh   = "//run.googleapis.com/projects/p1/locations/us-central1/services/webhook"
		fnWh    = "//cloudfunctions.googleapis.com/projects/p1/locations/us-central1/functions/webhook"
		fnLocal = "//cloudfunctions.googleapis.com/projects/p1/locations/us-central1/functions/fn1"
		caller  = "//run.googleapis.com/projects/p1/locations/us-central1/services/caller"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/1001", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "1001"})}},
				{Name: frPSC, AssetType: assetTypeForwardingRule, Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
					"target": "https://www.googleapis.com/compute/v1/projects/ext-producer/regions/us-central1/serviceAttachments/svc-att-1",
				})}},
				{Name: sqlPrim, AssetType: "sqladmin.googleapis.com/Instance", Ancestors: []string{"projects/1001"}},
				{Name: sqlRepl, AssetType: "sqladmin.googleapis.com/Instance", Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"masterInstanceName": "1001:primary-db"})}},
				{Name: sqlExtR, AssetType: "sqladmin.googleapis.com/Instance", Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"masterInstanceName": "ext-sql-proj:upstream-db"})}},
				{Name: runAPI, AssetType: assetTypeRunService, Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{"uri": "https://api-abcdef-uc.a.run.app"})}},
				{Name: fnLocal, AssetType: assetTypeCloudFunction, Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Location: "us-central1"}},
				{Name: fnWh, AssetType: assetTypeCloudFunction, Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Location: "us-central1"}},
				{Name: runWh, AssetType: assetTypeRunService, Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Location: "us-central1"}},
				{Name: caller, AssetType: assetTypeRunService, Ancestors: []string{"projects/1001"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
					"template": map[string]any{
						"containers": []any{map[string]any{
							"env": []any{
								map[string]any{"name": "API_WITH_PORT", "value": "https://api-abcdef-uc.a.run.app:443/v1"},
								map[string]any{"name": "OOS_FN", "value": "https://us-central1-ext-fn-proj.cloudfunctions.net:443/fn1"},
								map[string]any{"name": "GEN2_RUN_FALLBACK", "value": "https://webhook-123456-uc.a.run.app:443/hook"},
								map[string]any{"name": "GEN2_FN_FALLBACK", "value": "https://us-central1-p1.cloudfunctions.net:443/webhook"},
								map[string]any{"name": "OOS_GOOGLEAPI", "value": "HTTPS://PUBSUB.GOOGLEAPIS.COM/v1/projects/ext-api-proj/topics/ev:publish"},
							},
						}},
					},
				})}},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	for _, want := range []struct {
		from, to, detail string
	}{
		{frPSC, "//cloudresourcemanager.googleapis.com/projects/ext-producer", "forwarding_rule.target"},
		{sqlRepl, sqlPrim, "replica_of"},
		{sqlExtR, "//cloudresourcemanager.googleapis.com/projects/ext-sql-proj", "replica_of"},
		{caller, runAPI, ""},
		{caller, runWh, ""},
		{caller, fnWh, ""},
		{caller, "//cloudresourcemanager.googleapis.com/projects/ext-api-proj", ""},
	} {
		if want.detail != "" && !hasEdgeDetail(facts.Edges, want.from, want.to, EdgeConfigRef, want.detail) {
			t.Errorf("missing edge %s -> %s (%s)", want.from, want.to, want.detail)
		} else if want.detail == "" && !hasEdge(facts.Edges, want.from, want.to, EdgeConfigRef) {
			t.Errorf("missing edge %s -> %s", want.from, want.to)
		}
	}
	if hasEdge(facts.Edges, caller, fnLocal, EdgeConfigRef) {
		t.Fatalf("out-of-scope .cloudfunctions.net URL falsely matched local fn1: %+v", facts.Edges)
	}

	st := newExtractState([]string{"projects/p1"}, nil, 3)
	st.inScopeProjects["p1"] = true
	svc := &ingestedAsset{uri: runAPI, assetType: assetTypeRunService, projectID: "p1", location: "us-central1"}
	st.assets = []*ingestedAsset{svc}
	st.assetsByURI[runAPI] = svc
	st.indexCloudRunHosts()
	if got := st.resolveHTTPTarget("https://api-999999.us-central1.run.app:443"); got != "" {
		t.Fatalf("out-of-scope run v2 URL falsely resolved to %q, want empty", got)
	}
}

func TestSAProjectIDGuardsAndDatasetColons(t *testing.T) {
	projIdx := map[string]string{"101": "p1"}
	if got := saProjectID("service-01@customer-proj.iam.gserviceaccount.com", "fallback", projIdx); got != "customer-proj" {
		t.Fatalf("customer service-01 SA project = %q, want customer-proj", got)
	}
	if got := saProjectID("service-101@gcp-sa-cloudbuild.iam.gserviceaccount.com", "fallback", projIdx); got != "p1" {
		t.Fatalf("Google-managed service-101 SA project = %q, want p1", got)
	}
	st := newExtractState([]string{"projects/p1"}, nil, 3)
	if got := st.serviceAccountURI("default", "p1"); got != "" {
		t.Fatalf("unresolved default SA URI = %q, want empty", got)
	}
	if got := st.serviceAccountURI("bare-user", ""); got != "" {
		t.Fatalf("empty saProj SA URI = %q, want empty", got)
	}
	if _, _, ok := parseProjectDatasetRef("p1:us-central1:db1", nil); ok {
		t.Fatal("parseProjectDatasetRef accepted multi-colon Cloud SQL connection name")
	}
}

func TestEdgesIAMConditionsDedupSharedVPCMultiNICAndGKEOrder(t *testing.T) {
	const (
		bktPinned = "//storage.googleapis.com/bkt-pinned"
		ds1       = "//bigquery.googleapis.com/projects/p1/datasets/ds1"
		saEditor  = "//iam.googleapis.com/projects/p1/serviceAccounts/cond-ed@p1.iam.gserviceaccount.com"
		saMiss    = "//iam.googleapis.com/projects/p1/serviceAccounts/cond-miss@p1.iam.gserviceaccount.com"
		vpcA      = "//compute.googleapis.com/projects/p1/global/networks/vpc-a"
		vpcB      = "//compute.googleapis.com/projects/p1/global/networks/vpc-b"
		nvaVM     = "//compute.googleapis.com/projects/p1/zones/us-central1-a/instances/nva-vm"
		clientA   = "//run.googleapis.com/projects/p1/locations/us-central1/services/client-a"
		clientB   = "//run.googleapis.com/projects/p1/locations/us-central1/services/client-b"
		classicGW = "//compute.googleapis.com/projects/p1/regions/us-central1/targetVpnGateways/gw1"
		frVPN     = "//compute.googleapis.com/projects/p1/regions/us-central1/forwardingRules/fr-vpn"
		rtr1      = "//compute.googleapis.com/projects/p1/regions/us-central1/routers/rtr1"
		vgw1      = "//compute.googleapis.com/projects/p1/regions/us-central1/vpnGateways/vgw1"
		ic1       = "//compute.googleapis.com/projects/p1/regions/us-central1/interconnectAttachments/ic1"
		sqlPSA    = "//sqladmin.googleapis.com/projects/p1/instances/sql-psa"
		sharedVM  = "//compute.googleapis.com/projects/p2/zones/us-central1-a/instances/shared-vm"
		gkeProd   = "//container.googleapis.com/projects/p2/locations/us-central1/clusters/unique-prod-gke"
		trigCICD  = "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/tr-deploy"
		gkeVM     = "//compute.googleapis.com/projects/p2/zones/us-central1-a/instances/worker-aaa"
		gkeMIG    = "//compute.googleapis.com/projects/p2/zones/us-central1-b/instanceGroupManagers/gke-unique-prod-gke-pool"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{
				ReadTime: timestamppb.Now(),
				Assets: []*assetpb.Asset{{
					Name:      "//cloudresourcemanager.googleapis.com/projects/101",
					AssetType: assetTypeProject,
					IamPolicy: &iampb.Policy{Bindings: []*iampb.Binding{
						{
							Role:      "roles/editor",
							Members:   []string{"serviceAccount:cond-ed@p1.iam.gserviceaccount.com"},
							Condition: &expr.Expr{Expression: `resource.name == "//storage.googleapis.com/projects/_/buckets/bkt-pinned"`},
						},
						{
							Role:      "roles/bigquery.dataViewer",
							Members:   []string{"serviceAccount:cond-ed@p1.iam.gserviceaccount.com"},
							Condition: &expr.Expr{Expression: `resource.name.startsWith("projects/p1/datasets/ds1/tables/")`},
						},
						{
							Role:      "roles/storage.objectAdmin",
							Members:   []string{"serviceAccount:cond-miss@p1.iam.gserviceaccount.com"},
							Condition: &expr.Expr{Expression: `resource.name == "//storage.googleapis.com/projects/_/buckets/nonexistent"`},
						},
					}},
				}},
			}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/202", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p2", "projectNumber": "202"})}},
				{Name: bktPinned, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
				{Name: ds1, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: saEditor, AssetType: assetTypeServiceAccount, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": "cond-ed@p1.iam.gserviceaccount.com"})}},
				{Name: saMiss, AssetType: assetTypeServiceAccount, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": "cond-miss@p1.iam.gserviceaccount.com"})}},
				{Name: vpcA, AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
					"peerings": []any{
						map[string]any{"name": "hub-to-spoke", "network": "projects/101/global/networks/vpc-b", "state": "ACTIVE"},
						map[string]any{"name": "servicenetworking-googleapis-com", "network": "projects/p222222222222-tp/global/networks/sn", "state": "ACTIVE"},
						map[string]any{"name": "servicenetworking-alloydb", "network": "projects/p111111111111-tp/global/networks/sn", "state": "ACTIVE"},
					},
				})}},
				{Name: vpcB, AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
					"peerings": []any{map[string]any{"name": "spoke-to-hub", "network": "projects/101/global/networks/vpc-a", "state": "ACTIVE"}},
				})}},
				{Name: sqlPSA, AssetType: "sqladmin.googleapis.com/Instance", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"settings": map[string]any{"ipConfiguration": map[string]any{"privateNetwork": "global/networks/vpc-a"}}})}},
				{Name: "//compute.googleapis.com/projects/p1/global/networks/vpc-iso-1", AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}},
				{Name: "//compute.googleapis.com/projects/p1/global/networks/vpc-iso-2", AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}},
				{Name: nvaVM, AssetType: "compute.googleapis.com/Instance", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1-a", Data: mustStruct(t, map[string]any{
					"networkInterfaces": []any{
						map[string]any{"network": "projects/101/global/networks/vpc-iso-1", "networkIP": "10.1.0.5"},
						map[string]any{"network": "projects/101/global/networks/vpc-iso-2", "networkIP": "10.2.0.5"},
					},
				})}},
				{Name: clientA, AssetType: assetTypeRunService, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
					"template": map[string]any{
						"vpcAccess":  map[string]any{"networkInterfaces": []any{map[string]any{"network": "vpc-iso-1"}}},
						"containers": []any{map[string]any{"env": []any{map[string]any{"name": "OTHER_NIC", "value": "10.2.0.5"}, map[string]any{"name": "GCR_IMG", "value": "gcr.io/ext-gcr-proj/app:v1"}}}},
					},
				})}},
				{Name: clientB, AssetType: assetTypeRunService, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
					"template": map[string]any{
						"vpcAccess":  map[string]any{"networkInterfaces": []any{map[string]any{"network": "vpc-iso-2"}}},
						"containers": []any{map[string]any{"env": []any{map[string]any{"name": "MY_NIC", "value": "10.2.0.5"}}}},
					},
				})}},
				{Name: classicGW, AssetType: "compute.googleapis.com/TargetVpnGateway", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"network": vpcA, "forwardingRules": []any{frVPN}})}},
				{Name: frVPN, AssetType: assetTypeForwardingRule, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"target": classicGW})}},
				{Name: rtr1, AssetType: "compute.googleapis.com/Router", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
					"network": vpcA,
					"interfaces": []any{
						map[string]any{"linkedVpnTunnel": "projects/101/regions/us-central1/vpnTunnels/tun-ha"},
						map[string]any{"linkedInterconnectAttachment": ic1},
					},
				})}},
				{Name: vgw1, AssetType: "compute.googleapis.com/VpnGateway", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"network": vpcA})}},
				{Name: "//compute.googleapis.com/projects/101/regions/us-central1/vpnTunnels/tun-ha", AssetType: "compute.googleapis.com/VpnTunnel", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"router": rtr1, "vpnGateway": vgw1})}},
				{Name: ic1, AssetType: "compute.googleapis.com/InterconnectAttachment", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"router": rtr1})}},
				{Name: sharedVM, AssetType: "compute.googleapis.com/Instance", Ancestors: []string{"projects/202"}, Resource: &assetpb.Resource{Location: "us-central1-a", Data: mustStruct(t, map[string]any{
					"networkInterfaces": []any{map[string]any{"subnetwork": "projects/ext-host-vpc/regions/us-central1/subnetworks/shared-sub"}},
				})}},
				{Name: gkeProd, AssetType: assetTypeGKECluster, Ancestors: []string{"projects/202"}, Resource: &assetpb.Resource{Location: "us-central1"}},
				{Name: gkeVM, AssetType: "compute.googleapis.com/Instance", Ancestors: []string{"projects/202"}, Resource: &assetpb.Resource{Location: "us-central1-a", Data: mustStruct(t, map[string]any{
					"metadata": map[string]any{"items": []any{map[string]any{"key": "created-by", "value": gkeMIG}}},
				})}},
				{Name: gkeMIG, AssetType: "compute.googleapis.com/InstanceGroupManager", Ancestors: []string{"projects/202"}, Resource: &assetpb.Resource{Location: "us-central1-b"}},
				{Name: trigCICD, AssetType: assetTypeBuildTrigger, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
					"build": map[string]any{"steps": []any{map[string]any{"name": "gcr.io/cloud-builders/gcloud", "args": []any{"container", "clusters", "get-credentials", "--cluster=unique-prod-gke"}}}},
				})}},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1", "projects/p2"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	assertIAMConditionResults(t, facts, saEditor, saMiss, bktPinned, ds1)
	assertDedupedNetworkAndPSA(t, facts, vpcA, vpcB, frVPN, classicGW, rtr1, vgw1, ic1, sqlPSA)
	assertSharedVPCMultiNICAndGKE(t, facts, sharedVM, gkeVM, gkeMIG, trigCICD, gkeProd, clientA, clientB, nvaVM)
}

func assertIAMConditionResults(t *testing.T, facts *FactsFile, saEditor, saMiss, bktPinned, ds1 string) {
	t.Helper()
	if e := findEdge(facts.Edges, saEditor, bktPinned, EdgeIAMResourceBinding); e == nil || e.Heuristic || e.Detail != "roles/editor" {
		t.Fatalf("expected structural conditional roles/editor edge to bkt-pinned, got %+v", e)
	}
	if saRes := findResource(facts.Resources, saEditor); saRes != nil && slices.Contains(saRes.ProjectCapabilities, "roles/editor") {
		t.Fatalf("conditional roles/editor must not be recorded as project-wide capability: %+v", saRes.ProjectCapabilities)
	}
	if e := findEdge(facts.Edges, saEditor, ds1, EdgeIAMResourceBinding); e == nil || e.Heuristic {
		t.Fatalf("expected structural BigQuery condition edge to ds1, got %+v", e)
	}
	if hasEdge(facts.Edges, saMiss, bktPinned, EdgeIAMResourceBinding) {
		t.Fatal("unmatched conditional storage role falsely fell through to bkt-pinned")
	}
}

func assertDedupedNetworkAndPSA(t *testing.T, facts *FactsFile, vpcA, vpcB, frVPN, classicGW, rtr1, vgw1, ic1, sqlPSA string) {
	t.Helper()
	if cnt := countEdgesBetween(facts.Edges, vpcA, vpcB, EdgeVPCPeering); cnt != 1 {
		t.Fatalf("expected 1 deduped VPC_PEERING edge between vpc-a and vpc-b, got %d", cnt)
	}
	if !hasEdgeDetail(facts.Edges, vpcA, vpcB, EdgeVPCPeering, "hub-to-spoke / spoke-to-hub") {
		t.Fatalf("expected canonical sorted VPC peering detail")
	}
	for _, pair := range [][2]string{{frVPN, classicGW}, {rtr1, vgw1}, {rtr1, ic1}} {
		if cnt := countEdgesBetween(facts.Edges, pair[0], pair[1], EdgeConfigRef); cnt != 1 {
			t.Errorf("expected exactly 1 CONFIG_REF edge for %s -> %s, got %d", pair[0], pair[1], cnt)
		}
	}
	if sqlRes := findResource(facts.Resources, sqlPSA); sqlRes == nil || sqlRes.Attributes["psa_tenant_project"] != "p111111111111-tp, p222222222222-tp" {
		t.Fatalf("expected sorted multi-PSA tenant attribute, got %+v", sqlRes)
	}
}

func assertSharedVPCMultiNICAndGKE(t *testing.T, facts *FactsFile, sharedVM, gkeVM, gkeMIG, trigCICD, gkeProd, clientA, clientB, nvaVM string) {
	t.Helper()
	var hostProj string
	for _, p := range facts.Hierarchy.Projects {
		if p.ProjectID == "p2" {
			hostProj = p.SharedVPCHostProject
		}
	}
	if hostProj != "ext-host-vpc" {
		t.Fatalf("p2 SharedVPCHostProject = %q, want ext-host-vpc", hostProj)
	}
	if !hasEdgeDetail(facts.Edges, sharedVM, "//cloudresourcemanager.googleapis.com/projects/ext-host-vpc", EdgeConfigRef, "shared_vpc") {
		t.Fatalf("missing shared_vpc OOS edge from subnet-only VM")
	}
	if findResource(facts.Resources, gkeVM) != nil || findResource(facts.Resources, gkeMIG) != nil {
		t.Fatal("expected GKE MIG and worker VM to both be suppressed regardless of URI sort order")
	}
	if !hasEdgeDetail(facts.Edges, trigCICD, gkeProd, EdgeCloudBuildStepRef, "--cluster=unique-prod-gke") {
		t.Fatalf("expected bare --cluster fallback across scanned projects")
	}
	if !hasEdge(facts.Edges, clientA, "//cloudresourcemanager.googleapis.com/projects/ext-gcr-proj", EdgeConfigRef) {
		t.Fatalf("expected gcr.io OOS edge from regular container env")
	}
	if !hasEdge(facts.Edges, clientB, nvaVM, EdgeConfigRef) || hasEdge(facts.Edges, clientA, nvaVM, EdgeConfigRef) {
		t.Fatalf("multi-NIC VM private IP isolation failed")
	}
}

func TestEnricherHelpersDeterminismAndMethods(t *testing.T) {
	if got := canonicalBQDatasetRef(&bigquery.TableReference{ProjectId: "p1", DatasetId: "analytics", TableId: "anon_users"}, nil); got != "//bigquery.googleapis.com/projects/p1/datasets/analytics" {
		t.Fatalf("customer table anon_users was dropped: got %q", got)
	}
	if got := canonicalBQDatasetRef(&bigquery.TableReference{ProjectId: "p1", DatasetId: "analytics", TableId: "anon0123456789abcdef0123456789abcdef01234567"}, nil); got != "" {
		t.Fatalf("40-hex anon temp table should be filtered, got %q", got)
	}

	pts := []*monitoringpb.Point{{Value: &monitoringpb.TypedValue{Value: &monitoringpb.TypedValue_DoubleValue{DoubleValue: 0.25}}}}
	if got := sumPointsInt64(pts); got != 1 {
		t.Fatalf("sumPointsInt64(0.25) = %d, want 1", got)
	}
	if got := sumPointsInt64([]*monitoringpb.Point{{Value: &monitoringpb.TypedValue{Value: &monitoringpb.TypedValue_DoubleValue{DoubleValue: 0}}}}); got != 0 {
		t.Fatalf("sumPointsInt64(0) = %d, want 0", got)
	}

	st := newExtractState([]string{"projects/p1"}, map[string]string{"alias-key": "p1", "2002": "p1", "1001": "p1"}, 3)
	for range 10 {
		if got := st.projectNumberFor("p1"); got != "1001" {
			t.Fatalf("projectNumberFor(p1) = %q, want deterministic 1001", got)
		}
	}

	res := buildMonitoringResult(
		map[consumedAPIKey]int64{
			{proj: "p1", svc: "s", saID: "", method: "m", kind: "unknown"}: 1,
			{proj: "p1", svc: "s", saID: "", method: "m", kind: "non_sa"}:  2,
		},
		map[publisherModelKey]*publisherModelStat{
			{proj: "p1", loc: "global", pub: "google", model: "m1"}:    {projectID: "p1", location: "global", publisher: "google", modelID: "m1", invocations: 1},
			{proj: "p1", loc: "global", pub: "anthropic", model: "m1"}: {projectID: "p1", location: "global", publisher: "anthropic", modelID: "m1", invocations: 2},
		},
	)
	if res.consumed[0].callerKind != "non_sa" || res.publisherModels[0].publisher != "anthropic" {
		t.Fatalf("deterministic sort order wrong: consumed=%+v pub=%+v", res.consumed, res.publisherModels)
	}

	var buf bytes.Buffer
	c := &Clients{ProgressWriter: &buf}
	if err := forEachProject(context.Background(), c, "Test", []string{"p1", "p2"},
		func(_ context.Context, p string) (string, error) { return p, nil },
		func(string) {},
	); err != nil {
		t.Fatalf("forEachProject: %v", err)
	}
	if !strings.Contains(buf.String(), "Test: 2/2 projects") {
		t.Fatalf("expected forced final progress line, got %q", buf.String())
	}

	for _, m := range []string{
		"google.cloud.aiplatform.v1.PredictionService.Predict",
		"google.cloud.aiplatform.v1.PredictionService.RawPredict",
		"google.cloud.aiplatform.v1.PredictionService.StreamRawPredict",
	} {
		if !isGenAIInferenceMethod(m) {
			t.Errorf("isGenAIInferenceMethod(%q) = false, want true", m)
		}
	}
	for _, m := range []string{
		"google.cloud.aiplatform.v1.PredictionService.Explain",
		"google.cloud.aiplatform.v1.JobService.CreateBatchPredictionJob",
	} {
		if isGenAIInferenceMethod(m) {
			t.Errorf("isGenAIInferenceMethod(%q) = true, want false", m)
		}
	}
}

func TestEnrichersBQFiltersDataflowAndAIOnlyMonitoring(t *testing.T) {
	const (
		vpcURI  = "//compute.googleapis.com/projects/p-main/global/networks/vpc1"
		subURI  = "//compute.googleapis.com/projects/p-main/regions/us-central1/subnetworks/sub1"
		sqlURI  = "//sqladmin.googleapis.com/projects/p-main/instances/sql1"
		secURI  = "//secretmanager.googleapis.com/projects/p-main/secrets/df-sec"
		srcDS   = "//bigquery.googleapis.com/projects/p-main/datasets/src_ds"
		dstDS   = "//bigquery.googleapis.com/projects/p-main/datasets/dst_ds"
		failDS  = "//bigquery.googleapis.com/projects/p-main/datasets/fail_ds"
		dfURI   = "//dataflow.googleapis.com/projects/p-main/locations/us-central1/jobs/df-live"
		aiModel = "//aiplatform.googleapis.com/projects/ai-only/locations/global/publishers/google/models/gemini-4-carbon"
		aiSA    = "//iam.googleapis.com/projects/ai-only/serviceAccounts/ai-caller@ai-only.iam.gserviceaccount.com"
	)

	pinnedTime := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.New(pinnedTime)}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.New(pinnedTime),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p-main", "projectNumber": "101"})}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/202", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "ai-only", "projectNumber": "202"})}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/303", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "df-only", "projectNumber": "303"})}},
				{Name: "//serviceusage.googleapis.com/projects/202/services/aiplatform.googleapis.com", AssetType: "serviceusage.googleapis.com/Service", Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"state": "ENABLED"})}},
				{Name: "//serviceusage.googleapis.com/projects/202/services/monitoring.googleapis.com", AssetType: "serviceusage.googleapis.com/Service", Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"state": "ENABLED"})}},
				{Name: aiSA, AssetType: assetTypeServiceAccount, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": "ai-caller@ai-only.iam.gserviceaccount.com", "uniqueId": "8080"})}},
				{Name: vpcURI, AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}},
				{Name: subURI, AssetType: assetTypeSubnetwork, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{"network": vpcURI})}},
				{Name: sqlURI, AssetType: "sqladmin.googleapis.com/Instance", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
					"ipAddresses": []any{map[string]any{"type": "PRIVATE", "ipAddress": "10.55.0.8"}},
					"settings":    map[string]any{"ipConfiguration": map[string]any{"privateNetwork": vpcURI}},
				})}},
				{Name: secURI, AssetType: assetTypeSecret, Ancestors: []string{"projects/101"}},
				{Name: srcDS, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: dstDS, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: failDS, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
			},
		}, nil
	}

	var sawBQStateDone, sawBQMaxTime, sawBQStatusField, sawDFOnlyMon atomic.Bool
	mux := newEnricherRemediationMux(&sawBQStateDone, &sawBQMaxTime, &sawBQStatusField)
	monHandler := newEnricherRemediationMonHandler(&sawDFOnlyMon)

	clients, _ := newTestClients(t, assetHandler, monHandler, mux, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"organizations/999"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if !sawBQStateDone.Load() || !sawBQMaxTime.Load() || !sawBQStatusField.Load() {
		t.Fatalf("BQ jobs.list params missing: stateDone=%v maxTime=%v statusField=%v", sawBQStateDone.Load(), sawBQMaxTime.Load(), sawBQStatusField.Load())
	}
	if !hasEdge(facts.Edges, srcDS, dstDS, EdgeBQLineage) || hasEdge(facts.Edges, srcDS, failDS, EdgeBQLineage) {
		t.Fatalf("BQ lineage mismatch for anon_users vs failed ErrorResult job")
	}
	dfRes := findResource(facts.Resources, dfURI)
	if dfRes == nil || dfRes.Attributes["subnet"] != subURI || dfRes.Attributes["vpc"] != vpcURI {
		t.Fatalf("Dataflow relative subnet/vpc mismatch: %+v", dfRes)
	}
	if !hasEdgeDetail(facts.Edges, dfURI, secURI, EdgeConfigRef, "secret_ref") || !hasEdge(facts.Edges, dfURI, sqlURI, EdgeConfigRef) {
		t.Fatalf("missing Dataflow secret_ref or subnet-derived private IP edge: %+v", facts.Edges)
	}
	if pmRes := findResource(facts.Resources, aiModel); pmRes == nil || pmRes.Attributes["dedicated_throughput"] != true {
		t.Fatalf("expected AI-only PublisherModel with dedicated_throughput=true, got %+v", pmRes)
	}
	if !hasEdge(facts.Edges, aiSA, aiModel, EdgeMonitoringTraffic) {
		t.Fatalf("missing RawPredict MONITORING_TRAFFIC edge on AI-only project")
	}
	if !sawDFOnlyMon.Load() {
		t.Fatal("expected Monitoring follow-up query for Dataflow-only project df-only")
	}
}

func newEnricherRemediationMux(sawDone, sawMax, sawStatus *atomic.Bool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/projects/p-main/jobs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("stateFilter") == "done" {
			sawDone.Store(true)
		}
		if q.Get("maxCreationTime") != "" {
			sawMax.Store(true)
		}
		if strings.Contains(q.Get("fields"), "status(errorResult)") {
			sawStatus.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&bigquery.JobList{
			Jobs: []*bigquery.JobListJobs{
				{
					Id: "ok-job",
					Statistics: &bigquery.JobStatistics{Query: &bigquery.JobStatistics2{
						ReferencedTables: []*bigquery.TableReference{{ProjectId: "p-main", DatasetId: "src_ds", TableId: "anon_users"}},
					}},
					Configuration: &bigquery.JobConfiguration{Query: &bigquery.JobConfigurationQuery{
						DestinationTable: &bigquery.TableReference{ProjectId: "p-main", DatasetId: "dst_ds", TableId: "out"},
					}},
				},
				{
					Id:     "failed-job",
					Status: &bigquery.JobStatus{ErrorResult: &bigquery.ErrorProto{Reason: "invalidQuery", Message: "syntax error"}},
					Statistics: &bigquery.JobStatistics{Query: &bigquery.JobStatistics2{
						ReferencedTables: []*bigquery.TableReference{{ProjectId: "p-main", DatasetId: "src_ds", TableId: "t1"}},
					}},
					Configuration: &bigquery.JobConfiguration{Query: &bigquery.JobConfigurationQuery{
						DestinationTable: &bigquery.TableReference{ProjectId: "p-main", DatasetId: "fail_ds", TableId: "bad"},
					}},
				},
			},
		})
	})
	mux.HandleFunc("/v1b3/projects/p-main/locations/-/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&dataflow.ListJobsResponse{
			Jobs: []*dataflow.Job{
				{Id: "df-gone", Location: "us-central1"},
				{Id: "df-live", Name: "live-pipe", Location: "us-central1"},
			},
		})
	})
	mux.HandleFunc("/v1b3/projects/p-main/locations/us-central1/jobs/df-gone", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":404,"message":"job disappeared"}}`))
	})
	mux.HandleFunc("/v1b3/projects/p-main/locations/us-central1/jobs/df-live", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&dataflow.Job{
			Id: "df-live", Name: "live-pipe", Type: "JOB_TYPE_STREAMING", CurrentState: "JOB_STATE_RUNNING",
			Environment: &dataflow.Environment{
				WorkerPools: []*dataflow.WorkerPool{{Subnetwork: "regions/us-central1/subnetworks/sub1"}},
			},
			PipelineDescription: &dataflow.PipelineDescription{
				DisplayData: []*dataflow.DisplayData{
					{StrValue: "projects/p-main/secrets/df-sec/versions/latest"},
					{StrValue: "10.55.0.8"},
				},
			},
		})
	})
	mux.HandleFunc("/v1b3/projects/df-only/locations/-/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&dataflow.ListJobsResponse{
			Jobs: []*dataflow.Job{{Id: "df-solo", Name: "solo-pipe", Location: "us-central1"}},
		})
	})
	mux.HandleFunc("/v1b3/projects/df-only/locations/us-central1/jobs/df-solo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&dataflow.Job{Id: "df-solo", Name: "solo-pipe", Type: "JOB_TYPE_BATCH", CurrentState: "JOB_STATE_RUNNING"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	return mux
}

func newEnricherRemediationMonHandler(sawDFOnlyMon *atomic.Bool) func(context.Context, *monitoringpb.ListTimeSeriesRequest) (*monitoringpb.ListTimeSeriesResponse, error) {
	return func(_ context.Context, req *monitoringpb.ListTimeSeriesRequest) (*monitoringpb.ListTimeSeriesResponse, error) {
		if req.Name == "projects/df-only" {
			sawDFOnlyMon.Store(true)
			return &monitoringpb.ListTimeSeriesResponse{}, nil
		}
		if req.Name == "projects/p-main" && strings.Contains(req.Filter, "PublisherModel") {
			return nil, status.Error(codes.InvalidArgument, "unknown metric descriptor")
		}
		if req.Name != "projects/ai-only" {
			return &monitoringpb.ListTimeSeriesResponse{}, nil
		}
		switch {
		case strings.Contains(req.Filter, "consumed_api"):
			return &monitoringpb.ListTimeSeriesResponse{
				TimeSeries: []*monitoringpb.TimeSeries{{
					Resource: &monitoredres.MonitoredResource{Labels: map[string]string{
						"project_id": "ai-only", "service": "aiplatform.googleapis.com",
						"credential_id": "serviceaccount:8080", "method": "google.cloud.aiplatform.v1.PredictionService.RawPredict",
					}},
					Points: []*monitoringpb.Point{{Value: &monitoringpb.TypedValue{Value: &monitoringpb.TypedValue_Int64Value{Int64Value: 15}}}},
				}},
			}, nil
		case strings.Contains(req.Filter, "model_invocation_count"):
			return &monitoringpb.ListTimeSeriesResponse{
				TimeSeries: []*monitoringpb.TimeSeries{{
					Resource: &monitoredres.MonitoredResource{Labels: map[string]string{
						"project_id": "ai-only", "location": "global", "publisher": "google", "model_user_id": "gemini-4-carbon",
					}},
					Points: []*monitoringpb.Point{{Value: &monitoringpb.TypedValue{Value: &monitoringpb.TypedValue_Int64Value{Int64Value: 15}}}},
				}},
			}, nil
		case strings.Contains(req.Filter, "consumed_token_throughput"):
			return &monitoringpb.ListTimeSeriesResponse{
				TimeSeries: []*monitoringpb.TimeSeries{{
					Resource: &monitoredres.MonitoredResource{Labels: map[string]string{
						"project_id": "ai-only", "location": "global", "publisher": "google", "model_user_id": "gemini-4-carbon",
					}},
					Metric: &metric.Metric{Labels: map[string]string{"request_type": "dedicated"}},
					Points: []*monitoringpb.Point{{Value: &monitoringpb.TypedValue{Value: &monitoringpb.TypedValue_DoubleValue{DoubleValue: 0.4}}}},
				}},
			}, nil
		}
		return &monitoringpb.ListTimeSeriesResponse{}, nil
	}
}

func findPreflightProbe(probes []PreflightProbe, source string) (PreflightProbe, bool) {
	for _, p := range probes {
		if p.Source == source {
			return p, true
		}
	}
	return PreflightProbe{}, false
}

func hasPreflightProbeStatus(probes []PreflightProbe, source string, want ProbeStatus) bool {
	p, ok := findPreflightProbe(probes, source)
	return ok && p.Status == want
}

func countEdgesBetween(edges []FactEdge, from, to string, kind FactEdgeKind) int {
	cnt := 0
	for _, e := range edges {
		if e.FromURI == from && e.ToURI == to && e.Kind == kind {
			cnt++
		}
	}
	return cnt
}
