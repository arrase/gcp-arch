package extract

import (
	"context"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/asset/apiv1/assetpb"
	"cloud.google.com/go/iam/apiv1/iampb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSanitizeURLCredentialEdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		want      string
		forbidden []string
	}{
		{
			name:      "percent in password",
			raw:       "https://user:p%ss@example.com/path?tok=1#frag",
			want:      "https://example.com/path",
			forbidden: []string{"user", "p%ss", "tok=1", "frag"},
		},
		{
			name:      "bracket in password",
			raw:       "https://user:[pass@example.com/path?x=1",
			want:      "https://example.com/path",
			forbidden: []string{"user", "[pass"},
		},
		{
			name:      "space in password",
			raw:       "https://user:pa ss@example.com/path",
			want:      "https://example.com/path",
			forbidden: []string{"user", "pa ss"},
		},
		{
			name:      "hash in password",
			raw:       "https://user:my#pass@host/path?a=1#frag",
			want:      "https://host/path",
			forbidden: []string{"user", "my#pass", "pass"},
		},
		{
			name:      "numeric prefix before hash in password",
			raw:       "https://user:1234#pass@host/path",
			want:      "https://host/path",
			forbidden: []string{"user", "1234", "pass"},
		},
		{
			name:      "question mark in password",
			raw:       "https://user:p?ss@example.com/x",
			want:      "https://example.com/x",
			forbidden: []string{"user", "p?ss"},
		},
		{
			name:      "slash in password",
			raw:       "https://user:p/ss@example.com/path?q=1",
			want:      "https://example.com/path",
			forbidden: []string{"user", "p/ss"},
		},
		{
			name:      "slash and hash in password",
			raw:       "https://user:my/pa#ss@host/path?k=1",
			want:      "https://host/path",
			forbidden: []string{"user", "my/pa", "ss"},
		},
		{
			name:      "schemeless credentials",
			raw:       "user:secret@host/path?k=1#f",
			want:      "host/path",
			forbidden: []string{"user", "secret"},
		},
		{
			name:      "schemeless credentials with hash",
			raw:       "user:my#pass@host/path",
			want:      "host/path",
			forbidden: []string{"user", "my#pass", "pass"},
		},
		{
			name:      "schemeless credentials with port and query email",
			raw:       "user:secret@host:5432/db?email=a@b.com",
			want:      "host:5432/db",
			forbidden: []string{"user", "secret", "email"},
		},
		{
			name:      "double slash credentials",
			raw:       "//user:secret@host/path?k=1",
			want:      "//host/path",
			forbidden: []string{"user", "secret"},
		},
		{
			name:      "credentials with unparseable host",
			raw:       "https://user:secret@bad[host/path?x=1",
			want:      "https://bad[host/path",
			forbidden: []string{"user", "secret"},
		},
		{
			name:      "credentials with empty host",
			raw:       "https://user:secret@",
			want:      "",
			forbidden: []string{"user", "secret"},
		},
		{
			name: "query email without credentials preserved host",
			raw:  "https://example.com?email=a@b.com",
			want: "https://example.com",
		},
		{
			name: "at sign in path preserved",
			raw:  "https://example.com/users/@alice?k=1",
			want: "https://example.com/users/@alice",
		},
		{
			name:      "jdbc with hash and percent in password",
			raw:       "JDBC:postgresql://admin:my#p%ss@10.10.0.5:5432/app?ssl=true",
			want:      "postgresql://10.10.0.5:5432/app",
			forbidden: []string{"admin", "my#p%ss"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeURL(tc.raw)
			if got != tc.want {
				t.Errorf("SanitizeURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			for _, f := range tc.forbidden {
				if strings.Contains(got, f) {
					t.Errorf("SanitizeURL(%q) = %q leaked %q", tc.raw, got, f)
				}
			}
		})
	}
}

