package synth

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/manifest"
)

func partitionDetailViewNodes(
	targetViews int,
	orderedNodes []skeletonNode,
	nodeByID map[string]skeletonNode,
	allEdges []manifest.Edge,
	llmBySlot map[string]annotationDetailView,
) ([][]string, []bool) {
	adj := buildFlowAdjacency(orderedNodes, allEdges)
	fallbackSlices := computeVerticalFlowPartitions(targetViews, orderedNodes, nodeByID, allEdges, adj)

	allFallback := make([]bool, targetViews)
	for i := range allFallback {
		allFallback[i] = true
	}

	fallbackSlot := make(map[string]int, len(orderedNodes))
	for i, slice := range fallbackSlices {
		for _, nid := range slice {
			if _, seen := fallbackSlot[nid]; !seen {
				fallbackSlot[nid] = i
			}
		}
	}

	pickedByView := make([][]string, targetViews)
	usedFallback := make([]bool, targetViews)
	assigned := make(map[string]bool, len(orderedNodes))
	llmPopulatedSlots := 0
	for i := range targetViews {
		slotID := fmt.Sprintf("view_%d", i+1)
		picked := filterValidNodeIDs(llmBySlot[slotID].NodeIDs, nodeByID)
		if len(picked) >= 2 {
			llmPopulatedSlots++
		} else {
			usedFallback[i] = true
			picked = slices.Clone(fallbackSlices[i])
		}
		pickedByView[i] = picked
		for _, nid := range picked {
			assigned[nid] = true
		}
	}

	if llmPopulatedSlots == 0 {
		// fallbackSlices already ran bridgeSharedHubsForViews once; return directly without double-bridging.
		return fallbackSlices, allFallback
	}

	assignRemainingNodesByFlowAffinity(pickedByView, orderedNodes, assigned, adj, fallbackSlot)
	bridgeSharedHubsForViews(pickedByView, orderedNodes, allEdges)

	if hasAvoidableZeroEdgeView(pickedByView, fallbackSlices, allEdges) {
		return fallbackSlices, allFallback
	}
	return pickedByView, usedFallback
}

func hasAvoidableZeroEdgeView(candidate, fallback [][]string, allEdges []manifest.Edge) bool {
	candNonZero := countViewsWithEdges(candidate, allEdges)
	fbNonZero := countViewsWithEdges(fallback, allEdges)
	return candNonZero < fbNonZero && candNonZero < len(candidate)
}

func countViewsWithEdges(views [][]string, allEdges []manifest.Edge) int {
	n := 0
	for _, picked := range views {
		if len(collectDetailViewEdges(picked, allEdges)) > 0 {
			n++
		}
	}
	return n
}

func assignRemainingNodesByFlowAffinity(
	pickedByView [][]string,
	orderedNodes []skeletonNode,
	assigned map[string]bool,
	adj map[string][]string,
	fallbackSlot map[string]int,
) {
	for _, n := range orderedNodes {
		if assigned[n.ID] {
			continue
		}
		bestSlot := bestAffinitySlot(n.ID, pickedByView, adj, fallbackSlot[n.ID])
		pickedByView[bestSlot] = append(pickedByView[bestSlot], n.ID)
		assigned[n.ID] = true
	}
}

func bestAffinitySlot(nid string, pickedByView [][]string, adj map[string][]string, defaultSlot int) int {
	neighbors := adj[nid]
	if len(neighbors) == 0 {
		return defaultSlot
	}
	bestSlot := defaultSlot
	bestHits := -1
	for i, viewNodes := range pickedByView {
		hits := countSharedMembers(neighbors, viewNodes)
		if hits > bestHits || (hits == bestHits && hits > 0 && len(viewNodes) < len(pickedByView[bestSlot])) {
			bestHits = hits
			bestSlot = i
		}
	}
	if bestHits <= 0 {
		return defaultSlot
	}
	return bestSlot
}

func countSharedMembers(sortedA, listB []string) int {
	count := 0
	for _, id := range listB {
		if _, ok := slices.BinarySearch(sortedA, id); ok {
			count++
		}
	}
	return count
}

func buildFlowAdjacency(orderedNodes []skeletonNode, allEdges []manifest.Edge) map[string][]string {
	valid := make(map[string]bool, len(orderedNodes))
	adj := make(map[string][]string, len(orderedNodes))
	for _, n := range orderedNodes {
		valid[n.ID] = true
	}
	for _, e := range allEdges {
		if e.From == e.To || !valid[e.From] || !valid[e.To] {
			continue
		}
		adj[e.From] = append(adj[e.From], e.To)
		adj[e.To] = append(adj[e.To], e.From)
	}
	for id := range adj {
		slices.Sort(adj[id])
		adj[id] = slices.Compact(adj[id])
	}
	return adj
}

