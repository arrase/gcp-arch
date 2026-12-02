package extract

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"cloud.google.com/go/asset/apiv1/assetpb"
	"cloud.google.com/go/iam/apiv1/iampb"
	"google.golang.org/api/bigquery/v2"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestExpandedPlumbingAndDefaultSandboxFiltering(t *testing.T) {
	plumbingTypes := []string{
		"secretmanager.googleapis.com/SecretVersion",
		"iam.googleapis.com/ServiceAccountKey",
		"run.googleapis.com/Execution",
		"run.googleapis.com/Task",
		"compute.googleapis.com/InstanceSettings",
		"logging.googleapis.com/RecentQuery",
		"logging.googleapis.com/SavedQuery",
		"logging.googleapis.com/View",
		"logging.googleapis.com/Link",
		"logging.googleapis.com/Settings",
		"logging.googleapis.com/CmekSettings",
		"dataform.googleapis.com/ReleaseConfig",
		"dataform.googleapis.com/CompilationResult",
		"dataform.googleapis.com/WorkflowInvocation",
		"dataplex.googleapis.com/EntryGroup",
		"dataplex.googleapis.com/AspectType",
		"dataplex.googleapis.com/EntryType",
		"dataplex.googleapis.com/Entry",
		"dataplex.googleapis.com/MetadataJob",
		"dataplex.googleapis.com/Task",
		"dataplex.googleapis.com/Environment",
		"dataplex.googleapis.com/Glossary",
		"dataplex.googleapis.com/GlossaryCategory",
		"dataplex.googleapis.com/GlossaryTerm",
		"workflows.googleapis.com/Execution",
		"cloudtasks.googleapis.com/Task",
	}
	for _, at := range plumbingTypes {
		if !IsPlumbingAssetType(at) {
			t.Errorf("IsPlumbingAssetType(%q) = false, want true", at)
		}
	}

	const (
		cbBucketUnused = "//storage.googleapis.com/p1_cloudbuild"
		cbLogsUnused   = "//storage.googleapis.com/101-global-cloudbuild-logs"
		cbBucketUsed   = "//storage.googleapis.com/p1-used_cloudbuild"
		userBucket     = "//storage.googleapis.com/p1-tfstate"
		sinkDefault    = "//logging.googleapis.com/projects/p1/sinks/_Default"
		sinkRequired   = "//logging.googleapis.com/projects/p1/sinks/_Required"
		sinkCustom     = "//logging.googleapis.com/projects/p1/sinks/audit-export"
		runSvc         = "//run.googleapis.com/projects/p1/locations/europe-west1/services/app"
		ciSA           = "//iam.googleapis.com/projects/p1/serviceAccounts/ci@p1.iam.gserviceaccount.com"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{
				ReadTime: timestamppb.Now(),
				Assets: []*assetpb.Asset{
					// Project-level roles/storage.admin must resolve unambiguously to userBucket despite default Cloud Build buckets.
					{
						Name:      "//cloudresourcemanager.googleapis.com/projects/101",
						AssetType: assetTypeProject,
						IamPolicy: &iampb.Policy{Bindings: []*iampb.Binding{
							{Role: "roles/storage.admin", Members: []string{"serviceAccount:ci@p1.iam.gserviceaccount.com"}},
						}},
					},
					// Cross-project IAM binding on an unused _cloudbuild bucket must not retain it or leak orphan OutOfScopeTargets.
					{
						Name:      cbBucketUnused,
						AssetType: assetTypeBucket,
						Ancestors: []string{"projects/101"},
						IamPolicy: &iampb.Policy{Bindings: []*iampb.Binding{
							{Role: "roles/storage.objectViewer", Members: []string{"serviceAccount:ext@other-proj.iam.gserviceaccount.com"}},
						}},
					},
				},
			}, nil
		}
		assets := []*assetpb.Asset{
			{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
			{Name: cbBucketUnused, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
			{Name: cbLogsUnused, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
			{Name: cbBucketUsed, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
			{Name: userBucket, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
			{Name: sinkDefault, AssetType: assetTypeLogSink, Ancestors: []string{"projects/101"}},
			{Name: sinkRequired, AssetType: assetTypeLogSink, Ancestors: []string{"projects/101"}},
			{Name: sinkCustom, AssetType: assetTypeLogSink, Ancestors: []string{"projects/101"}},
			{Name: ciSA, AssetType: assetTypeServiceAccount, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": "ci@p1.iam.gserviceaccount.com"})}},
			{
				Name:      runSvc,
				AssetType: assetTypeRunService,
				Ancestors: []string{"projects/101"},
				Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
					"template": map[string]any{
						"containers": []any{map[string]any{
							"env": []any{map[string]any{"name": "ARTIFACTS", "value": "gs://p1-used_cloudbuild/out"}},
						}},
					},
				})},
			},
		}
		for i, at := range plumbingTypes {
			assets = append(assets, &assetpb.Asset{
				Name:      "//plumbing.googleapis.com/projects/101/items/" + string(rune('a'+i%26)),
				AssetType: at,
				Ancestors: []string{"projects/101"},
			})
		}
		return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now(), Assets: assets}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	for _, pruned := range []string{cbBucketUnused, cbLogsUnused, sinkDefault, sinkRequired} {
		if findResource(facts.Resources, pruned) != nil {
			t.Errorf("expected default sandbox asset %s to be pruned", pruned)
		}
	}
	for _, kept := range []string{cbBucketUsed, userBucket, sinkCustom} {
		if findResource(facts.Resources, kept) == nil {
			t.Errorf("expected asset %s to be retained", kept)
		}
	}
	if !hasEdge(facts.Edges, ciSA, userBucket, EdgeIAMResourceBinding) {
		t.Errorf("expected project-level roles/storage.admin to attribute to sole customer bucket %s", userBucket)
	}
	if len(facts.OutOfScopeTargets) != 0 {
		t.Errorf("expected zero OutOfScopeTargets after pruning unused _cloudbuild bucket, got %+v", facts.OutOfScopeTargets)
	}
	if hasCoverageState(facts.CoverageLedger, "", "edge_closure", CoverageDanglingEdges) {
		t.Errorf("unexpected dangling edges after pruning default sandbox assets: %+v", facts.CoverageLedger)
	}
	for _, at := range plumbingTypes {
		if facts.SuppressedPlumbingCounts[at] == 0 {
			t.Errorf("expected %s in SuppressedPlumbingCounts", at)
		}
	}
}

func TestGoogleManagedServiceAgentsAndAIP136ExternalProjectFix(t *testing.T) {
	managedEmails := []string{
		"service-org-999@gcp-sa-datastudio.iam.gserviceaccount.com",
		"bqcx-101-abcd@gcp-sa-bigquery-condel.iam.gserviceaccount.com",
		"service-101@serverless-robot-prod.iam.gserviceaccount.com",
		"service-101@container-engine-robot.iam.gserviceaccount.com",
		"service-101@cloudcomposer-accounts.iam.gserviceaccount.com",
		"service-101@dataproc-accounts.iam.gserviceaccount.com",
		"service-101@cloud-filer.iam.gserviceaccount.com",
	}
	for _, em := range managedEmails {
		if !isDefaultServiceAccount(em) {
			t.Errorf("isDefaultServiceAccount(%q) = false, want true", em)
		}
		if proj := saProjectID(em, "", nil); isGoogleManagedSAProject(proj) && proj != "" {
			t.Errorf("saProjectID(%q) leaked Google-managed project %q", em, proj)
		}
	}

	const (
		dsURI  = "//bigquery.googleapis.com/projects/p1/datasets/bronze"
		runURI = "//run.googleapis.com/projects/p1/locations/europe-west1/services/atlantis"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			members := make([]string, 0, len(managedEmails))
			for _, em := range managedEmails {
				members = append(members, "serviceAccount:"+em)
			}
			return &assetpb.ListAssetsResponse{
				ReadTime: timestamppb.Now(),
				Assets: []*assetpb.Asset{{
					Name:      dsURI,
					AssetType: "bigquery.googleapis.com/Dataset",
					Ancestors: []string{"projects/101"},
					IamPolicy: &iampb.Policy{Bindings: []*iampb.Binding{
						{Role: "roles/bigquery.dataViewer", Members: members},
					}},
				}},
			}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
				{Name: dsURI, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{
					Name:      runURI,
					AssetType: assetTypeRunService,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"template": map[string]any{
							"containers": []any{map[string]any{
								"env": []any{map[string]any{
									"name":  "CHECK_URL",
									"value": "https://cloudresourcemanager.googleapis.com/v1/projects/roiback-shared-vpn:testIamPermissions",
								}},
							}},
						},
					})},
				},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	wantStub := "//cloudresourcemanager.googleapis.com/projects/roiback-shared-vpn"
	if findResource(facts.Resources, wantStub) == nil {
		t.Fatalf("expected clean external project stub %s, got %+v", wantStub, facts.Resources)
	}
	for _, r := range facts.Resources {
		if r.IsExternal && r.ProjectID != "roiback-shared-vpn" {
			t.Errorf("unexpected external resource %+v", r)
		}
	}
	if len(facts.OutOfScopeTargets) != 1 || facts.OutOfScopeTargets[0].TargetProjectID != "roiback-shared-vpn" {
		t.Errorf("expected sole OutOfScopeTarget roiback-shared-vpn, got %+v", facts.OutOfScopeTargets)
	}
}

func TestNormalizeServiceAccountEmailAndWorkflowBQAttribution(t *testing.T) {
	cases := []struct {
		raw, defProj, want string
	}{
		{"projects/p1/serviceAccounts/wf-sa@p1.iam.gserviceaccount.com", "p1", "wf-sa@p1.iam.gserviceaccount.com"},
		{"//iam.googleapis.com/projects/p1/serviceAccounts/wf-sa@p1.iam.gserviceaccount.com", "", "wf-sa@p1.iam.gserviceaccount.com"},
		{"https://iam.googleapis.com/v1/projects/p1/serviceAccounts/wf-sa", "other", "wf-sa@p1.iam.gserviceaccount.com"},
		{"projects/-/serviceAccounts/wf-sa", "p1", "wf-sa@p1.iam.gserviceaccount.com"},
		{"wf-sa", "p1", "wf-sa@p1.iam.gserviceaccount.com"},
		{"wf-sa", "101", "wf-sa"},
		{"default", "p1", "default"},
	}
	for _, tc := range cases {
		if got := normalizeServiceAccountEmail(tc.raw, tc.defProj, nil); got != tc.want {
			t.Errorf("normalizeServiceAccountEmail(%q, %q, nil) = %q, want %q", tc.raw, tc.defProj, got, tc.want)
		}
	}

	const (
		sharedEmail = "sa-shared@p1.iam.gserviceaccount.com"
		sharedSAURI = "//iam.googleapis.com/projects/p1/serviceAccounts/9001"
		dedEmail    = "sa-wf-ded@p1.iam.gserviceaccount.com"
		schShared   = "//cloudscheduler.googleapis.com/projects/p1/locations/europe-west1/jobs/sch-shared"
		wfShared    = "//workflows.googleapis.com/projects/p1/locations/europe-west1/workflows/wf-shared"
		wfDed       = "//workflows.googleapis.com/projects/p1/locations/europe-west1/workflows/wf-ded"
		dsShared    = "//bigquery.googleapis.com/projects/p1/datasets/ds_shared"
		dsDed       = "//bigquery.googleapis.com/projects/p1/datasets/ds_ded"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				// Deliver Workflows with numeric project path BEFORE Project asset to test rekey normalization.
				{
					Name:      "//workflows.googleapis.com/projects/101/locations/europe-west1/workflows/wf-shared",
					AssetType: "workflows.googleapis.com/Workflow",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"state":          "ACTIVE",
						"serviceAccount": "projects/101/serviceAccounts/" + sharedEmail,
					})},
				},
				{
					Name:      "//workflows.googleapis.com/projects/101/locations/europe-west1/workflows/wf-ded",
					AssetType: "workflows.googleapis.com/Workflow",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"state":          "ACTIVE",
						"serviceAccount": "projects/101/serviceAccounts/sa-wf-ded",
					})},
				},
				{
					Name:      "//cloudscheduler.googleapis.com/projects/101/locations/europe-west1/jobs/sch-shared",
					AssetType: "cloudscheduler.googleapis.com/Job",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"httpTarget": map[string]any{
							"uri":       "https://workflowexecutions.googleapis.com/v1/projects/101/locations/europe-west1/workflows/wf-shared/executions",
							"oidcToken": map[string]any{"serviceAccountEmail": sharedEmail},
						},
					})},
				},
				{Name: "//iam.googleapis.com/projects/101/serviceAccounts/9001", AssetType: assetTypeServiceAccount, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": sharedEmail, "uniqueId": "9001"})}},
				{Name: "//iam.googleapis.com/projects/101/serviceAccounts/9002", AssetType: assetTypeServiceAccount, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": dedEmail, "uniqueId": "9002"})}},
				{Name: "//bigquery.googleapis.com/projects/101/datasets/ds_shared", AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: "//bigquery.googleapis.com/projects/101/datasets/ds_ded", AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
			},
		}, nil
	}

	bqMux := http.NewServeMux()
	bqMux.HandleFunc("/projects/p1/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&bigquery.JobList{
			Jobs: []*bigquery.JobListJobs{
				{
					UserEmail: sharedEmail,
					Statistics: &bigquery.JobStatistics{Query: &bigquery.JobStatistics2{
						ReferencedTables: []*bigquery.TableReference{{ProjectId: "p1", DatasetId: "ds_shared", TableId: "t1"}},
					}},
				},
				{
					UserEmail: dedEmail,
					Statistics: &bigquery.JobStatistics{Query: &bigquery.JobStatistics2{
						ReferencedTables: []*bigquery.TableReference{{ProjectId: "p1", DatasetId: "ds_ded", TableId: "t2"}},
					}},
				},
			},
		})
	})
	bqMux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})

	clients, _ := newTestClients(t, assetHandler, nil, bqMux, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	// Scheduler -> Workflow via workflowexecutions.googleapis.com URL.
	if !hasEdgeDetail(facts.Edges, schShared, wfShared, EdgeConfigRef, "scheduler.http") {
		t.Errorf("expected Scheduler -> Workflow edge via workflowexecutions URL, got %+v", facts.Edges)
	}
	// Shared OIDC SA between Scheduler and Workflow MUST NOT misattribute BQ job to Scheduler!
	if hasEdge(facts.Edges, schShared, dsShared, EdgeBQLineage) {
		t.Fatalf("BQ job run by shared SA was misattributed to Cloud Scheduler %s", schShared)
	}
	if e := findEdge(facts.Edges, sharedSAURI, dsShared, EdgeBQLineage); e == nil || !e.Heuristic {
		t.Errorf("expected heuristic BQ_LINEAGE from shared SA %s -> %s, got %+v", sharedSAURI, dsShared, e)
	}
	// Dedicated Workflow with projects/101/serviceAccounts/sa-wf-ded short name normalizes SA email and attributes BQ directly (non-heuristic).
	if wfRes := findResource(facts.Resources, wfDed); wfRes == nil || wfRes.Attributes["service_account"] != dedEmail {
		t.Errorf("expected Workflow %s service_account=%s, got %+v", wfDed, dedEmail, wfRes)
	}
	if e := findEdge(facts.Edges, wfDed, dsDed, EdgeBQLineage); e == nil || e.Heuristic {
		t.Errorf("expected non-heuristic BQ_LINEAGE from dedicated Workflow %s -> %s, got %+v", wfDed, dsDed, e)
	}
}

