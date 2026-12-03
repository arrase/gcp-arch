package manifest

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/arrase/gcp-arch/internal/extract"
)

// EvidenceIndex resolves VERIFIED edge evidence against facts.json FactEdges and the manifest's
// resource ownership. A walk may only pass through URIs owned by its two endpoint components or
// by no component/container/transversal item at all (excluded resources), so it can never
// shortcut a third component, route through a VPC/cluster container, or launder a walk through a
// transversal resource such as a ServiceAccount.
type EvidenceIndex struct {
	factEdges       map[string]extract.FactEdge
	sortedEdges     []extract.FactEdge
	adjByFrom       map[string][]extract.FactEdge
	owner           map[string]string
	containerURIs   map[string]bool
	transversalURIs map[string]bool
	backed          map[string]map[string]bool
}

// NewEvidenceIndex indexes components, containers, and facts edges for evidence checks.
func NewEvidenceIndex(components []Component, containers []Container, edges []extract.FactEdge) *EvidenceIndex {
	x := &EvidenceIndex{
		factEdges:       make(map[string]extract.FactEdge, len(edges)),
		adjByFrom:       make(map[string][]extract.FactEdge),
		owner:           make(map[string]string),
		containerURIs:   make(map[string]bool),
		transversalURIs: make(map[string]bool),
		backed:          make(map[string]map[string]bool, len(components)),
	}
	x.indexEdges(edges)
	x.indexComponents(components)
	for _, ct := range containers {
		recordBackedURIs(x.containerURIs, ct.BackedBy)
	}
	return x
}

func (x *EvidenceIndex) indexEdges(edges []extract.FactEdge) {
	for _, fe := range edges {
		if fe.ID == "" {
			fe.ID = extract.EdgeID(fe.Kind, fe.FromURI, fe.ToURI, fe.Detail)
		}
		x.factEdges[fe.ID] = fe
	}
	x.sortedEdges = slices.SortedFunc(maps.Values(x.factEdges), func(a, b extract.FactEdge) int {
		return cmp.Or(
			cmp.Compare(a.FromURI, b.FromURI),
			cmp.Compare(a.ToURI, b.ToURI),
			compareBool(extract.IsPermissionOnlyEdgeKind(a.Kind), extract.IsPermissionOnlyEdgeKind(b.Kind)),
			cmp.Compare(a.ID, b.ID),
		)
	})
	for _, fe := range x.sortedEdges {
		if !fe.Heuristic {
			x.adjByFrom[fe.FromURI] = append(x.adjByFrom[fe.FromURI], fe)
		}
	}
}

func (x *EvidenceIndex) indexComponents(components []Component) {
	for _, c := range components {
		set := make(map[string]bool, len(c.BackedBy))
		for _, br := range c.BackedBy {
			if br.URI == "" {
				continue
			}
			set[br.URI] = true
			x.owner[br.URI] = c.ID
		}
		x.backed[c.ID] = set
	}
}

func recordBackedURIs(dst map[string]bool, backed []BackedResource) {
	for _, br := range backed {
		if br.URI != "" {
			dst[br.URI] = true
		}
	}
}

// NewEvidenceIndexForManifest indexes components, containers, transversal items, and facts edges
// for manifest evidence checks. Transversal item URIs are blocked from component-to-component walks.
func NewEvidenceIndexForManifest(m *Manifest, edges []extract.FactEdge) *EvidenceIndex {
	if m == nil {
		return NewEvidenceIndex(nil, nil, edges)
	}
	idx := NewEvidenceIndex(m.Components, m.Containers, edges)
	idx.BlockTransversals(m.TransversalItems)
	return idx
}

// BlockTransversals marks every URI backed by items as ineligible on component-to-component walks.
func (x *EvidenceIndex) BlockTransversals(items []TransversalItem) {
	if x == nil {
		return
	}
	for _, ti := range items {
		for _, br := range ti.BackedBy {
			if br.URI != "" {
				x.transversalURIs[br.URI] = true
			}
		}
	}
}