func computeVerticalFlowPartitions(
	targetViews int,
	orderedNodes []skeletonNode,
	nodeByID map[string]skeletonNode,
	allEdges []manifest.Edge,
	adj map[string][]string,
) [][]string {
	wccs, isolated := extractFlowWCCs(orderedNodes, adj)
	clusters := splitOversizedFlowClusters(wccs, targetViews, adj, nodeByID)
	views := packFlowClustersIntoViews(targetViews, clusters, adj)
	distributeIsolatedNodes(views, isolated, nodeByID)
	rebalanceUnderfilledViews(views)
	bridgeSharedHubsForViews(views, orderedNodes, allEdges)
	return views
}

func extractFlowWCCs(orderedNodes []skeletonNode, adj map[string][]string) ([][]string, []string) {
	visited := make(map[string]bool, len(orderedNodes))
	var wccs [][]string
	var isolated []string

	for _, n := range orderedNodes {
		if visited[n.ID] {
			continue
		}
		if len(adj[n.ID]) == 0 {
			visited[n.ID] = true
			isolated = append(isolated, n.ID)
			continue
		}
		var comp []string
		queue := []string{n.ID}
		visited[n.ID] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nb := range adj[cur] {
				if !visited[nb] {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		slices.Sort(comp)
		wccs = append(wccs, comp)
	}
	return wccs, isolated
}

func splitOversizedFlowClusters(
	wccs [][]string,
	targetViews int,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) [][]string {
	clusters := slices.Clone(wccs)
	connectedTotal := 0
	for _, c := range clusters {
		connectedTotal += len(c)
	}
	if connectedTotal == 0 {
		return nil
	}
	idealSize := max(4, (connectedTotal+targetViews-1)/targetViews)
	maxSize := idealSize + max(3, idealSize/2)

	for range targetViews * 4 {
		idx := largestSplittableClusterIdx(clusters)
		if idx < 0 {
			break
		}
		if len(clusters) >= targetViews && len(clusters[idx]) <= maxSize {
			break
		}
		left, right := bisectFlowCluster(clusters[idx], adj, nodeByID)
		if len(left) < 2 || len(right) < 2 {
			break
		}
		clusters[idx] = left
		clusters = append(clusters, right)
	}

	slices.SortFunc(clusters, func(a, b []string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a[0], b[0]))
	})
	return clusters
}

func largestSplittableClusterIdx(clusters [][]string) int {
	best := -1
	for i, c := range clusters {
		if len(c) < 4 {
			continue
		}
		if best < 0 || len(c) > len(clusters[best]) || (len(c) == len(clusters[best]) && c[0] < clusters[best][0]) {
			best = i
		}
	}
	return best
}

func bisectFlowCluster(
	cluster []string,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) ([]string, []string) {
	inCluster := make(map[string]bool, len(cluster))
	for _, id := range cluster {
		inCluster[id] = true
	}
	seedA := farthestClusterNode(cluster[0], inCluster, adj)
	seedB := farthestClusterNode(seedA, inCluster, adj)
	if seedA == seedB {
		mid := len(cluster) / 2
		return slices.Clone(cluster[:mid]), slices.Clone(cluster[mid:])
	}

	sideOf := map[string]int{seedA: 0, seedB: 1}
	sides := [2][]string{{seedA}, {seedB}}

	for len(sides[0])+len(sides[1]) < len(cluster) {
		turn := 0
		if len(sides[1]) < len(sides[0]) {
			turn = 1
		}
		next, ok := pickBestClusterNeighbor(turn, cluster, sideOf, adj, nodeByID)
		if !ok {
			turn = 1 - turn
			next, ok = pickBestClusterNeighbor(turn, cluster, sideOf, adj, nodeByID)
		}
		if !ok {
			break
		}
		sideOf[next] = turn
		sides[turn] = append(sides[turn], next)
	}

	for _, id := range cluster {
		if _, ok := sideOf[id]; !ok {
			turn := 0
			if len(sides[1]) < len(sides[0]) {
				turn = 1
			}
			sideOf[id] = turn
			sides[turn] = append(sides[turn], id)
		}
	}

	rebalanceStarBisection(&sides, inCluster, adj)
	slices.Sort(sides[0])
	slices.Sort(sides[1])
	return sides[0], sides[1]
}