func TestCanonicalizeAIP122RemediationCases(t *testing.T) {
	projIdx := map[string]string{"111": "acme-cicd"}

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "case insensitive https and gs schemes",
			raw:  "GS://my-bucket/path/obj?generation=1",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "case insensitive HTTP scheme",
			raw:  "HTTPS://STORAGE.GOOGLEAPIS.COM/my-bucket/a/b",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "http url with ? in password does not leak credentials",
			raw:  "https://user:p?ss@example.com/x",
			want: "https://example.com/x",
		},
		{
			name: "http url with # in password does not leak credentials",
			raw:  "https://user:my#pass@example.com/x",
			want: "https://example.com/x",
		},
		{
			name: "double slash storage object path collapses to bucket",
			raw:  "//storage.googleapis.com/my-bucket/path/obj",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "double slash storage v1 b bucket",
			raw:  "//storage.googleapis.com/storage/v1/b/my-bucket",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "storage download api url",
			raw:  "https://storage.googleapis.com/download/storage/v1/b/my-bucket/o/foo",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "storage upload api url",
			raw:  "https://storage.googleapis.com/upload/storage/v1/b/my-bucket/o",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "www googleapis storage projects buckets url",
			raw:  "https://www.googleapis.com/storage/v1/projects/111/buckets/my-bucket",
			want: "//storage.googleapis.com/my-bucket",
		},
		{
			name: "www googleapis workflowexecutions rewritten to workflows",
			raw:  "https://www.googleapis.com/workflowexecutions/v1/projects/111/locations/europe-west1/workflows/wf1/executions",
			want: "//workflows.googleapis.com/projects/acme-cicd/locations/europe-west1/workflows/wf1",
		},
		{
			name: "storage root url has no trailing slash",
			raw:  "https://storage.googleapis.com/",
			want: "//storage.googleapis.com",
		},
		{
			name: "non googleapis alpha segment preserved",
			raw:  "//github.com/alpha/repo",
			want: "//github.com/alpha/repo",
		},
		{
			name: "non googleapis v1 segment preserved",
			raw:  "//github.com/v1/repo",
			want: "//github.com/v1/repo",
		},
		{
			name: "compute networkAttachments inferred",
			raw:  "projects/111/regions/us-central1/networkAttachments/na1",
			want: "//compute.googleapis.com/projects/acme-cicd/regions/us-central1/networkAttachments/na1",
		},
		{
			name: "regional secret manager inferred",
			raw:  "projects/111/locations/us-central1/secrets/reg-sec",
			want: "//secretmanager.googleapis.com/projects/acme-cicd/locations/us-central1/secrets/reg-sec",
		},
		{
			name: "gke regions cluster normalized to locations",
			raw:  "//container.googleapis.com/projects/111/regions/us-central1/clusters/c1",
			want: "//container.googleapis.com/projects/acme-cicd/locations/us-central1/clusters/c1",
		},
		{
			name: "gke relative regions cluster inferred and normalized",
			raw:  "projects/111/regions/us-central1/clusters/c1",
			want: "//container.googleapis.com/projects/acme-cicd/locations/us-central1/clusters/c1",
		},
		{
			name: "dataform child resource with >7 segments collapses to repo",
			raw:  "//dataform.googleapis.com/projects/111/locations/europe-west1/repositories/dwh/workflowInvocations/inv-42",
			want: "//dataform.googleapis.com/projects/acme-cicd/locations/europe-west1/repositories/dwh",
		},
		{
			name: "k8s apps segment not remapped as appengine project",
			raw:  "//container.googleapis.com/projects/111/locations/us-central1/clusters/c1/k8s/namespaces/default/apps/111/web",
			want: "//container.googleapis.com/projects/acme-cicd/locations/us-central1/clusters/c1/k8s/namespaces/default/apps/111/web",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanonicalizeAIP122(tc.raw, projIdx); got != tc.want {
				t.Errorf("CanonicalizeAIP122(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestRegexesVolumeRefsAndAttributeProjectionFixes(t *testing.T) {
	projIdx := map[string]string{"111222333": "acme-cicd"}

	// 1. bareCloudSQLRe must extract ALL comma-separated instances, not just odd-indexed ones.
	envRefs, _ := ExtractSanitizedRefs("proj-a:us-central1:db1,proj-a:us-central1:db2,proj-a:us-central1:db3", projIdx)
	for _, want := range []string{
		"//sqladmin.googleapis.com/projects/proj-a/instances/db1",
		"//sqladmin.googleapis.com/projects/proj-a/instances/db2",
		"//sqladmin.googleapis.com/projects/proj-a/instances/db3",
	} {
		if !slices.Contains(envRefs, want) {
			t.Errorf("bareCloudSQLRe list missing %q in %v", want, envRefs)
		}
	}

	// 2. relResourceRe, secretRefRe (including regional secrets), aip122URIRe exclude trailing punctuation / ] / \.
	envRefs, secRefs := ExtractSanitizedRefs(
		`(projects/111222333/topics/t1); {projects/111222333/datasets/d1} [projects/111222333/locations/us-central1/secrets/reg-s/versions/1] \"//pubsub.googleapis.com/projects/111222333/topics/t2\"`,
		projIdx,
	)
	for _, want := range []string{
		"//pubsub.googleapis.com/projects/acme-cicd/topics/t1",
		"//bigquery.googleapis.com/projects/acme-cicd/datasets/d1",
		"//pubsub.googleapis.com/projects/acme-cicd/topics/t2",
	} {
		if !slices.Contains(envRefs, want) {
			t.Errorf("missing cleaned envRef %q in %v", want, envRefs)
		}
	}
	wantRegSec := "//secretmanager.googleapis.com/projects/acme-cicd/locations/us-central1/secrets/reg-s/versions/1"
	if !slices.Contains(secRefs, wantRegSec) {
		t.Errorf("missing regional secret %q in %v", wantRegSec, secRefs)
	}

	// 3. projDatasetRe accepts 6+ digit numeric project IDs without false positives on version numbers.
	numDS, _ := ExtractSanitizedRefs("111222333.analytics", projIdx)
	if !slices.Equal(numDS, []string{"acme-cicd.analytics"}) {
		t.Errorf("numeric projDatasetRe = %v, want [acme-cicd.analytics]", numDS)
	}
	if bad, _ := ExtractSanitizedRefs("1.2", projIdx); len(bad) != 0 {
		t.Errorf("version number 1.2 matched projDatasetRe: %v", bad)
	}

	// 4. extractSingleVolumeRefs / extractVolumeSecretRef explicit allowBareSecrets.
	vol := mustStruct(t, map[string]any{
		"configMap":        map[string]any{"name": "app-cfg"},
		"secret":           map[string]any{"secretName": "bare-secret"},
		"cloudSqlInstance": map[string]any{"instances": []any{"111222333:us-central1:db1"}},
	})
	var secK8s, csqlK8s, cmK8s []string
	podRefTargets{projID: "acme-cicd", projIdx: projIdx, secretRefs: &secK8s, cloudSQL: &csqlK8s, configMaps: &cmK8s}.extractSingleVolumeRefs(vol)
	if len(secK8s) != 0 || !slices.Equal(cmK8s, []string{"app-cfg"}) || !slices.Equal(csqlK8s, []string{"//sqladmin.googleapis.com/projects/acme-cicd/instances/db1"}) {
		t.Errorf("K8s volume refs unexpected: sec=%v cm=%v csql=%v", secK8s, cmK8s, csqlK8s)
	}
	var secRun, csqlRun []string
	podRefTargets{projID: "acme-cicd", projIdx: projIdx, allowBareSecrets: true, secretRefs: &secRun, cloudSQL: &csqlRun}.extractSingleVolumeRefs(vol)
	if !slices.Equal(secRun, []string{"//secretmanager.googleapis.com/projects/acme-cicd/secrets/bare-secret"}) {
		t.Errorf("Cloud Run bare volume secret = %v", secRun)
	}

	// 5. ForwardingRule target projection (PSC all-apis, vpc-sc, serviceAttachments).
	frAllAPIs := ProjectAttributes(assetTypeGlobalForwardingRule, mustStruct(t, map[string]any{"target": "all-apis"}), "acme-cicd", projIdx)
	if frAllAPIs["target"] != "all-apis" {
		t.Errorf("ForwardingRule all-apis target = %v, want all-apis", frAllAPIs["target"])
	}
	frPSC := ProjectAttributes(assetTypeForwardingRule, mustStruct(t, map[string]any{
		"target":  "https://www.googleapis.com/compute/v1/projects/111222333/regions/us-central1/serviceAttachments/sa1",
		"network": "global/networks/app-vpc",
	}), "111222333", projIdx)
	if frPSC["target"] != "//compute.googleapis.com/projects/acme-cicd/regions/us-central1/serviceAttachments/sa1" {
		t.Errorf("ForwardingRule PSC target = %v", frPSC["target"])
	}
	if frPSC["vpc"] != "//compute.googleapis.com/projects/acme-cicd/global/networks/app-vpc" {
		t.Errorf("project-less global/networks vpc = %v", frPSC["vpc"])
	}

	// 6. NetApp kmsConfig uses netapp.googleapis.com defaultSvc; Secret projects userManaged replica KMS; CF Gen 1 fallbacks.
	naAttrs := ProjectAttributes("netapp.googleapis.com/StoragePool", mustStruct(t, map[string]any{
		"kmsConfig": "projects/111222333/locations/us-central1/kmsConfigs/kc1",
	}), "acme-cicd", projIdx)
	if naAttrs["kms_key_uri"] != "//netapp.googleapis.com/projects/acme-cicd/locations/us-central1/kmsConfigs/kc1" {
		t.Errorf("NetApp kmsConfig = %v", naAttrs["kms_key_uri"])
	}

	secAttrs := ProjectAttributes(assetTypeSecret, mustStruct(t, map[string]any{
		"replication": map[string]any{
			"userManaged": map[string]any{
				"replicas": []any{map[string]any{
					"location":                  "us-central1",
					"customerManagedEncryption": map[string]any{"kmsKeyName": "projects/111222333/locations/us-central1/keyRings/kr/cryptoKeys/k1"},
				}},
			},
		},
	}), "acme-cicd", projIdx)
	if secAttrs["kms_key_uri"] != "//cloudkms.googleapis.com/projects/acme-cicd/locations/us-central1/keyRings/kr/cryptoKeys/k1" {
		t.Errorf("Secret userManaged KMS = %v", secAttrs["kms_key_uri"])
	}

	cfGen1 := ProjectAttributes(assetTypeCloudFunction, mustStruct(t, map[string]any{
		"region":          "us-central1",
		"ingressSettings": "ALLOW_INTERNAL_ONLY",
		"vpcConnector":    "my-conn",
	}), "acme-cicd", projIdx)
	if cfGen1["ingress"] != "ALLOW_INTERNAL_ONLY" || cfGen1["vpc_connector"] != "//vpcaccess.googleapis.com/projects/acme-cicd/locations/us-central1/connectors/my-conn" {
		t.Errorf("CF Gen 1 attrs = %v", cfGen1)
	}

	// 7. isDefaultServiceAccount does not misclassify customer service-01@my-proj.
	if isDefaultServiceAccount("service-01@my-proj.iam.gserviceaccount.com") {
		t.Error("customer SA service-01@my-proj.iam.gserviceaccount.com must not be classified as default")
	}
	if !isDefaultServiceAccount("service-101@compute-system.iam.gserviceaccount.com") {
		t.Error("Google compute-system service agent should be classified as default")
	}

	// 8. Cross-project numeric SA preservation before projIdx is populated.
	preserved := normalizeServiceAccountEmail("projects/202/serviceAccounts/sa-cross", "101", nil)
	if preserved != "projects/202/serviceAccounts/sa-cross" {
		t.Errorf("cross-project numeric SA = %q, want projects/202/serviceAccounts/sa-cross", preserved)
	}
	resolved := normalizeServiceAccountEmail(preserved, "p1", map[string]string{"101": "p1", "202": "p2"})
	if resolved != "sa-cross@p2.iam.gserviceaccount.com" {
		t.Errorf("rekeyed cross-project SA = %q, want sa-cross@p2.iam.gserviceaccount.com", resolved)
	}

	// 9. ExtractProjectID ignores "-" and "_" and falls back to ancestors.
	if got := ExtractProjectID("//storage.googleapis.com/projects/_/buckets/b1", []string{"projects/101"}); got != "101" {
		t.Errorf("ExtractProjectID wildcard _ = %q, want 101", got)
	}
	if got := ExtractProjectID("//secretmanager.googleapis.com/projects/-/secrets/s1", []string{"projects/p1"}); got != "p1" {
		t.Errorf("ExtractProjectID wildcard - = %q, want p1", got)
	}
}

func TestNilDataMetadataPruningAndOverlappingScopeFixes(t *testing.T) {
	const (
		krURI       = "//cloudkms.googleapis.com/projects/p1/locations/us-central1/keyRings/kr1"
		ckURI       = krURI + "/cryptoKeys/k1"
		saNilURI    = "//iam.googleapis.com/projects/p1/serviceAccounts/nil-sa@p1.iam.gserviceaccount.com"
		trigNilURI  = "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/trig-nil"
		defSAURI    = "//iam.googleapis.com/projects/p1/serviceAccounts/101-compute@developer.gserviceaccount.com"
		cbBktURI    = "//storage.googleapis.com/p1_cloudbuild"
		defLogBkt   = "//logging.googleapis.com/projects/p1/locations/global/buckets/_Default"
		defLogSink  = "//logging.googleapis.com/projects/p1/sinks/_Default"
		userBktURI  = "//storage.googleapis.com/p1-user-data"
		userBktURI2 = "//storage.googleapis.com/p1-user-data-2"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{
				ReadTime: timestamppb.Now(),
				Assets: []*assetpb.Asset{
					// Edge between two candidate default assets (default SA -> _cloudbuild bucket) must NOT keep either alive.
					{
						Name:      cbBktURI,
						AssetType: assetTypeBucket,
						Ancestors: []string{"projects/101"},
						IamPolicy: &iampb.Policy{Bindings: []*iampb.Binding{
							{Role: "roles/storage.objectAdmin", Members: []string{"serviceAccount:101-compute@developer.gserviceaccount.com"}},
						}},
					},
				},
			}, nil
		}
		// Overlapping scopes return the same assets; Project in scope 2 lacks human DisplayName/Parent.
		projData := map[string]any{"projectId": "p1", "projectNumber": "101", "name": "Human Prod Name"}
		ancs := []string{"projects/101", "folders/777"}
		if req.Parent == "projects/p1" {
			projData = map[string]any{"projectId": "p1"}
			ancs = nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Ancestors: ancs, Resource: &assetpb.Resource{Data: mustStruct(t, projData)}},
				// Nil-data CryptoKey, ServiceAccount, and BuildTrigger.
				{Name: krURI, AssetType: "cloudkms.googleapis.com/KeyRing", Ancestors: []string{"projects/101"}},
				{Name: ckURI, AssetType: assetTypeCryptoKey, Ancestors: []string{"projects/101"}},
				{Name: saNilURI, AssetType: assetTypeServiceAccount, Ancestors: []string{"projects/101"}},
				{Name: trigNilURI, AssetType: assetTypeBuildTrigger, Ancestors: []string{"projects/101"}},
				// Two distinct builds for trig-nil; overlapping scopes must not duplicate b2 and evict b1.
				{
					Name:      "//cloudbuild.googleapis.com/projects/101/builds/b1",
					AssetType: "cloudbuild.googleapis.com/Build",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"status": "SUCCESS", "buildTriggerId": "trig-nil", "createTime": "2026-01-01T00:00:00Z",
						"steps": []any{map[string]any{"args": []any{"gs://p1-user-data/a"}}},
					})},
				},
				{
					Name:      "//cloudbuild.googleapis.com/projects/101/builds/b2",
					AssetType: "cloudbuild.googleapis.com/Build",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"status": "SUCCESS", "buildTriggerId": "trig-nil", "createTime": "2026-01-02T00:00:00Z",
						"steps": []any{map[string]any{"args": []any{"gs://p1-user-data-2/b"}}},
					})},
				},
				// Folded BigQuery table to verify no double-counting across overlapping scopes.
				{Name: "//bigquery.googleapis.com/projects/101/datasets/ds1", AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: "//bigquery.googleapis.com/projects/101/datasets/ds1/tables/t1", AssetType: "bigquery.googleapis.com/Table", Ancestors: []string{"projects/101"}},
				// Candidate default assets.
				{Name: defSAURI, AssetType: assetTypeServiceAccount, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": "101-compute@developer.gserviceaccount.com"})}},
				{Name: cbBktURI, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
				{Name: defLogBkt, AssetType: assetTypeLogBucket, Ancestors: []string{"projects/101"}},
				{Name: defLogSink, AssetType: assetTypeLogSink, Ancestors: []string{"projects/101"}},
				{Name: userBktURI, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
				{Name: userBktURI2, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
				// DisplayName="/" fallback.
				{
					Name:      "//storage.googleapis.com/p1-slash-name",
					AssetType: assetTypeBucket,
					Ancestors: []string{"projects/101"},
					Resource:  &assetpb.Resource{Data: mustStruct(t, map[string]any{"name": "/"})},
				},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{
		Scopes:         []string{"folders/777", "projects/p1"},
		CloudBuildRuns: 2,
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	// Nil-data CryptoKey folded key_count onto KeyRing.
	if kr := findResource(facts.Resources, krURI); kr == nil || kr.Attributes["key_count"] != 1 {
		t.Errorf("KeyRing key_count = %+v, want 1", kr)
	}
	// Nil-data BuildTrigger linked to both distinct builds (no duplicate eviction across overlapping scopes).
	if !hasEdge(facts.Edges, trigNilURI, userBktURI, EdgeCloudBuildStepRef) ||
		!hasEdge(facts.Edges, trigNilURI, userBktURI2, EdgeCloudBuildStepRef) {
		t.Errorf("expected nil-data BuildTrigger linked to both build buckets, got %+v", facts.Edges)
	}
	// No double-counting of foldedCounts or suppressed counts across overlapping scopes.
	if ds := findResource(facts.Resources, "//bigquery.googleapis.com/projects/p1/datasets/ds1"); ds == nil || ds.Attributes["table_count"] != 1 {
		t.Errorf("expected table_count=1 without overlapping-scope double counting, got %+v", ds)
	}
	if got := facts.SuppressedPlumbingCounts["cloudbuild.googleapis.com/Build"]; got != 2 {
		t.Errorf("suppressed Build count = %d, want 2", got)
	}
	// Candidate-to-candidate edge did not keep default SA or default bucket alive.
	for _, pruned := range []string{defSAURI, cbBktURI, defLogBkt, defLogSink} {
		if findResource(facts.Resources, pruned) != nil {
			t.Errorf("expected default asset %s to be pruned", pruned)
		}
	}
	// Project preserved human DisplayName, ProjectNumber, Parent across overlapping scopes.
	if len(facts.Hierarchy.Projects) != 1 ||
		facts.Hierarchy.Projects[0].DisplayName != "Human Prod Name" ||
		facts.Hierarchy.Projects[0].ProjectNumber != "101" ||
		facts.Hierarchy.Projects[0].Parent != "folders/777" {
		t.Errorf("unexpected merged ProjectNode: %+v", facts.Hierarchy.Projects)
	}
	// data.name == "/" fell through to short resource name.
	if slashBkt := findResource(facts.Resources, "//storage.googleapis.com/p1-slash-name"); slashBkt == nil || slashBkt.DisplayName != "p1-slash-name" {
		t.Errorf("slash name fallback failed: %+v", slashBkt)
	}
}

func TestWorkflowEventarcCloudFunctionsAndCloudBuildFixes(t *testing.T) {
	const (
		gkeURI      = "//container.googleapis.com/projects/p1/locations/us-central1/clusters/gke-dest"
		eaURI       = "//eventarc.googleapis.com/projects/p1/locations/us-central1/triggers/ea-gke"
		cfGen1URI   = "//cloudfunctions.googleapis.com/projects/p1/locations/us-central1/functions/fn-gen1"
		cfGen2URI   = "//cloudfunctions.googleapis.com/projects/p1/locations/us-central1/functions/fn-gen2"
		connURI     = "//vpcaccess.googleapis.com/projects/p1/locations/us-central1/connectors/bare-conn"
		bktGen1     = "//storage.googleapis.com/p1-gen1-in"
		bktGen2     = "//storage.googleapis.com/p1-gen2-in"
		secCross    = "//secretmanager.googleapis.com/projects/p2/secrets/shared-sec"
		wfURI       = "//workflows.googleapis.com/projects/p1/locations/us-central1/workflows/wf-fixes"
		arRepo      = "//artifactregistry.googleapis.com/projects/p1/locations/us-central1/repositories/app"
		dfRepo      = "//dataform.googleapis.com/projects/p1/locations/us-central1/repositories/app"
		dsWildcard  = "//bigquery.googleapis.com/projects/p1/datasets/ds_wild"
		dsCross2Pt  = "//bigquery.googleapis.com/projects/my-proj/datasets/analytics"
		dsCommented = "//bigquery.googleapis.com/projects/p1/datasets/ds_commented"
		runJobFake  = "//run.googleapis.com/projects/p1/locations/us-central1/jobs/df-job"
		trigGLSub   = "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/tr-gl-sub"
		trigGLCase  = "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/tr-gl-case"
		trig2GenGL  = "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/tr-2g-gl"
		trig2GenBB  = "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/tr-2g-bb"
	)

	wfYAML := `
main:
  steps:
    # dataset_id: ds_commented
    # job_id: df-job
    - pull_image:
        assign:
          - img: //artifactregistry.googleapis.com/projects/p1/locations/us-central1/repositories/app
    - call_dataflow:
        call: http.post
        args:
          url: https://dataflow.googleapis.com/v1b3/projects/p1/locations/us-central1/jobs/df-job
    - call_dataform:
        call: http.post
        args:
          url: ${"https://dataform.googleapis.com/v1beta1/projects/" + p + "/locations/us-central1/repositories/app/workflowInvocations"}
    - run_sql:
        args:
          query: "SELECT * FROM ` + "`ds_wild.events_*`" + ` JOIN ` + "`my-proj.analytics`" + `"
`

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/202", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p2", "projectNumber": "202"})}},
				{Name: "//cloudresourcemanager.googleapis.com/projects/303", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "my-proj", "projectNumber": "303"})}},
				{Name: gkeURI, AssetType: assetTypeGKECluster, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1"}},
				{Name: connURI, AssetType: "vpcaccess.googleapis.com/Connector", Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1"}},
				{Name: bktGen1, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
				{Name: bktGen2, AssetType: assetTypeBucket, Ancestors: []string{"projects/101"}},
				{Name: secCross, AssetType: assetTypeSecret, Ancestors: []string{"projects/202"}},
				{Name: arRepo, AssetType: "artifactregistry.googleapis.com/Repository", Ancestors: []string{"projects/101"}},
				{Name: dfRepo, AssetType: assetTypeDataformRepo, Ancestors: []string{"projects/101"}},
				{Name: dsWildcard, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: dsCross2Pt, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/303"}},
				{Name: dsCommented, AssetType: "bigquery.googleapis.com/Dataset", Ancestors: []string{"projects/101"}},
				{Name: runJobFake, AssetType: assetTypeRunJob, Ancestors: []string{"projects/101"}},
				{
					Name:      eaURI,
					AssetType: "eventarc.googleapis.com/Trigger",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
						"destination": map[string]any{"gke": map[string]any{"cluster": "gke-dest", "location": "us-central1"}},
					})},
				},
				{
					Name:      cfGen1URI,
					AssetType: assetTypeCloudFunction,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
						"vpcConnector": "bare-conn",
						"eventTrigger": map[string]any{"eventType": "google.storage.object.finalize", "resource": "projects/_/buckets/p1-gen1-in"},
						"secretEnvironmentVariables": []any{map[string]any{
							"key":       "TOK",
							"projectId": "202",
							"secret":    "shared-sec",
						}},
					})},
				},
				{
					Name:      cfGen2URI,
					AssetType: assetTypeCloudFunction,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
						"eventTrigger": map[string]any{
							"eventFilters": []any{map[string]any{"attribute": "bucket", "value": "p1-gen2-in"}},
						},
					})},
				},
				{
					Name:      wfURI,
					AssetType: "workflows.googleapis.com/Workflow",
					Ancestors: []string{"projects/101"},
					Resource:  &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{"sourceContents": wfYAML})},
				},
				{
					Name:      trigGLSub,
					AssetType: assetTypeBuildTrigger,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"sourceToBuild": map[string]any{"uri": "https://gitlab.com/Acme/Platform/Team/MyRepo.git", "ref": "main"},
					})},
				},
				{
					Name:      trigGLCase,
					AssetType: assetTypeBuildTrigger,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"sourceToBuild": map[string]any{"uri": "https://gitlab.com/acme/platform/team/myrepo.git", "ref": "main"},
					})},
				},
				{
					Name:      trig2GenGL,
					AssetType: assetTypeBuildTrigger,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"repositoryEventConfig": map[string]any{
							"repositoryType": "GITLAB_ENTERPRISE",
							"repository":     "projects/101/locations/us-central1/connections/conn1/repositories/gl-app",
						},
					})},
				},
				{
					Name:      trig2GenBB,
					AssetType: assetTypeBuildTrigger,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{
						"repositoryEventConfig": map[string]any{
							"repository": "projects/101/locations/us-central1/connections/bitbucket-conn/repositories/bb-app",
						},
					})},
				},
			},
		}, nil
	}

	clients, _ := newTestClients(t, assetHandler, nil, nil, nil)
	facts, err := Extract(context.Background(), clients, ExtractOptions{Scopes: []string{"projects/p1", "projects/p2", "projects/my-proj"}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	// Eventarc GKE destination.
	if !hasEdge(facts.Edges, eaURI, gkeURI, EdgeConfigRef) {
		t.Errorf("missing Eventarc -> GKE edge")
	}
	// Cloud Functions Gen 1 (bare vpcConnector, GCS eventTrigger.resource, secret with projectId) + Gen 2 eventFilters.
	for _, pair := range [][2]string{
		{cfGen1URI, connURI},
		{bktGen1, cfGen1URI},
		{cfGen1URI, secCross},
		{bktGen2, cfGen2URI},
	} {
		if !hasEdge(facts.Edges, pair[0], pair[1], EdgeConfigRef) {
			t.Errorf("missing Cloud Function edge %s -> %s", pair[0], pair[1])
		}
	}
	// Workflow fixes: Dataform not suppressed by same-named AR repo, wildcard BQ + hyphenated 2-part BQ resolved, comments & foreign hosts ignored.
	for _, pair := range [][2]string{
		{wfURI, dfRepo},
		{wfURI, dsWildcard},
		{wfURI, dsCross2Pt},
	} {
		if !hasEdge(facts.Edges, pair[0], pair[1], EdgeConfigRef) {
			t.Errorf("missing Workflow edge %s -> %s", pair[0], pair[1])
		}
	}
	if hasEdge(facts.Edges, wfURI, dsCommented, EdgeConfigRef) {
		t.Error("commented-out dataset_id in workflow YAML should not emit an edge")
	}
	if hasEdge(facts.Edges, wfURI, runJobFake, EdgeConfigRef) {
		t.Error("dataflow.googleapis.com /jobs/ path should not match Cloud Run Job")
	}

	// Cloud Build GitLab subgroup + case-normalized dedup + 2nd-gen GitLab/Bitbucket inference.
	wantGLURI := "//gitlab.com/acme/platform/team/myrepo"
	if findResource(facts.Resources, wantGLURI) == nil {
		t.Fatalf("missing deduplicated GitLab subgroup repo %s", wantGLURI)
	}
	if !hasEdge(facts.Edges, wantGLURI, trigGLSub, EdgeCloudBuildRepo) || !hasEdge(facts.Edges, wantGLURI, trigGLCase, EdgeCloudBuildRepo) {
		t.Errorf("expected both case variants to link to single external repo %s", wantGLURI)
	}
	if gl2 := findResource(facts.Resources, "//gitlab.com/repo/gl-app"); gl2 == nil || gl2.AssetType != "external.gitlab.com/Repository" {
		t.Errorf("2nd-gen GitLab repo not inferred: %+v", gl2)
	}
	if bb2 := findResource(facts.Resources, "//bitbucket.org/repo/bb-app"); bb2 == nil || bb2.AssetType != "external.bitbucket.org/Repository" {
		t.Errorf("2nd-gen Bitbucket repo not inferred: %+v", bb2)
	}
}

func TestGKEClassicIngressVPCScopedL4AndNormalizedWIF(t *testing.T) {
	const (
		vpcA    = "//compute.googleapis.com/projects/p1/global/networks/vpc-a"
		vpcB    = "//compute.googleapis.com/projects/p1/global/networks/vpc-b"
		clA     = "//container.googleapis.com/projects/p1/locations/us-central1/clusters/cl-a"
		clB     = "//container.googleapis.com/projects/p1/locations/us-central1/clusters/cl-b"
		depA    = clA + "/k8s/namespaces/app/apps/deployments/web"
		svcA    = clA + "/k8s/namespaces/app/services/web-svc"
		ingA    = clA + "/k8s/namespaces/app/networking.k8s.io/ingresses/classic-ing"
		l4SvcA  = clA + "/k8s/namespaces/app/services/ilb-a"
		l4SvcB  = clB + "/k8s/namespaces/app/services/ilb-b"
		frIng   = "//compute.googleapis.com/projects/p1/global/forwardingRules/fr-classic-ing"
		frILBA  = "//compute.googleapis.com/projects/p1/regions/us-central1/forwardingRules/fr-ilb-a"
		gsaA    = "//iam.googleapis.com/projects/p1/serviceAccounts/web-sa@p1.iam.gserviceaccount.com"
		runSub  = "//compute.googleapis.com/projects/p1/regions/us-central1/subnetworks/sub-a"
		runSvc  = "//run.googleapis.com/projects/p1/locations/us-central1/services/direct-vpc-svc"
		vpcConn = "//vpcaccess.googleapis.com/projects/p1/locations/us-central1/connectors/sub-conn"
	)

	assetHandler := func(_ context.Context, req *assetpb.ListAssetsRequest) (*assetpb.ListAssetsResponse, error) {
		if req.ContentType != assetpb.ContentType_RESOURCE {
			return &assetpb.ListAssetsResponse{ReadTime: timestamppb.Now()}, nil
		}
		return &assetpb.ListAssetsResponse{
			ReadTime: timestamppb.Now(),
			Assets: []*assetpb.Asset{
				{Name: "//cloudresourcemanager.googleapis.com/projects/101", AssetType: assetTypeProject, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"projectId": "p1", "projectNumber": "101"})}},
				{Name: vpcA, AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}},
				{Name: vpcB, AssetType: assetTypeNetwork, Ancestors: []string{"projects/101"}},
				{Name: runSub, AssetType: assetTypeSubnetwork, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{"network": vpcA})}},
				// Cloud Run & VPC Connector with subnet only -> backfillSubnetVPC fills vpc!
				{
					Name:      runSvc,
					AssetType: assetTypeRunService,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
						"template": map[string]any{
							"vpcAccess": map[string]any{
								"networkInterfaces": []any{map[string]any{"subnetwork": runSub}},
							},
						},
					})},
				},
				{
					Name:      vpcConn,
					AssetType: "vpcaccess.googleapis.com/Connector",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
						"subnet": map[string]any{"name": "sub-a", "projectId": "101"},
					})},
				},
				{Name: clA, AssetType: assetTypeGKECluster, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{"network": vpcA})}},
				{Name: clB, AssetType: assetTypeGKECluster, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{"network": vpcB})}},
				{Name: gsaA, AssetType: assetTypeServiceAccount, Ancestors: []string{"projects/101"}, Resource: &assetpb.Resource{Data: mustStruct(t, map[string]any{"email": "web-sa@p1.iam.gserviceaccount.com"})}},
				{
					Name:      clA + "/k8s/namespaces/app/serviceaccounts/web-ksa",
					AssetType: "k8s.io/ServiceAccount",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Parent: clA, Data: mustStruct(t, map[string]any{
						"metadata": map[string]any{
							"name": "web-ksa", "namespace": "app",
							// Short project/serviceAccounts form must normalize to email in attrs["service_account"].
							"annotations": map[string]any{"iam.gke.io/gcp-service-account": "projects/101/serviceAccounts/web-sa"},
						},
					})},
				},
				{
					Name:      depA,
					AssetType: "apps.k8s.io/Deployment",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Parent: clA, Data: mustStruct(t, map[string]any{
						"metadata": map[string]any{"name": "web", "namespace": "app"},
						"spec": map[string]any{
							"template": map[string]any{
								"metadata": map[string]any{"labels": map[string]any{"app": "web"}},
								"spec":     map[string]any{"serviceAccountName": "web-ksa"},
							},
						},
					})},
				},
				// Classic non-NEG K8s Service + Ingress + ForwardingRule.
				{
					Name:      svcA,
					AssetType: "k8s.io/Service",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Parent: clA, Data: mustStruct(t, map[string]any{
						"metadata": map[string]any{"name": "web-svc", "namespace": "app"},
						"spec":     map[string]any{"selector": map[string]any{"app": "web"}},
					})},
				},
				{
					Name:      ingA,
					AssetType: "networking.k8s.io/Ingress",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Parent: clA, Data: mustStruct(t, map[string]any{
						"metadata": map[string]any{
							"name": "classic-ing", "namespace": "app",
							"annotations": map[string]any{"ingress.kubernetes.io/forwarding-rule": "fr-classic-ing"},
						},
						"spec": map[string]any{
							"rules": []any{map[string]any{
								"host": "classic.example.com",
								"http": map[string]any{"paths": []any{map[string]any{
									"path":    "/api",
									"backend": map[string]any{"service": map[string]any{"name": "web-svc"}},
								}}},
							}},
						},
					})},
				},
				{Name: frIng, AssetType: assetTypeGlobalForwardingRule, Ancestors: []string{"projects/101"}},
				// Two internal L4 Services in different VPCs with the same RFC1918 IP 10.0.0.5.
				{
					Name:      l4SvcA,
					AssetType: "k8s.io/Service",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Parent: clA, Data: mustStruct(t, map[string]any{
						"metadata": map[string]any{"name": "ilb-a", "namespace": "app"},
						"status":   map[string]any{"loadBalancer": map[string]any{"ingress": []any{map[string]any{"ip": "10.0.0.5"}}}},
					})},
				},
				{
					Name:      l4SvcB,
					AssetType: "k8s.io/Service",
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Parent: clB, Data: mustStruct(t, map[string]any{
						"metadata": map[string]any{"name": "ilb-b", "namespace": "app"},
						"status":   map[string]any{"loadBalancer": map[string]any{"ingress": []any{map[string]any{"ip": "10.0.0.5"}}}},
					})},
				},
				{
					Name:      frILBA,
					AssetType: assetTypeForwardingRule,
					Ancestors: []string{"projects/101"},
					Resource: &assetpb.Resource{Location: "us-central1", Data: mustStruct(t, map[string]any{
						"IPAddress":           "10.0.0.5",
						"loadBalancingScheme": "INTERNAL",
						"network":             vpcA,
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

	// Classic non-NEG GKE Ingress ForwardingRule emits K8S_INGRESS_BACKEND edge to backend Service.
	if !hasEdgeDetail(facts.Edges, frIng, svcA, EdgeK8sIngressBackend, "classic.example.com/api") {
		t.Errorf("expected classic non-NEG ForwardingRule -> K8s Service edge, got %+v", facts.Edges)
	}
	// GKE Workload Identity stores normalized email in attrs["service_account"].
	if dep := findResource(facts.Resources, depA); dep == nil || dep.Attributes["service_account"] != "web-sa@p1.iam.gserviceaccount.com" {
		t.Errorf("expected normalized Workload Identity service_account, got %+v", dep)
	}
	// VPC-scoped L4 LB IP matches ONLY ilb-a (vpc-a), NEVER ilb-b (vpc-b).
	if !hasEdge(facts.Edges, frILBA, l4SvcA, EdgeK8sIngressBackend) {
		t.Errorf("expected L4 ForwardingRule -> ilb-a in vpc-a")
	}
	if hasEdge(facts.Edges, frILBA, l4SvcB, EdgeK8sIngressBackend) {
		t.Errorf("L4 ForwardingRule in vpc-a must not match ilb-b in vpc-b")
	}
	// Generalized backfillSubnetVPC populated vpc on both Cloud Run Direct VPC Egress and VPC Connector.
	for _, uri := range []string{runSvc, vpcConn} {
		if r := findResource(facts.Resources, uri); r == nil || r.Attributes["vpc"] != vpcA {
			t.Errorf("expected backfilled vpc=%s on %s, got %+v", vpcA, uri, r)
		}
	}
}

func TestExportedSharedHelpers(t *testing.T) {
	if !IsPermissionOnlyEdgeKind(EdgeIAMResourceBinding) || !IsPermissionOnlyEdgeKind(EdgeWorkloadIdentity) || IsPermissionOnlyEdgeKind(EdgeConfigRef) {
		t.Error("IsPermissionOnlyEdgeKind mismatch")
	}
	if !IsFunctionalFactEdge(FactEdge{Kind: EdgeConfigRef}) ||
		IsFunctionalFactEdge(FactEdge{Kind: EdgeConfigRef, Heuristic: true}) ||
		IsFunctionalFactEdge(FactEdge{Kind: EdgeIAMResourceBinding}) ||
		IsFunctionalFactEdge(FactEdge{Kind: EdgeWorkloadIdentity}) ||
		IsFunctionalFactEdge(FactEdge{Kind: EdgeMonitoringTraffic}) {
		t.Error("IsFunctionalFactEdge mismatch")
	}
	if RegionFromLocation("zones/europe-west1-b") != "europe-west1" ||
		RegionFromLocation("us-central1") != "us-central1" ||
		RegionFromLocation("global") != "" ||
		RegionFromLocation("") != "" {
		t.Error("RegionFromLocation mismatch")
	}
	if ShortResourceName("//compute.googleapis.com/projects/p1/global/networks/vpc1/") != "vpc1" {
		t.Error("ShortResourceName mismatch")
	}
	if !IsAllDigits("123456") || IsAllDigits("") || IsAllDigits("123a") {
		t.Error("IsAllDigits mismatch")
	}
	if got := AppendUnique(AppendUnique([]string{"a"}, "a"), "b"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("AppendUnique = %v, want [a b]", got)
	}
	if got := UniqueSortedStrings([]string{"b", "a", "b"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("UniqueSortedStrings = %v, want [a b]", got)
	}
	if got := UniqueSortedStrings(nil); got == nil || len(got) != 0 {
		t.Errorf("UniqueSortedStrings(nil) = %#v, want empty non-nil slice", got)
	}
}
