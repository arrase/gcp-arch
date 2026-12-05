package render

import (
	"cmp"
	"container/heap"
	"math"
	"slices"
	"strings"
)

type portSide int

const (
	sideLeft portSide = iota
	sideRight
	sideTop
	sideBottom
)

type point struct {
	X, Y float64
}

type routedEdge struct {
	Edge      RoutingEdge
	ParentID  string // "" means draw.io root layer "1"
	ExitX     float64
	ExitY     float64
	EntryX    float64
	EntryY    float64
	SrcPort   point
	DstPort   point
	AbsPoints []point // intermediate orthogonal waypoints in canvas-absolute coordinates
	RelPoints []point // intermediate orthogonal waypoints in ParentID-relative coordinates
	LabelPos  float64 // mxGraph relative edgeLabel x in [-1, 1]
	LabelOffX float64 // canvas pixel X offset (<mxPoint x="..." as="offset"/>)
	LabelOffY float64 // canvas pixel Y offset (<mxPoint y="..." as="offset"/>)
	LabelRect rect    // predicted label pill bounding box in canvas coordinates
	HasLabel  bool
}

type edgeEndpointSpec struct {
	edgeIdx   int
	nodeID    string
	side      portSide
	other     point
	isSource  bool
	portFrac  float64
	portPoint point
	stubPoint point
}

type routingGrid struct {
	xs       []float64
	ys       []float64
	hBlocked [][]bool // [len(ys)][len(xs)-1]
	vBlocked [][]bool // [len(ys)-1][len(xs)]
	hUsed    [][]int
	vUsed    [][]int
	conts    []laidOutContainer
}

const (
	obsPad        = 5.0
	stubDistH     = 12.0
	stubDistV     = 9.0
	bendPenalty   = 42.0
	reusePenalty  = 85.0
	headerPenalty = 140.0
	contPenalty   = 55.0
)

func routeViewEdges(vl viewLayout) []routedEdge {
	if len(vl.View.Edges) == 0 {
		return nil
	}

	valid := filterRoutableEdges(vl)
	if len(valid) == 0 {
		return nil
	}

	out := make([]routedEdge, len(valid))
	srcSpecs := make([]edgeEndpointSpec, len(valid))
	dstSpecs := make([]edgeEndpointSpec, len(valid))

	for i, e := range valid {
		srcRect := vl.NodeAbs[e.From]
		dstRect := vl.NodeAbs[e.To]
		exSide, enSide := chooseEdgeSides(e.From, e.To, srcRect, dstRect, vl)
		srcSpecs[i] = edgeEndpointSpec{
			edgeIdx:  i,
			nodeID:   e.From,
			side:     exSide,
			other:    point{X: dstRect.cx(), Y: dstRect.cy()},
			isSource: true,
		}
		dstSpecs[i] = edgeEndpointSpec{
			edgeIdx:  i,
			nodeID:   e.To,
			side:     enSide,
			other:    point{X: srcRect.cx(), Y: srcRect.cy()},
			isSource: false,
		}
		out[i] = routedEdge{
			Edge:     e,
			ParentID: nearestCommonAncestor(e.From, e.To, vl.NodeParent),
		}
	}

	assignDistributedPorts(srcSpecs, dstSpecs, vl.NodeAbs)

	grid := buildRoutingGrid(vl, srcSpecs, dstSpecs)
	placedLabels := make([]rect, 0, len(valid))

	for i := range valid {
		s := srcSpecs[i]
		d := dstSpecs[i]
		out[i].ExitX, out[i].ExitY = sideFracToPort(s.side, s.portFrac)
		out[i].EntryX, out[i].EntryY = sideFracToPort(d.side, d.portFrac)
		out[i].SrcPort = s.portPoint
		out[i].DstPort = d.portPoint

		poly := routeSingleEdge(grid, s, d, vl)
		grid.markUsed(poly)

		if len(poly) > 2 {
			out[i].AbsPoints = poly[1 : len(poly)-1]
			origin := point{}
			if out[i].ParentID != "" {
				c := vl.ContAbs[out[i].ParentID]
				origin = point{X: c.X, Y: c.Y}
			}
			rel := make([]point, len(out[i].AbsPoints))
			for j, pt := range out[i].AbsPoints {
				rel[j] = point{X: pt.X - origin.X, Y: pt.Y - origin.Y}
			}
			out[i].RelPoints = rel
		}

		if verb := strings.TrimSpace(out[i].Edge.Verb); verb != "" {
			pos, offX, offY, pillRect := placeEdgeLabel(verb, poly, vl, placedLabels)
			out[i].HasLabel = true
			out[i].LabelPos = pos
			out[i].LabelOffX = offX
			out[i].LabelOffY = offY
			out[i].LabelRect = pillRect
			placedLabels = append(placedLabels, pillRect)
		}
	}

	return out
}

