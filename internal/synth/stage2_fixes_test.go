package synth

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

func TestVerticalConnectedFlowDetailViewPartitioning(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}
	facts := buildMultiDomainVerticalFlowFacts()
	skel := buildSkeleton(facts, reg)

	m1 := assembleManifest(skel, annotationResponse{}, reg, "2026-11-30T00:00:00Z")
	m2 := assembleManifest(skel, annotationResponse{}, reg, "2026-11-30T00:00:00Z")

	rep, err := manifest.ValidateWithFactsAndConservation(m1, facts, reg)
	if err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}
	b1, _ := manifest.Marshal(m1)
	b2, _ := manifest.Marshal(m2)
	if string(b1) != string(b2) {
		t.Fatal("vertical flow detail view partitioning is non-deterministic across runs")
	}

	totalDetailEdges := countAndVerifyDetailViewEdges(t, m1)
	if totalDetailEdges != 20 {
		t.Fatalf("expected all 20 vertical cross-rank edges preserved in detail views, got %d", totalDetailEdges)
	}

	mRepaired := assembleManifest(skel, buildHorizontalRankLLMPartition(skel.Nodes), reg, "2026-11-30T00:00:00Z")
	if countAndVerifyDetailViewEdges(t, mRepaired) == 0 {
		t.Fatal("expected repaired manifest detail views to preserve edges")
	}
}

func TestAllMultiViewFixturesHaveNonZeroDetailEdges(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}
	examples, err := filepath.Glob(filepath.Join("..", "..", "testdata", "examples", "*.facts.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append(loadAllCatalogAndAcmePaths(t), examples...) {
		facts, err := extract.LoadFacts(p)
		if err != nil {
			t.Fatal(err)
		}
		m := assembleManifest(buildSkeleton(facts, reg), annotationResponse{}, reg, "2026-11-30T00:00:00Z")
		for _, v := range m.Views {
			if v.ID != manifest.SystemIndexViewID && len(v.Edges) == 0 {
				t.Errorf("%s/%s: detail view has 0 edges", filepath.Base(p), v.ID)
			}
		}
	}
}

func buildMultiDomainVerticalFlowFacts() *extract.FactsFile {
	var resources []extract.FactResource
	var edges []extract.FactEdge

	domains := []struct {
		name        string
		midType     string
		midDisplay  string
		pipeType    string
		pipeDisplay string
	}{
		{"orders", "run.googleapis.com/Service", "orders-api", "dataflow.googleapis.com/Job", "orders-etl"},
		{"agents", "geminidataanalytics.googleapis.com/DataAgent", "sales-agent", "workflows.googleapis.com/Workflow", "agent-orch"},
		{"cicd", "cloudbuild.googleapis.com/BuildTrigger", "deploy-main", "clouddeploy.googleapis.com/DeliveryPipeline", "prod-pipe"},
		{"payments", "run.googleapis.com/WorkerPool", "pay-workers", "datastream.googleapis.com/Stream", "pay-cdc"},
	}

	for i, d := range domains {
		p := fmt.Sprintf("proj-%s", d.name)
		uCaller := fmt.Sprintf("//external.internet/clients/%s", d.name)
		uIng := fmt.Sprintf("//compute.googleapis.com/projects/%s/global/forwardingRules/fr-%s", p, d.name)
		uMid := fmt.Sprintf("//svc.googleapis.com/projects/%s/items/%s", p, d.midDisplay)
		uMsg := fmt.Sprintf("//pubsub.googleapis.com/projects/%s/topics/topic-%s", p, d.name)
		uPipe := fmt.Sprintf("//pipe.googleapis.com/projects/%s/items/%s", p, d.pipeDisplay)
		uStore := fmt.Sprintf("//bigquery.googleapis.com/projects/%s/datasets/ds_%s", p, d.name)
		uIso := fmt.Sprintf("//storage.googleapis.com/%s-archive-%d", p, i)

		resources = append(resources,
			extract.FactResource{URI: uCaller, AssetType: "external.internet/ClientGroup", ProjectID: "external", DisplayName: d.name + "-clients", IsExternal: true},
			extract.FactResource{URI: uIng, AssetType: "compute.googleapis.com/GlobalForwardingRule", ProjectID: p, DisplayName: "fr-" + d.name, Attributes: map[string]any{"load_balancing_scheme": "EXTERNAL"}},
			extract.FactResource{URI: uMid, AssetType: d.midType, ProjectID: p, DisplayName: d.midDisplay},
			extract.FactResource{URI: uMsg, AssetType: "pubsub.googleapis.com/Topic", ProjectID: p, DisplayName: "topic-" + d.name},
			extract.FactResource{URI: uPipe, AssetType: d.pipeType, ProjectID: p, DisplayName: d.pipeDisplay},
			extract.FactResource{URI: uStore, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: p, DisplayName: "ds_" + d.name},
			extract.FactResource{URI: uIso, AssetType: "storage.googleapis.com/Bucket", ProjectID: p, DisplayName: fmt.Sprintf("%s-archive-%d", d.name, i)},
		)

		chain := []string{uCaller, uIng, uMid, uMsg, uPipe, uStore}
		for step := 0; step+1 < len(chain); step++ {
			fe := extract.FactEdge{FromURI: chain[step], ToURI: chain[step+1], Kind: extract.EdgeConfigRef, Detail: "flow"}
			fe.ID = extract.EdgeID(fe.Kind, fe.FromURI, fe.ToURI, fe.Detail)
			edges = append(edges, fe)
		}
	}
	for extra := range 2 {
		resources = append(resources, extract.FactResource{
			URI:         fmt.Sprintf("//storage.googleapis.com/extra-iso-%d", extra),
			AssetType:   "storage.googleapis.com/Bucket",
			ProjectID:   "proj-orders",
			DisplayName: fmt.Sprintf("extra-iso-%d", extra),
		})
	}
	return &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/proj-orders", "projects/proj-agents", "projects/proj-cicd", "projects/proj-payments"},
		Resources:     resources,
		Edges:         edges,
	}
}