func TestWorkflowSourceContentsDataformAndSchedulerRunJobTargets(t *testing.T) {
	const (
		schV1Reg = "//cloudscheduler.googleapis.com/projects/p1/locations/europe-west1/jobs/sch-job-v1-reg"
		schV1NoR = "//cloudscheduler.googleapis.com/projects/p1/locations/europe-west1/jobs/sch-job-v1-noreg"
		schV2    = "//cloudscheduler.googleapis.com/projects/p1/locations/europe-west1/jobs/sch-job-v2"
		wfURI    = "//workflows.googleapis.com/projects/p1/locations/europe-west1/workflows/wf-orchestrator"
		jobA     = "//run.googleapis.com/projects/p1/locations/europe-west1/jobs/crj-elastic"
		jobB     = "//run.googleapis.com/projects/p1/locations/europe-west1/jobs/crj-cleanup"
		runSvc   = "//run.googleapis.com/projects/p1/locations/europe-west1/services/cr-alerts"
		dfRepo   = "//dataform.googleapis.com/projects/p1/locations/europe-west1/repositories/dwh-dataform"
		dsSilver = "//bigquery.googleapis.com/projects/p1/datasets/d_silver_ga4"
		dsGold   = "//bigquery.googleapis.com/projects/p1/datasets/d_gold_kpi"
		dsDef    = "//bigquery.googleapis.com/projects/p1/datasets/d_dataform_out"
		secPat   = "//secretmanager.googleapis.com/projects/p1/secrets/sm-gitlab-pat"
	)

	workflowYAML := `
main:
  steps:
    - run_ingest:
        call: googleapis.run.v1.namespaces.jobs.run
        args:
          job_id: crj-cleanup
          location: europe-west1
    - trigger_dataform:
        call: http.post
        args:
          url: ${"https://dataform.googleapis.com/v1beta1/projects/" + proj + "/locations/europe-west1/repositories/dwh-dataform/workflowInvocations"}
    - query_bq:
        call: googleapis.bigquery.v2.jobs.query
        args:
          datasetId: d_silver_ga4
          query: "SELECT * FROM ` + "`p1.d_gold_kpi.daily_metrics`" + ` WHERE secret != 'hunter2-secret'"
    - notify_alerts:
        call: http.post
        args:
          url: https://cr-alerts-101.europe-west1.run.app/dispatch
`

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
				{Name: jobA, AssetType: assetTypeRunJob, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "europe-west1"}},
				{Name: jobB, AssetType: assetTypeRunJob, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "europe-west1"}},
				{Name: runSvc, AssetType: assetTypeRunService, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{"uri": "https://cr-alerts-abcdef-ew.a.run.app"})}},
				{Name: dsSilver, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: dsGold, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: dsDef, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: secPat, AssetType: "secretmanager.googleapis.com/Secret", Ancestors: []string{"projects/101"}},
				{
					Name:      dfRepo,
					AssetType: "dataform.googleapis.com/Repository",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"serviceAccount": "projects/101/serviceAccounts/sa-dataform",
						"gitRemoteSettings": map[string]any{
							"url":                              "https://gitlab.com/acme/dwh.git",
							"authenticationTokenSecretVersion": "projects/101/secrets/sm-gitlab-pat/versions/2",
						},
						"workspaceCompilationOverrides": map[string]any{
							"defaultDatabase": "101",
							"defaultSchema":   "d_dataform_out",
						},
					})},
				},
				{
					Name:      wfURI,
					AssetType: "workflows.googleapis.com/Workflow",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"state":          "ACTIVE",
						"sourceContents": workflowYAML,
					})},
				},
				{
					Name:      schV1Reg,
					AssetType: "cloudscheduler.googleapis.com/Job",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"httpTarget": map[string]any{"uri": "https://europe-west1-run.googleapis.com/apis/run.googleapis.com/v1/namespaces/101/jobs/crj-elastic:run"},
					})},
				},
				{
					Name:      schV1NoR,
					AssetType: "cloudscheduler.googleapis.com/Job",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"httpTarget": map[string]any{"uri": "https://run.googleapis.com/apis/run.googleapis.com/v1/namespaces/101/jobs/crj-elastic:run"},
					})},
				},
				{
					Name:      schV2,
					AssetType: "cloudscheduler.googleapis.com/Job",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"httpTarget": map[string]any{"uri": "https://europe-west1-run.googleapis.com/v2/projects/101/locations/europe-west1/jobs/crj-elastic:run"},
					})},
				},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	wfRes := findResource(facts.Resources, wfURI)
	if wfRes == nil {
		t.Fatalf("missing Workflow %s", wfURI)
	}
	if _, leaked := wfRes.Attributes["sourceContents"]; leaked {
		t.Fatal("Workflow sourceContents must never be forwarded into FactResource.Attributes")
	}

	dfRes := findResource(facts.Resources, dfRepo)
	if dfRes == nil ||
		dfRes.Attributes["service_account"] != "sa-dataform@p1.iam.gserviceaccount.com" ||
		dfRes.Attributes["default_database"] != "p1" ||
		dfRes.Attributes["default_schema"] != "d_dataform_out" {
		t.Fatalf("unexpected Dataform attributes: %+v", dfRes)
	}

	wantEdges := [][2]string{
		{schV1Reg, jobA},
		{schV1NoR, jobA},
		{schV2, jobA},
		{wfURI, jobB},
		{wfURI, dfRepo},
		{wfURI, dsSilver},
		{wfURI, dsGold},
		{wfURI, runSvc},
		{dfRepo, dsDef},
		{dfRepo, secPat},
	}
	for _, pair := range wantEdges {
		if !hasEdge(facts.Edges, pair[0], pair[1], EdgeConfigRef) {
			t.Errorf("missing expected CONFIG_REF edge %s -> %s (got %+v)", pair[0], pair[1], facts.Edges)
		}
	}
	if len(facts.OutOfScopeTargets) != 0 {
		t.Errorf("googleapis.run.v1 in workflow YAML must not produce false OutOfScopeTargets: %+v", facts.OutOfScopeTargets)
	}
}

