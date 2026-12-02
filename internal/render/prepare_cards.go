package render

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

// PreparedCard holds resolved display fields for a rendered component card.
type PreparedCard struct {
	ComponentID    string
	Title          string
	Subtitle       string
	IconKey        string
	RoleTag        string
	Wide           bool
	ExtraWide      bool
	TopoRank       int
	SubRank        int
	PlacementOrder int
	RawName        string
	Members        []string
	Badges         []manifest.ComponentBadge
	InlineMeta     []manifest.InlineMeta
	OffPageRefs    []manifest.OffPageRef
}

var iconKeyDisambiguators = map[string]string{
	"artifact_registry":        "Registry",
	"cloud_tasks":              "Queue",
	"pubsub":                   "Topic",
	"cloud_storage":            "Bucket",
	"bigquery":                 "Dataset",
	"firestore":                "Firestore",
	"data_transfer":            "Transfer",
	"cloud_scheduler":          "Scheduler",
	"cloud_build":              "Build",
	"cloud_deploy":             "Pipeline",
	"workflows":                "Workflow",
	"eventarc":                 "Trigger",
	"managed_kafka":            "Kafka",
	"dataflow":                 "Dataflow",
	"datastream":               "Stream",
	"cloud_composer":           "Composer",
	"dataproc":                 "Dataproc",
	"dataform":                 "Dataform",
	"cloud_data_fusion":        "Data Fusion",
	"looker":                   "Looker",
	"cloud_sql":                "SQL",
	"alloydb":                  "AlloyDB",
	"memorystore":              "Redis",
	"cloud_spanner":            "Spanner",
	"cloud_bigtable":           "Bigtable",
	"filestore":                "Filestore",
	"cloud_run":                "Cloud Run",
	"cloud_functions":          "Function",
	"k8s_workload":             "Workload",
	"google_kubernetes_engine": "GKE",
	"compute_engine":           "VM",
	"app_engine":               "App Engine",
	"batch":                    "Batch",
	"api_gateway":              "Gateway",
	"apigee_api_platform":      "Apigee",
	"cloud_load_balancing":     "LB",
	"cloud_dns":                "DNS",
	"cloud_vpn":                "VPN",
	"cloud_router":             "Router",
	"private_service_connect":  "PSC",
	"vertex_agent_engine":      "Agent",
	"vertexai":                 "Vertex AI",
	"vertex_search":            "Search",
	"vertex_vector_search":     "Vector Search",
	"foundation_model":         "Model",
	"dialogflow":               "Dialogflow",
	"document_ai":              "Document AI",
}

func cardTitleDisambiguator(c manifest.Component) string {
	if s, ok := iconKeyDisambiguators[c.IconKey]; ok {
		return s
	}
	switch c.ComponentKind {
	case manifest.KindIngress:
		return "Ingress"
	case manifest.KindWorkload:
		return "Workload"
	case manifest.KindPipeline:
		return "Pipeline"
	case manifest.KindMessaging:
		return "Messaging"
	case manifest.KindDatastore:
		return "Store"
	case manifest.KindCohort:
		return "Cohort"
	case manifest.KindExternalCaller, manifest.KindExternalTarget:
		return "External"
	default:
		return ""
	}
}

func disambiguateViewCardTitles(
	directCardsByCont map[string][]PreparedCard,
	uncontainedCards []PreparedCard,
	compByID map[string]manifest.Component,
) map[string]string {
	var all []*PreparedCard
	for cid := range directCardsByCont {
		cards := directCardsByCont[cid]
		for i := range cards {
			all = append(all, &cards[i])
		}
	}
	for i := range uncontainedCards {
		all = append(all, &uncontainedCards[i])
	}

	byTitle := make(map[string][]*PreparedCard, len(all))
	for _, card := range all {
		if key := strings.ToLower(strings.TrimSpace(card.Title)); key != "" {
			byTitle[key] = append(byTitle[key], card)
		}
	}
	for _, group := range byTitle {
		if len(group) >= 2 {
			disambiguateTitleGroup(group, compByID)
		}
	}

	titles := make(map[string]string, len(all))
	for _, card := range all {
		titles[card.ComponentID] = card.Title
	}
	return titles
}