func countAndVerifyDetailViewEdges(t *testing.T, m *manifest.Manifest) int {
	t.Helper()
	total := 0
	for _, v := range m.Views {
		if v.ID == manifest.SystemIndexViewID {
			continue
		}
		if len(v.Edges) == 0 {
			t.Fatalf("detail view %s (%q) has 0 edges", v.ID, v.Title)
		}
		if strings.HasPrefix(v.Title, "Subsystem View ") {
			t.Fatalf("detail view %s kept generic placeholder title %q", v.ID, v.Title)
		}
		total += len(v.Edges)
	}
	return total
}

func buildHorizontalRankLLMPartition(nodes []skeletonNode) annotationResponse {
	var rankLE1, rankMid, rankStore []string
	for _, n := range nodes {
		switch {
		case n.TopoRank <= 1:
			rankLE1 = append(rankLE1, n.ID)
		case n.TopoRank == 3:
			rankMid = append(rankMid, n.ID)
		case n.TopoRank >= 5:
			rankStore = append(rankStore, n.ID)
		}
	}
	return annotationResponse{
		DetailViews: []annotationDetailView{
			{ViewSlot: "view_1", Title: "Horizontal Ingress", NodeIDs: rankLE1},
			{ViewSlot: "view_2", Title: "Horizontal Topics", NodeIDs: rankMid},
			{ViewSlot: "view_3", Title: "Horizontal Datastores", NodeIDs: rankStore},
		},
	}
}