func TestCloudRunDirectVPCEgressWorkerPoolAndClassicVPN(t *testing.T) {
	const (
		vpcURI      = "//compute.googleapis.com/projects/p1/global/networks/atlantis-vpc"
		subURI      = "//compute.googleapis.com/projects/p1/regions/europe-west1/subnetworks/atlantis-subnet-europe-west1"
		connURI     = "//vpcaccess.googleapis.com/projects/p1/locations/europe-west1/connectors/c1"
		secURI      = "//secretmanager.googleapis.com/projects/p1/secrets/slack-token"
		svcRevURI   = "//run.googleapis.com/projects/p1/locations/europe-west1/services/cr-atlantis-eu-dev"
		jobAnnURI   = "//run.googleapis.com/projects/p1/locations/europe-west1/jobs/crj-direct-vpc"
		wpURI       = "//run.googleapis.com/projects/p1/locations/europe-west1/workerPools/cr-slack-agent-eu-dev"
		classicGW   = "//compute.googleapis.com/projects/p1/regions/europe-west1/targetVpnGateways/classic-vpn-gw"
		routerURI   = "//compute.googleapis.com/projects/p1/regions/europe-west1/routers/vpn-rtr"
		frESP       = "//compute.googleapis.com/projects/p1/regions/europe-west1/forwardingRules/fr-esp"
		extPeerProj = "//cloudresourcemanager.googleapis.com/projects/peer-vpn-proj"
	)

	nicJSON := `[{"network":"atlantis-vpc","subnetwork":"atlantis-subnet-europe-west1"}]`

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				// Revision arrives BEFORE Project with bare network/subnetwork in both vpcAccess and v1 annotation!
				{
					Name:      "//run.googleapis.com/projects/101/locations/europe-west1/revisions/cr-atlantis-eu-dev-00001",
					AssetType: "run.googleapis.com/Revision",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"service":        "cr-atlantis-eu-dev",
						"serviceAccount": "projects/101/serviceAccounts/sa-atlantis",
						"metadata": map[string]any{
							"annotations": map[string]any{"run.googleapis.com/network-interfaces": nicJSON},
						},
						"vpcAccess": map[string]any{
							"networkInterfaces": []any{map[string]any{
								"network":    "atlantis-vpc",
								"subnetwork": "atlantis-subnet-europe-west1",
							}},
						},
					})},
				},
				{
					Name:      "//run.googleapis.com/projects/101/locations/europe-west1/services/cr-atlantis-eu-dev",
					AssetType: assetTypeRunService,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{
						Location: "europe-west1",
						Parent:   "//cloudresourcemanager.googleapis.com/projects/101",
						Data: mustStruct(t, map[string]any{
							"latestReadyRevision": "cr-atlantis-eu-dev-00001",
						}),
					},
				},
				{
					Name:      "//run.googleapis.com/projects/101/locations/europe-west1/jobs/crj-direct-vpc",
					AssetType: assetTypeRunJob,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"spec": map[string]any{
							"template": map[string]any{
								"metadata": map[string]any{
									"annotations": map[string]any{"run.googleapis.com/network-interfaces": nicJSON},
								},
								"spec": map[string]any{
									"template": map[string]any{
										"spec": map[string]any{"serviceAccountName": "sa-job"},
									},
								},
							},
						},
					})},
				},
				{
					Name:      "//run.googleapis.com/projects/101/locations/europe-west1/workerPools/cr-slack-agent-eu-dev",
					AssetType: assetTypeRunWorkerPool,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"template": map[string]any{
							"serviceAccount": "projects/101/serviceAccounts/sa-slack-agent",
							"vpcAccess": map[string]any{
								"connector": "projects/101/locations/europe-west1/connectors/c1",
								"networkInterfaces": []any{map[string]any{
									"network":    "atlantis-vpc",
									"subnetwork": "atlantis-subnet-europe-west1",
								}},
							},
							"containers": []any{map[string]any{
								"env": []any{map[string]any{
									"name":        "SLACK_TOKEN",
									"valueSource": map[string]any{"secretKeyRef": map[string]any{"secret": "slack-token"}},
								}},
							}},
						},
					})},
				},
				// Classic VPN: TargetVpnGateway + ForwardingRule + VpnTunnel (router + peerGcpGateway).
				{
					Name:      "//compute.googleapis.com/projects/101/regions/europe-west1/targetVpnGateways/classic-vpn-gw",
					AssetType: "compute.googleapis.com/TargetVpnGateway",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"network": "projects/101/global/networks/atlantis-vpc",
						"region":  "https://www.googleapis.com/compute/v1/projects/101/regions/europe-west1",
					})},
				},
				{
					Name:      "//compute.googleapis.com/projects/101/regions/europe-west1/routers/vpn-rtr",
					AssetType: "compute.googleapis.com/Router",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"network": "projects/101/global/networks/atlantis-vpc",
					})},
				},
				{
					Name:      "//compute.googleapis.com/projects/101/regions/europe-west1/forwardingRules/fr-esp",
					AssetType: "compute.googleapis.com/ForwardingRule",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"IPProtocol": "ESP",
						"target":     "projects/101/regions/europe-west1/targetVpnGateways/classic-vpn-gw",
					})},
				},
				{
					Name:      "//compute.googleapis.com/projects/101/regions/europe-west1/vpnTunnels/classic-tun-1",
					AssetType: "compute.googleapis.com/VpnTunnel",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"targetVpnGateway": "projects/101/regions/europe-west1/targetVpnGateways/classic-vpn-gw",
						"router":           "projects/101/regions/europe-west1/routers/vpn-rtr",
						"peerGcpGateway":   "projects/peer-vpn-proj/regions/europe-west1/vpnGateways/peer-gw",
					})},
				},
				{Name: vpcURI, AssetType: "compute.googleapis.com/Network", Ancestors: []string{"projects/101"}},
				{Name: subURI, AssetType: assetTypeSubnetwork, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{"network": vpcURI})}},
				{Name: connURI, AssetType: "vpcaccess.googleapis.com/Connector", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{"network": "atlantis-vpc"})}},
				{Name: secURI, AssetType: "secretmanager.googleapis.com/Secret", Ancestors: []string{"projects/101"}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	for _, check := range []struct {
		uri, wantSA string
	}{
		{svcRevURI, "sa-atlantis@p1.iam.gserviceaccount.com"},
		{jobAnnURI, "sa-job@p1.iam.gserviceaccount.com"},
		{wpURI, "sa-slack-agent@p1.iam.gserviceaccount.com"},
	} {
		r := findResource(facts.Resources, check.uri)
		if r == nil {
			t.Fatalf("missing Cloud Run resource %s", check.uri)
		}
		if r.Attributes["vpc"] != vpcURI || r.Attributes["subnet"] != subURI {
			t.Errorf("%s vpc=%v subnet=%v, want vpc=%s subnet=%s", check.uri, r.Attributes["vpc"], r.Attributes["subnet"], vpcURI, subURI)
		}
		if r.ParentURI != subURI {
			t.Errorf("%s ParentURI=%q, want %q", check.uri, r.ParentURI, subURI)
		}
		if r.Attributes["service_account"] != check.wantSA {
			t.Errorf("%s service_account=%v, want %s", check.uri, r.Attributes["service_account"], check.wantSA)
		}
	}

	wpRes := findResource(facts.Resources, wpURI)
	if wpRes.Attributes["vpc_connector"] != connURI {
		t.Errorf("WorkerPool vpc_connector = %v, want %s", wpRes.Attributes["vpc_connector"], connURI)
	}
	if !hasEdge(facts.Edges, wpURI, connURI, EdgeConfigRef) || !hasEdge(facts.Edges, wpURI, secURI, EdgeConfigRef) {
		t.Errorf("WorkerPool missing connector or secret edge: %+v", facts.Edges)
	}

	gwRes := findResource(facts.Resources, classicGW)
	if gwRes == nil || gwRes.ParentURI != vpcURI || gwRes.Attributes["vpc"] != vpcURI || gwRes.Attributes["region"] != "europe-west1" {
		t.Fatalf("unexpected TargetVpnGateway resource: %+v", gwRes)
	}
	for _, want := range [][2]string{
		{routerURI, classicGW},
		{frESP, classicGW},
		{classicGW, extPeerProj},
	} {
		if !hasEdge(facts.Edges, want[0], want[1], EdgeConfigRef) {
			t.Errorf("missing Classic VPN edge %s -> %s (got %+v)", want[0], want[1], facts.Edges)
		}
	}
}

