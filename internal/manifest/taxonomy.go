package manifest

import (
	"maps"
	"slices"
)

// Canonical TransversalItem.Category values.
const (
	TransversalCategoryIAMSA         = "IAM_SA"
	TransversalCategoryKMS           = "KMS"
	TransversalCategorySecret        = "SECRET"
	TransversalCategoryFirewallArmor = "FIREWALL_ARMOR"
	TransversalCategoryNATRouter     = "NAT_ROUTER"
	TransversalCategoryVPCAccess     = "VPC_ACCESS"
	TransversalCategoryObservability = "OBSERVABILITY"
)

var canonicalTransversalCategories = []string{
	TransversalCategoryIAMSA,
	TransversalCategoryKMS,
	TransversalCategorySecret,
	TransversalCategoryFirewallArmor,
	TransversalCategoryNATRouter,
	TransversalCategoryVPCAccess,
	TransversalCategoryObservability,
}

var validTransversalCategories = map[string]bool{
	TransversalCategoryIAMSA:         true,
	TransversalCategoryKMS:           true,
	TransversalCategorySecret:        true,
	TransversalCategoryFirewallArmor: true,
	TransversalCategoryNATRouter:     true,
	TransversalCategoryVPCAccess:     true,
	TransversalCategoryObservability: true,
}

// IsValidTransversalCategory reports whether category is a supported TransversalItem.Category value.
func IsValidTransversalCategory(category string) bool {
	return validTransversalCategories[category]
}

// CanonicalTransversalCategories returns the ordered list of supported TransversalItem.Category values.
func CanonicalTransversalCategories() []string {
	return slices.Clone(canonicalTransversalCategories)
}

// Canonical StructuralEdge.Reason values.
const (
	StructuralReasonIntraComponentFold      = "intra_component_fold"
	StructuralReasonOneToOnePlumbingFold    = "1to1_plumbing_fold"
	StructuralReasonContainerAttachment     = "container_attachment"
	StructuralReasonStructuralLink          = "structural_link"
	StructuralReasonPSAContainerBoundary    = "psa_container_boundary"
	StructuralReasonVPCPeering              = "vpc_peering"
	StructuralReasonVPCPeeringContainerLink = "vpc_peering_container_link"
	StructuralReasonHeuristicCorrelation    = "heuristic_correlation"
)

var validStructuralEdgeReasons = map[string]bool{
	StructuralReasonOneToOnePlumbingFold:    true,
	StructuralReasonIntraComponentFold:      true,
	StructuralReasonPSAContainerBoundary:    true,
	StructuralReasonVPCPeering:              true,
	StructuralReasonVPCPeeringContainerLink: true,
	StructuralReasonContainerAttachment:     true,
	StructuralReasonHeuristicCorrelation:    true,
	StructuralReasonStructuralLink:          true,
}

// IsValidStructuralEdgeReason reports whether reason is a supported StructuralEdge.Reason value.
func IsValidStructuralEdgeReason(reason string) bool {
	return validStructuralEdgeReasons[reason]
}

// Canonical Edge.SemanticTag values.
const (
	SemanticTagIngress = "ingress"
	SemanticTagTraffic = "traffic"
	SemanticTagData    = "data"
	SemanticTagAsync   = "async"
	SemanticTagRetry   = "retry"
	SemanticTagDLQ     = "dlq"
	SemanticTagCICD    = "cicd"
	SemanticTagPeering = "peering"
	SemanticTagHybrid  = "hybrid"
)

var canonicalSemanticTags = []string{
	SemanticTagIngress,
	SemanticTagTraffic,
	SemanticTagData,
	SemanticTagAsync,
	SemanticTagRetry,
	SemanticTagDLQ,
	SemanticTagCICD,
	SemanticTagPeering,
	SemanticTagHybrid,
}

var validSemanticTags = map[string]bool{
	SemanticTagIngress: true,
	SemanticTagTraffic: true,
	SemanticTagData:    true,
	SemanticTagAsync:   true,
	SemanticTagRetry:   true,
	SemanticTagDLQ:     true,
	SemanticTagCICD:    true,
	SemanticTagPeering: true,
	SemanticTagHybrid:  true,
}

// IsValidSemanticTag reports whether tag is a supported Edge.SemanticTag value.
func IsValidSemanticTag(tag string) bool {
	return validSemanticTags[tag]
}

// CanonicalSemanticTags returns the ordered list of supported Edge.SemanticTag values.
func CanonicalSemanticTags() []string {
	return slices.Clone(canonicalSemanticTags)
}

// StructuralContainerAssetTypes lists the GCP asset types represented as structural Containers.
var StructuralContainerAssetTypes = map[string]bool{
	"compute.googleapis.com/Network":    true,
	"compute.googleapis.com/Subnetwork": true,
	"container.googleapis.com/Cluster":  true,
}

// IsStructuralContainerAssetType reports whether assetType is represented as a structural Container.
func IsStructuralContainerAssetType(assetType string) bool {
	return StructuralContainerAssetTypes[assetType]
}

