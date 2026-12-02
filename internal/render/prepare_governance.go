package render

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/manifest"
)

// PreparedTransversalGroup groups transversal items for the right-hand governance panel.
type PreparedTransversalGroup struct {
	Title string
	Items []PreparedTransversalItem
}

// PreparedTransversalItem holds display details for one transversal control-plane entry.
type PreparedTransversalItem struct {
	DisplayName string
	Meta        string
}

var transversalCategoryOrder = []struct {
	Key   string
	Title string
}{
	{Key: manifest.TransversalCategoryIAMSA, Title: "Identity & IAM"},
	{Key: manifest.TransversalCategoryKMS, Title: "Encryption (Cloud KMS)"},
	{Key: manifest.TransversalCategorySecret, Title: "Secrets (Secret Manager)"},
	{Key: manifest.TransversalCategoryFirewallArmor, Title: "Edge Security & Firewall"},
	{Key: manifest.TransversalCategoryNATRouter, Title: "Cloud Router & NAT"},
	{Key: manifest.TransversalCategoryVPCAccess, Title: "Serverless VPC Access"},
	{Key: manifest.TransversalCategoryObservability, Title: "Observability (Logging & Monitoring)"},
}

func buildTransversalGroups(
	items []manifest.TransversalItem,
	placedSet, activeContainers map[string]bool,
	compByID map[string]manifest.Component,
	contByID map[string]manifest.Container,
	isOverview bool,
) ([]PreparedTransversalGroup, int) {
	if len(items) == 0 {
		return nil, 0
	}

	byCat := make(map[string][]PreparedTransversalItem)
	total := 0
	for _, item := range items {
		if !isTransversalItemRelevant(item, placedSet, activeContainers, compByID, contByID, isOverview) {
			continue
		}
		cat := cmp.Or(item.Category, "OTHER")
		byCat[cat] = append(byCat[cat], formatTransversalItem(item))
		total++
	}
	return orderTransversalGroups(byCat), total
}

func isBroadGovernanceScope(kind manifest.ContainerKind) bool {
	return kind == manifest.ContainerProject || kind == manifest.ContainerFolder || kind == manifest.ContainerOrg
}

func isPassiveDatastoreIcon(iconKey string) bool {
	switch iconKey {
	case "bigquery", "cloud_storage", "firestore", "cloud_sql", "alloydb",
		"memorystore", "cloud_spanner", "cloud_bigtable", "filestore",
		"dataproc_metastore", "dataplex", "artifact_registry",
		"vertexai", "vertex_vector_search", "foundation_model", "vertex_search":
		return true
	default:
		return false
	}
}

func isActiveGovernanceTarget(nid string, compByID map[string]manifest.Component) bool {
	c, ok := compByID[nid]
	if !ok {
		return true
	}
	switch c.ComponentKind {
	case manifest.KindWorkload, manifest.KindPipeline, manifest.KindMessaging, manifest.KindIngress:
		return true
	case manifest.KindCohort:
		return !isPassiveDatastoreIcon(c.IconKey)
	default:
		return false
	}
}

func isTransversalItemRelevant(
	item manifest.TransversalItem,
	placedSet, activeContainers map[string]bool,
	compByID map[string]manifest.Component,
	contByID map[string]manifest.Container,
	isOverview bool,
) bool {
	if isOverview {
		return true
	}
	for _, nid := range item.AttachedNodeIDs {
		if !placedSet[nid] {
			continue
		}
		if item.Category == manifest.TransversalCategoryIAMSA && !isActiveGovernanceTarget(nid, compByID) {
			continue
		}
		return true
	}
	if item.OwnerContainerID != "" && activeContainers[item.OwnerContainerID] {
		if ct, ok := contByID[item.OwnerContainerID]; !ok || !isBroadGovernanceScope(ct.Kind) {
			return true
		}
	}
	return false
}

func formatTransversalItem(item manifest.TransversalItem) PreparedTransversalItem {
	name := cmp.Or(item.DisplayName, item.ID)
	var metaParts []string
	if item.ProjectID != "" {
		metaParts = append(metaParts, item.ProjectID)
	}
	if item.Detail != "" {
		metaParts = append(metaParts, item.Detail)
	}
	if len(item.Roles) > 0 {
		metaParts = append(metaParts, strings.Join(item.Roles, ", "))
	}
	if len(item.AttachedNodeIDs) > 0 {
		metaParts = append(metaParts, fmt.Sprintf("attached: %d", len(item.AttachedNodeIDs)))
	}
	return PreparedTransversalItem{
		DisplayName: name,
		Meta:        strings.Join(metaParts, " · "),
	}
}

func orderTransversalGroups(byCat map[string][]PreparedTransversalItem) []PreparedTransversalGroup {
	var groups []PreparedTransversalGroup
	seenCat := make(map[string]bool)
	for _, spec := range transversalCategoryOrder {
		seenCat[spec.Key] = true
		if list := byCat[spec.Key]; len(list) > 0 {
			groups = append(groups, PreparedTransversalGroup{
				Title: spec.Title,
				Items: list,
			})
		}
	}
	var extraCats []string
	for cat := range byCat {
		if !seenCat[cat] {
			extraCats = append(extraCats, cat)
		}
	}
	slices.Sort(extraCats)
	for _, cat := range extraCats {
		groups = append(groups, PreparedTransversalGroup{
			Title: strings.ReplaceAll(cat, "_", " "),
			Items: byCat[cat],
		})
	}
	return groups
}

func shortAssetTypeName(assetType string) (service, kind string) {
	idx := strings.LastIndex(assetType, "/")
	if idx < 0 {
		return "", assetType
	}
	host := assetType[:idx]
	kind = assetType[idx+1:]
	if dot := strings.Index(host, "."); dot > 0 {
		service = host[:dot]
	} else {
		service = host
	}
	return service, kind
}

func formatSuppressedSummary(counts map[string]int, totalOut *int) string {
	keys := make([]string, 0, len(counts))
	shortFreq := make(map[string]int, len(counts))
	total := 0
	for k, c := range counts {
		keys = append(keys, k)
		_, kind := shortAssetTypeName(k)
		shortFreq[kind]++
		total += c
	}
	slices.Sort(keys)
	*totalOut = total
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		svc, kind := shortAssetTypeName(k)
		label := kind
		if shortFreq[kind] > 1 && svc != "" {
			label = svc + "/" + kind
		}
		parts = append(parts, fmt.Sprintf("%s: %d", label, counts[k]))
	}
	return strings.Join(parts, ", ")
}
