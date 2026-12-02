package synth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"google.golang.org/genai"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

func mustLoadTestIcons(t *testing.T) *icons.Registry {
	t.Helper()
	reg, err := icons.Load()
	if err != nil {
		t.Fatalf("icons.Load(): %v", err)
	}
	return reg
}

func makeTestFactEdge(from, to string, kind extract.FactEdgeKind, detail string) extract.FactEdge {
	return extract.FactEdge{
		ID:      extract.EdgeID(kind, from, to, detail),
		FromURI: from,
		ToURI:   to,
		Kind:    kind,
		Detail:  detail,
	}
}

func TestPureNetworkMatchingTargetsNoPanicAndPeeredVPCConservation(t *testing.T) {
	reg := mustLoadTestIcons(t)

	t.Run("routers only without subnets or VPCs does not panic", func(t *testing.T) {
		facts := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p-net"},
			Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p-net"}}},
			Resources: []extract.FactResource{
				{URI: "//compute.googleapis.com/projects/p-net/regions/europe-west1/routers/rtr-a", AssetType: "compute.googleapis.com/Router", ProjectID: "p-net", Location: "europe-west1", DisplayName: "rtr-a"},
				{URI: "//compute.googleapis.com/projects/p-net/regions/us-central1/routers/rtr-b", AssetType: "compute.googleapis.com/Router", ProjectID: "p-net", Location: "us-central1", DisplayName: "rtr-b"},
			},
		}
		skel := buildSkeleton(facts, reg)
		if len(skel.Nodes) != 2 {
			t.Fatalf("expected 2 router nodes, got %d", len(skel.Nodes))
		}
		m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
		if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
			t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
		}
	})

	t.Run("pure-network peered VPCs conserve EdgeVPCPeering as View 0 edge", func(t *testing.T) {
		uVPCA := "//compute.googleapis.com/projects/p-net/global/networks/vpc-a"
		uVPCB := "//compute.googleapis.com/projects/p-net/global/networks/vpc-b"
		peerEdge := makeTestFactEdge(uVPCA, uVPCB, extract.EdgeVPCPeering, "peer-a-to-b")

		facts := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p-net"},
			Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p-net"}}},
			Resources: []extract.FactResource{
				{URI: uVPCA, AssetType: assetTypeComputeNetwork, ProjectID: "p-net", DisplayName: "vpc-a"},
				{URI: uVPCB, AssetType: assetTypeComputeNetwork, ProjectID: "p-net", DisplayName: "vpc-b"},
			},
			Edges: []extract.FactEdge{peerEdge},
		}
		skel := buildSkeleton(facts, reg)
		if len(skel.Edges) != 1 {
			t.Fatalf("expected 1 View 0 peering edge, got %+v", skel.Edges)
		}
		e := skel.Edges[0]
		if e.Verb != "Peers with" || e.SemanticTag != manifest.SemanticTagPeering || e.Provenance != manifest.ProvenanceVerified {
			t.Fatalf("unexpected peering edge annotation: %+v", e)
		}
		m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
		if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
			t.Fatalf("pure-network peered VPC conservation failed: err=%v rep=%+v", err, rep)
		}
	})
}

func TestExternalTransversalTypedResourceConservation(t *testing.T) {
	reg := mustLoadTestIcons(t)
	uSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/api"
	uExtSA := "//iam.googleapis.com/projects/p-ext/serviceAccounts/ext-caller@p-ext.iam.gserviceaccount.com"
	uExtSecret := "//secretmanager.googleapis.com/projects/p-ext/secrets/ext-token"

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p1"}}},
		Resources: []extract.FactResource{
			{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", Location: "europe-west1", DisplayName: "api"},
			{
				URI: uExtSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-ext",
				DisplayName: "ext-caller", IsExternal: true,
				Attributes: map[string]any{"service_account": "should-not-badge@p1.iam.gserviceaccount.com"},
			},
			{
				URI: uExtSecret, AssetType: "secretmanager.googleapis.com/Secret", ProjectID: "p-ext",
				DisplayName: "ext-token", IsExternal: true,
				Attributes: map[string]any{"kms_key_uri": "//cloudkms.googleapis.com/projects/p1/locations/global/keyRings/kr/cryptoKeys/k1"},
			},
		},
		Edges: []extract.FactEdge{
			makeTestFactEdge(uSvc, uExtSecret, extract.EdgeConfigRef, "ext_secret"),
		},
	}

	skel := buildSkeleton(facts, reg)
	if len(skel.TransversalItems) != 0 {
		t.Fatalf("external transversal-typed resources must not enter TransversalItems, got %+v", skel.TransversalItems)
	}
	for _, n := range skel.Nodes {
		if n.IsExternal {
			for _, b := range n.Badges {
				if b.Kind == "sa" || b.Kind == "kms" {
					t.Errorf("external node %q received unexpected badge %+v", n.Title, b)
				}
			}
		}
	}
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("external transversal-typed resource conservation failed: err=%v rep=%+v", err, rep)
	}
}

func TestMemcacheDatastoreSpecAndPSCForwardingRule(t *testing.T) {
	reg := mustLoadTestIcons(t)

	spec := classifyAssetSpec(extract.FactResource{
		AssetType:   "memcache.googleapis.com/Instance",
		DisplayName: "session-cache",
	}, reg)
	if spec.componentKind != manifest.KindDatastore || spec.roleTag != "data" || spec.iconKey != "memorystore" || !reg.Has(spec.iconKey) {
		t.Fatalf("unexpected memcache asset spec: %+v", spec)
	}

	// Verify tightened isPSCForwardingRule target matching.
	if !isPSCForwardingRule(extract.FactResource{
		AssetType:  "compute.googleapis.com/GlobalForwardingRule",
		Attributes: map[string]any{"target": "vpc-sc"},
	}) {
		t.Error("expected target=vpc-sc to be classified as PSC forwarding rule")
	}
	if !isPSCForwardingRule(extract.FactResource{
		AssetType:  "compute.googleapis.com/ForwardingRule",
		Attributes: map[string]any{"target": "//compute.googleapis.com/projects/p2/regions/us-central1/serviceAttachments/sa1"},
	}) {
		t.Error("expected canonical serviceAttachments target to be classified as PSC forwarding rule")
	}
	if isPSCForwardingRule(extract.FactResource{
		AssetType:   "compute.googleapis.com/GlobalForwardingRule",
		DisplayName: "public-lb",
		Attributes:  map[string]any{"target": "//compute.googleapis.com/projects/p1/global/targetHttpProxies/all-apis-proxy", "load_balancing_scheme": "EXTERNAL_MANAGED"},
	}) {
		t.Error("non-PSC proxy named all-apis-proxy must not be misclassified as PSC")
	}
}