// blocked reports whether uri may not appear on an evidence walk between from and to.
func (x *EvidenceIndex) blocked(uri, from, to string) bool {
	if x.containerURIs[uri] || x.transversalURIs[uri] {
		return true
	}
	owner, owned := x.owner[uri]
	return owned && owner != from && owner != to
}

// usable reports whether fe may serve as VERIFIED evidence between from and to.
func (x *EvidenceIndex) usable(fe extract.FactEdge, from, to string) bool {
	return !fe.Heuristic && !x.blocked(fe.FromURI, from, to) && !x.blocked(fe.ToURI, from, to)
}

// WalkIssue returns empty strings when e's evidence_edge_ids form a valid VERIFIED walk, or a
// validation error code and human-readable reason otherwise. Non-VERIFIED edges always pass.
func (x *EvidenceIndex) WalkIssue(e Edge) (code, msg string) {
	if e.Provenance != ProvenanceVerified {
		return "", ""
	}
	if len(e.EvidenceEdgeIDs) == 0 {
		return ErrMissingEvidenceEdgeIDs, "VERIFIED edge requires evidence_edge_ids"
	}
	cited := make([]extract.FactEdge, 0, len(e.EvidenceEdgeIDs))
	for _, id := range e.EvidenceEdgeIDs {
		fe, ok := x.factEdges[id]
		if !ok {
			return ErrUnknownEvidenceEdge, fmt.Sprintf("evidence edge ID %q does not exist in facts.json", id)
		}
		if fe.Heuristic {
			return ErrInvalidEdgeProvenance, fmt.Sprintf("evidence edge %q is heuristic (%s) and can only back an INFERRED edge", id, fe.Kind)
		}
		if !x.usable(fe, e.From, e.To) {
			return ErrInvalidEdgeProvenance, fmt.Sprintf("evidence edge %q passes through a resource owned by another component, a container, or a transversal item", id)
		}
		cited = append(cited, fe)
	}
	if !isValidDirectedWalk(cited, x.backed[e.From], x.backed[e.To]) {
		return ErrInvalidEdgeProvenance, fmt.Sprintf("evidence_edge_ids %v do not form a connected directed walk from %s.backed_by to %s.backed_by", e.EvidenceEdgeIDs, e.From, e.To)
	}
	if e.FlowKind != FlowAdmin && permissionOnly(cited) {
		return ErrInvalidEdgeProvenance, fmt.Sprintf("evidence %v only proves IAM access or identity, so flow_kind must be ADMIN (got %s)", e.EvidenceEdgeIDs, e.FlowKind)
	}
	return "", ""
}

func permissionOnly(edges []extract.FactEdge) bool {
	for _, fe := range edges {
		if !extract.IsPermissionOnlyEdgeKind(fe.Kind) {
			return false
		}
	}
	return true
}

type walkStep struct {
	fromURI string
	edgeID  string
}

func reconstructWalk(parent map[string]walkStep, cur, lastEdgeID string) []string {
	path := []string{lastEdgeID}
	for s, ok := parent[cur]; ok; s, ok = parent[s.fromURI] {
		path = append(path, s.edgeID)
	}
	slices.Reverse(path)
	return path
}

type walkState struct {
	uri        string
	hasNonPerm bool
}

type stateWalkStep struct {
	prev   walkState
	edgeID string
}

func reconstructStateWalk(parent map[walkState]stateWalkStep, cur walkState, lastEdgeID string) []string {
	path := []string{lastEdgeID}
	for s, ok := parent[cur]; ok; s, ok = parent[s.prev] {
		path = append(path, s.edgeID)
	}
	slices.Reverse(path)
	return path
}

// ShortestWalk returns the evidence edge IDs of the shortest usable directed walk from component
// from to component to, preferring non-permission-only walks when available, or nil when none exists.
func (x *EvidenceIndex) ShortestWalk(from, to string) []string {
	return x.ShortestWalkForFlow(from, to, FlowRuntime)
}

