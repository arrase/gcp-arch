package manifest

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arrase/gcp-arch/internal/extract"
)

func TestCanonicalTaxonomyContracts(t *testing.T) {
	cats := CanonicalTransversalCategories()
	if len(cats) != 7 {
		t.Fatalf("expected 7 canonical transversal categories, got %d: %v", len(cats), cats)
	}
	for _, c := range cats {
		if !IsValidTransversalCategory(c) {
			t.Errorf("IsValidTransversalCategory(%q) = false, want true", c)
		}
	}
	if IsValidTransversalCategory("DATA") || IsValidTransversalCategory("") {
		t.Error("invalid transversal category reported valid")
	}
	// Mutating returned slice must not affect subsequent calls.
	cats[0] = "MUTATED"
	if CanonicalTransversalCategories()[0] != TransversalCategoryIAMSA {
		t.Fatal("CanonicalTransversalCategories leaked backing slice")
	}

	reasons := []string{
		StructuralReasonIntraComponentFold,
		StructuralReasonOneToOnePlumbingFold,
		StructuralReasonContainerAttachment,
		StructuralReasonStructuralLink,
		StructuralReasonPSAContainerBoundary,
		StructuralReasonVPCPeering,
		StructuralReasonVPCPeeringContainerLink,
		StructuralReasonHeuristicCorrelation,
	}
	for _, r := range reasons {
		if !IsValidStructuralEdgeReason(r) {
			t.Errorf("IsValidStructuralEdgeReason(%q) = false, want true", r)
		}
	}
	if IsValidStructuralEdgeReason("bogus") || IsValidStructuralEdgeReason("") {
		t.Error("invalid structural edge reason reported valid")
	}

	tags := CanonicalSemanticTags()
	if len(tags) != 9 {
		t.Fatalf("expected 9 canonical semantic tags, got %d: %v", len(tags), tags)
	}
	for _, tag := range tags {
		if !IsValidSemanticTag(tag) {
			t.Errorf("IsValidSemanticTag(%q) = false, want true", tag)
		}
	}
	if IsValidSemanticTag("unknown") {
		t.Error("invalid semantic tag reported valid")
	}
	tags[0] = "MUTATED"
	if CanonicalSemanticTags()[0] != SemanticTagIngress {
		t.Fatal("CanonicalSemanticTags leaked backing slice")
	}
}

func TestUnifiedAssetTaxonomyPartitions(t *testing.T) {
	if !IsStructuralContainerAssetType("compute.googleapis.com/Network") ||
		!IsStructuralContainerAssetType("compute.googleapis.com/Subnetwork") ||
		!IsStructuralContainerAssetType("container.googleapis.com/Cluster") ||
		IsStructuralContainerAssetType("run.googleapis.com/Service") {
		t.Fatal("IsStructuralContainerAssetType mismatch")
	}

	accountingCount := 0
	eligibleCount := 0
	for at := range transversalAssetSpecs {
		cat, ok := TransversalAssetCategory(at)
		if !ok || !IsValidTransversalCategory(cat) || !IsTransversalAssetType(at) {
			t.Errorf("transversal asset %q has invalid category %q (ok=%v)", at, cat, ok)
		}
		acc := IsTransversalAccountingAssetType(at)
		elig := IsTransversalEligiblePrimaryAssetType(at)
		if acc == elig {
			t.Errorf("transversal asset %q must be exclusively accounting or eligible-primary (acc=%v elig=%v)", at, acc, elig)
		}
		if acc {
			accountingCount++
		} else {
			eligibleCount++
		}
	}
	if accountingCount != 5 || eligibleCount != 17 {
		t.Fatalf("expected 5 accounting + 17 eligible-primary transversal types, got %d + %d", accountingCount, eligibleCount)
	}
	if _, ok := TransversalAssetCategory("run.googleapis.com/Service"); ok || IsTransversalAssetType("run.googleapis.com/Service") {
		t.Fatal("non-transversal asset reported as transversal")
	}

	// Verify memcache + 6 newly aligned KindDatastore types are all stateful datastores.
	for _, ds := range []string{
		"memcache.googleapis.com/Instance",
		"dataplex.googleapis.com/Lake",
		"metastore.googleapis.com/Service",
		"aiplatform.googleapis.com/FeatureOnlineStore",
		"aiplatform.googleapis.com/IndexEndpoint",
		"aiplatform.googleapis.com/PublisherModel",
		"discoveryengine.googleapis.com/DataStore",
	} {
		if !IsStatefulDatastoreAssetType(ds) {
			t.Errorf("IsStatefulDatastoreAssetType(%q) = false, want true", ds)
		}
	}
	if IsStatefulDatastoreAssetType("run.googleapis.com/Service") {
		t.Error("Cloud Run Service must not be stateful datastore")
	}
}