func disambiguateTitleGroup(group []*PreparedCard, compByID map[string]manifest.Component) {
	workloadCount := 0
	for _, card := range group {
		if compByID[card.ComponentID].ComponentKind == manifest.KindWorkload {
			workloadCount++
		}
	}
	for _, card := range group {
		comp, ok := compByID[card.ComponentID]
		if !ok || (workloadCount == 1 && comp.ComponentKind == manifest.KindWorkload) {
			continue
		}
		suffix := cardTitleDisambiguator(comp)
		if suffix == "" {
			continue
		}
		tag := " (" + suffix + ")"
		if !strings.HasSuffix(strings.ToLower(card.Title), strings.ToLower(tag)) {
			card.Title += tag
			card.Wide = isCardWide(card.Title, card.RawName, card.Members, card.Badges)
			card.ExtraWide = isCardExtraWide(card.Title, card.RawName)
		}
	}
}

func sortCardsByRank(cards []PreparedCard) []PreparedCard {
	sorted := slices.Clone(cards)
	slices.SortStableFunc(sorted, func(a, b PreparedCard) int {
		return cmp.Or(
			cmp.Compare(a.TopoRank, b.TopoRank),
			cmp.Compare(a.SubRank, b.SubRank),
			cmp.Compare(a.PlacementOrder, b.PlacementOrder),
			cmp.Compare(a.Title, b.Title),
			cmp.Compare(a.ComponentID, b.ComponentID),
		)
	})
	return sorted
}

func chunkSortedCardsByRank(sorted []PreparedCard, maxCardsPerLane int) []PreparedLane {
	var lanes []PreparedLane
	for i := 0; i < len(sorted); {
		rank := sorted[i].TopoRank
		j := i + 1
		for j < len(sorted) && sorted[j].TopoRank == rank {
			j++
		}
		group := sorted[i:j]
		for start := 0; start < len(group); start += maxCardsPerLane {
			end := min(len(group), start+maxCardsPerLane)
			lanes = append(lanes, PreparedLane{
				Cards: group[start:end],
			})
		}
		i = j
	}
	return lanes
}

func groupLeafContainerLanes(cards []PreparedCard, maxCardsPerLane int, connectedIDs map[string]bool, allowOrphanShelf bool) ([]PreparedLane, []PreparedCard) {
	if len(cards) == 0 {
		return nil, nil
	}
	if allowOrphanShelf {
		var connected, disconnected []PreparedCard
		for _, c := range cards {
			if connectedIDs[c.ComponentID] {
				connected = append(connected, c)
			} else {
				disconnected = append(disconnected, c)
			}
		}
		if len(connected) > 0 && len(disconnected) > 0 {
			return groupCardsIntoLanes(connected, maxCardsPerLane), sortCardsByRank(disconnected)
		}
	}
	return groupCardsIntoLanes(cards, maxCardsPerLane), nil
}

func groupCardsIntoLanes(cards []PreparedCard, maxCardsPerLane int) []PreparedLane {
	if len(cards) == 0 {
		return nil
	}
	return chunkSortedCardsByRank(sortCardsByRank(cards), maxCardsPerLane)
}

func resolvedPlacementColumn(p manifest.Placement, c manifest.Component, hasComp bool) int {
	if p.Column == 0 && hasComp && c.TopoRank > 0 {
		return c.TopoRank
	}
	return p.Column
}

func (dp *docPreparer) resolveCard(viewID string, p manifest.Placement, placementIdx int, singleProject bool) PreparedCard {
	if c, ok := dp.compByID[p.ComponentID]; ok {
		return resolveComponentCardForView(c, p, placementIdx, singleProject)
	}
	if viewID == manifest.SystemIndexViewID {
		if dv, ok := dp.detailByID[p.ComponentID]; ok {
			return resolveDetailViewCard(dv, p, placementIdx, dp.reg)
		}
	}
	return PreparedCard{
		ComponentID:    p.ComponentID,
		Title:          p.ComponentID,
		IconKey:        "family_compute",
		RoleTag:        "compute",
		TopoRank:       p.Column,
		PlacementOrder: placementIdx,
		OffPageRefs:    slices.Clone(p.OffPageRefs),
	}
}