func filterRoutableEdges(vl viewLayout) []RoutingEdge {
	out := make([]RoutingEdge, 0, len(vl.View.Edges))
	for _, e := range vl.View.Edges {
		if e.From == e.To {
			continue
		}
		if _, ok := vl.NodeAbs[e.From]; !ok {
			continue
		}
		if _, ok := vl.NodeAbs[e.To]; !ok {
			continue
		}
		out = append(out, e)
	}
	return out
}

func nearestCommonAncestor(a, b string, parent map[string]string) string {
	ancA := make(map[string]bool)
	for cur := parent[a]; cur != ""; cur = parent[cur] {
		ancA[cur] = true
	}
	for cur := parent[b]; cur != ""; cur = parent[cur] {
		if ancA[cur] {
			return cur
		}
	}
	return ""
}

func chooseEdgeSides(fromID, toID string, src, dst rect, vl viewLayout) (portSide, portSide) {
	if dst.X >= src.right()-4 {
		return sideRight, sideLeft
	}
	if src.X >= dst.right()-4 {
		return sideLeft, sideRight
	}
	if dst.Y >= src.bottom()-4 {
		if hasCardBetweenVertically(fromID, toID, src, dst, vl.Cards) {
			return sideRight, sideRight
		}
		return sideBottom, sideTop
	}
	if src.Y >= dst.bottom()-4 {
		if hasCardBetweenVertically(fromID, toID, dst, src, vl.Cards) {
			return sideRight, sideRight
		}
		return sideTop, sideBottom
	}
	// Overlapping X/Y ranges (e.g., container-to-descendant edge): use right face.
	return sideRight, sideRight
}

func hasCardBetweenVertically(fromID, toID string, topR, botR rect, cards []laidOutCard) bool {
	minX := min(topR.X, botR.X)
	maxX := max(topR.right(), botR.right())
	for _, c := range cards {
		if c.Card.ComponentID == fromID || c.Card.ComponentID == toID {
			continue
		}
		if c.Abs.right() > minX && c.Abs.X < maxX && c.Abs.Y >= topR.bottom()-2 && c.Abs.bottom() <= botR.Y+2 {
			return true
		}
	}
	return false
}

type nodeSideKey struct {
	nodeID string
	side   portSide
}

func assignDistributedPorts(srcSpecs, dstSpecs []edgeEndpointSpec, nodeAbs map[string]rect) {
	groups := make(map[nodeSideKey][]*edgeEndpointSpec)
	addSpecsToGroups(groups, srcSpecs)
	addSpecsToGroups(groups, dstSpecs)

	for key, list := range groups {
		assignSidePorts(nodeAbs[key.nodeID], key.side, list)
	}
}

func addSpecsToGroups(groups map[nodeSideKey][]*edgeEndpointSpec, specs []edgeEndpointSpec) {
	for i := range specs {
		k := nodeSideKey{nodeID: specs[i].nodeID, side: specs[i].side}
		groups[k] = append(groups[k], &specs[i])
	}
}

func assignSidePorts(r rect, side portSide, list []*edgeEndpointSpec) {
	horizontal := side == sideTop || side == sideBottom
	slices.SortStableFunc(list, func(a, b *edgeEndpointSpec) int {
		if horizontal {
			return cmp.Or(cmp.Compare(a.other.X, b.other.X), cmp.Compare(a.other.Y, b.other.Y), cmp.Compare(a.edgeIdx, b.edgeIdx))
		}
		return cmp.Or(cmp.Compare(a.other.Y, b.other.Y), cmp.Compare(a.other.X, b.other.X), cmp.Compare(a.edgeIdx, b.edgeIdx))
	})
	n := len(list)
	for idx, sp := range list {
		frac := distributedPortFrac(idx, n)
		sp.portFrac = frac
		sp.portPoint, sp.stubPoint = computePortAndStub(r, side, frac)
	}
}