func TestNestedFoldersChildIDLessThanParentIDAndCycleGuard(t *testing.T) {
	reg := mustLoadTestIcons(t)

	t.Run("nested child folder 100 under parent folder 200", func(t *testing.T) {
		facts := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"organizations/999"},
			Hierarchy: extract.Hierarchy{
				Organizations: []extract.OrgNode{{OrgID: "999", DisplayName: "Acme Corp"}},
				Folders: []extract.FolderNode{
					{FolderID: "100", DisplayName: "Payments", Parent: "folders/200"},
					{FolderID: "200", DisplayName: "Production", Parent: "organizations/999"},
				},
				Projects: []extract.ProjectNode{
					{ProjectID: "p-pay", Parent: "folders/100"},
				},
			},
			Resources: []extract.FactResource{
				{URI: "//storage.googleapis.com/pay-bkt", AssetType: "storage.googleapis.com/Bucket", ProjectID: "p-pay", DisplayName: "pay-bkt"},
			},
		}

		skel := buildSkeleton(facts, reg)
		parentOf := manifest.ContainerParentMap(skel.Containers)
		if got := parentOf["proj_p_pay"]; got != "folder_100" {
			t.Fatalf("proj_p_pay parent = %q, want folder_100", got)
		}
		if got := parentOf["folder_100"]; got != "folder_200" {
			t.Fatalf("folder_100 parent = %q, want folder_200", got)
		}
		if got := parentOf["folder_200"]; got != "org_999" {
			t.Fatalf("folder_200 parent = %q, want org_999", got)
		}
		m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
		if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
			t.Fatalf("nested folders manifest invalid: err=%v rep=%+v", err, rep)
		}
	})

	t.Run("invalid folder cycle does not loop or fail validation", func(t *testing.T) {
		facts := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p1"},
			Hierarchy: extract.Hierarchy{
				Folders: []extract.FolderNode{
					{FolderID: "10", DisplayName: "F10", Parent: "folders/20"},
					{FolderID: "20", DisplayName: "F20", Parent: "folders/10"},
				},
				Projects: []extract.ProjectNode{{ProjectID: "p1", Parent: "folders/10"}},
			},
			Resources: []extract.FactResource{
				{URI: "//storage.googleapis.com/b1", AssetType: "storage.googleapis.com/Bucket", ProjectID: "p1", DisplayName: "b1"},
			},
		}
		m := assembleManifest(buildSkeleton(facts, reg), annotationResponse{}, reg, "2026-12-02T00:00:00Z")
		if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
			t.Fatalf("cyclic folder guard failed validation: err=%v rep=%+v", err, rep)
		}
	})
}

func TestMultiVPCLoadBalancerPlacement(t *testing.T) {
	reg := mustLoadTestIcons(t)
	uVPCA := "//compute.googleapis.com/projects/p1/global/networks/vpc-a"
	uVPCB := "//compute.googleapis.com/projects/p1/global/networks/vpc-b"
	uLBAttr := "//compute.googleapis.com/projects/p1/regions/europe-west1/forwardingRules/ilb-vpc-b"
	uLBParent := "//compute.googleapis.com/projects/p1/global/forwardingRules/lb-parent-b"

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p1"}}},
		Resources: []extract.FactResource{
			{URI: uVPCA, AssetType: assetTypeComputeNetwork, ProjectID: "p1", DisplayName: "vpc-a"},
			{URI: uVPCB, AssetType: assetTypeComputeNetwork, ProjectID: "p1", DisplayName: "vpc-b"},
			{
				URI: uLBAttr, AssetType: "compute.googleapis.com/ForwardingRule", ProjectID: "p1", Location: "europe-west1",
				DisplayName: "ilb-vpc-b", Attributes: map[string]any{"load_balancing_scheme": "INTERNAL_MANAGED", "vpc": uVPCB},
			},
			{
				URI: uLBParent, AssetType: "compute.googleapis.com/GlobalForwardingRule", ProjectID: "p1",
				DisplayName: "lb-parent-b", ParentURI: uVPCB, Attributes: map[string]any{"load_balancing_scheme": "EXTERNAL_MANAGED"},
			},
		},
	}

	skel := buildSkeleton(facts, reg)
	parentOf := manifest.ContainerParentMap(skel.Containers)
	for _, n := range skel.Nodes {
		if n.Title != "ilb-vpc-b" && n.Title != "lb-parent-b" {
			continue
		}
		inVPCB := false
		manifest.WalkContainerAncestors(n.ContainerID, parentOf, func(id string) bool {
			if id == "vpc_p1_vpc_b" {
				inVPCB = true
				return false
			}
			return true
		})
		if !inVPCB {
			t.Errorf("LB %q placed in %q, expected ancestor vpc_p1_vpc_b", n.Title, n.ContainerID)
		}
	}
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("multi-VPC LB manifest invalid: err=%v rep=%+v", err, rep)
	}
}

