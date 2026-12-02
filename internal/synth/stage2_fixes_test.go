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
			// Unique execution owner svc-a on sa-app -> connects svc-a -> d_ops_orphan; caller IAM bindings on svc-b / cross-proj do not pollute execOwnerCount.
			mkEdge(uSvcA, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSvcB, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSvcCrossProj, uTopicConnected, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSvcA, uSAApp, extract.EdgeConfigRef, "service_account"),
			mkEdge(uSAApp, uSvcB, extract.EdgeIAMResourceBinding, "roles/run.invoker"),
			mkEdge(uSAApp, uSvcCrossProj, extract.EdgeIAMResourceBinding, "roles/run.invoker"),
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
			if ct.Subtitle != "" {
				t.Fatalf("stub VPC must omit redundant Host subtitle when Shared VPC badge names hostProj, got %q", ct.Subtitle)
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

func TestNewGovernanceTransversalsAndPSCForwardingRuleIcon(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources: []extract.FactResource{
			{URI: "//iam.googleapis.com/projects/p1/roles/customRole", AssetType: "iam.googleapis.com/Role", ProjectID: "p1", DisplayName: "customRole"},
			{URI: "//identitytoolkit.googleapis.com/projects/p1/config", AssetType: "identitytoolkit.googleapis.com/Config", ProjectID: "p1", DisplayName: "identity-config"},
			{URI: "//apikeys.googleapis.com/projects/p1/locations/global/keys/api-k1", AssetType: "apikeys.googleapis.com/Key", ProjectID: "p1", DisplayName: "api-k1"},
			{URI: "//modelarmor.googleapis.com/projects/p1/locations/europe-west1/templates/ma-tpl", AssetType: "modelarmor.googleapis.com/Template", ProjectID: "p1", DisplayName: "ma-tpl"},
			{URI: "//dlp.googleapis.com/projects/p1/locations/europe-west1/inspectTemplates/dlp-ins", AssetType: "dlp.googleapis.com/InspectTemplate", ProjectID: "p1", DisplayName: "dlp-ins"},
			{URI: "//dlp.googleapis.com/projects/p1/locations/europe-west1/deidentifyTemplates/dlp-deid", AssetType: "dlp.googleapis.com/DeidentifyTemplate", ProjectID: "p1", DisplayName: "dlp-deid"},
			{
				URI: "//compute.googleapis.com/projects/p1/global/forwardingRules/psc-googleapis", AssetType: "compute.googleapis.com/GlobalForwardingRule",
				ProjectID: "p1", DisplayName: "psc-googleapis", Attributes: map[string]any{"target": "all-apis"},
			},
			{
				URI: "//compute.googleapis.com/projects/p1/regions/europe-west1/forwardingRules/psc-svc-att", AssetType: "compute.googleapis.com/ForwardingRule",
				ProjectID: "p1", DisplayName: "fr-svc-att", Attributes: map[string]any{"target": "projects/p2/regions/europe-west1/serviceAttachments/sa1"},
			},
			{
				URI: "//compute.googleapis.com/projects/p1/global/forwardingRules/psc-by-name", AssetType: "compute.googleapis.com/GlobalForwardingRule",
				ProjectID: "p1", DisplayName: "my-psc-endpoint",
			},
			{
				URI: "//compute.googleapis.com/projects/p1/global/forwardingRules/ext-https-lb", AssetType: "compute.googleapis.com/GlobalForwardingRule",
				ProjectID: "p1", DisplayName: "ext-https-lb", Attributes: map[string]any{"load_balancing_scheme": "EXTERNAL_MANAGED"},
			},
		},
	}

	skel := buildSkeleton(facts, reg)
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}

	wantCat := map[string]string{
		"iam.googleapis.com/Role":               "IAM_SA",
		"identitytoolkit.googleapis.com/Config": "IAM_SA",
		"apikeys.googleapis.com/Key":            "SECRET",
		"modelarmor.googleapis.com/Template":    "FIREWALL_ARMOR",
		"dlp.googleapis.com/InspectTemplate":    "FIREWALL_ARMOR",
		"dlp.googleapis.com/DeidentifyTemplate": "FIREWALL_ARMOR",
	}
	if len(m.TransversalItems) != len(wantCat) {
		t.Fatalf("expected %d transversal items, got %d: %+v", len(wantCat), len(m.TransversalItems), m.TransversalItems)
	}
	for _, ti := range m.TransversalItems {
		if wantCat[ti.AssetType] != ti.Category {
			t.Errorf("transversal %s category = %q, want %q", ti.AssetType, ti.Category, wantCat[ti.AssetType])
		}
	}

	iconByTitle := make(map[string]string, len(m.Components))
	for _, c := range m.Components {
		iconByTitle[c.Title] = c.IconKey
	}
	for _, pscTitle := range []string{"psc-googleapis", "fr-svc-att", "my-psc-endpoint"} {
		if iconByTitle[pscTitle] != "private_service_connect" {
			t.Errorf("PSC forwarding rule %q icon = %q, want private_service_connect", pscTitle, iconByTitle[pscTitle])
		}
	}
	if iconByTitle["ext-https-lb"] != "cloud_load_balancing" {
		t.Errorf("regular LB forwarding rule icon = %q, want cloud_load_balancing", iconByTitle["ext-https-lb"])
	}
}