func distributedPortFrac(idx, n int) float64 {
	if n <= 1 {
		return 0.5
	}
	lo, hi := 0.18, 0.82
	if n >= 6 {
		lo, hi = 0.12, 0.88
	}
	return lo + (hi-lo)*float64(idx)/float64(n-1)
}

func sideFracToPort(side portSide, frac float64) (float64, float64) {
	switch side {
	case sideLeft:
		return 0, frac
	case sideRight:
		return 1, frac
	case sideTop:
		return frac, 0
	default:
		return frac, 1
	}
}

func computePortAndStub(r rect, side portSide, frac float64) (port, stub point) {
	switch side {
	case sideLeft:
		y := roundHalf(r.Y + r.H*frac)
		return point{X: r.X, Y: y}, point{X: roundHalf(r.X - stubDistH), Y: y}
	case sideRight:
		y := roundHalf(r.Y + r.H*frac)
		return point{X: r.right(), Y: y}, point{X: roundHalf(r.right() + stubDistH), Y: y}
	case sideTop:
		x := roundHalf(r.X + r.W*frac)
		return point{X: x, Y: r.Y}, point{X: x, Y: roundHalf(r.Y - stubDistV)}
	default:
		x := roundHalf(r.X + r.W*frac)
		return point{X: x, Y: r.bottom()}, point{X: x, Y: roundHalf(r.bottom() + stubDistV)}
	}
}

func roundHalf(v float64) float64 {
	return math.Round(v*2) / 2
}

func buildRoutingGrid(vl viewLayout, srcSpecs, dstSpecs []edgeEndpointSpec) *routingGrid {
	st := vl.StageRect
	xs := []float64{
		st.X + 24, st.X + 48, st.X + 74,
		st.right() - 74, st.right() - 48, st.right() - 24,
	}
	ys := []float64{
		st.Y + 20, st.Y + 38,
		st.bottom() - 38, st.bottom() - 20,
	}

	for _, c := range vl.Cards {
		xs = append(xs, roundHalf(c.Abs.X-obsPad-4), roundHalf(c.Abs.right()+obsPad+4))
		ys = append(ys, roundHalf(c.Abs.Y-obsPad-4), roundHalf(c.Abs.bottom()+obsPad+4))
	}
	for _, ct := range vl.Containers {
		xs = append(xs, roundHalf(ct.Abs.X-10), roundHalf(ct.Abs.right()+10))
		ys = append(ys, roundHalf(ct.Abs.Y-10), roundHalf(ct.Abs.bottom()+10))
	}
	for _, sp := range srcSpecs {
		xs = append(xs, sp.stubPoint.X)
		ys = append(ys, sp.stubPoint.Y)
	}
	for _, sp := range dstSpecs {
		xs = append(xs, sp.stubPoint.X)
		ys = append(ys, sp.stubPoint.Y)
	}

	xs = finalizeGridAxis(xs)
	ys = finalizeGridAxis(ys)

	nx, ny := len(xs), len(ys)
	hBlocked := make([][]bool, ny)
	hUsed := make([][]int, ny)
	for iy := range ny {
		hBlocked[iy] = make([]bool, nx-1)
		hUsed[iy] = make([]int, nx-1)
	}
	vBlocked := make([][]bool, ny-1)
	vUsed := make([][]int, ny-1)
	for iy := range ny - 1 {
		vBlocked[iy] = make([]bool, nx)
		vUsed[iy] = make([]int, nx)
	}

	for _, c := range vl.Cards {
		ob := rect{
			X: c.Abs.X - obsPad,
			Y: c.Abs.Y - obsPad,
			W: c.Abs.W + 2*obsPad,
			H: c.Abs.H + 2*obsPad,
		}
		markObstacleOnGrid(ob, xs, ys, hBlocked, vBlocked)
	}

	return &routingGrid{
		xs:       xs,
		ys:       ys,
		hBlocked: hBlocked,
		vBlocked: vBlocked,
		hUsed:    hUsed,
		vUsed:    vUsed,
		conts:    vl.Containers,
	}
}