func resolveComponentCardForView(c manifest.Component, p manifest.Placement, placementIdx int, singleProject bool) PreparedCard {
	rank := resolvedPlacementColumn(p, c, true)
	members := slices.Clone(c.Members)
	rawName := ""
	if len(members) == 1 && members[0] != "" && members[0] != c.Title {
		rawName = members[0]
	}
	badges := appendProjectBadge(slices.Clone(c.Badges), c.ProjectID, c.ServiceProjectID, singleProject)
	inlineMeta := slices.Clone(c.InlineMeta)
	if c.ComponentKind == manifest.KindCohort && len(members) > 1 {
		inlineMeta = slices.DeleteFunc(inlineMeta, func(m manifest.InlineMeta) bool {
			return strings.EqualFold(strings.TrimSpace(m.Label), "Members")
		})
	}
	sub := strings.Join(slices.Compact(strings.Fields(c.Subtitle)), " ")
	return PreparedCard{
		ComponentID:    c.ID,
		Title:          c.Title,
		Subtitle:       sub,
		IconKey:        c.IconKey,
		RoleTag:        deriveRoleTag(c),
		Wide:           isCardWide(c.Title, rawName, members, badges),
		ExtraWide:      isCardExtraWide(c.Title, rawName),
		TopoRank:       rank,
		SubRank:        c.SubRank,
		PlacementOrder: placementIdx,
		RawName:        rawName,
		Members:        members,
		Badges:         badges,
		InlineMeta:     inlineMeta,
		OffPageRefs:    slices.Clone(p.OffPageRefs),
	}
}

func appendProjectBadge(badges []manifest.ComponentBadge, projectID, serviceProjectID string, singleProject bool) []manifest.ComponentBadge {
	if singleProject && projectID != "" {
		badges = slices.DeleteFunc(badges, func(b manifest.ComponentBadge) bool {
			return b.Kind == "project" && b.Label == projectID
		})
	}
	if serviceProjectID == "" || (singleProject && serviceProjectID == projectID) {
		return badges
	}
	for _, b := range badges {
		if b.Kind == "project" && b.Label == serviceProjectID {
			return badges
		}
	}
	return append(badges, manifest.ComponentBadge{Kind: "project", Label: serviceProjectID})
}

const maxNarrowNBChunkRunes = 16

// splitShortTailToken splits tok before its penultimate '-'/'_' separator when tok ends with a
// 1..3-rune suffix. Shared by HTML <span class="nb"> wrapping and card widening so no token
// falls into a wrap/widen dead zone.
func splitShortTailToken(tok string) (prefix, nbChunk string, ok bool) {
	sep := strings.LastIndexAny(tok, "-_")
	if sep <= 0 {
		return "", "", false
	}
	tailLen := utf8.RuneCountInString(tok[sep+1:])
	if tailLen < 1 || tailLen > 3 {
		return "", "", false
	}
	prevSep := strings.LastIndexAny(tok[:sep], "-_")
	nbStart := prevSep + 1
	return tok[:nbStart], tok[nbStart:], true
}

func isCardWide(title, rawName string, members []string, badges []manifest.ComponentBadge) bool {
	if utf8.RuneCountInString(title) >= 34 || utf8.RuneCountInString(rawName) >= 34 ||
		len(members) >= 5 || len(badges) >= 5 ||
		hasLongStemWithShortTail(title) || hasLongStemWithShortTail(rawName) {
		return true
	}
	for _, m := range members {
		if utf8.RuneCountInString(m) >= 34 {
			return true
		}
	}
	return false
}