func TestCloneManifestForEachURIAndWalkAncestors(t *testing.T) {
	if CloneManifest(nil) != nil {
		t.Fatal("CloneManifest(nil) must return nil")
	}

	m, _ := baseFixture()
	m.TransversalItems = []TransversalItem{{
		ID: "tr1", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount",
		DisplayName: "sa", ProjectID: "p1", AttachedNodeIDs: []string{"atlantis"},
		BackedBy: []BackedResource{{URI: "//iam/sa1", AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1"}},
		Roles:    []string{"roles/viewer"}, BackedEdgeIDs: []string{"e1"},
	}}
	m.StructuralEdges = []StructuralEdge{{EdgeID: "se1", Kind: "CONFIG_REF", FromURI: "a", ToURI: "b", Reason: StructuralReasonStructuralLink}}
	m.SuppressedPlumbingCounts = map[string]int{"compute.googleapis.com/Route": 3}
	m.AcknowledgedEdges = []ComponentPair{{From: "atlantis", To: "sonarqube"}}
	m.Components[0].Members = []string{"m1"}
	m.Components[0].Badges = []ComponentBadge{{Kind: "sa", Label: "SA"}}
	m.Components[0].FoldedEdgeIDs = []string{"fe1"}
	m.Containers[0].Badges = []string{"VPC"}
	m.Containers[0].FoldedEdgeIDs = []string{"cfe1"}
	m.Views[0].Placements[0].OffPageRefs = []OffPageRef{{TargetViewID: "other", Label: "L", Direction: "OUT"}}

	cloned := CloneManifest(m)
	if !reflect.DeepEqual(m, cloned) {
		t.Fatal("CloneManifest did not produce equal copy")
	}

	// Mutate nested fields on clone and ensure original is untouched.
	cloned.Metadata.Scopes[0] = "mutated"
	cloned.Components[0].BackedBy[0].URI = "mutated"
	cloned.Components[0].Members[0] = "mutated"
	cloned.Components[0].Badges[0].Label = "mutated"
	cloned.Components[0].FoldedEdgeIDs[0] = "mutated"
	cloned.Components[1].InlineMeta[0].Value = "mutated"
	cloned.Containers[0].Badges[0] = "mutated"
	cloned.Containers[0].FoldedEdgeIDs[0] = "mutated"
	cloned.Containers[0].BackedBy[0].URI = "mutated"
	cloned.TransversalItems[0].AttachedNodeIDs[0] = "mutated"
	cloned.TransversalItems[0].BackedBy[0].URI = "mutated"
	cloned.TransversalItems[0].BackedEdgeIDs[0] = "mutated"
	cloned.TransversalItems[0].Roles[0] = "mutated"
	cloned.StructuralEdges[0].Reason = "mutated"
	cloned.SuppressedPlumbingCounts["compute.googleapis.com/Route"] = 99
	cloned.ExcludedResources[0].Reason = "mutated"
	cloned.RejectedEdges[0].Reason = "mutated"
	cloned.AcknowledgedEdges[0].From = "mutated"
	cloned.Views[0].ContainerIDs[0] = "mutated"
	cloned.Views[0].Placements[0].OffPageRefs[0].Label = "mutated"
	cloned.Views[0].Edges[0].EvidenceEdgeIDs[0] = "mutated"

	if m.Metadata.Scopes[0] == "mutated" ||
		m.Components[0].BackedBy[0].URI == "mutated" ||
		m.TransversalItems[0].Roles[0] == "mutated" ||
		m.SuppressedPlumbingCounts["compute.googleapis.com/Route"] != 3 ||
		m.Views[0].Placements[0].OffPageRefs[0].Label == "mutated" ||
		m.Views[0].Edges[0].EvidenceEdgeIDs[0] == "mutated" {
		t.Fatal("mutating CloneManifest output mutated original manifest")
	}

	// ForEachAccountedURI visits all 4 buckets and handles nil safely.
	ForEachAccountedURI(nil, func(string) { t.Fatal("must not call fn on nil manifest") })
	ForEachAccountedURI(m, nil)
	var uris []string
	ForEachAccountedURI(m, func(uri string) { uris = append(uris, uri) })
	if !slices.Contains(uris, "//iam/sa1") || !slices.Contains(uris, m.ExcludedResources[0].URI) {
		t.Fatalf("ForEachAccountedURI missed expected URIs: %v", uris)
	}

	// WalkContainerAncestors handles normal chains, early stop, and cycles.
	parentOf := ContainerParentMap([]Container{
		{ID: "org"},
		{ID: "proj", ParentContainerID: "org"},
		{ID: "vpc", ParentContainerID: "proj"},
		{ID: "cyc_a", ParentContainerID: "cyc_b"},
		{ID: "cyc_b", ParentContainerID: "cyc_a"},
	})
	var chain []string
	WalkContainerAncestors("vpc", parentOf, func(id string) bool {
		chain = append(chain, id)
		return true
	})
	if !slices.Equal(chain, []string{"vpc", "proj", "org"}) {
		t.Fatalf("WalkContainerAncestors chain = %v, want [vpc proj org]", chain)
	}
	var stopped []string
	WalkContainerAncestors("vpc", parentOf, func(id string) bool {
		stopped = append(stopped, id)
		return id != "proj"
	})
	if !slices.Equal(stopped, []string{"vpc", "proj"}) {
		t.Fatalf("WalkContainerAncestors early stop = %v, want [vpc proj]", stopped)
	}
	var cyc []string
	WalkContainerAncestors("cyc_a", parentOf, func(id string) bool {
		cyc = append(cyc, id)
		return true
	})
	if !slices.Equal(cyc, []string{"cyc_a", "cyc_b"}) {
		t.Fatalf("WalkContainerAncestors cycle = %v, want [cyc_a cyc_b]", cyc)
	}
	WalkContainerAncestors("", parentOf, func(string) bool { t.Fatal("empty cid must not invoke fn"); return true })
	WalkContainerAncestors("vpc", parentOf, nil)
}

func TestEvidenceIndexBackfillIDAndBlockTransversals(t *testing.T) {
	reg := loadTestIcons(t)
	uAPI := "//run.googleapis.com/projects/p1/locations/europe-west1/services/api"
	uDB := "//sqladmin.googleapis.com/projects/p1/instances/db"
	uSA := "//iam.googleapis.com/projects/p1/serviceAccounts/shared@p1.iam.gserviceaccount.com"

	// Edge with empty ID must be backfilled cleanly in NewEvidenceIndex.
	eNoID := extract.FactEdge{FromURI: uAPI, ToURI: uDB, Kind: extract.EdgeConfigRef, Detail: "tcp:5432"}
	wantID := extract.EdgeID(eNoID.Kind, eNoID.FromURI, eNoID.ToURI, eNoID.Detail)
	comps := []Component{
		{ID: "api", BackedBy: []BackedResource{{URI: uAPI, AssetType: "run.googleapis.com/Service", ProjectID: "p1"}}},
		{ID: "db", BackedBy: []BackedResource{{URI: uDB, AssetType: "sqladmin.googleapis.com/Instance", ProjectID: "p1"}}},
	}
	idx := NewEvidenceIndex(comps, nil, []extract.FactEdge{eNoID})
	if got := idx.ShortestWalk("api", "db"); !slices.Equal(got, []string{wantID}) {
		t.Fatalf("ShortestWalk with empty FactEdge.ID = %v, want [%s]", got, wantID)
	}
	if code, msg := idx.WalkIssue(Edge{
		From: "api", To: "db", FlowKind: FlowRuntime, Provenance: ProvenanceVerified, EvidenceEdgeIDs: []string{wantID},
	}); code != "" {
		t.Fatalf("WalkIssue failed on backfilled ID: %s %s", code, msg)
	}

	// Transversal URI must be blocked so CONFIG_REF -> SA -> IAM_RESOURCE_BINDING cannot be laundered.
	eToSA := extract.FactEdge{
		ID:      extract.EdgeID(extract.EdgeConfigRef, uAPI, uSA, "service_account"),
		FromURI: uAPI, ToURI: uSA, Kind: extract.EdgeConfigRef, Detail: "service_account",
	}
	eSAToDB := extract.FactEdge{
		ID:      extract.EdgeID(extract.EdgeIAMResourceBinding, uSA, uDB, "roles/cloudsql.client"),
		FromURI: uSA, ToURI: uDB, Kind: extract.EdgeIAMResourceBinding, Detail: "roles/cloudsql.client",
	}
	facts := &extract.FactsFile{
		SchemaVersion: extract.FactsSchemaVersion,
		Scopes:        []string{"projects/p1"},
		Resources: []extract.FactResource{
			{URI: uAPI, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "api"},
			{URI: uDB, AssetType: "sqladmin.googleapis.com/Instance", ProjectID: "p1", DisplayName: "db"},
			{URI: uSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1", DisplayName: "shared"},
		},
		Edges: []extract.FactEdge{eToSA, eSAToDB},
	}
	m := &Manifest{
		SchemaVersion: SchemaVersion,
		Components: []Component{
			{ID: "api", Title: "api", IconKey: "cloud_run", ComponentKind: KindWorkload, ProjectID: "p1", BackedBy: []BackedResource{{URI: uAPI, AssetType: "run.googleapis.com/Service", ProjectID: "p1"}}},
			{ID: "db", Title: "db", IconKey: "cloud_sql", ComponentKind: KindDatastore, ProjectID: "p1", BackedBy: []BackedResource{{URI: uDB, AssetType: "sqladmin.googleapis.com/Instance", ProjectID: "p1"}}},
		},
		TransversalItems: []TransversalItem{{
			ID: "tr_sa", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount",
			DisplayName: "shared", ProjectID: "p1",
			BackedBy:      []BackedResource{{URI: uSA, AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "p1"}},
			BackedEdgeIDs: []string{eToSA.ID, eSAToDB.ID},
		}},
		Views: []View{{
			ID: SystemIndexViewID, Title: "Overview", Archetype: ArchetypeLayeredFlow, AccentMode: AccentRuntime,
			Placements: []Placement{{ComponentID: "api", Column: 0}, {ComponentID: "db", Column: 1}},
			Edges: []Edge{{
				From: "api", To: "db", Verb: "Queries", FlowKind: FlowRuntime,
				Provenance: ProvenanceVerified, EvidenceEdgeIDs: []string{eToSA.ID, eSAToDB.ID},
			}},
		}},
	}

	mIdx := NewEvidenceIndexForManifest(m, facts.Edges)
	if got := mIdx.ShortestWalk("api", "db"); got != nil {
		t.Fatalf("ShortestWalk must not traverse TransversalItem URI, got %v", got)
	}
	ve := assertHasValidationCode(t, ValidateWithFacts(m, facts, reg), ErrInvalidEdgeProvenance)
	if !strings.Contains(ve.Error(), "transversal") {
		t.Fatalf("expected transversal block message, got %v", ve)
	}
}

func TestEvidenceIndexShortestWalkForFlow(t *testing.T) {
	uA := "//run.googleapis.com/projects/p1/locations/europe-west1/services/a"
	uB := "//storage.googleapis.com/p1-bucket"
	uMid := "//compute.googleapis.com/projects/p1/regions/europe-west1/networkEndpointGroups/mid"

	comps := []Component{
		{ID: "a", BackedBy: []BackedResource{{URI: uA, AssetType: "run.googleapis.com/Service", ProjectID: "p1"}}},
		{ID: "b", BackedBy: []BackedResource{{URI: uB, AssetType: "storage.googleapis.com/Bucket", ProjectID: "p1"}}},
	}

	t.Run("parallel IAM and CONFIG_REF prefers CONFIG_REF regardless of ID order", func(t *testing.T) {
		// Force IAM edge to have lexicographically smaller ID than CONFIG_REF.
		eIAM := extract.FactEdge{ID: "0000000000000001", FromURI: uA, ToURI: uB, Kind: extract.EdgeIAMResourceBinding, Detail: "roles/storage.objectViewer"}
		eCfg := extract.FactEdge{ID: "ffffffffffffffff", FromURI: uA, ToURI: uB, Kind: extract.EdgeConfigRef, Detail: "gs://p1-bucket"}
		idx := NewEvidenceIndex(comps, nil, []extract.FactEdge{eIAM, eCfg})

		if got := idx.ShortestWalk("a", "b"); !slices.Equal(got, []string{eCfg.ID}) {
			t.Fatalf("ShortestWalk = %v, want [%s]", got, eCfg.ID)
		}
		if got := idx.ShortestWalkForFlow("a", "b", FlowRuntime); !slices.Equal(got, []string{eCfg.ID}) {
			t.Fatalf("ShortestWalkForFlow(RUNTIME) = %v, want [%s]", got, eCfg.ID)
		}
		if got := idx.ShortestWalkForFlow("a", "b", FlowCICD); !slices.Equal(got, []string{eCfg.ID}) {
			t.Fatalf("ShortestWalkForFlow(CICD) = %v, want [%s]", got, eCfg.ID)
		}
	})

	t.Run("2-hop non-permission walk preferred over 1-hop IAM for RUNTIME, 1-hop IAM for ADMIN", func(t *testing.T) {
		eIAM := extract.FactEdge{ID: "0000000000000001", FromURI: uA, ToURI: uB, Kind: extract.EdgeIAMResourceBinding, Detail: "roles/storage.objectViewer"}
		eHop1 := extract.FactEdge{ID: "e_hop1", FromURI: uA, ToURI: uMid, Kind: extract.EdgeConfigRef, Detail: "mid"}
		eHop2 := extract.FactEdge{ID: "e_hop2", FromURI: uMid, ToURI: uB, Kind: extract.EdgeIAMResourceBinding, Detail: "roles/storage.objectViewer"}
		idx := NewEvidenceIndex(comps, nil, []extract.FactEdge{eIAM, eHop1, eHop2})

		if got := idx.ShortestWalkForFlow("a", "b", FlowRuntime); !slices.Equal(got, []string{"e_hop1", "e_hop2"}) {
			t.Fatalf("ShortestWalkForFlow(RUNTIME) = %v, want [e_hop1 e_hop2]", got)
		}
		if got := idx.ShortestWalkForFlow("a", "b", FlowAdmin); !slices.Equal(got, []string{eIAM.ID}) {
			t.Fatalf("ShortestWalkForFlow(ADMIN) = %v, want [%s]", got, eIAM.ID)
		}
	})

	t.Run("falls back to IAM walk when no non-permission walk exists", func(t *testing.T) {
		eIAM := extract.FactEdge{ID: "e_iam_only", FromURI: uA, ToURI: uB, Kind: extract.EdgeIAMResourceBinding, Detail: "roles/storage.objectViewer"}
		idx := NewEvidenceIndex(comps, nil, []extract.FactEdge{eIAM})

		if got := idx.ShortestWalk("a", "b"); !slices.Equal(got, []string{eIAM.ID}) {
			t.Fatalf("ShortestWalk = %v, want [e_iam_only]", got)
		}
		if got := idx.ShortestWalkForFlow("a", "b", FlowAdmin); !slices.Equal(got, []string{eIAM.ID}) {
			t.Fatalf("ShortestWalkForFlow(ADMIN) = %v, want [e_iam_only]", got)
		}
	})
}

func TestConservationHardenedStructuralEdgesAndEdgeCases(t *testing.T) {
	t.Run("container_attachment cannot smuggle transversal edge", func(t *testing.T) {
		uRouter := "//compute.googleapis.com/projects/p1/regions/europe-west1/routers/nat1"
		f := newViolationBaseFacts()
		f.Resources = append(f.Resources, extract.FactResource{
			URI: uRouter, AssetType: "compute.googleapis.com/Router", ProjectID: "p1", DisplayName: "nat1",
		})
		eRouter := extract.EdgeID(extract.EdgeConfigRef, f.Resources[0].URI, uRouter, "egress_nat")
		f.Edges = append(f.Edges, extract.FactEdge{
			ID: eRouter, FromURI: f.Resources[0].URI, ToURI: uRouter, Kind: extract.EdgeConfigRef, Detail: "egress_nat",
		})
		m := newViolationBaseManifest(f)
		m.TransversalItems = append(m.TransversalItems, TransversalItem{
			ID: "tr_nat", Category: TransversalCategoryNATRouter, AssetType: "compute.googleapis.com/Router",
			DisplayName: "nat1", ProjectID: "p1",
			BackedBy: []BackedResource{{URI: uRouter, AssetType: "compute.googleapis.com/Router", ProjectID: "p1"}},
		})
		m.StructuralEdges = append(m.StructuralEdges, StructuralEdge{
			EdgeID: eRouter, Kind: string(extract.EdgeConfigRef), FromURI: f.Resources[0].URI, ToURI: uRouter,
			Reason: StructuralReasonContainerAttachment,
		})
		rep := VerifyConservation(m, f)
		if rep.Status != "FAIL" || !slices.Contains(rep.MissingEdgeIDs, eRouter) {
			t.Fatalf("expected container_attachment smuggling transversal edge to FAIL, got %+v", rep)
		}
	})

	t.Run("psa_container_boundary and vpc_peering enforce matching edge kind and endpoints", func(t *testing.T) {
		uVPC1 := "//compute.googleapis.com/projects/p1/global/networks/vpc1"
		uVPC2 := "//compute.googleapis.com/projects/p1/global/networks/vpc2"
		f := newViolationBaseFacts()
		f.Resources = append(f.Resources,
			extract.FactResource{URI: uVPC1, AssetType: "compute.googleapis.com/Network", ProjectID: "p1", DisplayName: "vpc1"},
			extract.FactResource{URI: uVPC2, AssetType: "compute.googleapis.com/Network", ProjectID: "p1", DisplayName: "vpc2"},
		)
		eCfg := extract.EdgeID(extract.EdgeConfigRef, uVPC1, f.Resources[1].URI, "wrong_kind")
		ePeer := extract.EdgeID(extract.EdgeVPCPeering, uVPC1, uVPC2, "peering")
		f.Edges = append(f.Edges,
			extract.FactEdge{ID: eCfg, FromURI: uVPC1, ToURI: f.Resources[1].URI, Kind: extract.EdgeConfigRef, Detail: "wrong_kind"},
			extract.FactEdge{ID: ePeer, FromURI: uVPC1, ToURI: uVPC2, Kind: extract.EdgeVPCPeering, Detail: "peering"},
		)
		m := newViolationBaseManifest(f)
		m.Containers = []Container{
			{ID: "vpc_1", Title: "vpc1", Kind: ContainerVPC, BackedBy: []BackedResource{{URI: uVPC1, AssetType: "compute.googleapis.com/Network", ProjectID: "p1"}}},
			{ID: "vpc_2", Title: "vpc2", Kind: ContainerVPC, BackedBy: []BackedResource{{URI: uVPC2, AssetType: "compute.googleapis.com/Network", ProjectID: "p1"}}},
		}
		// Spoofing psa_container_boundary on a CONFIG_REF edge must fail.
		m.StructuralEdges = []StructuralEdge{
			{EdgeID: eCfg, Kind: string(extract.EdgeConfigRef), FromURI: uVPC1, ToURI: f.Resources[1].URI, Reason: StructuralReasonPSAContainerBoundary, TargetID: "vpc_1"},
			{EdgeID: ePeer, Kind: string(extract.EdgeVPCPeering), FromURI: uVPC1, ToURI: uVPC2, Reason: StructuralReasonVPCPeeringContainerLink, TargetID: "vpc_2"},
		}
		rep := VerifyConservation(m, f)
		if rep.Status != "FAIL" || !slices.Equal(rep.MissingEdgeIDs, []string{eCfg}) {
			t.Fatalf("expected only spoofed psa_container_boundary edge %s missing, got %+v", eCfg, rep)
		}

		// Valid container_attachment on eCfg + valid vpc_peering_container_link on ePeer passes.
		m.StructuralEdges[0].Reason = StructuralReasonContainerAttachment
		rep2 := VerifyConservation(m, f)
		if rep2.Status != "PASS" {
			t.Fatalf("expected PASS with valid structural edges, got %+v", rep2)
		}
	})

	t.Run("dangling fact edge is not misclassified as required transversal edge", func(t *testing.T) {
		f := newViolationBaseFacts()
		eDangling := extract.EdgeID(extract.EdgeConfigRef, f.Resources[0].URI, "//ghost/not-in-resources", "dangling")
		f.Edges = append(f.Edges, extract.FactEdge{
			ID: eDangling, FromURI: f.Resources[0].URI, ToURI: "//ghost/not-in-resources", Kind: extract.EdgeConfigRef, Detail: "dangling",
		})
		m := newViolationBaseManifest(f)
		rep := VerifyConservation(m, f)
		if rep.Status != "PASS" || len(rep.MissingTransversalEdgeIDs) != 0 {
			t.Fatalf("dangling FactEdge must not become required transversal edge, got %+v", rep)
		}
	})

	t.Run("external transversal-asset resource stays primary component", func(t *testing.T) {
		uExtRouter := "//compute.googleapis.com/projects/ext-p/regions/europe-west1/routers/ext-rtr"
		f := newViolationBaseFacts()
		f.Resources = append(f.Resources, extract.FactResource{
			URI: uExtRouter, AssetType: "compute.googleapis.com/Router", ProjectID: "ext-p", DisplayName: "ext-rtr", IsExternal: true,
		})
		eExt := extract.EdgeID(extract.EdgeConfigRef, f.Resources[0].URI, uExtRouter, "bgp")
		f.Edges = append(f.Edges, extract.FactEdge{
			ID: eExt, FromURI: f.Resources[0].URI, ToURI: uExtRouter, Kind: extract.EdgeConfigRef, Detail: "bgp",
		})
		m := newViolationBaseManifest(f)
		m.Components = append(m.Components, Component{
			ID: "ext_rtr", Title: "ext-rtr", IconKey: "cloud_router", ComponentKind: KindExternalTarget, ProjectID: "ext-p",
			BackedBy: []BackedResource{{URI: uExtRouter, AssetType: "compute.googleapis.com/Router", ProjectID: "ext-p"}},
		})
		m.Views[0].Placements = append(m.Views[0].Placements, Placement{ComponentID: "ext_rtr", Column: 2})
		m.Views[0].Edges = append(m.Views[0].Edges, Edge{
			From: "api", To: "ext_rtr", Verb: "Routes", FlowKind: FlowRuntime, Provenance: ProvenanceVerified, EvidenceEdgeIDs: []string{eExt},
		})
		rep := VerifyConservation(m, f)
		if rep.Status != "PASS" {
			t.Fatalf("external Router as EXTERNAL_TARGET component must PASS conservation, got %+v", rep)
		}
	})

	t.Run("hallucinated excluded resource detected in VerifyConservation", func(t *testing.T) {
		f := newViolationBaseFacts()
		m := newViolationBaseManifest(f)
		m.ExcludedResources = append(m.ExcludedResources, ExcludedResource{
			URI: "//compute.googleapis.com/projects/p1/regions/europe-west1/addresses/phantom", AssetType: "compute.googleapis.com/Address", ProjectID: "p1", Reason: "phantom",
		})
		rep := VerifyConservation(m, f)
		if rep.Status != "FAIL" || len(rep.HallucinatedPrimaryURIs) != 1 {
			t.Fatalf("expected hallucinated excluded resource failure, got %+v", rep)
		}
	})

	t.Run("sortedTrueKeys skips false entries", func(t *testing.T) {
		got := sortedTrueKeys(map[string]bool{"b": true, "a": false, "c": true})
		if !slices.Equal(got, []string{"b", "c"}) {
			t.Fatalf("sortedTrueKeys = %v, want [b c]", got)
		}
	})
}

func TestValidateTransversalsStructuralEdgesAndSuppressedPlumbing(t *testing.T) {
	reg := loadTestIcons(t)

	cases := []struct {
		name     string
		mutate   func(m *Manifest)
		wantCode string
	}{
		{
			name: "empty transversal id",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "  ", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa", ProjectID: "p1",
				}}
			},
			wantCode: ErrEmptyTransversalID,
		},
		{
			name: "duplicate transversal id",
			mutate: func(m *Manifest) {
				ti := TransversalItem{ID: "tr_sa", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa", ProjectID: "p1"}
				m.TransversalItems = []TransversalItem{ti, ti}
			},
			wantCode: ErrDuplicateTransversalID,
		},
		{
			name: "invalid transversal category",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "tr_bad", Category: "DATA", AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa", ProjectID: "p1",
				}}
			},
			wantCode: ErrInvalidTransversalCategory,
		},
		{
			name: "missing transversal display_name",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "tr_sa", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "", ProjectID: "p1",
				}}
			},
			wantCode: ErrInvalidTransversalItem,
		},
		{
			name: "stateful datastore smuggled in transversal asset_type",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "tr_db", Category: TransversalCategoryObservability, AssetType: "dataplex.googleapis.com/Lake", DisplayName: "lake", ProjectID: "p1",
				}}
			},
			wantCode: ErrTransversalDatastore,
		},
		{
			name: "stateful datastore smuggled in transversal backed_by",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "tr_db", Category: TransversalCategoryObservability, AssetType: "logging.googleapis.com/LogSink", DisplayName: "sink", ProjectID: "p1",
					BackedBy: []BackedResource{{URI: "//storage.googleapis.com/smuggled", AssetType: "storage.googleapis.com/Bucket", ProjectID: "p1"}},
				}}
			},
			wantCode: ErrTransversalDatastore,
		},
		{
			name: "unknown transversal attached node",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "tr_sa", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa", ProjectID: "p1",
					AttachedNodeIDs: []string{"no_such_comp"},
				}}
			},
			wantCode: ErrUnknownTransversalNode,
		},
		{
			name: "unknown transversal owner container",
			mutate: func(m *Manifest) {
				m.TransversalItems = []TransversalItem{{
					ID: "tr_sa", Category: TransversalCategoryIAMSA, AssetType: "iam.googleapis.com/ServiceAccount", DisplayName: "sa", ProjectID: "p1",
					OwnerContainerID: "no_such_cont",
				}}
			},
			wantCode: ErrUnknownTransversalContainer,
		},
		{
			name: "invalid structural edge missing fields",
			mutate: func(m *Manifest) {
				m.StructuralEdges = []StructuralEdge{{EdgeID: "", FromURI: "a", ToURI: "b", Reason: StructuralReasonStructuralLink}}
			},
			wantCode: ErrInvalidStructuralEdge,
		},
		{
			name: "invalid structural edge reason",
			mutate: func(m *Manifest) {
				m.StructuralEdges = []StructuralEdge{{EdgeID: "e1", FromURI: "a", ToURI: "b", Reason: "bogus_reason"}}
			},
			wantCode: ErrInvalidStructuralEdge,
		},
		{
			name: "invalid structural edge unknown target",
			mutate: func(m *Manifest) {
				m.StructuralEdges = []StructuralEdge{{EdgeID: "e1", FromURI: "a", ToURI: "b", Reason: StructuralReasonStructuralLink, TargetID: "ghost_target"}}
			},
			wantCode: ErrInvalidStructuralEdge,
		},
		{
			name: "suppressed plumbing empty key",
			mutate: func(m *Manifest) {
				m.SuppressedPlumbingCounts = map[string]int{"   ": 1}
			},
			wantCode: ErrInvalidSuppressedPlumbing,
		},
		{
			name: "suppressed plumbing negative count",
			mutate: func(m *Manifest) {
				m.SuppressedPlumbingCounts = map[string]int{"compute.googleapis.com/Route": -2}
			},
			wantCode: ErrInvalidSuppressedPlumbing,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := baseFixture()
			tc.mutate(m)
			_ = assertHasValidationCode(t, ValidateStructure(m, reg), tc.wantCode)
		})
	}
}