func TestPublicServerlessWithoutVPCExposureZone(t *testing.T) {
	reg := mustLoadTestIcons(t)
	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p1"}}},
		Resources: []extract.FactResource{
			{
				URI: "//run.googleapis.com/projects/p1/locations/europe-west1/services/public-api", AssetType: "run.googleapis.com/Service",
				ProjectID: "p1", Location: "europe-west1", DisplayName: "public-api",
				Attributes: map[string]any{"ingress": "INGRESS_TRAFFIC_ALL"},
			},
			{
				URI: "//cloudfunctions.googleapis.com/projects/p1/locations/europe-west1/functions/public-webhook", AssetType: "cloudfunctions.googleapis.com/CloudFunction",
				ProjectID: "p1", Location: "europe-west1", DisplayName: "public-webhook",
				Attributes: map[string]any{"ingress": "ALLOW_ALL"},
			},
			{
				URI: "//run.googleapis.com/projects/p1/locations/europe-west1/services/internal-worker", AssetType: "run.googleapis.com/Service",
				ProjectID: "p1", Location: "europe-west1", DisplayName: "internal-worker",
				Attributes: map[string]any{"ingress": "INGRESS_TRAFFIC_INTERNAL_ONLY"},
			},
		},
	}

	skel := buildSkeleton(facts, reg)
	contByID := make(map[string]manifest.Container, len(skel.Containers))
	for _, ct := range skel.Containers {
		contByID[ct.ID] = ct
	}
	nodeByTitle := make(map[string]skeletonNode, len(skel.Nodes))
	for _, n := range skel.Nodes {
		nodeByTitle[n.Title] = n
	}

	for _, pubTitle := range []string{"public-api", "public-webhook"} {
		n := nodeByTitle[pubTitle]
		ct := contByID[n.ContainerID]
		if n.Exposure != "PUBLIC" || ct.Kind != manifest.ContainerExposureZone || ct.Exposure != "PUBLIC" {
			t.Errorf("%q got exposure=%q container=%+v, want PUBLIC EXPOSURE_ZONE", pubTitle, n.Exposure, ct)
		}
		if !slices.Contains(n.Badges, manifest.ComponentBadge{Kind: "exposure", Label: "PUBLIC"}) {
			t.Errorf("%q missing PUBLIC exposure badge: %+v", pubTitle, n.Badges)
		}
	}
	priv := nodeByTitle["internal-worker"]
	if priv.Exposure != "PRIVATE" || contByID[priv.ContainerID].Exposure != "PRIVATE" {
		t.Errorf("internal-worker got exposure=%q container=%+v, want PRIVATE", priv.Exposure, contByID[priv.ContainerID])
	}
}

func TestGKEClusterVPCParentAndTransversalOnlyProjectCleanup(t *testing.T) {
	reg := mustLoadTestIcons(t)
	uVPC := "//compute.googleapis.com/projects/p-app/global/networks/vpc-main"
	uGKE := "//container.googleapis.com/projects/p-app/locations/europe-west1/clusters/gke-main"
	uDep := "//container.googleapis.com/projects/p-app/locations/europe-west1/clusters/gke-main/k8s/namespaces/default/apps/deployments/web"
	uSec := "//secretmanager.googleapis.com/projects/p-sec/secrets/global-key"
	uSA := "//iam.googleapis.com/projects/p-orphan/serviceAccounts/sa@p-orphan.iam.gserviceaccount.com"

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p-app", "projects/p-sec", "projects/p-orphan"},
		Hierarchy: extract.Hierarchy{
			Folders: []extract.FolderNode{{FolderID: "500", DisplayName: "Shared"}},
			Projects: []extract.ProjectNode{
				{ProjectID: "p-app", Parent: "folders/500"},
				{ProjectID: "p-sec", Parent: "folders/500"}, // transversal-only under surviving folder
				{ProjectID: "p-orphan"},                     // transversal-only with no surviving ancestor
			},
		},
		Resources: []extract.FactResource{
			{URI: uVPC, AssetType: assetTypeComputeNetwork, ProjectID: "p-app", DisplayName: "vpc-main"},
			{URI: uGKE, AssetType: "container.googleapis.com/Cluster", ProjectID: "p-app", Location: "europe-west1", DisplayName: "gke-main", Attributes: map[string]any{"vpc": uVPC}},
			{URI: uDep, AssetType: assetK8sDeployment, ProjectID: "p-app", Location: "europe-west1", DisplayName: "web", ParentURI: uGKE},
			{URI: uSec, AssetType: "secretmanager.googleapis.com/Secret", ProjectID: "p-sec", DisplayName: "global-key"},
			{URI: uSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-orphan", DisplayName: "sa"},
		},
	}

	skel := buildSkeleton(facts, reg)
	parentOf := manifest.ContainerParentMap(skel.Containers)

	// Verify GKE cluster with vpc attr (no subnet) nests under VPC -> Region rather than directly under Project.
	var gkeCID string
	for _, ct := range skel.Containers {
		if ct.Kind == manifest.ContainerGKECluster {
			gkeCID = ct.ID
		}
	}
	inVPC := false
	manifest.WalkContainerAncestors(gkeCID, parentOf, func(id string) bool {
		if id == "vpc_p_app_vpc_main" {
			inVPC = true
			return false
		}
		return true
	})
	if !inVPC {
		t.Fatalf("GKE cluster %q did not nest under vpc_p_app_vpc_main (parent=%q)", gkeCID, parentOf[gkeCID])
	}

	// Verify transversal-only projects re-parented or cleared OwnerContainerID cleanly.
	for _, ti := range skel.TransversalItems {
		switch ti.ProjectID {
		case "p-sec":
			if ti.OwnerContainerID != "folder_500" {
				t.Errorf("p-sec transversal OwnerContainerID = %q, want folder_500", ti.OwnerContainerID)
			}
		case "p-orphan":
			if ti.OwnerContainerID != "" {
				t.Errorf("p-orphan transversal OwnerContainerID = %q, want empty", ti.OwnerContainerID)
			}
		}
	}

	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("transversal-only project manifest failed validation: err=%v rep=%+v", err, rep)
	}
}