func finalizeGridAxis(vals []float64) []float64 {
	slices.Sort(vals)
	uniq := make([]float64, 0, len(vals)*2)
	for _, v := range vals {
		v = roundHalf(v)
		if len(uniq) == 0 || v-uniq[len(uniq)-1] >= 0.5 {
			uniq = append(uniq, v)
		}
	}
	// Insert corridor midlines across wide gaps so parallel tracks spread naturally.
	withMids := make([]float64, 0, len(uniq)*2)
	for i, v := range uniq {
		withMids = append(withMids, v)
		if i+1 < len(uniq) {
			gap := uniq[i+1] - v
			if gap >= 36 {
				withMids = append(withMids, roundHalf(v+gap/2))
			}
		}
	}
	slices.Sort(withMids)
	return withMids
}

func markObstacleOnGrid(ob rect, xs, ys []float64, hBlocked, vBlocked [][]bool) {
	markHorizontalObstacle(ob, xs, ys, hBlocked)
	markVerticalObstacle(ob, xs, ys, vBlocked)
}

func markHorizontalObstacle(ob rect, xs, ys []float64, hBlocked [][]bool) {
	for iy, y := range ys {
		if y <= ob.Y || y >= ob.bottom() {
			continue
		}
		for ix := range len(xs) - 1 {
			if xs[ix] < ob.right() && xs[ix+1] > ob.X {
				hBlocked[iy][ix] = true
			}
		}
	}
}

func markVerticalObstacle(ob rect, xs, ys []float64, vBlocked [][]bool) {
	for ix, x := range xs {
		if x <= ob.X || x >= ob.right() {
			continue
		}
		for iy := range len(ys) - 1 {
			if ys[iy] < ob.bottom() && ys[iy+1] > ob.Y {
				vBlocked[iy][ix] = true
			}
		}
	}
}

func (g *routingGrid) indexOfX(x float64) int {
	return closestAxisIndex(g.xs, x)
}

func (g *routingGrid) indexOfY(y float64) int {
	return closestAxisIndex(g.ys, y)
}

func closestAxisIndex(axis []float64, target float64) int {
	idx, found := slices.BinarySearch(axis, target)
	if found {
		return idx
	}
	if idx == 0 {
		return 0
	}
	if idx >= len(axis) {
		return len(axis) - 1
	}
	if math.Abs(axis[idx]-target) < math.Abs(axis[idx-1]-target) {
		return idx
	}
	return idx - 1
}

type astarState struct {
	ix, iy int
	dir    int // 0=none, 1=horiz, 2=vert
	g      float64
	f      float64
}

type astarHeap []astarState