type transversalAssetSpec struct {
	category   string
	accounting bool
}

// transversalAssetSpecs is the single source of truth for all 22 transversal GCP asset types:
// 5 core transversal accounting types (excluded from FactsPrimaryCount and required in
// UnrepresentedTransversalURIs) and 17 transversal-eligible primary types.
var transversalAssetSpecs = map[string]transversalAssetSpec{
	// 5 core governance/transversal accounting asset types.
	"iam.googleapis.com/ServiceAccount":     {category: TransversalCategoryIAMSA, accounting: true},
	"cloudkms.googleapis.com/CryptoKey":     {category: TransversalCategoryKMS, accounting: true},
	"secretmanager.googleapis.com/Secret":   {category: TransversalCategorySecret, accounting: true},
	"logging.googleapis.com/LogSink":        {category: TransversalCategoryObservability, accounting: true},
	"monitoring.googleapis.com/AlertPolicy": {category: TransversalCategoryObservability, accounting: true},

	// 17 transversal-eligible primary asset types.
	"iam.googleapis.com/Role":                         {category: TransversalCategoryIAMSA},
	"iam.googleapis.com/WorkloadIdentityPool":         {category: TransversalCategoryIAMSA},
	"iam.googleapis.com/WorkloadIdentityPoolProvider": {category: TransversalCategoryIAMSA},
	"identitytoolkit.googleapis.com/Config":           {category: TransversalCategoryIAMSA},
	"apikeys.googleapis.com/Key":                      {category: TransversalCategorySecret},
	"logging.googleapis.com/LogBucket":                {category: TransversalCategoryObservability},
	"monitoring.googleapis.com/NotificationChannel":   {category: TransversalCategoryObservability},
	"monitoring.googleapis.com/UptimeCheckConfig":     {category: TransversalCategoryObservability},
	"compute.googleapis.com/Router":                   {category: TransversalCategoryNATRouter},
	"compute.googleapis.com/Firewall":                 {category: TransversalCategoryFirewallArmor},
	"compute.googleapis.com/Policy":                   {category: TransversalCategoryFirewallArmor},
	"compute.googleapis.com/SecurityPolicy":           {category: TransversalCategoryFirewallArmor},
	"compute.googleapis.com/Route":                    {category: TransversalCategoryFirewallArmor},
	"modelarmor.googleapis.com/Template":              {category: TransversalCategoryFirewallArmor},
	"dlp.googleapis.com/InspectTemplate":              {category: TransversalCategoryFirewallArmor},
	"dlp.googleapis.com/DeidentifyTemplate":           {category: TransversalCategoryFirewallArmor},
	"vpcaccess.googleapis.com/Connector":              {category: TransversalCategoryVPCAccess},
}

// TransversalAssetCategory returns the canonical transversal category for assetType, if any.
func TransversalAssetCategory(assetType string) (string, bool) {
	spec, ok := transversalAssetSpecs[assetType]
	return spec.category, ok
}

// IsTransversalAssetType reports whether assetType belongs to the transversal asset taxonomy.
func IsTransversalAssetType(assetType string) bool {
	_, ok := transversalAssetSpecs[assetType]
	return ok
}

// IsTransversalAccountingAssetType reports whether assetType is one of the 5 core governance
// asset types tracked in UnrepresentedTransversalURIs rather than FactsPrimaryCount.
func IsTransversalAccountingAssetType(assetType string) bool {
	return transversalAssetSpecs[assetType].accounting
}

// IsTransversalEligiblePrimaryAssetType reports whether assetType is a primary asset type that
// may be represented in TransversalItems instead of Components.
func IsTransversalEligiblePrimaryAssetType(assetType string) bool {
	spec, ok := transversalAssetSpecs[assetType]
	return ok && !spec.accounting
}

var statefulDatastoreAssetTypes = map[string]bool{
	"sqladmin.googleapis.com/Instance":             true,
	"alloydb.googleapis.com/Cluster":               true,
	"alloydb.googleapis.com/Instance":              true,
	"spanner.googleapis.com/Instance":              true,
	"spanner.googleapis.com/Database":              true,
	"bigtableadmin.googleapis.com/Instance":        true,
	"firestore.googleapis.com/Database":            true,
	"redis.googleapis.com/Instance":                true,
	"redis.googleapis.com/Cluster":                 true,
	"memcache.googleapis.com/Instance":             true,
	"storage.googleapis.com/Bucket":                true,
	"bigquery.googleapis.com/Dataset":              true,
	"artifactregistry.googleapis.com/Repository":   true,
	"file.googleapis.com/Instance":                 true,
	"pubsub.googleapis.com/Topic":                  true,
	"dataplex.googleapis.com/Lake":                 true,
	"metastore.googleapis.com/Service":             true,
	"aiplatform.googleapis.com/FeatureOnlineStore": true,
	"aiplatform.googleapis.com/IndexEndpoint":      true,
	"aiplatform.googleapis.com/PublisherModel":     true,
	"discoveryengine.googleapis.com/DataStore":     true,
}