func TestValidateViewIDPathTraversalAndMiscFixes(t *testing.T) {
	reg := loadTestIcons(t)

	for _, badID := range []string{"../escape", "sub/view", `sub\view`, ".", "view space", "view\x00id", "view\nid"} {
		t.Run("unsafe_view_id_"+badID, func(t *testing.T) {
			m, _ := baseFixture()
			m.Views[0].ID = badID
			_ = assertHasValidationCode(t, ValidateStructure(m, reg), ErrInvalidViewID)
		})
	}

	t.Run("layered_flow negative column bounds message says >= 0", func(t *testing.T) {
		m, _ := baseFixture()
		m.Views[0].Archetype = ArchetypeLayeredFlow
		m.Views[0].Placements[0].Column = -1
		ve := assertHasValidationCode(t, ValidateStructure(m, reg), ErrColumnOutOfBounds)
		if !strings.Contains(ve.Error(), ">= 0") || strings.Contains(ve.Error(), "0..-1") {
			t.Fatalf("unexpected layered_flow column bounds message: %v", ve)
		}
	})

	t.Run("no duplicate ErrMissingEvidenceEdgeIDs in ValidateWithFacts and accurate view message", func(t *testing.T) {
		m, facts := baseFixture()
		m.Views[0].ID = SystemIndexViewID
		m.Views[0].Archetype = ArchetypeLayeredFlow
		m.Views[0].Edges[3].EvidenceEdgeIDs = nil
		ve := assertHasValidationCode(t, ValidateWithFacts(m, facts, reg), ErrMissingEvidenceEdgeIDs)
		count := 0
		for _, iss := range ve.Issues {
			if iss.Code == ErrMissingEvidenceEdgeIDs {
				count++
				if strings.Contains(iss.Message, "on detail view") {
					t.Fatalf("misleading detail view message on View 0: %q", iss.Message)
				}
			}
		}
		if count != 1 {
			t.Fatalf("expected exactly 1 ErrMissingEvidenceEdgeIDs, got %d: %v", count, ve)
		}
	})

	t.Run("layered_flow View 0 included in cross-view consistency check", func(t *testing.T) {
		m, _ := baseFixture()
		v0 := m.Views[0]
		v0.ID = SystemIndexViewID
		v0.Archetype = ArchetypeLayeredFlow
		d1 := m.Views[0]
		d1.ID = "detail_1"
		d1.Archetype = ArchetypeLayeredFlow
		d1.Edges = slices.Clone(v0.Edges)
		d1.Edges[3].Verb = "Different Verb"
		d2 := m.Views[0]
		d2.ID = "detail_2"
		d2.Archetype = ArchetypeLayeredFlow
		d2.Edges = nil
		m.Views = []View{v0, d1, d2}
		_ = assertHasValidationCode(t, ValidateStructure(m, reg), ErrInconsistentCrossViewEdge)
	})

	t.Run("non-empty Subject fallbacks for whitespace excluded URI, empty container ID, empty view ID", func(t *testing.T) {
		m, _ := baseFixture()
		m.ExcludedResources[0].URI = "   "
		m.Containers[0].ID = ""
		m.Containers[0].ParentContainerID = "missing_parent"
		m.Views[0].ID = "  "
		m.Views[0].Title = ""
		err := ValidateStructure(m, reg)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("expected ValidationError, got %v", err)
		}
		for _, iss := range ve.Issues {
			if iss.Code == ErrInvalidExcludedResource || iss.Code == ErrUnknownParentContainer || iss.Code == ErrEmptyViewTitle {
				if strings.TrimSpace(iss.Subject) == "" {
					t.Errorf("issue %s had blank Subject: %+v", iss.Code, iss)
				}
			}
		}
	})
}