func TestExternalTargetDoesNotInflateTopoRank(t *testing.T) {
	nodes := []skeletonNode{
		{ID: "ext_proj", ComponentKind: manifest.KindExternalTarget, TopoRank: 6},
		{ID: "bq_raw", ComponentKind: manifest.KindDatastore, TopoRank: 5},
		{ID: "bq_mart", ComponentKind: manifest.KindDatastore, TopoRank: 5},
	}
	edges := []skeletonEdge{
		{ID: "e1", FromNodeID: "ext_proj", ToNodeID: "bq_raw"},
		{ID: "e2", FromNodeID: "bq_raw", ToNodeID: "bq_mart"},
	}
	computeTopoRanks(nodes, edges)
	rankOf := make(map[string]int, len(nodes))
	for _, n := range nodes {
		rankOf[n.ID] = n.TopoRank
	}
	if rankOf["bq_raw"] != 5 || rankOf["bq_mart"] != 6 {
		t.Fatalf("EXTERNAL_TARGET inflated internal datastore ranks: got %+v, want bq_raw=5 bq_mart=6", rankOf)
	}
}

func TestSAAttachedCountDisplayNameCohortDisambiguationAndAdHocCloudBuild(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	saEmail := "translator-admin@p1.iam.gserviceaccount.com"
	uSA := "//iam.googleapis.com/projects/p1/serviceAccounts/" + saEmail
	uSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/translator-api"
	uAdHoc := "//cloudresourcemanager.googleapis.com/projects/p1"

	resources := []extract.FactResource{
		{
			URI: uSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1",
			DisplayName: "Roiback Translator - backoffice", Attributes: map[string]any{"email": saEmail},
		},
		{
			URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1",
			DisplayName: "translator-api", Attributes: map[string]any{"service_account": saEmail},
		},
		{
			URI: uAdHoc, AssetType: "cloudresourcemanager.googleapis.com/Project", ProjectID: "p1",
			DisplayName: "p1", Attributes: map[string]any{"triggerless_builds": "3"},
		},
	}

	// 4 unconnected BQ datasets -> should cohort (minCohort=4).
	for i := range 4 {
		resources = append(resources, extract.FactResource{
			URI: fmt.Sprintf("//bigquery.googleapis.com/projects/p1/datasets/ds_%d", i), AssetType: "bigquery.googleapis.com/Dataset",
			ProjectID: "p1", DisplayName: fmt.Sprintf("ds_%d", i),
		})
	}
	// 3 unconnected Dataform repos -> should cohort (minCohort=3).
	for i := range 3 {
		resources = append(resources, extract.FactResource{
			URI: fmt.Sprintf("//dataform.googleapis.com/projects/p1/locations/europe-west1/repositories/repo_%d", i), AssetType: "dataform.googleapis.com/Repository",
			ProjectID: "p1", Location: "europe-west1", DisplayName: fmt.Sprintf("repo_%d", i),
		})
	}
	// 4 DataAgents with colliding DisplayNames across and within locations -> len(Members) must equal len(BackedBy).
	resources = append(resources,
		extract.FactResource{URI: "//geminidataanalytics.googleapis.com/projects/p1/locations/eu/dataAgents/a1", AssetType: "geminidataanalytics.googleapis.com/DataAgent", ProjectID: "p1", Location: "eu", DisplayName: "Sales Agent"},
		extract.FactResource{URI: "//geminidataanalytics.googleapis.com/projects/p1/locations/global/dataAgents/a2", AssetType: "geminidataanalytics.googleapis.com/DataAgent", ProjectID: "p1", Location: "global", DisplayName: "Sales Agent"},
		extract.FactResource{URI: "//geminidataanalytics.googleapis.com/projects/p1/locations/eu/dataAgents/a3", AssetType: "geminidataanalytics.googleapis.com/DataAgent", ProjectID: "p1", Location: "eu", DisplayName: "Ops Agent"},
		extract.FactResource{URI: "//geminidataanalytics.googleapis.com/projects/p1/locations/eu/dataAgents/a4", AssetType: "geminidataanalytics.googleapis.com/DataAgent", ProjectID: "p1", Location: "eu", DisplayName: "Ops Agent"},
	)

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources:     resources,
	}

	skel := buildSkeleton(facts, reg)
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}

	// Verify SA TransversalItem display name and AttachedNodeIDs populated from attribute-only service_account.
	if len(m.TransversalItems) != 1 {
		t.Fatalf("expected 1 SA transversal, got %+v", m.TransversalItems)
	}
	saTI := m.TransversalItems[0]
	if saTI.DisplayName != "translator-admin (Roiback Translator - backoffice)" {
		t.Fatalf("SA DisplayName = %q, want %q", saTI.DisplayName, "translator-admin (Roiback Translator - backoffice)")
	}
	var svcComp, cbComp manifest.Component
	cohortsByType := make(map[string]manifest.Component)
	for _, c := range m.Components {
		switch {
		case c.Title == "translator-api":
			svcComp = c
		case c.Title == "Cloud Build (Ad-hoc)":
			cbComp = c
		case c.ComponentKind == manifest.KindCohort && len(c.BackedBy) > 0:
			cohortsByType[c.BackedBy[0].AssetType] = c
		}
	}
	if !slices.Contains(saTI.AttachedNodeIDs, svcComp.ID) {
		t.Fatalf("SA AttachedNodeIDs %v missing workload %q carrying SA badge", saTI.AttachedNodeIDs, svcComp.ID)
	}

	// Verify Cloud Build (Ad-hoc) Members matches Title (no raw project ID chip).
	if len(cbComp.Members) != 1 || cbComp.Members[0] != cbComp.Title {
		t.Fatalf("Cloud Build (Ad-hoc) Members = %v, want [%q]", cbComp.Members, cbComp.Title)
	}

	// Verify BQ Dataset (4x), Dataform Repository (3x), and DataAgent (4x) cohorts.
	if c := cohortsByType["bigquery.googleapis.com/Dataset"]; len(c.BackedBy) != 4 {
		t.Fatalf("expected BQ Dataset cohort of 4, got %+v", c)
	}
	if c := cohortsByType["dataform.googleapis.com/Repository"]; len(c.BackedBy) != 3 {
		t.Fatalf("expected Dataform Repository cohort of 3, got %+v", c)
	}
	daCohort := cohortsByType["geminidataanalytics.googleapis.com/DataAgent"]
	if len(daCohort.BackedBy) != 4 || len(daCohort.Members) != 4 {
		t.Fatalf("DataAgent cohort self-contradiction: len(BackedBy)=%d len(Members)=%d members=%v", len(daCohort.BackedBy), len(daCohort.Members), daCohort.Members)
	}
	if !slices.Contains(daCohort.Members, "Sales Agent (eu)") || !slices.Contains(daCohort.Members, "Sales Agent (global)") {
		t.Fatalf("expected location-disambiguated Sales Agent members, got %v", daCohort.Members)
	}
}