func (h astarHeap) Len() int           { return len(h) }
func (h astarHeap) Less(i, j int) bool { return h[i].f < h[j].f }
func (h astarHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *astarHeap) Push(x any)        { *h = append(*h, x.(astarState)) }
func (h *astarHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

func routeSingleEdge(g *routingGrid, s, d edgeEndpointSpec, vl viewLayout) []point {
	sx, sy := g.indexOfX(s.stubPoint.X), g.indexOfY(s.stubPoint.Y)
	dx, dy := g.indexOfX(d.stubPoint.X), g.indexOfY(d.stubPoint.Y)

	initDir := 1
	if s.side == sideTop || s.side == sideBottom {
		initDir = 2
	}

	allowed := collectAncestors(s.nodeID, d.nodeID, vl.NodeParent)
	mid := runGridAStar(g, sx, sy, dx, dy, initDir, allowed)
	if len(mid) == 0 {
		// Guaranteed obstacle-free outer perimeter fallback.
		perimY := vl.StageRect.Y + 14
		mid = []point{
			s.stubPoint,
			{X: s.stubPoint.X, Y: perimY},
			{X: d.stubPoint.X, Y: perimY},
			d.stubPoint,
		}
	}

	full := make([]point, 0, len(mid)+2)
	full = append(full, s.portPoint)
	full = append(full, mid...)
	full = append(full, d.portPoint)
	return simplifyOrthogonal(full)
}

func collectAncestors(a, b string, parent map[string]string) map[string]bool {
	allowed := map[string]bool{a: true, b: true}
	for cur := parent[a]; cur != ""; cur = parent[cur] {
		allowed[cur] = true
	}
	for cur := parent[b]; cur != ""; cur = parent[cur] {
		allowed[cur] = true
	}
	return allowed
}

type astarSearch struct {
	grid    *routingGrid
	nx, ny  int
	goalX   float64
	goalY   float64
	allowed map[string]bool
	dist    []float64
	prev    []int
	open    *astarHeap
}

type astarStep struct {
	nix, niy, ndir int
	stepLen        float64
	used           int
}

func (s *astarSearch) stateIdx(ix, iy, dir int) int {
	return ((iy*s.nx + ix) * 3) + dir
}

func runGridAStar(g *routingGrid, sx, sy, dx, dy, initDir int, allowed map[string]bool) []point {
	nx, ny := len(g.xs), len(g.ys)
	stateCount := nx * ny * 3

	dist := make([]float64, stateCount)
	prev := make([]int, stateCount)
	for i := range dist {
		dist[i] = math.Inf(1)
		prev[i] = -1
	}

	goalX, goalY := g.xs[dx], g.ys[dy]
	open := &astarHeap{{
		ix:  sx,
		iy:  sy,
		dir: initDir,
		g:   0,
		f:   math.Abs(g.xs[sx]-goalX) + math.Abs(g.ys[sy]-goalY),
	}}
	heap.Init(open)

	s := &astarSearch{
		grid:    g,
		nx:      nx,
		ny:      ny,
		goalX:   goalX,
		goalY:   goalY,
		allowed: allowed,
		dist:    dist,
		prev:    prev,
		open:    open,
	}

	startID := s.stateIdx(sx, sy, initDir)
	dist[startID] = 0

	bestGoalID := -1

	for open.Len() > 0 {
		cur := heap.Pop(open).(astarState)
		curID := s.stateIdx(cur.ix, cur.iy, cur.dir)
		if cur.g > dist[curID]+1e-9 {
			continue
		}
		if cur.ix == dx && cur.iy == dy {
			bestGoalID = curID
			break
		}

		s.expandNeighbors(cur, curID)
	}

	if bestGoalID < 0 {
		return nil
	}

	var rev []point
	for id := bestGoalID; id >= 0; id = prev[id] {
		cell := id / 3
		ix := cell % nx
		iy := cell / nx
		rev = append(rev, point{X: g.xs[ix], Y: g.ys[iy]})
		if id == startID {
			break
		}
	}
	slices.Reverse(rev)
	return rev
}

func (s *astarSearch) expandNeighbors(cur astarState, curID int) {
	g := s.grid
	if cur.ix+1 < s.nx && !g.hBlocked[cur.iy][cur.ix] {
		s.tryStep(cur, curID, astarStep{
			nix: cur.ix + 1, niy: cur.iy, ndir: 1,
			stepLen: g.xs[cur.ix+1] - g.xs[cur.ix],
			used:    g.hUsed[cur.iy][cur.ix],
		})
	}
	if cur.ix-1 >= 0 && !g.hBlocked[cur.iy][cur.ix-1] {
		s.tryStep(cur, curID, astarStep{
			nix: cur.ix - 1, niy: cur.iy, ndir: 1,
			stepLen: g.xs[cur.ix] - g.xs[cur.ix-1],
			used:    g.hUsed[cur.iy][cur.ix-1],
		})
	}
	if cur.iy+1 < s.ny && !g.vBlocked[cur.iy][cur.ix] {
		s.tryStep(cur, curID, astarStep{
			nix: cur.ix, niy: cur.iy + 1, ndir: 2,
			stepLen: g.ys[cur.iy+1] - g.ys[cur.iy],
			used:    g.vUsed[cur.iy][cur.ix],
		})
	}
	if cur.iy-1 >= 0 && !g.vBlocked[cur.iy-1][cur.ix] {
		s.tryStep(cur, curID, astarStep{
			nix: cur.ix, niy: cur.iy - 1, ndir: 2,
			stepLen: g.ys[cur.iy] - g.ys[cur.iy-1],
			used:    g.vUsed[cur.iy-1][cur.ix],
		})
	}
}

func (s *astarSearch) tryStep(cur astarState, curID int, step astarStep) {
	g := s.grid
	mx := (g.xs[cur.ix] + g.xs[step.nix]) / 2
	my := (g.ys[cur.iy] + g.ys[step.niy]) / 2
	cost := cur.g + step.stepLen + float64(step.used)*reusePenalty + containerCrossCost(g.conts, s.allowed, mx, my)
	if cur.dir != 0 && cur.dir != step.ndir {
		cost += bendPenalty
	}
	nid := s.stateIdx(step.nix, step.niy, step.ndir)
	if cost+1e-9 >= s.dist[nid] {
		return
	}
	s.dist[nid] = cost
	s.prev[nid] = curID
	h := math.Abs(g.xs[step.nix]-s.goalX) + math.Abs(g.ys[step.niy]-s.goalY)
	heap.Push(s.open, astarState{ix: step.nix, iy: step.niy, dir: step.ndir, g: cost, f: cost + h})
}

func containerCrossCost(conts []laidOutContainer, allowed map[string]bool, mx, my float64) float64 {
	cost := 0.0
	for _, ct := range conts {
		if mx <= ct.Abs.X || mx >= ct.Abs.right() || my <= ct.Abs.Y || my >= ct.Abs.bottom() {
			continue
		}
		if my < ct.Abs.Y+ct.HeaderH {
			cost += headerPenalty
		} else if !allowed[ct.Node.ID] {
			cost += contPenalty
		}
	}
	return cost
}

func (g *routingGrid) markUsed(poly []point) {
	for i := 0; i+1 < len(poly); i++ {
		a, b := poly[i], poly[i+1]
		if math.Abs(a.Y-b.Y) < 0.5 {
			iy := g.indexOfY(a.Y)
			ix0, ix1 := g.indexOfX(min(a.X, b.X)), g.indexOfX(max(a.X, b.X))
			for ix := ix0; ix < ix1 && ix < len(g.xs)-1; ix++ {
				g.hUsed[iy][ix]++
			}
		} else if math.Abs(a.X-b.X) < 0.5 {
			ix := g.indexOfX(a.X)
			iy0, iy1 := g.indexOfY(min(a.Y, b.Y)), g.indexOfY(max(a.Y, b.Y))
			for iy := iy0; iy < iy1 && iy < len(g.ys)-1; iy++ {
				g.vUsed[iy][ix]++
			}
		}
	}
}

func simplifyOrthogonal(pts []point) []point {
	if len(pts) <= 2 {
		return pts
	}
	dedup := make([]point, 0, len(pts))
	for _, p := range pts {
		if len(dedup) > 0 && math.Abs(p.X-dedup[len(dedup)-1].X) < 0.25 && math.Abs(p.Y-dedup[len(dedup)-1].Y) < 0.25 {
			continue
		}
		dedup = append(dedup, p)
	}
	if len(dedup) <= 2 {
		return dedup
	}
	out := []point{dedup[0]}
	for i := 1; i+1 < len(dedup); i++ {
		a, b, c := out[len(out)-1], dedup[i], dedup[i+1]
		sameX := math.Abs(a.X-b.X) < 0.25 && math.Abs(b.X-c.X) < 0.25
		sameY := math.Abs(a.Y-b.Y) < 0.25 && math.Abs(b.Y-c.Y) < 0.25
		if sameX || sameY {
			continue
		}
		out = append(out, b)
	}
	out = append(out, dedup[len(dedup)-1])
	return out
}

var (
	labelBaseFracs = []float64{0.5, 0.4, 0.6, 0.3, 0.7, 0.2, 0.8, 0.12, 0.88}
	labelHorizOffs = []point{
		{0, 0}, {0, -14}, {0, 14}, {0, -26}, {0, 26}, {0, -40}, {0, 40},
		{0, -54}, {0, 54}, {0, -68}, {0, 68}, {32, -14}, {-32, -14}, {32, 14}, {-32, 14},
	}
	labelVertOffs = []point{
		{0, 0}, {0, -14}, {0, 14}, {18, 0}, {-18, 0}, {0, -26}, {0, 26},
		{0, -40}, {0, 40}, {0, -54}, {0, 54}, {32, 0}, {-32, 0},
	}
)

type labelPlacement struct {
	score float64
	pos   float64
	offX  float64
	offY  float64
	box   rect
}

type labelSearchCtx struct {
	pillW    float64
	pillH    float64
	totalLen float64
	vl       viewLayout
	placed   []rect
}

func placeEdgeLabel(verb string, poly []point, vl viewLayout, placed []rect) (pos, offX, offY float64, box rect) {
	pillW := estimateTextWidth(verb, 9.5, true, false) + 18
	pillH := 20.0

	segLens, totalLen := polylineSegmentLengths(poly)
	if totalLen < 1 {
		mid := poly[0]
		return 0, 0, 0, rect{X: mid.X - pillW/2, Y: mid.Y - pillH/2, W: pillW, H: pillH}
	}

	ctx := labelSearchCtx{
		pillW:    pillW,
		pillH:    pillH,
		totalLen: totalLen,
		vl:       vl,
		placed:   placed,
	}
	best := labelPlacement{score: math.Inf(1)}

	cum := 0.0
	for i, sl := range segLens {
		if sl >= 14 {
			ctx.searchSegment(poly[i], poly[i+1], sl, cum, &best)
		}
		cum += sl
	}

	if math.IsInf(best.score, 1) {
		mid := poly[len(poly)/2]
		return 0, 0, 0, rect{X: mid.X - pillW/2, Y: mid.Y - pillH/2, W: pillW, H: pillH}
	}
	return best.pos, best.offX, best.offY, best.box
}

func polylineSegmentLengths(poly []point) ([]float64, float64) {
	totalLen := 0.0
	segLens := make([]float64, max(0, len(poly)-1))
	for i := 0; i+1 < len(poly); i++ {
		l := math.Abs(poly[i+1].X-poly[i].X) + math.Abs(poly[i+1].Y-poly[i].Y)
		segLens[i] = l
		totalLen += l
	}
	return segLens, totalLen
}

func (ctx *labelSearchCtx) searchSegment(a, b point, segLen, cum float64, best *labelPlacement) {
	isHoriz := math.Abs(a.Y-b.Y) < 0.5
	fracs := segmentSampleFractions(segLen, labelBaseFracs)
	offsets := labelVertOffs
	if isHoriz {
		offsets = labelHorizOffs
	}
	for _, f := range fracs {
		ax := a.X + (b.X-a.X)*f
		ay := a.Y + (b.Y-a.Y)*f
		globalFrac := (cum + segLen*f) / ctx.totalLen
		for _, off := range offsets {
			cand := rect{X: ax + off.X - ctx.pillW/2, Y: ay + off.Y - ctx.pillH/2, W: ctx.pillW, H: ctx.pillH}
			score := scoreLabelCandidate(cand, isHoriz, segLen, globalFrac, off, ctx.vl, ctx.placed)
			if score < best.score {
				best.score = score
				best.pos = clampFloat(2*globalFrac-1, -0.96, 0.96)
				best.offX = off.X
				best.offY = off.Y
				best.box = cand
			}
		}
	}
}

func segmentSampleFractions(segLen float64, base []float64) []float64 {
	if segLen < 220 {
		return base
	}
	steps := min(16, int(segLen/70))
	out := make([]float64, 0, len(base)+steps)
	out = append(out, base...)
	for k := 1; k < steps; k++ {
		out = append(out, float64(k)/float64(steps))
	}
	return out
}

func scoreLabelCandidate(cand rect, isHoriz bool, segLen, globalFrac float64, off point, vl viewLayout, placed []rect) float64 {
	score := math.Abs(globalFrac-0.5)*20 + (math.Abs(off.X)+math.Abs(off.Y))*1.6
	if !isHoriz {
		score += 10
	}
	if segLen < cand.W {
		score += 24
	}
	if !vl.StageRect.contains(cand) {
		score += 40000
	}
	cardPad := rect{X: cand.X - 3, Y: cand.Y - 3, W: cand.W + 6, H: cand.H + 6}
	for _, c := range vl.Cards {
		if cardPad.intersects(c.Abs) {
			score += 100000
		}
	}
	hdrPad := rect{X: cand.X - 2, Y: cand.Y - 2, W: cand.W + 4, H: cand.H + 4}
	for _, ct := range vl.Containers {
		hdr := rect{X: ct.Abs.X, Y: ct.Abs.Y, W: ct.Abs.W, H: ct.HeaderH}
		if hdrPad.intersects(hdr) {
			score += 25000
		}
	}
	pillPad := rect{X: cand.X - 3, Y: cand.Y - 3, W: cand.W + 6, H: cand.H + 6}
	for _, p := range placed {
		if pillPad.intersects(p) {
			score += 60000
		}
	}
	return score
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