// IsStatefulDatastoreAssetType reports whether assetType is a stateful datastore that must be
// diagrammed in a homogeneous Component rather than excluded or hidden in TransversalItems.
func IsStatefulDatastoreAssetType(assetType string) bool {
	return statefulDatastoreAssetTypes[assetType]
}

// CloneManifest returns a deep copy of m, or nil when m is nil.
func CloneManifest(m *Manifest) *Manifest {
	if m == nil {
		return nil
	}
	out := &Manifest{
		SchemaVersion: m.SchemaVersion,
		Metadata: Metadata{
			GeneratedAt: m.Metadata.GeneratedAt,
			Scopes:      slices.Clone(m.Metadata.Scopes),
		},
		StructuralEdges:          slices.Clone(m.StructuralEdges),
		SuppressedPlumbingCounts: maps.Clone(m.SuppressedPlumbingCounts),
		ExcludedResources:        slices.Clone(m.ExcludedResources),
		RejectedEdges:            slices.Clone(m.RejectedEdges),
		AcknowledgedEdges:        slices.Clone(m.AcknowledgedEdges),
	}
	out.Components = cloneComponents(m.Components)
	out.Containers = cloneContainers(m.Containers)
	out.TransversalItems = cloneTransversalItems(m.TransversalItems)
	out.Views = cloneViews(m.Views)
	return out
}

func cloneComponents(in []Component) []Component {
	if in == nil {
		return nil
	}
	out := make([]Component, len(in))
	for i, c := range in {
		cc := c
		cc.BackedBy = slices.Clone(c.BackedBy)
		cc.Members = slices.Clone(c.Members)
		cc.Badges = slices.Clone(c.Badges)
		cc.FoldedEdgeIDs = slices.Clone(c.FoldedEdgeIDs)
		cc.InlineMeta = slices.Clone(c.InlineMeta)
		out[i] = cc
	}
	return out
}

func cloneContainers(in []Container) []Container {
	if in == nil {
		return nil
	}
	out := make([]Container, len(in))
	for i, ct := range in {
		ctc := ct
		ctc.Badges = slices.Clone(ct.Badges)
		ctc.FoldedEdgeIDs = slices.Clone(ct.FoldedEdgeIDs)
		ctc.BackedBy = slices.Clone(ct.BackedBy)
		out[i] = ctc
	}
	return out
}

func cloneTransversalItems(in []TransversalItem) []TransversalItem {
	if in == nil {
		return nil
	}
	out := make([]TransversalItem, len(in))
	for i, ti := range in {
		tic := ti
		tic.AttachedNodeIDs = slices.Clone(ti.AttachedNodeIDs)
		tic.BackedBy = slices.Clone(ti.BackedBy)
		tic.BackedEdgeIDs = slices.Clone(ti.BackedEdgeIDs)
		tic.Roles = slices.Clone(ti.Roles)
		out[i] = tic
	}
	return out
}

func cloneViews(in []View) []View {
	if in == nil {
		return nil
	}
	out := make([]View, len(in))
	for i, v := range in {
		vc := v
		vc.ContainerIDs = slices.Clone(v.ContainerIDs)
		if v.Placements != nil {
			vc.Placements = make([]Placement, len(v.Placements))
			for pi, p := range v.Placements {
				pc := p
				pc.OffPageRefs = slices.Clone(p.OffPageRefs)
				vc.Placements[pi] = pc
			}
		}
		if v.Edges != nil {
			vc.Edges = make([]Edge, len(v.Edges))
			for ei, e := range v.Edges {
				ec := e
				ec.EvidenceEdgeIDs = slices.Clone(e.EvidenceEdgeIDs)
				vc.Edges[ei] = ec
			}
		}
		out[i] = vc
	}
	return out
}

// ForEachAccountedURI invokes fn for every non-empty resource URI accounted across
// components[].backed_by, containers[].backed_by, transversal_items[].backed_by,
// and excluded_resources.
func ForEachAccountedURI(m *Manifest, fn func(uri string)) {
	if m == nil || fn == nil {
		return
	}
	forEachAccountedURI(m, func(uri, _ string) {
		fn(uri)
	})
}

// ContainerParentMap returns a map from each non-empty Container.ID to its ParentContainerID.
func ContainerParentMap(containers []Container) map[string]string {
	parentOf := make(map[string]string, len(containers))
	for _, ct := range containers {
		if ct.ID != "" && ct.ParentContainerID != "" {
			parentOf[ct.ID] = ct.ParentContainerID
		}
	}
	return parentOf
}

// WalkContainerAncestors visits cid followed by each ancestor ID in parentOf until reaching an
// empty ID, detecting a cycle, or fn returning false.
func WalkContainerAncestors(cid string, parentOf map[string]string, fn func(id string) bool) {
	if cid == "" || fn == nil {
		return
	}
	seen := make(map[string]bool)
	for cur := cid; cur != "" && !seen[cur]; cur = parentOf[cur] {
		seen[cur] = true
		if !fn(cur) {
			return
		}
	}
}