func TestConnectSharedSAOrphansRejectsCallerDeployerAndSiblingExecSA(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	uCR := "//run.googleapis.com/projects/p1/locations/europe-west1/services/cr-gemini-alerts"
	uTask := "//cloudtasks.googleapis.com/projects/p1/locations/europe-west1/queues/task-anomalies-alerts"
	uSACaller := "//iam.googleapis.com/projects/p1/serviceAccounts/sa-workflows-dev@p1.iam.gserviceaccount.com"

	uTranslator := "//run.googleapis.com/projects/p1/locations/europe-west1/services/roiback-translator"
	uBuildBucket := "//storage.googleapis.com/translator-build"
	uSADeployer := "//iam.googleapis.com/projects/p1/serviceAccounts/translator-deployer@p1.iam.gserviceaccount.com"

	uSibA := "//run.googleapis.com/projects/p1/locations/europe-west1/services/sib-a"
	uSibB := "//run.googleapis.com/projects/p1/locations/europe-west1/services/sib-b"
	uSAShared := "//iam.googleapis.com/projects/p1/serviceAccounts/sa-shared-runtime@p1.iam.gserviceaccount.com"
	uTopic := "//pubsub.googleapis.com/projects/p1/topics/events"

	mkEdge := func(from, to string, kind extract.FactEdgeKind, detail string) extract.FactEdge {
		e := extract.FactEdge{FromURI: from, ToURI: to, Kind: kind, Detail: detail}
		e.ID = extract.EdgeID(kind, from, to, detail)
		return e
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources: []extract.FactResource{
			{URI: uCR, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "cr-gemini-alerts"},
			{URI: uTask, AssetType: "cloudtasks.googleapis.com/Queue", ProjectID: "p1", DisplayName: "task-anomalies-alerts"},
			{URI: uSACaller, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "sa-workflows-dev", Attributes: map[string]any{"email": "sa-workflows-dev@p1.iam.gserviceaccount.com"}},
			{URI: uTranslator, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "roiback-translator", Attributes: map[string]any{"service_account": "translator-deployer@p1.iam.gserviceaccount.com"}},
			{URI: uBuildBucket, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p1", DisplayName: "translator-build"},
			{URI: uSADeployer, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "translator-deployer", Attributes: map[string]any{"email": "translator-deployer@p1.iam.gserviceaccount.com"}},
			{URI: uSibA, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "sib-a", Attributes: map[string]any{"service_account": "sa-shared-runtime@p1.iam.gserviceaccount.com"}},
			{URI: uSibB, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "sib-b", Attributes: map[string]any{"service_account": "sa-shared-runtime@p1.iam.gserviceaccount.com"}},
			{URI: uSAShared, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "sa-shared-runtime", Attributes: map[string]any{"email": "sa-shared-runtime@p1.iam.gserviceaccount.com"}},
			{URI: uTopic, AssetType: "pubsub.googleapis.com/Topic", ProjectID: "p1", DisplayName: "events"},
		},
		Edges: []extract.FactEdge{
			mkEdge(uCR, uTopic, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uTranslator, uTopic, extract.EdgeConfigRef, "pubsub_publish"),
			mkEdge(uSibA, uTopic, extract.EdgeConfigRef, "pubsub_publish"),
			// Caller SA bound to both CR and Cloud Tasks (NOT CR's execution SA) -> must NOT link.
			mkEdge(uSACaller, uCR, extract.EdgeIAMResourceBinding, "roles/run.invoker"),
			mkEdge(uSACaller, uTask, extract.EdgeIAMResourceBinding, "roles/cloudtasks.enqueuer"),
			// Deployer SA -> must NOT link.
			mkEdge(uSADeployer, uBuildBucket, extract.EdgeIAMResourceBinding, "roles/storage.objectAdmin"),
		},
	}

	skel := buildSkeleton(facts, reg)
	for _, e := range skel.Edges {
		if e.Provenance == manifest.ProvenanceInferred {
			t.Fatalf("unexpected false inferred shared-SA edge: %+v", e)
		}
	}
}

func TestOffPageRefsHumanTitlesDedupAndFlowPluralization(t *testing.T) {
	views := []manifest.View{
		{
			ID:    "view_1",
			Title: "Order Ingestion Pipeline",
			Placements: []manifest.Placement{
				{ComponentID: "n_api"},
			},
		},
		{
			ID:    "view_2",
			Title: "Data Warehouse Analytics and Reporting",
			Placements: []manifest.Placement{
				{ComponentID: "n_hub"},
				{ComponentID: "n_bq"},
			},
		},
		{
			ID:    "view_3",
			Title: "",
			Placements: []manifest.Placement{
				{ComponentID: "n_hub"}, // shared hub already in view_2 -> must not be double-counted!
				{ComponentID: "n_ml"},
			},
		},
	}
	allEdges := []manifest.Edge{
		{From: "n_api", To: "n_hub"},
		{From: "n_api", To: "n_bq"},
		{From: "n_api", To: "n_ml"},
	}
	nodeByID := map[string]skeletonNode{
		"n_api": {ID: "n_api", Title: "orders-api"},
		"n_hub": {ID: "n_hub", Title: "shared-hub"},
		"n_bq":  {ID: "n_bq", Title: "bq-mart"},
		"n_ml":  {ID: "n_ml", Title: "vertex-endpoint"},
	}

	populateOffPageRefs(views, allEdges, nodeByID)
	refs := views[0].Placements[0].OffPageRefs
	if len(refs) != 2 {
		t.Fatalf("expected 2 OffPageRefs (view_2 and view_3), got %+v", refs)
	}
	// view_2 ref should contain shortened human title (not raw "view_2") and both n_bq + n_hub.
	if refs[0].TargetViewID != "view_2" || strings.Contains(refs[0].Label, "view_2") || !strings.Contains(refs[0].Label, "+1 in Data Warehouse Analytics") {
		t.Fatalf("unexpected view_2 OffPageRef: %+v", refs[0])
	}
	// view_3 ref should fall back to "view_3" (empty title) and ONLY list vertex-endpoint (n_hub deduplicated!).
	if refs[1].TargetViewID != "view_3" || refs[1].Label != "vertex-endpoint (view_3)" {
		t.Fatalf("expected deduplicated view_3 OffPageRef 'vertex-endpoint (view_3)', got %+v", refs[1])
	}

	if got := overviewSubtitle(1, 1, 1); got != "1 component · 1 flow · 1 governance item" {
		t.Fatalf("singular overviewSubtitle = %q", got)
	}
	if got := overviewSubtitle(2, 3, 4); got != "2 components · 3 flows · 4 governance items" {
		t.Fatalf("plural overviewSubtitle = %q", got)
	}
	_, sub1, focus1 := fallbackDetailViewSpec(
		[]string{"n_api", "n_bq"},
		[]manifest.Edge{{From: "n_api", To: "n_bq"}},
		nodeByID,
		map[string]int{"Compute & Runtime Flow": 1},
		map[string]int{},
	)
	if !strings.Contains(sub1, "1 flow") || strings.Contains(sub1, "1 flows") {
		t.Fatalf("fallbackDetailViewSpec subtitle pluralization bug: %q", sub1)
	}
	if !strings.Contains(focus1, "1 flow") || strings.Contains(focus1, "1 flows") {
		t.Fatalf("fallbackDetailViewSpec focus pluralization bug: %q", focus1)
	}
}

func TestShortenViewLabelWordBoundariesAnd34Runes(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"Glossary Ingestion & Dataform ELT", "Glossary Ingestion & Dataform ELT"},
		{"Hotel AI Agents & Mock Frontends", "Hotel AI Agents & Mock Frontends"},
		{"Data Warehouse Analytics and Reporting", "Data Warehouse Analytics…"},
		{"Order Ingestion & Event Streaming Pipeline", "Order Ingestion & Event Streaming…"},
		{"Hotel AI Agents & Mock Frontends in Production", "Hotel AI Agents & Mock Frontends…"},
		{"Telemetry Analytics, and Reporting Flow", "Telemetry Analytics…"},
		{"", "view_fallback"},
	}
	for _, tc := range cases {
		if got := shortenViewLabel(tc.title, "view_fallback", 34); got != tc.want {
			t.Errorf("shortenViewLabel(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestNetworkAttachmentPlacementFirestoreTitleAndBadgeHygiene(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	const (
		uVPC       = "//compute.googleapis.com/projects/p-vpn/global/networks/vpc-vpn"
		uSub       = "//compute.googleapis.com/projects/p-vpn/regions/europe-west1/subnetworks/snet-psc-datastream-eu-vpn"
		uNA        = "//compute.googleapis.com/projects/p-vpn/regions/europe-west1/networkAttachments/na-datastream-eu-vpn"
		uFSDef     = "//firestore.googleapis.com/projects/p-app/databases/(default)"
		uExtTarget = "//cloudresourcemanager.googleapis.com/projects/roiback-dwh-ai-dev"
		uExtCaller = "//external.github.com/roiback/translator"
		uSecret    = "//secretmanager.googleapis.com/projects/p-app/secrets/translator-backoffice-api-key"
		uSvc       = "//run.googleapis.com/projects/p-app/locations/europe-west1/services/translator-api"
		uWF        = "//workflows.googleapis.com/projects/p-app/locations/europe-west1/workflows/wf-sync"
		uQueue     = "//cloudtasks.googleapis.com/projects/p-app/locations/europe-west1/queues/q-jobs"
		uBucket    = "//storage.googleapis.com/p-app-assets"
		uSAExec    = "//iam.googleapis.com/projects/p-app/serviceAccounts/translator-exec@p-app.iam.gserviceaccount.com"
		uSAInvoker = "//iam.googleapis.com/projects/p-app/serviceAccounts/caller-invoker@p-app.iam.gserviceaccount.com"
		uSAAtl     = "//iam.googleapis.com/projects/p-iac/serviceAccounts/sa-atlantis@p-iac.iam.gserviceaccount.com"
		uSADep     = "//iam.googleapis.com/projects/p-app/serviceAccounts/app-deployer@p-app.iam.gserviceaccount.com"
		uSACross   = "//iam.googleapis.com/projects/p-ops/serviceAccounts/ops-ci@p-ops.iam.gserviceaccount.com"
	)

	mkEdge := func(from, to string, kind extract.FactEdgeKind, detail string) extract.FactEdge {
		e := extract.FactEdge{FromURI: from, ToURI: to, Kind: kind, Detail: detail}
		e.ID = extract.EdgeID(kind, from, to, detail)
		return e
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p-vpn", "projects/p-app"},
		Hierarchy: extract.Hierarchy{
			Projects: []extract.ProjectNode{{ProjectID: "p-vpn"}, {ProjectID: "p-app"}},
		},
		Resources: []extract.FactResource{
			{URI: uVPC, AssetType: "compute.googleapis.com/Network", ProjectID: "p-vpn", DisplayName: "vpc-vpn"},
			{URI: uSub, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p-vpn", Location: "europe-west1", DisplayName: "snet-psc-datastream-eu-vpn", ParentURI: uVPC, Attributes: map[string]any{"vpc": uVPC}},
			{URI: uNA, AssetType: "compute.googleapis.com/NetworkAttachment", ProjectID: "p-vpn", Location: "europe-west1", DisplayName: "na-datastream-eu-vpn", ParentURI: uSub, Attributes: map[string]any{"subnet": uSub, "vpc": uVPC}},
			{URI: uFSDef, AssetType: "firestore.googleapis.com/Database", ProjectID: "p-app", DisplayName: "(default)"},
			{URI: uExtTarget, AssetType: "cloudresourcemanager.googleapis.com/Project", ProjectID: "roiback-dwh-ai-dev", DisplayName: "roiback-dwh-ai-dev", IsExternal: true},
			{URI: uExtCaller, AssetType: "external.github.com/Repository", ProjectID: "external", DisplayName: "translator", IsExternal: true},
			{URI: uSecret, AssetType: "secretmanager.googleapis.com/Secret", ProjectID: "p-app", DisplayName: "translator-backoffice-api-key"},
			{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p-app", Location: "europe-west1", DisplayName: "translator-api"},
			{URI: uWF, AssetType: "workflows.googleapis.com/Workflow", ProjectID: "p-app", Location: "europe-west1", DisplayName: "wf-sync"},
			{URI: uQueue, AssetType: "cloudtasks.googleapis.com/Queue", ProjectID: "p-app", Location: "europe-west1", DisplayName: "q-jobs"},
			{URI: uBucket, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p-app", DisplayName: "p-app-assets"},
			{URI: uSAExec, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-app", DisplayName: "translator-exec", Attributes: map[string]any{"email": "translator-exec@p-app.iam.gserviceaccount.com"}},
			{URI: uSAInvoker, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-app", DisplayName: "caller-invoker", Attributes: map[string]any{"email": "caller-invoker@p-app.iam.gserviceaccount.com"}},
			{URI: uSAAtl, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-iac", DisplayName: "sa-atlantis", Attributes: map[string]any{"email": "sa-atlantis@p-iac.iam.gserviceaccount.com"}},
			{URI: uSADep, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-app", DisplayName: "app-deployer", Attributes: map[string]any{"email": "app-deployer@p-app.iam.gserviceaccount.com"}},
			{URI: uSACross, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-ops", DisplayName: "ops-ci", Attributes: map[string]any{"email": "ops-ci@p-ops.iam.gserviceaccount.com"}},
		},
		Edges: []extract.FactEdge{
			// Rule A: External nodes must not receive Secret/SA badges or AttachedNodeIDs.
			mkEdge(uExtTarget, uSecret, extract.EdgeIAMResourceBinding, "roles/secretmanager.secretAccessor"),
			mkEdge(uExtCaller, uSAInvoker, extract.EdgeIAMResourceBinding, "roles/iam.workloadIdentityUser"),
			// Rule B1: Execution SA vs inbound IAM bindings on workload/pipeline.
			mkEdge(uSvc, uSAExec, extract.EdgeConfigRef, "service_account"),
			mkEdge(uSAInvoker, uSvc, extract.EdgeIAMResourceBinding, "roles/run.invoker"),
			mkEdge(uSADep, uSvc, extract.EdgeIAMResourceBinding, "roles/run.developer"),
			mkEdge(uSAInvoker, uWF, extract.EdgeIAMResourceBinding, "roles/workflows.invoker"),
			// Rule B2: IaC/deployer/cross-project admin SAs on messaging/datastore.
			mkEdge(uSAAtl, uQueue, extract.EdgeIAMResourceBinding, "roles/cloudtasks.admin"),
			mkEdge(uSADep, uBucket, extract.EdgeIAMResourceBinding, "roles/storage.objectAdmin"),
			mkEdge(uSACross, uBucket, extract.EdgeIAMResourceBinding, "roles/storage.admin"),
			// Bug 1: Firestore (default) has only an external FlowAdmin IAM edge, yet must wire to translator-api via uSAExec!
			mkEdge(uExtTarget, uFSDef, extract.EdgeIAMResourceBinding, "roles/datastore.viewer"),
			mkEdge(uSAExec, uFSDef, extract.EdgeIAMResourceBinding, "roles/datastore.user"),
		},
	}

	skel := buildSkeleton(facts, reg)
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}

	compByTitle := make(map[string]manifest.Component, len(m.Components))
	for _, c := range m.Components {
		compByTitle[c.Title] = c
	}

	assertFirestoreAndNetworkAttachment(t, m, compByTitle)
	assertExternalAndWorkloadBadgeHygiene(t, m, compByTitle)
}

func assertFirestoreAndNetworkAttachment(t *testing.T, m *manifest.Manifest, compByTitle map[string]manifest.Component) {
	t.Helper()
	contByID := make(map[string]manifest.Container, len(m.Containers))
	for _, ct := range m.Containers {
		contByID[ct.ID] = ct
	}

	fsComp, ok := compByTitle["Firestore (default)"]
	if !ok {
		t.Fatalf("expected title 'Firestore (default)', got %d components", len(compByTitle))
	}
	svcComp := compByTitle["translator-api"]
	foundTranslatorToFS := slices.ContainsFunc(m.Views[0].Edges, func(e manifest.Edge) bool {
		return e.From == svcComp.ID && e.To == fsComp.ID && e.FlowKind == manifest.FlowRuntime
	})
	if !foundTranslatorToFS {
		t.Fatalf("expected inferred FlowRuntime edge translator-api -> Firestore (default), got %+v", m.Views[0].Edges)
	}

	naComp := compByTitle["na-datastream-eu-vpn"]
	var naPlacement manifest.Placement
	for _, p := range m.Views[0].Placements {
		if p.ComponentID == naComp.ID {
			naPlacement = p
		}
	}
	inSubnet := false
	for cur := naPlacement.ContainerID; cur != ""; cur = contByID[cur].ParentContainerID {
		if contByID[cur].Title == "Subnet: snet-psc-datastream-eu-vpn" {
			inSubnet = true
		}
	}
	if !inSubnet {
		t.Fatalf("na-datastream-eu-vpn was not placed inside Subnet: snet-psc-datastream-eu-vpn (container=%q)", naPlacement.ContainerID)
	}
}

func assertExternalAndWorkloadBadgeHygiene(t *testing.T, m *manifest.Manifest, compByTitle map[string]manifest.Component) {
	t.Helper()
	for _, extTitle := range []string{"roiback-dwh-ai-dev", "translator"} {
		for _, b := range compByTitle[extTitle].Badges {
			if b.Kind == "secret" || b.Kind == "sa" {
				t.Errorf("external component %q received unexpected badge %+v", extTitle, b)
			}
		}
		extID := compByTitle[extTitle].ID
		for _, ti := range m.TransversalItems {
			if slices.Contains(ti.AttachedNodeIDs, extID) {
				t.Errorf("transversal %q attached external node %q", ti.ID, extTitle)
			}
		}
	}

	svcComp := compByTitle["translator-api"]
	if len(svcComp.Badges) != 1 || svcComp.Badges[0].Label != "SA: translator-exec" {
		t.Errorf("translator-api badges = %+v, want [SA: translator-exec]", svcComp.Badges)
	}
	for _, cleanTitle := range []string{"wf-sync", "q-jobs", "p-app-assets"} {
		for _, b := range compByTitle[cleanTitle].Badges {
			if b.Kind == "sa" {
				t.Errorf("component %q received unwanted caller/deployer/IaC SA badge %+v", cleanTitle, b)
			}
		}
	}
}

func TestSharedSAOrphansSharedVPCMaskingAtlantisCohortAndMultiAgentNoBias(t *testing.T) {
	reg, err := icons.Load()
	if err != nil {
		t.Fatal(err)
	}

	const (
		uExtVPN   = "//cloudresourcemanager.googleapis.com/projects/roiback-shared-vpn"
		uJobElast = "//run.googleapis.com/projects/p-dwh/locations/europe-west1/jobs/crj-dwh-elastic-ingestion"
		uDSBronze = "//bigquery.googleapis.com/projects/p-dwh/datasets/d_bronze_elastic"
		uSAElast  = "//iam.googleapis.com/projects/p-dwh/serviceAccounts/sa-dwh-elastic-ingestion@p-dwh.iam.gserviceaccount.com"

		uAtlSvc  = "//run.googleapis.com/projects/p-atl/locations/europe-west1/services/cr-atlantis-eu-dev"
		uAtlBkt  = "//storage.googleapis.com/p-atl-tfstate"
		uCrossBk = "//storage.googleapis.com/p-dwh-tf-managed"
		uSAAtl   = "//iam.googleapis.com/projects/p-atl/serviceAccounts/sa-atlantis-dev@p-atl.iam.gserviceaccount.com"

		uDFDS = "//bigquery.googleapis.com/projects/p-dwh/datasets/d_silver_curated"
		uSADF = "//iam.googleapis.com/projects/p-dwh/serviceAccounts/sa-dataform@p-dwh.iam.gserviceaccount.com"

		uSAAgent  = "//iam.googleapis.com/projects/p-ai/serviceAccounts/agent-engine-sa@p-ai.iam.gserviceaccount.com"
		uModel    = "//aiplatform.googleapis.com/projects/p-ai/locations/global/publishers/google/models/gemini-2.5-flash"
		uAgentBkt = "//storage.googleapis.com/p-ai-kb-corpus"
	)

	mkEdge := func(from, to string, kind extract.FactEdgeKind, detail string) extract.FactEdge {
		e := extract.FactEdge{FromURI: from, ToURI: to, Kind: kind, Detail: detail}
		e.ID = extract.EdgeID(kind, from, to, detail)
		return e
	}

	resources := []extract.FactResource{
		{URI: uExtVPN, AssetType: "cloudresourcemanager.googleapis.com/Project", ProjectID: "roiback-shared-vpn", DisplayName: "roiback-shared-vpn", IsExternal: true},
		{URI: uJobElast, AssetType: "run.googleapis.com/Job", ProjectID: "p-dwh", DisplayName: "crj-dwh-elastic-ingestion"},
		{URI: uDSBronze, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p-dwh", DisplayName: "d_bronze_elastic"},
		{URI: uSAElast, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-dwh", DisplayName: "sa-dwh-elastic-ingestion", Attributes: map[string]any{"email": "sa-dwh-elastic-ingestion@p-dwh.iam.gserviceaccount.com"}},

		{URI: uAtlSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p-atl", DisplayName: "cr-atlantis-eu-dev"},
		{URI: uAtlBkt, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p-atl", DisplayName: "p-atl-tfstate"},
		{URI: uCrossBk, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p-dwh", DisplayName: "p-dwh-tf-managed"},
		{URI: uSAAtl, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-atl", DisplayName: "sa-atlantis-dev", Attributes: map[string]any{"email": "sa-atlantis-dev@p-atl.iam.gserviceaccount.com"}},

		{URI: uDFDS, AssetType: "bigquery.googleapis.com/Dataset", ProjectID: "p-dwh", DisplayName: "d_silver_curated"},
		{URI: uSADF, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-dwh", DisplayName: "sa-dataform", Attributes: map[string]any{"email": "sa-dataform@p-dwh.iam.gserviceaccount.com"}},

		{URI: uSAAgent, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p-ai", DisplayName: "agent-engine-sa", Attributes: map[string]any{"email": "agent-engine-sa@p-ai.iam.gserviceaccount.com"}},
		{URI: uModel, AssetType: "aiplatform.googleapis.com/PublisherModel", ProjectID: "p-ai", DisplayName: "gemini-2.5-flash"},
		{URI: uAgentBkt, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p-ai", DisplayName: "p-ai-kb-corpus"},
	}
	edges := []extract.FactEdge{
		// crj-dwh-elastic-ingestion has deg==1 ONLY to external Shared VPC stub, so functionalInternalDeg==0.
		mkEdge(uJobElast, uExtVPN, extract.EdgeConfigRef, "shared_vpc"),
		mkEdge(uJobElast, uSAElast, extract.EdgeConfigRef, "service_account"),
		mkEdge(uSAElast, uDSBronze, extract.EdgeIAMResourceBinding, "roles/bigquery.dataEditor"),

		// cr-atlantis-eu-dev connects to same-project tfstate bucket, NOT cross-project bucket.
		mkEdge(uAtlSvc, uExtVPN, extract.EdgeConfigRef, "shared_vpc"),
		mkEdge(uAtlSvc, uSAAtl, extract.EdgeConfigRef, "service_account"),
		mkEdge(uSAAtl, uAtlBkt, extract.EdgeIAMResourceBinding, "roles/storage.admin"),
		mkEdge(uSAAtl, uCrossBk, extract.EdgeIAMResourceBinding, "roles/storage.admin"),

		// Dataform cohort (5x) connects via sa-dataform -> d_silver_curated.
		mkEdge(uSADF, uDFDS, extract.EdgeIAMResourceBinding, "roles/bigquery.dataEditor"),

		// 6 ReasoningEngines share agent-engine-sa -> p-ai-kb-corpus must NOT wire only to Fiesta Hotels!
		mkEdge(uSAAgent, uAgentBkt, extract.EdgeIAMResourceBinding, "roles/storage.objectViewer"),
	}
	for i := range 5 {
		uRepo := fmt.Sprintf("//dataform.googleapis.com/projects/p-dwh/locations/europe-west1/repositories/repo-%d", i)
		resources = append(resources, extract.FactResource{
			URI: uRepo, AssetType: "dataform.googleapis.com/Repository", ProjectID: "p-dwh", Location: "europe-west1", DisplayName: fmt.Sprintf("df-%d", i),
		})
		edges = append(edges, mkEdge(uRepo, uSADF, extract.EdgeConfigRef, "service_account"))
	}
	hotels := []string{"Fiesta Hotels", "Grand Palladium", "Insotel", "Seth Hotels", "Viva Hotels", "Zafiro Hotels"}
	for i, h := range hotels {
		uRE := fmt.Sprintf("//aiplatform.googleapis.com/projects/p-ai/locations/europe-west1/reasoningEngines/re-%d", i)
		resources = append(resources, extract.FactResource{
			URI: uRE, AssetType: "aiplatform.googleapis.com/ReasoningEngine", ProjectID: "p-ai", Location: "europe-west1", DisplayName: h,
		})
		edges = append(edges,
			mkEdge(uRE, uSAAgent, extract.EdgeConfigRef, "service_account"),
			mkEdge(uRE, uModel, extract.EdgeConfigRef, "genai"),
		)
	}

	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p-dwh", "projects/p-atl", "projects/p-ai"},
		Resources:     resources,
		Edges:         edges,
	}

	skel := buildSkeleton(facts, reg)
	m := assembleManifest(skel, annotationResponse{}, reg, "2026-12-02T00:00:00Z")
	if rep, err := manifest.ValidateWithFactsAndConservation(m, facts, reg); err != nil || rep.Status != "PASS" {
		t.Fatalf("ValidateWithFactsAndConservation failed: err=%v rep=%+v", err, rep)
	}

	idByTitle := make(map[string]string, len(skel.Nodes))
	titleByID := make(map[string]string, len(skel.Nodes))
	var dfCohortID string
	for _, n := range skel.Nodes {
		idByTitle[n.Title] = n.ID
		titleByID[n.ID] = n.Title
		if n.ComponentKind == manifest.KindCohort && n.AssetType == "dataform.googleapis.com/Repository" {
			dfCohortID = n.ID
		}
	}

	hasFlow := func(fromID, toID string) bool {
		for _, e := range skel.Edges {
			if e.FromNodeID == fromID && e.ToNodeID == toID {
				return true
			}
		}
		return false
	}

	if !hasFlow(idByTitle["crj-dwh-elastic-ingestion"], idByTitle["d_bronze_elastic"]) {
		t.Error("expected crj-dwh-elastic-ingestion -> d_bronze_elastic despite Shared VPC external edge")
	}
	if !hasFlow(idByTitle["cr-atlantis-eu-dev"], idByTitle["p-atl-tfstate"]) {
		t.Error("expected cr-atlantis-eu-dev -> p-atl-tfstate via sa-atlantis-dev")
	}
	if hasFlow(idByTitle["cr-atlantis-eu-dev"], idByTitle["p-dwh-tf-managed"]) {
		t.Error("cr-atlantis-eu-dev must not connect across projects to p-dwh-tf-managed")
	}
	if dfCohortID == "" || !hasFlow(dfCohortID, idByTitle["d_silver_curated"]) {
		t.Errorf("expected Dataform cohort (%q) -> d_silver_curated via sa-dataform", dfCohortID)
	}
	for _, e := range skel.Edges {
		if e.ToNodeID == idByTitle["p-ai-kb-corpus"] || e.FromNodeID == idByTitle["p-ai-kb-corpus"] {
			t.Fatalf("multi-agent shared SA fabricated biased edge %s -> %s", titleByID[e.FromNodeID], titleByID[e.ToNodeID])
		}
	}
}