func TestValidatePlacementContainersExposureZoneAndHallucinatedFacts(t *testing.T) {
	reg := loadTestIcons(t)

	t.Run("EXPOSURE_ZONE inherits parent subnet container for placement check", func(t *testing.T) {
		uVPC := "//compute.googleapis.com/projects/p1/global/networks/vpc1"
		uSub1 := "//compute.googleapis.com/projects/p1/regions/europe-west1/subnetworks/sub1"
		uSub2 := "//compute.googleapis.com/projects/p1/regions/europe-west1/subnetworks/sub2"
		uSvc := "//run.googleapis.com/projects/p1/locations/europe-west1/services/api"
		facts := &extract.FactsFile{
			SchemaVersion: extract.FactsSchemaVersion,
			Scopes:        []string{"projects/p1"},
			Resources: []extract.FactResource{
				{URI: uVPC, AssetType: "compute.googleapis.com/Network", ProjectID: "p1", DisplayName: "vpc1"},
				{URI: uSub1, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1", DisplayName: "sub1", ParentURI: uVPC},
				{URI: uSub2, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1", DisplayName: "sub2", ParentURI: uVPC},
				{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1", DisplayName: "api", ParentURI: uSub2},
			},
		}
		m := &Manifest{
			SchemaVersion: SchemaVersion,
			Components: []Component{{
				ID: "api", Title: "api", IconKey: "cloud_run", ComponentKind: KindWorkload, ProjectID: "p1",
				BackedBy: []BackedResource{{URI: uSvc, AssetType: "run.googleapis.com/Service", ProjectID: "p1"}},
			}},
			Containers: []Container{
				{ID: "vpc_1", Title: "vpc1", Kind: ContainerVPC, BackedBy: []BackedResource{{URI: uVPC, AssetType: "compute.googleapis.com/Network", ProjectID: "p1"}}},
				{ID: "sub_1", Title: "sub1", Kind: ContainerSubnet, ParentContainerID: "vpc_1", BackedBy: []BackedResource{{URI: uSub1, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1"}}},
				{ID: "sub_2", Title: "sub2", Kind: ContainerSubnet, ParentContainerID: "vpc_1", BackedBy: []BackedResource{{URI: uSub2, AssetType: "compute.googleapis.com/Subnetwork", ProjectID: "p1"}}},
				{ID: "zone_sub1", Title: "Private Workloads", Kind: ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "sub_1"},
				{ID: "zone_sub2", Title: "Private Workloads", Kind: ContainerExposureZone, Exposure: "PRIVATE", ParentContainerID: "sub_2"},
			},
			Views: []View{{
				ID: SystemIndexViewID, Title: "Overview", Archetype: ArchetypeLayeredFlow, AccentMode: AccentRuntime,
				ContainerIDs: []string{"vpc_1", "sub_1", "sub_2", "zone_sub1", "zone_sub2"},
				Placements:   []Placement{{ComponentID: "api", ContainerID: "zone_sub1", Column: 0}},
			}},
		}
		// api belongs to sub2, placed in zone_sub1 under sub1 -> must fail!
		_ = assertHasValidationCode(t, ValidateWithFacts(m, facts, reg), ErrPlacementContainerMismatch)

		// Moving api to zone_sub2 under sub2 -> must pass!
		m.Views[0].Placements[0].ContainerID = "zone_sub2"
		if err := ValidateWithFacts(m, facts, reg); err != nil {
			t.Fatalf("expected valid EXPOSURE_ZONE placement under matching subnet to pass: %v", err)
		}
	})

	t.Run("ValidateWithFacts detects hallucinated manifest resources", func(t *testing.T) {
		m, facts := baseFixture()
		m.ExcludedResources = append(m.ExcludedResources, ExcludedResource{
			URI: "//compute.googleapis.com/projects/acme-cicd/regions/europe-west1/addresses/ghost", AssetType: "compute.googleapis.com/Address", ProjectID: "acme-cicd", Reason: "ghost",
		})
		ve := assertHasValidationCode(t, ValidateWithFacts(m, facts, reg), ErrUnknownFactResource)
		if !strings.Contains(ve.Error(), "ghost") {
			t.Fatalf("expected ghost URI in ErrUnknownFactResource, got %v", ve)
		}
	})

	t.Run("unaccounted facts resource message mentions transversal_items", func(t *testing.T) {
		m, facts := baseFixture()
		facts.Resources = append(facts.Resources, extract.FactResource{
			URI: "//iam.googleapis.com/projects/acme-cicd/serviceAccounts/missing@acme.iam.gserviceaccount.com", AssetType: "iam.googleapis.com/ServiceAccount", ProjectID: "acme-cicd",
		})
		ve := assertHasValidationCode(t, ValidateWithFacts(m, facts, reg), ErrUnaccountedFactResource)
		if !strings.Contains(ve.Error(), "transversal_items[].backed_by") {
			t.Fatalf("expected transversal_items[].backed_by in message, got %v", ve)
		}
	})

	t.Run("backedURISet skips empty URI", func(t *testing.T) {
		got := backedURISet([]BackedResource{{URI: ""}, {URI: "//ok/1"}})
		if got[""] || !got["//ok/1"] || len(got) != 1 {
			t.Fatalf("backedURISet = %v, want only //ok/1", got)
		}
	})
}

func TestMarshalCanonicalSortTieBreakersForSemanticTagRetryAndStructuralEdges(t *testing.T) {
	mA := &Manifest{
		SchemaVersion: SchemaVersion,
		StructuralEdges: []StructuralEdge{
			{EdgeID: "e1", Kind: "CONFIG_REF", FromURI: "a", ToURI: "b", Reason: StructuralReasonStructuralLink, TargetID: "t2"},
			{EdgeID: "e1", Kind: "CONFIG_REF", FromURI: "a", ToURI: "b", Reason: StructuralReasonStructuralLink, TargetID: "t1"},
			{EdgeID: "e1", Kind: "CONFIG_REF", FromURI: "a", ToURI: "b", Reason: StructuralReasonContainerAttachment, TargetID: "t9"},
		},
		Views: []View{{
			ID: "v",
			Edges: []Edge{
				{From: "a", To: "b", Verb: "v", FlowKind: FlowRuntime, SemanticTag: SemanticTagTraffic, IsRetryOrDLQ: true, Provenance: ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
				{From: "a", To: "b", Verb: "v", FlowKind: FlowRuntime, SemanticTag: SemanticTagTraffic, IsRetryOrDLQ: false, Provenance: ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
				{From: "a", To: "b", Verb: "v", FlowKind: FlowRuntime, SemanticTag: SemanticTagAsync, IsRetryOrDLQ: true, Provenance: ProvenanceVerified, EvidenceEdgeIDs: []string{"e1"}},
			},
		}},
	}
	mB := CloneManifest(mA)
	slices.Reverse(mB.StructuralEdges)
	slices.Reverse(mB.Views[0].Edges)

	bA, err := Marshal(mA)
	if err != nil {
		t.Fatal(err)
	}
	bB, err := Marshal(mB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bA, bB) {
		t.Fatalf("Marshal tie-breakers not deterministic:\n%s\nvs\n%s", bA, bB)
	}
}