func hasLongStemWithShortTail(s string) bool {
	for _, tok := range strings.Fields(s) {
		if _, nbChunk, ok := splitShortTailToken(tok); ok && utf8.RuneCountInString(nbChunk) > maxNarrowNBChunkRunes {
			return true
		}
	}
	return false
}

func maxTokenLen(s string) int {
	maxL := 0
	for _, tok := range strings.Fields(s) {
		if n := utf8.RuneCountInString(tok); n > maxL {
			maxL = n
		}
	}
	return maxL
}

func isCardExtraWide(title, rawName string) bool {
	return maxTokenLen(title) >= 36 || maxTokenLen(rawName) >= 36
}

func resolveDetailViewCard(dv manifest.View, p manifest.Placement, placementIdx int, reg *icons.Registry) PreparedCard {
	sub := dv.Subtitle
	if sub == "" {
		sub = fmt.Sprintf("%d components · %s", len(dv.Placements), dv.Archetype)
	}
	return PreparedCard{
		ComponentID:    dv.ID,
		Title:          dv.Title,
		Subtitle:       sub,
		IconKey:        systemIndexViewIcon(dv, reg),
		RoleTag:        "compute",
		TopoRank:       p.Column,
		PlacementOrder: placementIdx,
		InlineMeta: []manifest.InlineMeta{
			{Label: "Archetype", Value: string(dv.Archetype)},
			{Label: "Blocks", Value: fmt.Sprintf("%d", len(dv.Placements))},
		},
		OffPageRefs: slices.Clone(p.OffPageRefs),
	}
}

func deriveRoleTag(c manifest.Component) string {
	low := strings.ToLower(c.ID + " " + c.Title)
	if strings.Contains(low, "dlq") || strings.Contains(low, "dead_letter") || strings.Contains(low, "dead-letter") {
		return "dlq"
	}
	if strings.Contains(low, "replay") || strings.Contains(low, "reprocessor") || strings.Contains(low, "remediation") {
		return "retry"
	}
	switch c.IconKey {
	case "cloud_vpn", "cloud_interconnect", "network_connectivity_center", "cloud_router":
		return "hybrid"
	case "vertexai", "vertex_agent_engine", "vertex_search", "foundation_model", "vertex_vector_search",
		"dialogflow", "document_ai":
		return "ai"
	case "cloud_build", "cloud_deploy", "artifact_registry":
		return "cicd"
	case "pubsub", "eventarc", "cloud_tasks", "workflows", "cloud_scheduler", "managed_kafka":
		return "async"
	case "dataflow", "datastream", "cloud_composer", "dataproc", "dataplex", "dataform",
		"cloud_data_fusion", "looker", "bigquery", "cloud_storage", "firestore", "cloud_sql",
		"alloydb", "memorystore", "cloud_spanner", "cloud_bigtable", "filestore",
		"dataproc_metastore", "data_transfer":
		return "data"
	}
	switch c.ComponentKind {
	case manifest.KindExternalCaller:
		return "external_caller"
	case manifest.KindExternalTarget:
		return "external_target"
	case manifest.KindIngress:
		return "ingress"
	case manifest.KindMessaging:
		return "async"
	case manifest.KindDatastore:
		return "data"
	case manifest.KindPipeline:
		return "cicd"
	default:
		return "compute"
	}
}

func systemIndexViewIcon(dv manifest.View, reg *icons.Registry) string {
	var candidates []string
	switch dv.Archetype {
	case manifest.ArchetypeStagePipeline:
		candidates = []string{"cloud_build", "family_integration", "family_compute"}
	case manifest.ArchetypeHubSpoke:
		candidates = []string{"virtual_private_cloud", "family_network", "family_compute"}
	default:
		if dv.AccentMode == manifest.AccentCICD {
			candidates = []string{"cloud_build", "family_compute"}
		} else {
			candidates = []string{"google_kubernetes_engine", "family_compute"}
		}
	}
	for _, k := range candidates {
		if reg.Has(k) {
			return k
		}
	}
	return candidates[len(candidates)-1]
}