func TestStage1PlumbingAndPSCDNSZonePruning(t *testing.T) {
	plumbingTypes := []string{
		"aiplatform.googleapis.com/BatchPredictionJob",
		"firebaserules.googleapis.com/Ruleset",
		"firebaserules.googleapis.com/Release",
		"firebase.googleapis.com/FirebaseProject",
		"observability.googleapis.com/Dataset",
		"observability.googleapis.com/View",
		"observability.googleapis.com/Bucket",
	}
	for _, at := range plumbingTypes {
		if !IsPlumbingAssetType(at) {
			t.Errorf("IsPlumbingAssetType(%q) = false, want true", at)
		}
	}

	if !isDefaultSandboxAsset("dns.googleapis.com/ManagedZone", "//dns.googleapis.com/projects/p1/managedZones/goog-psc-vpc-1234", "", "", "") {
		t.Error("expected goog-psc-vpc-* URI tail to be classified as default sandbox asset")
	}
	if !isDefaultSandboxAsset("dns.googleapis.com/ManagedZone", "//dns.googleapis.com/projects/p1/managedZones/999", "goog-psc-vpc-auto", "", "") {
		t.Error("expected goog-psc-vpc-* displayName to be classified as default sandbox asset")
	}
	if isDefaultSandboxAsset("dns.googleapis.com/ManagedZone", "//dns.googleapis.com/projects/p1/managedZones/corp-internal", "corp-internal", "", "") {
		t.Error("expected user-created ManagedZone not to be classified as default sandbox asset")
	}

	const (
		pscZone  = "//dns.googleapis.com/projects/p1/managedZones/goog-psc-vpc-abc"
		userZone = "//dns.googleapis.com/projects/p1/managedZones/corp-internal"
	)
	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
				{Name: pscZone, AssetType: "dns.googleapis.com/ManagedZone", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"dnsName": "p.googleapis.com.", "visibility": "private"})}},
				{Name: userZone, AssetType: "dns.googleapis.com/ManagedZone", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"dnsName": "corp.internal.", "visibility": "private"})}},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if findResource(facts.Resources, pscZone) != nil {
		t.Errorf("unreferenced %s should be pruned", pscZone)
	}
	if findResource(facts.Resources, userZone) == nil {
		t.Errorf("user-created %s should be retained", userZone)
	}
	if facts.SuppressedPlumbingCounts["dns.googleapis.com/ManagedZone"] != 1 {
		t.Errorf("expected 1 suppressed ManagedZone, got %d", facts.SuppressedPlumbingCounts["dns.googleapis.com/ManagedZone"])
	}
}