func farthestClusterNode(start string, inCluster map[string]bool, adj map[string][]string) string {
	dist := map[string]int{start: 0}
	queue := []string{start}
	farthest := start
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if dist[cur] > dist[farthest] || (dist[cur] == dist[farthest] && cur < farthest) {
			farthest = cur
		}
		for _, nb := range adj[cur] {
			if inCluster[nb] {
				if _, seen := dist[nb]; !seen {
					dist[nb] = dist[cur] + 1
					queue = append(queue, nb)
				}
			}
		}
	}
	return farthest
}

func pickBestClusterNeighbor(
	side int,
	cluster []string,
	sideOf map[string]int,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) (string, bool) {
	bestID := ""
	bestLinks := 0
	bestCrossRank := 0
	bestSameProj := 0

	for _, cand := range cluster {
		if _, taken := sideOf[cand]; taken {
			continue
		}
		links, crossRank, sameProj := scoreSideNeighbor(cand, side, sideOf, adj, nodeByID)
		if links == 0 {
			continue
		}
		if bestID == "" ||
			cmp.Or(
				cmp.Compare(links, bestLinks),
				cmp.Compare(crossRank, bestCrossRank),
				cmp.Compare(sameProj, bestSameProj),
				cmp.Compare(bestID, cand),
			) > 0 {
			bestID = cand
			bestLinks = links
			bestCrossRank = crossRank
			bestSameProj = sameProj
		}
	}
	return bestID, bestID != ""
}

func scoreSideNeighbor(
	cand string,
	side int,
	sideOf map[string]int,
	adj map[string][]string,
	nodeByID map[string]skeletonNode,
) (links, crossRank, sameProj int) {
	cn := nodeByID[cand]
	for _, nb := range adj[cand] {
		s, ok := sideOf[nb]
		if !ok || s != side {
			continue
		}
		links++
		peer := nodeByID[nb]
		if peer.TopoRank != cn.TopoRank {
			crossRank = 1
		}
		if peer.ProjectID == cn.ProjectID {
			sameProj = 1
		}
	}
	return links, crossRank, sameProj
}

// rebalanceStarBisection handles hub-and-spoke clusters where one side captured the central cut-vertex
// and all spokes; moving leaf spokes balances the two halves so bridgeSharedHubsForViews can replicate
// the shared hub cleanly in both views.
func rebalanceStarBisection(sides *[2][]string, inCluster map[string]bool, adj map[string][]string) {
	big, small := 0, 1
	if len(sides[1]) > len(sides[0]) {
		big, small = 1, 0
	}
	total := len(sides[0]) + len(sides[1])
	if len(sides[small]) >= max(2, total/4) {
		return
	}
	target := total / 2
	var keep, move []string
	for i := len(sides[big]) - 1; i >= 0; i-- {
		id := sides[big][i]
		if len(sides[small])+len(move) < target && len(sides[big])-len(move) > 2 && clusterDegree(id, inCluster, adj) <= 1 {
			move = append(move, id)
		} else {
			keep = append(keep, id)
		}
	}
	sides[big] = keep
	sides[small] = append(sides[small], move...)
}

func clusterDegree(id string, inCluster map[string]bool, adj map[string][]string) int {
	deg := 0
	for _, nb := range adj[id] {
		if inCluster[nb] {
			deg++
		}
	}
	return deg
}

func packFlowClustersIntoViews(targetViews int, clusters [][]string, adj map[string][]string) [][]string {
	views := make([][]string, targetViews)
	for _, cl := range clusters {
		best := pickTargetViewForCluster(views, cl, adj)
		views[best] = append(views[best], cl...)
	}
	return views
}

func pickTargetViewForCluster(views [][]string, cluster []string, adj map[string][]string) int {
	for i, v := range views {
		if len(v) == 0 {
			return i
		}
	}
	bestIdx := 0
	bestScore := viewPackPenalty(views[0], cluster, adj)
	for i := 1; i < len(views); i++ {
		score := viewPackPenalty(views[i], cluster, adj)
		if score < bestScore || (score == bestScore && len(views[i]) < len(views[bestIdx])) {
			bestScore = score
			bestIdx = i
		}
	}
	return bestIdx
}

func viewPackPenalty(viewNodes, cluster []string, adj map[string][]string) int {
	crossEdges := 0
	for _, cid := range cluster {
		crossEdges += countSharedMembers(adj[cid], viewNodes)
	}
	return len(viewNodes) - 3*crossEdges
}