func TestConnectSharedSAOrphansActiveActorPairing(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	uExtProj := "//cloudresourcemanager.googleapis.com/projects/gcp-sa-datastudio"
	uBQGold := "//bigquery.googleapis.com/projects/p1/datasets/d_gold"
	uBQSilver := "//bigquery.googleapis.com/projects/p1/datasets/d_silver"
	uBQAssert := "//bigquery.googleapis.com/projects/p1/datasets/d_assertions"
	uSecret := "//secretmanager.googleapis.com/projects/p1/secrets/shared-sec"
	uOrphanSecSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/sec-only-svc"
	uPeerSecSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/sec-peer-svc"

	uSALooker := "//iam.googleapis.com/projects/p1/serviceAccounts/sa-looker@p1.iam.gserviceaccount.com"
	uSADataform := "//iam.googleapis.com/projects/p1/serviceAccounts/sa-dataform@p1.iam.gserviceaccount.com"
	uSAApp := "//iam.googleapis.com/projects/p1/serviceAccounts/sa-app@p1.iam.gserviceaccount.com"
	uSAWorker := "//iam.googleapis.com/projects/p1/serviceAccounts/sa-worker@p1.iam.gserviceaccount.com"

	uSvcA := "//run.googleapis.com/projects/p1/locations/europe-west1/services/svc-a"
	uSvcB := "//run.googleapis.com/projects/p1/locations/europe-west1/services/svc-b"
	uSvcCrossProj := "//run.googleapis.com/projects/p2/locations/europe-west1/services/svc-aaa-cross"
	uTopicConnected := "//pubsub.googleapis.com/projects/p1/topics/events"
	uBQOrphan := "//bigquery.googleapis.com/projects/p1/datasets/d_ops_orphan"

	uOrphanJob := "//run.googleapis.com/projects/p1/locations/europe-west1/jobs/job-orphan"
	uGCSConnected := "//storage.googleapis.com/p1-raw-connected"

	mkEdge := func(from, to string, kind extract.FactEdgeKind, detail string) extract.FactEdge {
		e := extract.FactEdge{FromURI: from, ToURI: to, Kind: kind, Detail: detail}
		e.ID = extract.EdgeID(kind, from, to, detail)
		return e
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1", "projects/p2"},
		Resources: []extract.FactResource{
			{URI: uExtProj, AssetType: "cloudresourcemanager.googleapis.com/Project", ProjectID: "gcp-sa-datastudio", DisplayName: "gcp-sa-datastudio", IsExternal: true},
			{URI: uBQGold, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p1", DisplayName: "d_gold"},
			{URI: uBQSilver, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p1", DisplayName: "d_silver"},
			{URI: uBQAssert, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p1", DisplayName: "d_assertions"},
			{URI: uSecret, AssetType: "secretmanager.googleapis.com/Secret", ProjectID: "p1", DisplayName: "shared-sec"},
			{URI: uOrphanSecSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "sec-only-svc"},
			{URI: uPeerSecSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "sec-peer-svc"},
			{URI: uSALooker, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "sa-looker@p1.iam.gserviceaccount.com"},
			{URI: uSADataform, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "sa-dataform@p1.iam.gserviceaccount.com"},
			{URI: uSAApp, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "sa-app@p1.iam.gserviceaccount.com"},
			{URI: uSAWorker, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "sa-worker@p1.iam.gserviceaccount.com"},
			{URI: uSvcA, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "svc-a"},
			{URI: uSvcB, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "svc-b"},
			{URI: uSvcCrossProj, AssetType: "run.googleapis.com/Service", ProjectID: "p2", DisplayName: "svc-aaa-cross"},
			{URI: uTopicConnected, AssetType: "pubsub.googleapis.com/Topic", ProjectID: "p1", DisplayName: "events"},
			{URI: uBQOrphan, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p1", DisplayName: "d_ops_orphan"},
			{URI: uOrphanJob, AssetType: "run.googleapis.com/Job", ProjectID: "p1", DisplayName: "job-orphan"},
			{URI: uGCSConnected, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p1", DisplayName: "p1-raw-connected"},
		},
		Edges: []extract.FactEdge{
			// Passive EXTERNAL_TARGET + DATASTORE on sa-looker -> must NOT connect
			mkEdge(uSALooker, uExtProj, extract.EdgeIAMResourceBinding, "roles/bigquery.user"),
			mkEdge(uSALooker, uBQGold, extract.EdgeIAMResourceBinding, "roles/bigquery.dataViewer"),
			// Passive DATASTORE + DATASTORE on sa-dataform -> must NOT connect
			mkEdge(uSADataform, uBQSilver, extract.EdgeIAMResourceBinding, "roles/bigquery.dataEditor"),
			mkEdge(uSADataform, uBQAssert, extract.EdgeIAMResourceBinding, "roles/bigquery.dataEditor"),
			// Non-SA Secret shared by two services -> must NOT connect
			mkEdge(uOrphanSecSvc, uSecret, extract.EdgeConfigRef, "secret_ref"),
			mkEdge(uPeerSecSvc, uSecret, extract.EdgeConfigRef, "secret_ref"),
			mkEdge(uPeerSecSvc, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			// Active services + orphan BQ dataset on sa-app -> connect to at most 1 same-project connected service (svc-a -> d_ops_orphan)
			mkEdge(uSvcA, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSvcB, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSvcCrossProj, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSvcA, uSAApp, extract.EdgeConfigRef, "service_account"),
			mkEdge(uSvcB, uSAApp, extract.EdgeConfigRef, "service_account"),
			mkEdge(uSvcCrossProj, uSAApp, extract.EdgeConfigRef, "service_account"),
			mkEdge(uSAApp, uBQOrphan, extract.EdgeIAMResourceBinding, "roles/bigquery.dataEditor"),
			// Orphan active job + connected GCS bucket on sa-worker -> orient active -> passive (job-orphan -> p1-raw-connected)
			mkEdge(uSvcA, uGCSConnected, extract.EdgeConfigRef, "gcs_write"),
			mkEdge(uOrphanJob, uSAWorker, extract.EdgeConfigRef, "service_account"),
			mkEdge(uSAWorker, uGCSConnected, extract.EdgeIAMResourceBinding, "roles/storage.objectViewer"),
		},
	}

	skel := buildSkeleton(facts, reg)
	nodeByID := make(map[string]skeletonNode, len(skel.Nodes))
	idByTitle := make(map[string]string, len(skel.Nodes))
	for _, n := range skel.Nodes {
		nodeByID[n.ID] = n
		idByTitle[n.Title] = n.ID
	}

	var inferred []skeletonEdge
	for _, e := range skel.Edges {
		if e.Provenance == manifest.ProvenanceInferred {
			inferred = append(inferred, e)
			fn, tn := nodeByID[e.FromNodeID], nodeByID[e.ToNodeID]
			if !isActiveSharedSAActor(fn.ComponentKind) && !isActiveSharedSAActor(tn.ComponentKind) {
				t.Fatalf("fabricated passive-to-passive inferred edge: %s (%s) -> %s (%s)", fn.Title, fn.ComponentKind, tn.Title, tn.ComponentKind)
			}
			if fn.Title == "sec-only-svc" || tn.Title == "sec-only-svc" {
				t.Fatalf("non-IAM_SA Secret transversal fabricated inferred edge: %+v", e)
			}
		}
	}

	// Verify d_ops_orphan received exactly 1 incoming edge from svc-a (same project p1, deterministic tie-break over svc-b).
	opsEdges := 0
	for _, e := range inferred {
		if e.ToNodeID == idByTitle["d_ops_orphan"] {
			opsEdges++
			if e.FromNodeID != idByTitle["svc-a"] {
				t.Fatalf("expected svc-a -> d_ops_orphan, got %s -> d_ops_orphan", nodeByID[e.FromNodeID].Title)
			}
		}
	}
	if opsEdges != 1 {
		t.Fatalf("expected exactly 1 inferred edge into d_ops_orphan, got %d", opsEdges)
	}

	// Verify orphan active workload job-orphan is oriented active -> passive (job-orphan -> p1-raw-connected).
	foundJobToBucket := false
	for _, e := range inferred {
		if e.FromNodeID == idByTitle["job-orphan"] && e.ToNodeID == idByTitle["p1-raw-connected"] {
			foundJobToBucket = true
		}
		if e.FromNodeID == idByTitle["p1-raw-connected"] && e.ToNodeID == idByTitle["job-orphan"] {
			t.Fatal("shared SA edge oriented backwards (DATASTORE -> WORKLOAD)")
		}
	}
	if !foundJobToBucket {
		t.Fatal("expected active -> passive edge job-orphan -> p1-raw-connected")
	}
}

func TestOutOfScopeSharedVPCStubContainersAndTargetVpnGateway(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	oosVPC := "//compute.googleapis.com/projects/roiback-shared-vpn/global/networks/vpc-shared-vpn"
	oosSubnet := "//compute.googleapis.com/projects/roiback-shared-vpn/regions/europe-west1/subnetworks/sub-vpn-ew1"
	uVM := "//compute.googleapis.com/projects/roiback-dwh-raw-data-dev/zones/europe-west1-b/instances/vm-vpn-test"
	uClassicVPN := "//compute.googleapis.com/projects/roiback-dwh-raw-data-dev/regions/europe-west1/targetVpnGateways/classic-vpn-gw"

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/roiback-dwh-raw-data-dev"},
		Hierarchy: extract.Hierarchy{
			Projects: []extract.ProjectNode{{
				ProjectID:            "roiback-dwh-raw-data-dev",
				SharedVPCHostProject: "roiback-shared-vpn",
			}},
		},
		Resources: []extract.FactResource{
			{
				URI:         uVM,
				AssetType:   "compute.googleapis.com/Instance",
				ProjectID:   "roiback-dwh-raw-data-dev",
				Location:    "europe-west1-b",
				DisplayName: "vm-vpn-test",
				Attributes: map[string]any{
					"subnet": oosSubnet,
					"vpc":    oosVPC,
				},
			},
			{
				URI:         uClassicVPN,
				AssetType:   "compute.googleapis.com/TargetVpnGateway",
				ProjectID:   "roiback-dwh-raw-data-dev",
				Location:    "europe-west1",
				DisplayName: "classic-vpn-gw",
				Attributes: map[string]any{
					"vpc": oosVPC,
				},
			},
		},
	}

	skel := buildSkeleton(facts, reg)
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-11-30T00:00:00Z")
	rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg)
	if err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}

	contByID := make(map[string]manifest.Container, len(m.Containers))
	for _, ct := range m.Containers {
		contByID[ct.ID] = ct
	}

	ancestorKinds := func(startCID string) []manifest.ContainerKind {
		var kinds []manifest.ContainerKind
		for cur := startCID; cur != ""; cur = contByID[cur].ParentContainerID {
			ct := contByID[cur]
			kinds = append(kinds, ct.Kind)
			if ct.Title == "Managed Services & Messaging" {
				t.Fatalf("Shared VPC workload fell through to Managed Services & Messaging")
			}
		}
		return kinds
	}

	nodeByTitle := make(map[string]skeletonNode, len(skel.Nodes))
	for _, n := range skel.Nodes {
		nodeByTitle[n.Title] = n
	}

	vmKinds := ancestorKinds(nodeByTitle["vm-vpn-test"].ContainerID)
	wantChain := []manifest.ContainerKind{
		manifest.ContainerExposureZone,
		manifest.ContainerSubnet,
		manifest.ContainerRegion,
		manifest.ContainerVPC,
		manifest.ContainerProject,
	}
	if !slices.Equal(vmKinds, wantChain) {
		t.Fatalf("vm-vpn-test container chain = %v, want %v", vmKinds, wantChain)
	}

	// Verify stub VPC and Subnet have BackedBy == nil and Shared VPC badge.
	foundStubVPC := false
	for _, ct := range m.Containers {
		if ct.Kind == manifest.ContainerVPC {
			foundStubVPC = true
			if len(ct.BackedBy) != 0 {
				t.Fatalf("stub VPC must have empty BackedBy, got %+v", ct.BackedBy)
			}
			if !slices.Contains(ct.Badges, "Shared VPC (roiback-shared-vpn)") {
				t.Fatalf("stub VPC missing Shared VPC badge: %+v", ct.Badges)
			}
		}
	}
	if !foundStubVPC {
		t.Fatal("expected stub ContainerVPC to be created")
	}

	vpnNode := nodeByTitle["classic-vpn-gw"]
	if vpnNode.ComponentKind != manifest.KindIngress || vpnNode.IconKey != "cloud_vpn" {
		t.Fatalf("unexpected TargetVpnGateway node spec: %+v", vpnNode)
	}
	if contByID[vpnNode.ContainerID].Kind != manifest.ContainerHybridZone {
		t.Fatalf("expected TargetVpnGateway in HYBRID_ZONE, got %s", contByID[vpnNode.ContainerID].Kind)
	}
}

func TestPureNetworkProjectSynthesis(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	uVPC := "//compute.googleapis.com/projects/roiback-shared-vpn/global/networks/vpc-shared"
	uSub1 := "//compute.googleapis.com/projects/roiback-shared-vpn/regions/europe-west1/subnetworks/sub-ew1-a"
	uSub2 := "//compute.googleapis.com/projects/roiback-shared-vpn/regions/europe-west1/subnetworks/sub-ew1-b"
	uRtr := "//compute.googleapis.com/projects/roiback-shared-vpn/regions/europe-west1/routers/nat-router-ew1"
	uFW := "//compute.googleapis.com/projects/roiback-shared-vpn/global/firewalls/allow-internal"

	fwEdge := extract.FactEdge{FromURI: uFW, ToURI: uVPC, Kind: extract.EdgeConfigRef, Detail: "firewall"}
	fwEdge.ID = extract.EdgeID(fwEdge.Kind, fwEdge.FromURI, fwEdge.ToURI, fwEdge.Detail)

	cases := []struct {
		name      string
		resources []extract.FactResource
		edges     []extract.FactEdge
		wantNodes int
		wantEdges int
	}{
		{
			name: "VPC + Subnetworks + Router + Firewall",
			resources: []extract.FactResource{
				{URI: uVPC, AssetType: "compute.googleapis.com/Network", ProjectID: "roiback-shared-vpn", DisplayName: "vpc-shared"},
				{URI: uSub1, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "roiback-shared-vpn", Location: "europe-west1", DisplayName: "sub-ew1-a", ParentURI: uVPC, Attributes: map[string]any{"cidr": "10.10.1.0/24", "vpc": uVPC}},
				{URI: uSub2, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "roiback-shared-vpn", Location: "europe-west1", DisplayName: "sub-ew1-b", ParentURI: uVPC, Attributes: map[string]any{"cidr": "10.10.2.0/24", "vpc": uVPC}},
				{URI: uRtr, AssetType: "compute.googleapis.com/Router", ProjectID: "roiback-shared-vpn", Location: "europe-west1", DisplayName: "nat-router-ew1", ParentURI: uVPC, Attributes: map[string]any{"nat_count": 1, "vpc": uVPC}},
				{URI: uFW, AssetType: "compute.googleapis.com/Firewall", ProjectID: "roiback-shared-vpn", DisplayName: "allow-internal", ParentURI: uVPC},
			},
			edges:     []extract.FactEdge{fwEdge},
			wantNodes: 3,
			wantEdges: 2,
		},
		{
			name: "VPC + Subnetworks without Router",
			resources: []extract.FactResource{
				{URI: uVPC, AssetType: "compute.googleapis.com/Network", ProjectID: "roiback-shared-vpn", DisplayName: "vpc-shared"},
				{URI: uSub1, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "roiback-shared-vpn", Location: "europe-west1", DisplayName: "sub-ew1-a", ParentURI: uVPC, Attributes: map[string]any{"vpc": uVPC}},
				{URI: uSub2, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "roiback-shared-vpn", Location: "europe-west1", DisplayName: "sub-ew1-b", ParentURI: uVPC, Attributes: map[string]any{"vpc": uVPC}},
			},
			wantNodes: 3,
			wantEdges: 2,
		},
		{
			name: "Single VPC only",
			resources: []extract.FactResource{
				{URI: uVPC, AssetType: "compute.googleapis.com/Network", ProjectID: "roiback-shared-vpn", DisplayName: "vpc-shared"},
			},
			wantNodes: 1,
			wantEdges: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := &extract.FactsFile{
				SchemaVersion: extract.FactsSchemaVersion,
				Scopes:        []string{"projects/roiback-shared-vpn"},
				Hierarchy:     extract.Hierarchy{Projects: []extract.ProjectNode{{ProjectID: "roiback-shared-vpn"}}},
				Resources:     tc.resources,
				Edges:         tc.edges,
			}
			skel := buildSkeleton(facts, reg)
			if len(skel.Nodes) != tc.wantNodes {
				t.Fatalf("got %d nodes, want %d", len(skel.Nodes), tc.wantNodes)
			}
			if len(skel.Edges) != tc.wantEdges {
				t.Fatalf("got %d edges, want %d", len(skel.Edges), tc.wantEdges)
			}
			if tc.wantNodes >= 2 {
				assertZeroOrphanNodes(t, tc.name, skel)
			}
			m := assembleManifest(skel, annotationResponse{}, reg, "2026-11-30T00:00:00Z")
			rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg)
			if err != nil || rep.Status != "PASS" {
				t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
			}
		})
	}
}

func TestShortSABadgeDedupDataAgentCohortAndAdHocCloudBuild(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	if got := shortSA("projects/roiback-dwh-ai-dev/serviceAccounts/wf-dwh-orchestrator@roiback-dwh-ai-dev.iam.gserviceaccount.com"); got != "wf-dwh-orchestrator" {
		t.Fatalf("shortSA full path+email = %q, want wf-dwh-orchestrator", got)
	}
	if got := shortSA("projects/roiback-dwh-ai-dev/serviceAccounts/wf-dwh-orchestrator"); got != "wf-dwh-orchestrator" {
		t.Fatalf("shortSA path without @ = %q, want wf-dwh-orchestrator", got)
	}

	uProjAdhoc := "//cloudresourcemanager.googleapis.com/projects/roiback-dwh-ai-dev"
	uWF := "//workflows.googleapis.com/projects/roiback-dwh-ai-dev/locations/europe-west1/workflows/wf-main"
	uSA := "//iam.googleapis.com/projects/roiback-dwh-ai-dev/serviceAccounts/wf-dwh-orchestrator@roiback-dwh-ai-dev.iam.gserviceaccount.com"
	uWIFPool := "//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/gitlab-pool"
	uWIFProv := "//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/gitlab-pool/providers/gitlab-oidc"
	uNotif := "//monitoring.googleapis.com/projects/roiback-dwh-ai-dev/notificationChannels/slack-ops"
	uUptime := "//monitoring.googleapis.com/projects/roiback-dwh-ai-dev/uptimeCheckConfigs/api-health"
	uWorkerPool := "//run.googleapis.com/projects/roiback-dwh-ai-dev/locations/europe-west1/workerPools/bg-workers"

	resources := []extract.FactResource{
		{
			URI:         uProjAdhoc,
			AssetType:   "cloudresourcemanager.googleapis.com/Project",
			ProjectID:   "roiback-dwh-ai-dev",
			DisplayName: "roiback-dwh-ai-dev",
			Attributes:  map[string]any{"triggerless_builds": "5"},
		},
		{
			URI:         uWF,
			AssetType:   "workflows.googleapis.com/Workflow",
			ProjectID:   "roiback-dwh-ai-dev",
			Location:    "europe-west1",
			DisplayName: "wf-main",
			Attributes: map[string]any{
				"service_account": "projects/roiback-dwh-ai-dev/serviceAccounts/wf-dwh-orchestrator@roiback-dwh-ai-dev.iam.gserviceaccount.com",
			},
		},
		{URI: uSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "roiback-dwh-ai-dev", DisplayName: "wf-dwh-orchestrator"},
		{URI: uWIFPool, AssetType: "iam.googleapis.com/WorkloadIdentityPool", ProjectID: "roiback-dwh-ai-dev", DisplayName: "gitlab-pool"},
		{URI: uWIFProv, AssetType: "iam.googleapis.com/WorkloadIdentityPoolProvider", ProjectID: "roiback-dwh-ai-dev", DisplayName: "gitlab-oidc"},
		{URI: uNotif, AssetType: "monitoring.googleapis.com/NotificationChannel", ProjectID: "roiback-dwh-ai-dev", DisplayName: "slack-ops"},
		{URI: uUptime, AssetType: "monitoring.googleapis.com/UptimeCheckConfig", ProjectID: "roiback-dwh-ai-dev", DisplayName: "api-health"},
		{URI: uWorkerPool, AssetType: "run.googleapis.com/WorkerPool", ProjectID: "roiback-dwh-ai-dev", DisplayName: "bg-workers"},
	}

	for i := range 6 {
		resources = append(resources, extract.FactResource{
			URI:         fmt.Sprintf("//geminidataanalytics.googleapis.com/projects/roiback-dwh-ai-dev/locations/eu/dataAgents/agent-%d", i),
			AssetType:   "geminidataanalytics.googleapis.com/DataAgent",
			ProjectID:   "roiback-dwh-ai-dev",
			Location:    "eu",
			DisplayName: fmt.Sprintf("Sample BQ Agent %d", i),
		})
	}

	saEdge := extract.FactEdge{FromURI: uWF, ToURI: uSA, Kind: extract.EdgeConfigRef, Detail: "service_account"}
	saEdge.ID = extract.EdgeID(saEdge.Kind, saEdge.FromURI, saEdge.ToURI, saEdge.Detail)
	wifEdge := extract.FactEdge{FromURI: uWIFPool, ToURI: uProjAdhoc, Kind: extract.EdgeWorkloadIdentity, Detail: "oidc"}
	wifEdge.ID = extract.EdgeID(wifEdge.Kind, wifEdge.FromURI, wifEdge.ToURI, wifEdge.Detail)

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/roiback-dwh-ai-dev"},
		Resources:     resources,
		Edges:         []extract.FactEdge{saEdge, wifEdge},
	}

	skel := buildSkeleton(facts, reg)
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-11-30T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}

	// Verify 5 transversals (SA + 2 WIF + 2 Monitoring).
	if len(m.TransversalItems) != 5 {
		t.Fatalf("expected 5 transversal items, got %d: %+v", len(m.TransversalItems), m.TransversalItems)
	}

	compByTitle := make(map[string]manifest.Component, len(m.Components))
	var agentCohorts []manifest.Component
	for _, c := range m.Components {
		compByTitle[c.Title] = c
		if c.ComponentKind == manifest.KindCohort {
			agentCohorts = append(agentCohorts, c)
		}
	}

	// Verify 6 DataAgents collapsed into 1 COHORT with vertex_agent_engine icon.
	if len(agentCohorts) != 1 || len(agentCohorts[0].BackedBy) != 6 || agentCohorts[0].IconKey != "vertex_agent_engine" {
		t.Fatalf("expected 1 DataAgent cohort of 6 members with vertex_agent_engine, got %+v", agentCohorts)
	}

	// Verify triggerless Cloud Build Project node materialization.
	cbNode, ok := compByTitle["Cloud Build (Ad-hoc)"]
	if !ok {
		t.Fatalf("expected component titled 'Cloud Build (Ad-hoc)', got titles %v", compByTitle)
	}
	if cbNode.ComponentKind != manifest.KindWorkload || cbNode.IconKey != "cloud_build" || !strings.Contains(cbNode.Subtitle, "roiback-dwh-ai-dev") {
		t.Fatalf("unexpected ad-hoc Cloud Build component: %+v", cbNode)
	}

	// Verify WorkerPool spec.
	wpNode := compByTitle["bg-workers"]
	if wpNode.ComponentKind != manifest.KindWorkload || wpNode.IconKey != "cloud_run" {
		t.Fatalf("unexpected WorkerPool component: %+v", wpNode)
	}

	// Verify wf-main has exactly 1 deduplicated SA badge ("SA: wf-dwh-orchestrator").
	wfNode := compByTitle["wf-main"]
	saBadges := 0
	for _, b := range wfNode.Badges {
		if b.Kind == "sa" {
			saBadges++
			if b.Label != "SA: wf-dwh-orchestrator" {
				t.Fatalf("unexpected SA badge label %q", b.Label)
			}
		}
	}
	if saBadges != 1 {
		t.Fatalf("expected exactly 1 deduplicated SA badge on wf-main, got %d (%+v)", saBadges, wfNode.Badges)
	}
}