func TestPublisherModelDeduplicationAcrossLocations(t *testing.T) {
	const (
		runURI    = "//run.googleapis.com/projects/p1/locations/europe-west1/services/ai-app"
		saEmail   = "ai-app@p1.iam.gserviceaccount.com"
		saUID     = "9001"
		canonURI  = "//aiplatform.googleapis.com/projects/p1/locations/global/publishers/google/models/gemini-4-hydrogen"
		regURI    = "//aiplatform.googleapis.com/projects/p2/locations/eu/publishers/google/models/gemini-4-carbon"
		singleURI = "//aiplatform.googleapis.com/projects/p3/locations/us-central1/publishers/google/models/gemini-4-flash"
	)

	st := newExtractState([]string{"projects/p1", "projects/p2", "projects/p3"}, nil, 0)
	st.saByUniqueID[saUID] = saEmail
	appAsset := &ingestedAsset{
		uri:         runURI,
		assetType:   assetTypeRunService,
		projectID:   "p1",
		location:    "europe-west1",
		displayName: "ai-app",
		attrs:       map[string]any{"service_account": saEmail},
	}
	st.assets = append(st.assets, appAsset)
	st.assetsByURI[runURI] = appAsset

	models := []*publisherModelStat{
		{projectID: "p1", location: "eu", publisher: "google", modelID: "gemini-4-hydrogen", invocations: 40, dedicatedThroughput: false},
		{projectID: "p1", location: "global", publisher: "google", modelID: "gemini-4-hydrogen", invocations: 60, dedicatedThroughput: true},
		// Regional-only multi-location should pick lexicographically first location ("eu" < "us-central1").
		{projectID: "p2", location: "us-central1", publisher: "google", modelID: "gemini-4-carbon", invocations: 10},
		{projectID: "p2", location: "eu", publisher: "google", modelID: "gemini-4-carbon", invocations: 15},
		// Single-location model should keep its location URI and omit the "locations" attribute.
		{projectID: "p3", location: "us-central1", publisher: "google", modelID: "gemini-4-flash", invocations: 5},
	}

	pubByProj := st.materializePublisherModels(models)
	if got := pubByProj["p1"]; len(got) != 1 || got[0] != canonURI {
		t.Fatalf("pubByProj[p1] = %v, want [%s]", got, canonURI)
	}
	rec := st.assetsByURI[canonURI]
	if rec == nil {
		t.Fatalf("missing deduplicated asset %s", canonURI)
	}
	if rec.location != "global" {
		t.Errorf("location = %q, want global", rec.location)
	}
	if rec.attrs["invocations"] != 100 {
		t.Errorf("invocations = %v, want 100", rec.attrs["invocations"])
	}
	if rec.attrs["dedicated_throughput"] != true {
		t.Errorf("dedicated_throughput = %v, want true", rec.attrs["dedicated_throughput"])
	}
	if rec.attrs["locations"] != "eu, global" {
		t.Errorf("locations = %v, want %q", rec.attrs["locations"], "eu, global")
	}

	regRec := st.assetsByURI[regURI]
	if regRec == nil {
		t.Fatalf("missing regional deduplicated asset %s", regURI)
	}
	if regRec.location != "eu" || regRec.attrs["invocations"] != 25 || regRec.attrs["locations"] != "eu, us-central1" {
		t.Errorf("unexpected regional deduplicated asset: loc=%q attrs=%+v", regRec.location, regRec.attrs)
	}

	singleRec := st.assetsByURI[singleURI]
	if singleRec == nil {
		t.Fatalf("missing single-location asset %s", singleURI)
	}
	if _, hasLocs := singleRec.attrs["locations"]; hasLocs {
		t.Errorf("single-location model should omit locations attr, got %+v", singleRec.attrs)
	}

	// Verify emitPublisherModelEdges emits the GenAI edge now that p1 deduplicated to 1 model.
	saWorkloads := st.indexSAEmailToWorkloads()
	genTotals := map[monitoringAggKey]int64{
		{proj: "p1", host: "aiplatform.googleapis.com", saUID: saUID}: 100,
	}
	st.emitPublisherModelEdges(genTotals, map[string]bool{}, pubByProj, saWorkloads)

	e := findEdge(st.edges, runURI, canonURI, EdgeMonitoringTraffic)
	if e == nil || !e.Heuristic {
		t.Fatalf("expected heuristic MONITORING_TRAFFIC edge %s -> %s, got %+v", runURI, canonURI, st.edges)
	}
}