func TestSATransversalLookupCrossProjectGuardAmbiguityAndAPIKeyBadge(t *testing.T) {
	reg := mustLoadTestIcons(t)
	uSA1 := "//iam.googleapis.com/projects/p1/serviceAccounts/app@p1.iam.gserviceaccount.com"
	uSA2 := "//iam.googleapis.com/projects/p1/serviceAccounts/worker@p1.iam.gserviceaccount.com"
	uKey := "//apikeys.googleapis.com/projects/p1/locations/global/keys/maps-key"
	uSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/svc"

	resByURI := map[string]extract.FactResource{
		uSA1: {URI: uSA1, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "Shared Display", Attributes: map[string]any{"email": "app@p1.iam.gserviceaccount.com"}},
		uSA2: {URI: uSA2, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "Shared Display", Attributes: map[string]any{"email": "worker@p1.iam.gserviceaccount.com"}},
	}
	items := []manifest.TransversalItem{
		{ID: "tr_sa1", Category: manifest.TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", BackedBy: []manifest.BackedResource{{URI: uSA1}}},
		{ID: "tr_sa2", Category: manifest.TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", BackedBy: []manifest.BackedResource{{URI: uSA2}}},
	}

	lookup := buildSATransversalLookup(items, resByURI)
	if idx, ok := lookup.match("app@other-proj.iam.gserviceaccount.com", "p1"); ok {
		t.Fatalf("external email app@other-proj falsely matched in-scope SA idx=%d", idx)
	}
	if idx, ok := lookup.match("Shared Display", "p1"); ok {
		t.Fatalf("ambiguous DisplayName falsely matched SA idx=%d", idx)
	}
	if idx, ok := lookup.match("app@p1.iam.gserviceaccount.com", "p1"); !ok || idx != 0 {
		t.Fatalf("exact email match failed: idx=%d ok=%v", idx, ok)
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources: []extract.FactResource{
			{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "svc"},
			{URI: uKey, AssetType: "apikeys.googleapis.com/Key", ProjectID: "p1", DisplayName: "maps-key"},
		},
		Edges: []extract.FactEdge{
			makeTestFactEdge(uSvc, uKey, extract.EdgeConfigRef, "api_key"),
		},
	}
	skel := buildSkeleton(facts, reg)
	if !slices.Contains(skel.Nodes[0].Badges, manifest.ComponentBadge{Kind: "secret", Label: "API Key: maps-key"}) {
		t.Fatalf("expected API Key badge on svc, got %+v", skel.Nodes[0].Badges)
	}
}

func TestSABadgeStrippingIngressAndMultiCohortSharedSA(t *testing.T) {
	reg := mustLoadTestIcons(t)
	uGW := "//apigateway.googleapis.com/projects/p1/locations/europe-west1/gateways/public-gw"
	uBucket := "//storage.googleapis.com/p1-data"
	uBQOrphan := "//bigquery.googleapis.com/projects/p1/datasets/orphan_ds"
	uSATF := "//iam.googleapis.com/projects/p1/serviceAccounts/terraform@p1.iam.gserviceaccount.com"
	uSACrossOwner := "//iam.googleapis.com/projects/p-ops/serviceAccounts/ops@p-ops.iam.gserviceaccount.com"
	uSASharedCohort := "//iam.googleapis.com/projects/p1/serviceAccounts/shared-runtime@p1.iam.gserviceaccount.com"
	uTopic := "//pubsub.googleapis.com/projects/p1/topics/shared-events"

	resources := []extract.FactResource{
		{URI: uGW, AssetType: "apigateway.googleapis.com/Gateway", ProjectID: "p1", DisplayName: "public-gw"},
		{URI: uBucket, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p1", DisplayName: "p1-data"},
		{URI: uBQOrphan, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p1", DisplayName: "orphan_ds"},
		{URI: uTopic, AssetType: "pubsub.googleapis.com/Topic", ProjectID: "p1", DisplayName: "shared-events"},
		{URI: uSATF, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "terraform"},
		{URI: uSACrossOwner, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-ops", DisplayName: "ops"},
		{URI: uSASharedCohort, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "shared-runtime"},
	}
	edges := []extract.FactEdge{
		makeTestFactEdge(uSATF, uGW, extract.EdgeIAMResourceBinding, "roles/apigateway.admin"),
		makeTestFactEdge(uSACrossOwner, uGW, extract.EdgeIAMResourceBinding, "roles/owner"),
		makeTestFactEdge(uSATF, uBucket, extract.EdgeIAMResourceBinding, "roles/storage.objectAdmin"),
		makeTestFactEdge(uSASharedCohort, uBQOrphan, extract.EdgeIAMResourceBinding, "roles/bigquery.dataEditor"),
	}
	// Two distinct cohorts (3 Cloud Run Services + 3 Cloud Run Jobs) sharing uSASharedCohort.
	for i := range 3 {
		uS := fmt.Sprintf("//run.googleapis.com/projects/p1/locations/europe-west1/services/svc-%d", i)
		uJ := fmt.Sprintf("//run.googleapis.com/projects/p1/locations/europe-west1/jobs/job-%d", i)
		resources = append(resources,
			extract.FactResource{URI: uS, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: fmt.Sprintf("svc-%d", i)},
			extract.FactResource{URI: uJ, AssetType: "run.googleapis.com/Job", ProjectID: "p1", DisplayName: fmt.Sprintf("job-%d", i)},
		)
		edges = append(edges,
			makeTestFactEdge(uS, uTopic, extract.EdgeConfigRef, "pubsub_publish"),
			makeTestFactEdge(uS, uSASharedCohort, extract.EdgeConfigRef, "service_account"),
			makeTestFactEdge(uJ, uTopic, extract.EdgeConfigRef, "pubsub_publish"),
			makeTestFactEdge(uJ, uSASharedCohort, extract.EdgeConfigRef, "service_account"),
		)
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources:     resources,
		Edges:         edges,
	}
	skel := buildSkeleton(facts, reg)

	nodeByTitle := make(map[string]skeletonNode, len(skel.Nodes))
	for _, n := range skel.Nodes {
		nodeByTitle[n.Title] = n
	}
	for _, title := range []string{"public-gw", "p1-data"} {
		for _, b := range nodeByTitle[title].Badges {
			if b.Kind == "sa" {
				t.Errorf("%q received unwanted IaC/admin SA badge %+v", title, b)
			}
		}
	}
	// Same-project terraform SA must not attach to p1-data or public-gw.
	for _, ti := range skel.TransversalItems {
		if strings.Contains(strings.ToLower(ti.DisplayName), "terraform") && len(ti.AttachedNodeIDs) > 0 {
			t.Errorf("terraform SA should not attach to ingress/datastore nodes, got %v", ti.AttachedNodeIDs)
		}
	}
	// Multi-cohort shared SA must NOT fabricate an arbitrary edge to orphan_ds.
	orphanID := nodeByTitle["orphan_ds"].ID
	for _, e := range skel.Edges {
		if e.ToNodeID == orphanID || e.FromNodeID == orphanID {
			t.Fatalf("multi-cohort shared SA fabricated biased edge %+v", e)
		}
	}
}

func TestClampVerbPreservesDeterministicVerbAndBoundsLLMText(t *testing.T) {
	if got := sanitizeVerb(""); got != "" {
		t.Fatalf("sanitizeVerb empty = %q, want empty", got)
	}
	if got := sanitizeVerb("..."); got != "" {
		t.Fatalf("sanitizeVerb ellipsis = %q, want empty", got)
	}

	ce := skeletonEdge{
		ID:          "edge_001",
		FromNodeID:  "n_a",
		ToNodeID:    "n_b",
		Verb:        "Publishes",
		FlowKind:    manifest.FlowRuntime,
		SemanticTag: manifest.SemanticTagAsync,
		Provenance:  manifest.ProvenanceVerified,
	}
	me := buildManifestEdge(ce, map[string]annotationEdgeEnrich{
		"edge_001": {EdgeID: "edge_001", Verb: "...", FlowKind: string(manifest.FlowRuntime), SemanticTag: manifest.SemanticTagAsync},
	})
	if me.Verb != "Publishes" {
		t.Fatalf("empty/stripped LLM verb overwrote deterministic verb: got %q, want Publishes", me.Verb)
	}

	longSub := strings.Repeat("word ", 40)
	clampedSub := cleanBoundedAnnotation(longSub, maxNodeSubtitleRunes)
	if clampedSub == "" || utf8.RuneCountInString(clampedSub) > maxNodeSubtitleRunes {
		t.Fatalf("cleanBoundedAnnotation failed bound: len=%d val=%q", utf8.RuneCountInString(clampedSub), clampedSub)
	}
}

func TestReconcileTopologyDriftParallelEdgesAndCuratedPreservation(t *testing.T) {
	reg := mustLoadTestIcons(t)

	t.Run("topology drift on unchanged URI set falls through to re-synthesis", func(t *testing.T) {
		uVPC := "//compute.googleapis.com/projects/p1/global/networks/vpc1"
		uSubA := "//compute.googleapis.com/projects/p1/regions/europe-west1/subnetworks/sub-a"
		uSubB := "//compute.googleapis.com/projects/p1/regions/europe-west1/subnetworks/sub-b"
		uSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/api"

		factsBefore := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p1"},
			Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p1"}}},
			Resources: []extract.FactResource{
				{URI: uVPC, AssetType: assetTypeComputeNetwork, ProjectID: "p1", DisplayName: "vpc1"},
				{URI: uSubA, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1", Location: "europe-west1", DisplayName: "sub-a", ParentURI: uVPC},
				{URI: uSubB, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1", Location: "europe-west1", DisplayName: "sub-b", ParentURI: uVPC},
				{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", Location: "europe-west1", DisplayName: "api", ParentURI: uSubA},
			},
		}
		existing := assembleManifest(buildSkeleton(factsBefore, reg), annotationResponse{FocusSummary: "Curated focus"}, reg, "2026-12-02T00:00:00Z")

		// Same URI set, but api moved from sub-a to sub-b -> fast path validation fails, must fall through!
		factsAfter := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p1"},
			Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "p1"}}},
			Resources: []extract.FactResource{
				{URI: uVPC, AssetType: assetTypeComputeNetwork, ProjectID: "p1", DisplayName: "vpc1"},
				{URI: uSubA, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1", Location: "europe-west1", DisplayName: "sub-a", ParentURI: uVPC},
				{URI: uSubB, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1", Location: "europe-west1", DisplayName: "sub-b", ParentURI: uVPC},
				{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", Location: "europe-west1", DisplayName: "api", ParentURI: uSubB},
			},
		}

		client := &stubModelClient{resp: annotationResponse{FocusSummary: "Refreshed focus"}}
		reconciled, err := Reconcile(context.Background(), factsAfter, existing, client, reg)
		if err != nil {
			t.Fatalf("topology-drift Reconcile failed instead of falling through: %v", err)
		}
		if client.calls != 1 {
			t.Fatalf("expected 1 LLM call after topology drift fallthrough, got %d", client.calls)
		}
		if reconciled.Views[0].FocusSummary != "Curated focus" {
			t.Fatalf("curated FocusSummary lost: got %q, want Curated focus", reconciled.Views[0].FocusSummary)
		}
		if rep, err := manifest.ValidateWithFactsAndConservation(reconciled, factsAfter, reg); err != nil || rep.Status != "PASS" {
			t.Fatalf("reconciled manifest invalid: err=%v rep=%+v", err, rep)
		}
	})

	t.Run("parallel direct edges preserved on fast path when one edge disappears", func(t *testing.T) {
		uAPI := "//run.googleapis.com/projects/p1/locations/europe-west1/services/api"
		uDB := "//sqladmin.googleapis.com/projects/p1/instances/db"
		e1 := makeTestFactEdge(uAPI, uDB, extract.EdgeConfigRef, "conn_a")
		e2 := makeTestFactEdge(uAPI, uDB, extract.EdgeConfigRef, "conn_b")
		e3 := makeTestFactEdge(uAPI, uDB, extract.EdgeConfigRef, "conn_c")

		facts3 := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p1"},
			Resources: []extract.FactResource{
				{URI: uAPI, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "api"},
				{URI: uDB, AssetType: "sqladmin.googleapis.com/Instance", ProjectID: "p1", DisplayName: "db"},
			},
			Edges: []extract.FactEdge{e1, e2, e3},
		}
		existing := assembleManifest(buildSkeleton(facts3, reg), annotationResponse{}, reg, "2026-12-02T00:00:00Z")
		if len(existing.Views[0].Edges[0].EvidenceEdgeIDs) != 3 {
			t.Fatalf("expected 3 parallel evidence IDs initially, got %v", existing.Views[0].Edges[0].EvidenceEdgeIDs)
		}

		// Drop e1 while keeping e2 and e3 -> fast path with nil client must keep BOTH e2 and e3!
		facts2 := *facts3
		facts2.Edges = []extract.FactEdge{e2, e3}
		reconciled, err := Reconcile(context.Background(), &facts2, existing, nil, reg)
		if err != nil {
			t.Fatalf("parallel edge fast-path Reconcile failed: %v", err)
		}
		gotIDs := reconciled.Views[0].Edges[0].EvidenceEdgeIDs
		if !slices.Contains(gotIDs, e2.ID) || !slices.Contains(gotIDs, e3.ID) || len(gotIDs) != 2 {
			t.Fatalf("expected [e2, e3] preserved, got %v", gotIDs)
		}
	})

	t.Run("detail view auto-subtitle refreshes and governance lists filter stale entries", func(t *testing.T) {
		facts := buildMultiDomainVerticalFlowFacts()
		existing := assembleManifest(buildSkeleton(facts, reg), annotationResponse{}, reg, "2026-12-02T00:00:00Z")
		// Leave view_1 with its auto-generated subtitle, customize view_2 subtitle.
		existing.Views[2].Subtitle = "Custom Detail Subtitle"
		comp0 := existing.Components[0].ID
		comp1 := existing.Components[1].ID
		existing.AcknowledgedEdges = []manifest.ComponentPair{
			{From: comp0, To: comp1},
			{From: comp0, To: "deleted_comp"},
		}
		existing.RejectedEdges = []manifest.RejectedEdge{
			{From: comp1, To: comp0, Reason: "no reverse runtime call"},
			{From: "deleted_comp", To: comp0, Reason: "stale"},
		}

		// Add a resource to trigger delta path.
		drifted := *facts
		drifted.Resources = append(slices.Clone(facts.Resources), extract.FactResource{
			URI: "//storage.googleapis.com/proj-orders-extra-delta", AssetType: "storage.googleapis.com/Bucket",
			ProjectID: "proj-orders", DisplayName: "proj-orders-extra-delta",
		})
		client := &stubModelClient{resp: annotationResponse{}}
		reconciled, err := Reconcile(context.Background(), &drifted, existing, client, reg)
		if err != nil {
			t.Fatalf("delta Reconcile failed: %v", err)
		}
		if reconciled.Views[2].Subtitle != "Custom Detail Subtitle" {
			t.Fatalf("custom detail view subtitle lost: got %q", reconciled.Views[2].Subtitle)
		}
		if len(reconciled.AcknowledgedEdges) != 1 || reconciled.AcknowledgedEdges[0] != (manifest.ComponentPair{From: comp0, To: comp1}) {
			t.Fatalf("AcknowledgedEdges not preserved/filtered cleanly: %+v", reconciled.AcknowledgedEdges)
		}
		if len(reconciled.RejectedEdges) != 1 || reconciled.RejectedEdges[0].From != comp1 || reconciled.RejectedEdges[0].To != comp0 {
			t.Fatalf("RejectedEdges not preserved/filtered cleanly: %+v", reconciled.RejectedEdges)
		}
	})
}

func TestCohortFoldingUnderscorePrefixSuffixAndEffectiveKind(t *testing.T) {
	reg := mustLoadTestIcons(t)

	// 1. commonPrefixName tests: underscore, 2-part hyphen, and delimiter boundary.
	bqMembers := []extract.FactResource{
		{DisplayName: "orders_raw"},
		{DisplayName: "orders_silver"},
		{DisplayName: "orders_gold"},
		{DisplayName: "orders_mart"},
	}
	if got := commonPrefixName(bqMembers); got != "orders" {
		t.Fatalf("commonPrefixName(BQ underscore) = %q, want orders", got)
	}
	if got := commonPrefixName([]extract.FactResource{{DisplayName: "orders-raw"}, {DisplayName: "orders-mart"}}); got != "orders" {
		t.Fatalf("commonPrefixName(2-part hyphen) = %q, want orders", got)
	}
	if got := commonPrefixName([]extract.FactResource{{DisplayName: "api-v1-a"}, {DisplayName: "api-v1-ab"}}); got != "api-v1" {
		t.Fatalf("commonPrefixName(boundary check) = %q, want api-v1", got)
	}

	// 2. Rune-safe tail disambiguation on colliding long suffixes & multibyte UTF-8.
	longMembers := []extract.FactResource{
		{URI: "//aiplatform.googleapis.com/projects/p1/locations/eu/dataAgents/agent-production-east-1", Location: "eu", DisplayName: "Sales Agent"},
		{URI: "//aiplatform.googleapis.com/projects/p1/locations/eu/dataAgents/agent-production-east-2", Location: "eu", DisplayName: "Sales Agent"},
		{URI: "//aiplatform.googleapis.com/projects/p1/locations/eu/dataAgents/日本語エージェント長い識別子壱", Location: "eu", DisplayName: "JP Agent"},
		{URI: "//aiplatform.googleapis.com/projects/p1/locations/eu/dataAgents/日本語エージェント長い識別子弐", Location: "eu", DisplayName: "JP Agent"},
	}
	names := buildCohortMemberNames(longMembers)
	for _, nm := range names {
		if !utf8.ValidString(nm) {
			t.Fatalf("buildCohortMemberNames produced invalid UTF-8: %q", nm)
		}
		if strings.Contains(nm, "#2") {
			t.Fatalf("long colliding tails fell back to #2 instead of tail disambiguation: %v", names)
		}
	}

	// 3. K8s Deployments with 1:1 folded Services cohort properly and retain folded svc badges.
	uGKE := "//container.googleapis.com/projects/p1/locations/europe-west1/clusters/main"
	uIng := "//container.googleapis.com/projects/p1/locations/europe-west1/clusters/main/k8s/namespaces/app/networking.k8s.io/ingresses/shared-ing"
	resources := []extract.FactResource{
		{URI: uGKE, AssetType: "container.googleapis.com/Cluster", ProjectID: "p1", Location: "europe-west1", DisplayName: "main"},
		{URI: uIng, AssetType: "networking.k8s.io/Ingress", ProjectID: "p1", Location: "europe-west1", DisplayName: "shared-ing", ParentURI: uGKE},
	}
	var edges []extract.FactEdge
	for i := range 3 {
		uDep := fmt.Sprintf("//container.googleapis.com/projects/p1/locations/europe-west1/clusters/main/k8s/namespaces/app/apps/deployments/worker-%d", i)
		uSvc := fmt.Sprintf("//container.googleapis.com/projects/p1/locations/europe-west1/clusters/main/k8s/namespaces/app/services/worker-%d-svc", i)
		resources = append(resources,
			extract.FactResource{URI: uDep, AssetType: assetK8sDeployment, ProjectID: "p1", Location: "europe-west1", DisplayName: fmt.Sprintf("worker-%d", i), ParentURI: uGKE},
			extract.FactResource{URI: uSvc, AssetType: "k8s.io/Service", ProjectID: "p1", Location: "europe-west1", DisplayName: fmt.Sprintf("worker-%d-svc", i), ParentURI: uGKE},
		)
		edges = append(edges,
			makeTestFactEdge(uSvc, uDep, extract.EdgeK8sServiceSelector, "app=worker"),
			makeTestFactEdge(uIng, uSvc, extract.EdgeK8sIngressBackend, "http"),
		)
	}
	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources:     resources,
		Edges:         edges,
	}
	skel := buildSkeleton(facts, reg)
	var depCohort *skeletonNode
	for i := range skel.Nodes {
		if skel.Nodes[i].ComponentKind == manifest.KindCohort && skel.Nodes[i].AssetType == assetK8sDeployment {
			depCohort = &skel.Nodes[i]
		}
	}
	if depCohort == nil || depCohort.CohortCount != 3 {
		t.Fatalf("expected 3 K8s Deployments with folded Services to cohort, got nodes=%+v", skel.Nodes)
	}
	hasSvcBadge := slices.ContainsFunc(depCohort.Badges, func(b manifest.ComponentBadge) bool { return b.Kind == "svc" })
	if !hasSvcBadge {
		t.Fatalf("expected K8s Deployment cohort to carry folded svc badges, got %+v", depCohort.Badges)
	}

	// 4. effectiveComponentKind on BigQuery Dataset COHORT.
	bqCohort := &skeletonNode{ID: "coh_bq", Title: "orders (4x Dataset)", ComponentKind: manifest.KindCohort, AssetType: "bigquery.googleapis.com/Dataset"}
	svcNode := &skeletonNode{ID: "n_svc", Title: "api", ComponentKind: manifest.KindWorkload, AssetType: "run.googleapis.com/Service"}
	if isActiveSharedSAActor(effectiveComponentKind(bqCohort)) {
		t.Fatal("BigQuery Dataset cohort must not be treated as active shared-SA actor")
	}
	verb, tag, _ := defaultEdgeAnnotation(extract.FactEdge{Kind: extract.EdgeConfigRef, Detail: "query"}, svcNode, bqCohort, false)
	if verb != "Reads/Writes" || tag != manifest.SemanticTagData {
		t.Fatalf("edge to BigQuery cohort got (%q, %q), want (Reads/Writes, data)", verb, tag)
	}
	rep := pickRepresentativeNode([]skeletonNode{*bqCohort, *svcNode}, "")
	if rep == nil || rep.ID != svcNode.ID {
		t.Fatalf("pickRepresentativeNode preferred datastore cohort over workload: %+v", rep)
	}
}

func TestDetailViewLabelsOffPageRefsAccentModeSubRanksAndEmptySynth(t *testing.T) {
	reg := mustLoadTestIcons(t)

	t.Run("no orphaned (2) label when view_1 uses LLM title", func(t *testing.T) {
		nodeByID := map[string]skeletonNode{
			"n1": {ID: "n1", Title: "svc-a", ComponentKind: manifest.KindWorkload, RoleTag: "compute"},
			"n2": {ID: "n2", Title: "svc-b", ComponentKind: manifest.KindWorkload, RoleTag: "compute"},
			"n3": {ID: "n3", Title: "svc-c", ComponentKind: manifest.KindWorkload, RoleTag: "compute"},
			"n4": {ID: "n4", Title: "svc-d", ComponentKind: manifest.KindWorkload, RoleTag: "compute"},
		}
		views := [][]string{{"n1", "n2"}, {"n3", "n4"}}
		usedFallback := []bool{false, true}
		llmBySlot := map[string]annotationDetailView{
			"view_1": {ViewSlot: "view_1", Title: "Payments API", NodeIDs: []string{"n1", "n2"}},
			"view_2": {ViewSlot: "view_2", Title: "Mismatched Slot Title"},
		}
		counts := countFallbackBaseTitles(views, usedFallback, llmBySlot, nodeByID)
		seen := make(map[string]int)

		t1, _, _ := resolveDetailViewLabels(llmBySlot["view_1"], usedFallback[0], views[0], nil, nodeByID, counts, seen)
		t2, _, _ := resolveDetailViewLabels(llmBySlot["view_2"], usedFallback[1], views[1], nil, nodeByID, counts, seen)
		if t1 != "Payments API" {
			t.Fatalf("view_1 title = %q, want Payments API", t1)
		}
		if strings.Contains(t2, "(2)") || t2 == "Mismatched Slot Title" {
			t.Fatalf("view_2 got orphaned (2) or mismatched LLM title: %q", t2)
		}
	})

	t.Run("OffPageRefs deduplicates by node ID so same-title distinct peers are both counted", func(t *testing.T) {
		views := []manifest.View{
			{ID: "view_1", Title: "API View", Placements: []manifest.Placement{{ComponentID: "n_api"}}},
			{ID: "view_2", Title: "Data View", Placements: []manifest.Placement{{ComponentID: "n_fs_a"}, {ComponentID: "n_fs_b"}}},
		}
		allEdges := []manifest.Edge{
			{From: "n_api", To: "n_fs_a"},
			{From: "n_api", To: "n_fs_b"},
		}
		nodeByID := map[string]skeletonNode{
			"n_api":  {ID: "n_api", Title: "api"},
			"n_fs_a": {ID: "n_fs_a", Title: "Firestore (default)"},
			"n_fs_b": {ID: "n_fs_b", Title: "Firestore (default)"},
		}
		populateOffPageRefs(views, allEdges, nodeByID)
		refs := views[0].Placements[0].OffPageRefs
		if len(refs) != 1 || !strings.Contains(refs[0].Label, "+1 in Data View") {
			t.Fatalf("expected both distinct Firestore peers counted (+1 in Data View), got %+v", refs)
		}
	})

	t.Run("buildManifestEdges does not treat FlowAdmin as runtime for AccentCICD", func(t *testing.T) {
		_, accent := buildManifestEdges([]skeletonEdge{
			{ID: "e1", FromNodeID: "a", ToNodeID: "b", Verb: "Deploys to", FlowKind: manifest.FlowCICD, SemanticTag: manifest.SemanticTagCICD, Provenance: manifest.ProvenanceVerified},
			{ID: "e2", FromNodeID: "a", ToNodeID: "c", Verb: "Calls", FlowKind: manifest.FlowAdmin, SemanticTag: manifest.SemanticTagTraffic, Provenance: manifest.ProvenanceVerified},
		}, nil)
		if accent != manifest.AccentCICD {
			t.Fatalf("CICD + ADMIN edges got AccentMode=%s, want CICD", accent)
		}
	})

	t.Run("refineSubRanks uses per-layer SubRanks and filterActiveTopoEdges protects ExternalCaller", func(t *testing.T) {
		nodes := []skeletonNode{
			{ID: "ext_caller", ComponentKind: manifest.KindExternalCaller, TopoRank: 0},
			{ID: "l1_a", ComponentKind: manifest.KindIngress, TopoRank: 1, Title: "a"},
			{ID: "l1_b", ComponentKind: manifest.KindIngress, TopoRank: 1, Title: "b"},
			{ID: "l1_c", ComponentKind: manifest.KindIngress, TopoRank: 1, Title: "c"},
			{ID: "l2_bot", ComponentKind: manifest.KindWorkload, TopoRank: 2, Title: "a_bot"},
			{ID: "l2_top", ComponentKind: manifest.KindWorkload, TopoRank: 2, Title: "z_top"},
			{ID: "l5_top", ComponentKind: manifest.KindDatastore, TopoRank: 5, Title: "db_top"},
		}
		edges := []skeletonEdge{
			{ID: "e_rev", FromNodeID: "l2_top", ToNodeID: "ext_caller"}, // reverse edge into ExternalCaller must be ignored
			{ID: "e_bot", FromNodeID: "l1_c", ToNodeID: "l2_bot"},       // l1_c is bottom of layer 1 (SubRank=2)
			{ID: "e_top", FromNodeID: "l2_top", ToNodeID: "l5_top"},     // l5_top is top of layer 5 (SubRank=0)
		}
		computeTopoRanks(nodes, edges)
		for _, n := range nodes {
			if n.ID == "ext_caller" && n.TopoRank != 0 {
				t.Fatalf("ExternalCaller pushed to TopoRank %d by incoming edge", n.TopoRank)
			}
		}
		refineSubRanks(nodes, edges)
		subOf := make(map[string]int, len(nodes))
		for _, n := range nodes {
			subOf[n.ID] = n.SubRank
		}
		if subOf["l2_top"] >= subOf["l2_bot"] {
			t.Fatalf("per-layer barycenter failed: expected l2_top (%d) < l2_bot (%d)", subOf["l2_top"], subOf["l2_bot"])
		}
		if subOf["l5_top"] != 0 {
			t.Fatalf("expected per-layer SubRank 0 for sole layer-5 node, got %d", subOf["l5_top"])
		}
	})

	t.Run("Synthesize fails fast on 0 primary nodes before calling LLM", func(t *testing.T) {
		facts := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p1"},
			Resources: []extract.FactResource{
				{URI: "//secretmanager.googleapis.com/projects/p1/secrets/s1", AssetType: "secretmanager.googleapis.com/Secret", ProjectID: "p1", DisplayName: "s1"},
			},
		}
		client := &stubModelClient{}
		_, err := Synthesize(context.Background(), facts, client, reg)
		var valErr *manifest.ValidationError
		if !errors.As(err, &valErr) {
			t.Fatalf("expected *manifest.ValidationError on empty skeleton, got %v", err)
		}
		if client.calls != 0 {
			t.Fatalf("expected 0 LLM calls on empty skeleton, got %d", client.calls)
		}
	})
}

func TestVertexClientFinishReasonPromptFeedbackAnd500_502Retry(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name:    "MAX_TOKENS truncation",
			body:    `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"{\"partial\":"}]}}]}`,
			wantErr: "MAX_TOKENS",
		},
		{
			name:    "SAFETY finish reason",
			body:    `{"candidates":[{"finishReason":"SAFETY","finishMessage":"blocked by safety"}]}`,
			wantErr: "SAFETY",
		},
		{
			name:    "RECITATION finish reason",
			body:    `{"candidates":[{"finishReason":"RECITATION"}]}`,
			wantErr: "RECITATION",
		},
		{
			name:    "PromptFeedback block reason",
			body:    `{"promptFeedback":{"blockReason":"SAFETY","blockReasonMessage":"policy violation"}}`,
			wantErr: "prompt blocked (SAFETY: policy violation)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			vc, err := NewVertexClient(context.Background(), VertexClientOptions{
				Project:        "p1",
				RetryBaseDelay: 5 * time.Millisecond,
				HTTPClient:     srv.Client(),
				BaseURL:        srv.URL,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = vc.GenerateJSONWithUsage(context.Background(), "sys", "usr", &genai.Schema{Type: genai.TypeObject})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got err=%v, want substring %q", err, tc.wantErr)
			}
		})
	}

	t.Run("retries HTTP 500 and 502 then succeeds", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			switch attempts.Add(1) {
			case 1:
				http.Error(w, "internal error", http.StatusInternalServerError)
			case 2:
				http.Error(w, "bad gateway", http.StatusBadGateway)
			default:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"ok\":true}"}]}}]}`))
			}
		}))
		defer srv.Close()

		vc, err := NewVertexClient(context.Background(), VertexClientOptions{
			Project:        "p1",
			RetryBaseDelay: 5 * time.Millisecond,
			HTTPClient:     srv.Client(),
			BaseURL:        srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := vc.GenerateJSON(context.Background(), "sys", "usr", &genai.Schema{Type: genai.TypeObject})
		if err != nil {
			t.Fatalf("expected 500/502 retry success, got %v", err)
		}
		if string(raw) != `{"ok":true}` || attempts.Load() != 3 {
			t.Fatalf("got raw=%s attempts=%d", raw, attempts.Load())
		}
	})
}