// ShortestWalkForFlow returns the evidence edge IDs of the shortest usable directed walk from
// component from to component to for flowKind. When flowKind is not FlowAdmin, a shortest walk
// containing at least one non-permission-only edge is preferred over permission-only walks; if no
// such walk exists, it falls back to the shortest usable walk (or nil when none exists).
func (x *EvidenceIndex) ShortestWalkForFlow(from, to string, flowKind FlowKind) []string {
	if flowKind != FlowAdmin {
		if walk := x.shortestNonPermissionWalk(from, to); len(walk) > 0 {
			return walk
		}
	}
	return x.shortestAnyWalk(from, to)
}

type nonPermBFS struct {
	idx     *EvidenceIndex
	from    string
	to      string
	queue   []walkState
	visited map[walkState]bool
	parent  map[walkState]stateWalkStep
}

func (b *nonPermBFS) expand(cur walkState) []string {
	for _, fe := range b.idx.adjByFrom[cur.uri] {
		if !b.idx.usable(fe, b.from, b.to) {
			continue
		}
		nextHasNonPerm := cur.hasNonPerm || !extract.IsPermissionOnlyEdgeKind(fe.Kind)
		if b.idx.backed[b.to][fe.ToURI] {
			if nextHasNonPerm {
				return reconstructStateWalk(b.parent, cur, fe.ID)
			}
			continue
		}
		if b.idx.backed[b.from][fe.ToURI] {
			continue
		}
		b.enqueue(cur, walkState{uri: fe.ToURI, hasNonPerm: nextHasNonPerm}, fe.ID)
	}
	return nil
}

func (b *nonPermBFS) enqueue(cur, next walkState, edgeID string) {
	if b.visited[next] {
		return
	}
	b.visited[next] = true
	b.parent[next] = stateWalkStep{prev: cur, edgeID: edgeID}
	b.queue = append(b.queue, next)
}

func (x *EvidenceIndex) shortestNonPermissionWalk(from, to string) []string {
	starts := slices.Sorted(maps.Keys(x.backed[from]))
	bfs := &nonPermBFS{
		idx:     x,
		from:    from,
		to:      to,
		queue:   make([]walkState, 0, len(starts)),
		visited: make(map[walkState]bool, len(starts)),
		parent:  make(map[walkState]stateWalkStep),
	}
	for _, u := range starts {
		st := walkState{uri: u}
		bfs.visited[st] = true
		bfs.queue = append(bfs.queue, st)
	}
	for len(bfs.queue) > 0 {
		cur := bfs.queue[0]
		bfs.queue = bfs.queue[1:]
		if walk := bfs.expand(cur); len(walk) > 0 {
			return walk
		}
	}
	return nil
}

func (x *EvidenceIndex) shortestAnyWalk(from, to string) []string {
	queue := slices.Sorted(maps.Keys(x.backed[from]))
	visited := maps.Clone(x.backed[from])
	parent := make(map[string]walkStep)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, fe := range x.adjByFrom[cur] {
			if !x.usable(fe, from, to) {
				continue
			}
			if x.backed[to][fe.ToURI] {
				return reconstructWalk(parent, cur, fe.ID)
			}
			if !visited[fe.ToURI] {
				visited[fe.ToURI] = true
				parent[fe.ToURI] = walkStep{fromURI: cur, edgeID: fe.ID}
				queue = append(queue, fe.ToURI)
			}
		}
	}
	return nil
}

// componentPair returns the ordered (from, to) pair of distinct components owning fe's endpoints.
func (x *EvidenceIndex) componentPair(fe extract.FactEdge) ([2]string, bool) {
	from, okFrom := x.owner[fe.FromURI]
	to, okTo := x.owner[fe.ToURI]
	return [2]string{from, to}, okFrom && okTo && from != to
}

// ProjectedPairs returns every ordered (from, to) component pair directly linked by a
// non-heuristic FactEdge.
func (x *EvidenceIndex) ProjectedPairs() map[[2]string]bool {
	pairs := make(map[[2]string]bool)
	for _, fe := range x.sortedEdges {
		if fe.Heuristic {
			continue
		}
		if pair, ok := x.componentPair(fe); ok {
			pairs[pair] = true
		}
	}
	return pairs
}