func distributeIsolatedNodes(views [][]string, isolated []string, nodeByID map[string]skeletonNode) {
	sortedIso := slices.Clone(isolated)
	slices.SortFunc(sortedIso, func(a, b string) int {
		na, nb := nodeByID[a], nodeByID[b]
		return cmp.Or(
			cmp.Compare(na.ProjectID, nb.ProjectID),
			cmp.Compare(na.RoleTag, nb.RoleTag),
			cmp.Compare(na.ID, nb.ID),
		)
	})
	for _, id := range sortedIso {
		smallest := 0
		for i := 1; i < len(views); i++ {
			if len(views[i]) < len(views[smallest]) {
				smallest = i
			}
		}
		views[smallest] = append(views[smallest], id)
	}
}

func rebalanceUnderfilledViews(views [][]string) {
	for i := range views {
		for len(views[i]) < 2 {
			largest := 0
			for j := 1; j < len(views); j++ {
				if len(views[j]) > len(views[largest]) {
					largest = j
				}
			}
			if len(views[largest]) <= 2 {
				return
			}
			last := len(views[largest]) - 1
			moved := views[largest][last]
			views[largest] = views[largest][:last]
			views[i] = append(views[i], moved)
		}
	}
}

func bridgeSharedHubsForViews(views [][]string, orderedNodes []skeletonNode, allEdges []manifest.Edge) {
	for i := range views {
		views[i] = addSharedHubsToSingleView(views[i], orderedNodes, allEdges)
	}
}

func addSharedHubsToSingleView(picked []string, orderedNodes []skeletonNode, allEdges []manifest.Edge) []string {
	for range 2 {
		inView := make(map[string]bool, len(picked))
		for _, id := range picked {
			inView[id] = true
		}
		inViewDeg := make(map[string]int, len(picked))
		viewEdgeCount := 0
		for _, e := range allEdges {
			if e.From != e.To && inView[e.From] && inView[e.To] {
				inViewDeg[e.From]++
				inViewDeg[e.To]++
				viewEdgeCount++
			}
		}

		hubID, totalLinks, orphanLinks := findBestExternalHub(inView, inViewDeg, orderedNodes, allEdges)
		if hubID == "" {
			break
		}
		if (viewEdgeCount == 0 && totalLinks >= 1) || orphanLinks >= 3 {
			picked = append(picked, hubID)
			continue
		}
		break
	}
	return picked
}

func findBestExternalHub(
	inView map[string]bool,
	inViewDeg map[string]int,
	orderedNodes []skeletonNode,
	allEdges []manifest.Edge,
) (bestID string, bestTotal, bestOrphans int) {
	totalByCand, orphanByCand := collectExternalHubCandidates(inView, inViewDeg, allEdges)
	for _, n := range orderedNodes {
		tot := len(totalByCand[n.ID])
		if tot == 0 {
			continue
		}
		orph := len(orphanByCand[n.ID])
		if bestID == "" || cmp.Or(cmp.Compare(orph, bestOrphans), cmp.Compare(tot, bestTotal), cmp.Compare(bestID, n.ID)) > 0 {
			bestID, bestTotal, bestOrphans = n.ID, tot, orph
		}
	}
	return bestID, bestTotal, bestOrphans
}

func collectExternalHubCandidates(
	inView map[string]bool,
	inViewDeg map[string]int,
	allEdges []manifest.Edge,
) (totalByCand, orphanByCand map[string]map[string]bool) {
	totalByCand = make(map[string]map[string]bool)
	orphanByCand = make(map[string]map[string]bool)
	for _, e := range allEdges {
		if e.From == e.To || inView[e.From] == inView[e.To] {
			continue
		}
		extID, memberID := e.From, e.To
		if inView[e.From] {
			extID, memberID = e.To, e.From
		}
		if totalByCand[extID] == nil {
			totalByCand[extID] = make(map[string]bool)
			orphanByCand[extID] = make(map[string]bool)
		}
		totalByCand[extID][memberID] = true
		if inViewDeg[memberID] == 0 {
			orphanByCand[extID][memberID] = true
		}
	}
	return totalByCand, orphanByCand
}

func countFallbackBaseTitles(
	views [][]string,
	usedFallback []bool,
	llmBySlot map[string]annotationDetailView,
	nodeByID map[string]skeletonNode,
) map[string]int {
	counts := make(map[string]int, len(views))
	for i, picked := range views {
		slotID := fmt.Sprintf("view_%d", i+1)
		if usedFallback[i] || cleanBoundedAnnotation(llmBySlot[slotID].Title, maxViewTitleRunes) == "" {
			counts[dominantFlowBaseTitle(picked, nodeByID)]++
		}
	}
	return counts
}