func TestNetworkAttachmentSubnetAndVPCExtraction(t *testing.T) {
	const (
		vpcURI = "//compute.googleapis.com/projects/roiback-shared-vpn/global/networks/vpc-eu-vpn"
		subURI = "//compute.googleapis.com/projects/roiback-shared-vpn/regions/europe-west1/subnetworks/snet-psc-datastream-eu-vpn"
		naURI  = "//compute.googleapis.com/projects/roiback-shared-vpn/regions/europe-west1/networkAttachments/na-datastream-eu-vpn"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				// Deliver NetworkAttachment with numeric project number BEFORE Project asset.
				{
					Name:      "//compute.googleapis.com/projects/202/regions/europe-west1/networkAttachments/na-datastream-eu-vpn",
					AssetType: "compute.googleapis.com/NetworkAttachment",
					Ancestors: []string{"projects/202"},
					Resource: &assetpb.Resource{
						Location: "europe-west1",
						Parent:   "//cloudresourcemanager.googleapis.com/projects/202",
						Data: mustStruct(t, map[string]any{
							"connectionPreference": "ACCEPT_AUTOMATIC",
							"region":               "https://www.googleapis.com/compute/v1/projects/202/regions/europe-west1",
							"subnetworks": []any{
								"https://www.googleapis.com/compute/v1/projects/202/regions/europe-west1/subnetworks/snet-psc-datastream-eu-vpn",
							},
						}),
					},
				},
				{
					Name:      "//compute.googleapis.com/projects/202/regions/europe-west1/subnetworks/snet-psc-datastream-eu-vpn",
					AssetType: assetTypeSubnetwork,
					Ancestors: []string{"projects/202"},
					Resource: &assetpb.Resource{Location: "europe-west1", Data: mustStruct(t, map[string]any{
						"network": "projects/202/global/networks/vpc-eu-vpn",
						"purpose": "PRIVATE",
					})},
				},
				{
					Name:      "//compute.googleapis.com/projects/202/global/networks/vpc-eu-vpn",
					AssetType: "compute.googleapis.com/Network",
					Ancestors: []string{"projects/202"},
				},
				{
					Name:      "//cloudresourcemanager.googleapis.com/projects/202",
					AssetType: assetTypeProject,
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"projectId":     "roiback-shared-vpn",
						"projectNumber": "202",
					})},
				},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/roiback-shared-vpn"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	naRes := findResource(facts.Resources, naURI)
	if naRes == nil {
		t.Fatalf("missing NetworkAttachment resource %s in %+v", naURI, facts.Resources)
	}
	if naRes.Attributes["subnet"] != subURI {
		t.Errorf("NetworkAttachment subnet = %v, want %s", naRes.Attributes["subnet"], subURI)
	}
	if naRes.Attributes["vpc"] != vpcURI {
		t.Errorf("NetworkAttachment vpc = %v, want %s", naRes.Attributes["vpc"], vpcURI)
	}
	if naRes.ParentURI != subURI {
		t.Errorf("NetworkAttachment ParentURI = %q, want %q", naRes.ParentURI, subURI)
	}
}