func resolveDetailViewLabels(
	lv annotationDetailView,
	usedFallbackSlice bool,
	picked []string,
	viewEdges []manifest.Edge,
	nodeByID map[string]skeletonNode,
	titleCounts, seenTitles map[string]int,
) (title, subtitle, focus string) {
	var llmTitle, llmSubtitle, llmFocus string
	if !usedFallbackSlice {
		llmTitle = cleanBoundedAnnotation(lv.Title, maxViewTitleRunes)
		llmSubtitle = cleanBoundedAnnotation(lv.Subtitle, maxViewSubtitleRunes)
		llmFocus = cleanBoundedAnnotation(lv.FocusSummary, maxViewFocusSummaryRunes)
	}
	var useTitleCounts, useSeenTitles map[string]int
	if llmTitle == "" {
		useTitleCounts, useSeenTitles = titleCounts, seenTitles
	}
	title, subtitle, focus = fallbackDetailViewSpec(picked, viewEdges, nodeByID, useTitleCounts, useSeenTitles)
	if llmTitle != "" {
		title = llmTitle
	}
	if llmSubtitle != "" {
		subtitle = llmSubtitle
	}
	if llmFocus != "" {
		focus = llmFocus
	}
	return title, subtitle, focus
}

func fallbackDetailViewSpec(
	picked []string,
	viewEdges []manifest.Edge,
	nodeByID map[string]skeletonNode,
	titleCounts, seenTitles map[string]int,
) (title, subtitle, focus string) {
	base := dominantFlowBaseTitle(picked, nodeByID)
	title = base
	if seenTitles != nil {
		seenTitles[base]++
		if titleCounts[base] > 1 {
			title = fmt.Sprintf("%s (%d)", base, seenTitles[base])
		}
	}
	subtitle = detailViewAutoSubtitle(len(picked), len(viewEdges))
	lead := leadFlowAnchorTitles(picked, nodeByID)
	if lead != "" {
		focus = fmt.Sprintf("End-to-end %s centered on %s (%s, %s)",
			strings.ToLower(base), lead,
			pluralCount(len(picked), "component", "components"),
			pluralCount(len(viewEdges), "flow", "flows"))
	} else {
		focus = fmt.Sprintf("End-to-end %s across %s and %s",
			strings.ToLower(base),
			pluralCount(len(picked), "component", "components"),
			pluralCount(len(viewEdges), "flow", "flows"))
	}
	return title, subtitle, focus
}

func dominantFlowBaseTitle(picked []string, nodeByID map[string]skeletonNode) string {
	scores := make(map[string]int)
	for _, id := range picked {
		n := nodeByID[id]
		if n.IsExternal {
			continue
		}
		weight := 1
		if isActiveSharedSAActor(effectiveComponentKind(&n)) {
			weight = 2
		}
		role := n.RoleTag
		if role == "retry" || role == "dlq" {
			role = "async"
		}
		scores[role] += weight
	}

	order := []struct {
		role  string
		title string
	}{
		{"cicd", "CI/CD Build & Delivery Flow"},
		{"ai", "AI & Analytics Agents Flow"},
		{"pipeline", "Data & Workflow Orchestration Flow"},
		{"async", "Event-Driven Messaging Flow"},
		{"hybrid", "Hybrid & Network Connectivity"},
		{"ingress", "Edge Ingress & Runtime Flow"},
		{"compute", "Application Runtime & Data Flow"},
		{"data", "Data & Storage Services"},
		{"network", "VPC Network Topology"},
	}

	bestTitle := "Application & Data Flow"
	bestScore := 0
	for _, item := range order {
		if scores[item.role] > bestScore {
			bestScore = scores[item.role]
			bestTitle = item.title
		}
	}
	return bestTitle
}

func leadFlowAnchorTitles(picked []string, nodeByID map[string]skeletonNode) string {
	var anchors []string
	for _, id := range picked {
		n := nodeByID[id]
		if !n.IsExternal && isActiveSharedSAActor(effectiveComponentKind(&n)) && n.Title != "" {
			anchors = append(anchors, n.Title)
			if len(anchors) == 2 {
				break
			}
		}
	}
	return strings.Join(anchors, " & ")
}

func filterValidNodeIDs(nodeIDs []string, nodeByID map[string]skeletonNode) []string {
	seen := make(map[string]bool, len(nodeIDs))
	var picked []string
	for _, nid := range nodeIDs {
		if _, ok := nodeByID[nid]; ok && !seen[nid] {
			seen[nid] = true
			picked = append(picked, nid)
		}
	}
	return picked
}
