package render

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/arrase/gcp-arch/internal/manifest"
)

const (
	sheetPadX         = 24.0
	sheetPadY         = 24.0
	headerToStageGap  = 18.0
	stagePadTop       = 64.0
	stagePadRight     = 104.0
	stagePadBottom    = 64.0
	stagePadLeft      = 104.0
	stageMinWidth     = 760.0
	stageColGap       = 108.0
	boxPadX           = 20.0
	boxPadTop         = 12.0
	boxPadBottom      = 24.0
	boxHeaderGap      = 16.0
	boxBodyGap        = 116.0
	boxWrapColGap     = 104.0
	boxWrapRowGap     = 36.0
	boxStackGap       = 40.0
	boxProjectsRowGap = 56.0
	laneCardGap       = 36.0
	orphanShelfTopGap = 14.0
	orphanHeaderH     = 22.0
	orphanColGap      = 24.0
	orphanRowGap      = 18.0
	cardWidthDefault  = 244.0
	cardWidthWide     = 320.0
	cardWidthExtra    = 372.0
	cardPadX          = 11.0
	cardPadY          = 9.0
	cardAccentW       = 4.0
	cardIconSize      = 22.0
	cardIconGap       = 9.0
	cardSectionGap    = 7.0
	cardSafetyBuffer  = 12.0
)

type rect struct {
	X, Y, W, H float64
}

func (r rect) right() float64  { return r.X + r.W }
func (r rect) bottom() float64 { return r.Y + r.H }
func (r rect) cx() float64     { return r.X + r.W/2 }
func (r rect) cy() float64     { return r.Y + r.H/2 }

func (r rect) intersects(o rect) bool {
	return r.X < o.right() && r.right() > o.X && r.Y < o.bottom() && r.bottom() > o.Y
}

func (r rect) contains(o rect) bool {
	return o.X >= r.X-0.5 && o.Y >= r.Y-0.5 && o.right() <= r.right()+0.5 && o.bottom() <= r.bottom()+0.5
}

type viewLayout struct {
	View       PreparedView
	CanvasW    float64
	CanvasH    float64
	HeaderRect rect
	StageRect  rect
	Containers []laidOutContainer
	Cards      []laidOutCard
	NodeAbs    map[string]rect
	NodeParent map[string]string
	ContAbs    map[string]rect
}

type laidOutContainer struct {
	Node            PreparedContainerNode
	ParentID        string
	Rel             rect
	Abs             rect
	HeaderH         float64
	HasOrphanShelf  bool
	OrphanHeaderRel rect
}

type laidOutCard struct {
	Card     PreparedCard
	ParentID string
	Rel      rect
	Abs      rect
}

type measuredLane struct {
	Cards      []PreparedCard
	CardH      []float64
	W, H       float64
	CardWidths float64
}

type measuredOrphanGrid struct {
	Cards      []PreparedCard
	Cols       int
	ColWidths  []float64
	RowHeights []float64
	CardH      []float64
	W, H       float64
}

type measuredContainer struct {
	Node              PreparedContainerNode
	W, H              float64
	HeaderH           float64
	DirectLanes       []measuredLane
	Children          []*measuredContainer
	PrimaryChildren   []*measuredContainer
	SecondaryChildren []*measuredContainer
	Orphans           *measuredOrphanGrid
	BodyW, BodyH      float64
}

func layoutView(v PreparedView) viewLayout {
	leftLanes := measureLanes(v.LeftUncontainedLanes, v.IsDense)
	rightLanes := measureLanes(v.RightUncontainedLanes, v.IsDense)
	roots := make([]*measuredContainer, len(v.RootContainers))
	for i, rc := range v.RootContainers {
		roots[i] = measureContainer(rc, v.IsDense)
	}

	contentW, contentH := measureStageContent(leftLanes, roots, rightLanes)
	stageW := max(stageMinWidth, contentW+stagePadLeft+stagePadRight)
	stageH := max(320.0, contentH+stagePadTop+stagePadBottom)

	headerH := measureViewHeaderHeight(v, stageW)
	headerRect := rect{X: sheetPadX, Y: sheetPadY, W: stageW, H: headerH}
	stageRect := rect{
		X: sheetPadX,
		Y: headerRect.bottom() + headerToStageGap,
		W: stageW,
		H: stageH,
	}

	vl := viewLayout{
		View:       v,
		CanvasW:    stageRect.right() + sheetPadX,
		CanvasH:    stageRect.bottom() + sheetPadY,
		HeaderRect: headerRect,
		StageRect:  stageRect,
		NodeAbs:    make(map[string]rect),
		NodeParent: make(map[string]string),
		ContAbs:    make(map[string]rect),
	}

	curX := stageRect.X + stagePadLeft
	startY := stageRect.Y + stagePadTop

	for _, ml := range leftLanes {
		vl.placeLane(ml, "", curX, startY, curX, startY)
		curX += ml.W + stageColGap
	}
	for _, mc := range roots {
		vl.placeContainer(mc, "", curX, startY, curX, startY)
		curX += mc.W + stageColGap
	}
	for _, ml := range rightLanes {
		vl.placeLane(ml, "", curX, startY, curX, startY)
		curX += ml.W + stageColGap
	}

	return vl
}

func measureStageContent(left []measuredLane, roots []*measuredContainer, right []measuredLane) (w, h float64) {
	count := 0
	add := func(bw, bh float64) {
		if count > 0 {
			w += stageColGap
		}
		w += bw
		if bh > h {
			h = bh
		}
		count++
	}
	for _, ml := range left {
		add(ml.W, ml.H)
	}
	for _, mc := range roots {
		add(mc.W, mc.H)
	}
	for _, ml := range right {
		add(ml.W, ml.H)
	}
	return w, h
}

func measureViewHeaderHeight(v PreparedView, availW float64) float64 {
	titleW := estimateTextWidth(v.Title, 20, true, false)
	legendW := 0.0
	if len(v.LegendItems) > 0 {
		legendW = 24
		for i, item := range v.LegendItems {
			if i > 0 {
				legendW += 12
			}
			legendW += 18 + 6 + estimateTextWidth(item.Label, 11, false, false)
		}
	}
	if legendW > 0 && titleW+24+legendW > availW {
		return 78
	}
	if titleW > availW {
		lines := wrapTextLines(v.Title, availW, 20, true, false)
		return math.Ceil(float64(lines)*26) + 18
	}
	return 48
}

func measureLanes(lanes []PreparedLane, isDense bool) []measuredLane {
	out := make([]measuredLane, len(lanes))
	for i, lane := range lanes {
		out[i] = measureLane(lane, isDense)
	}
	return out
}

func measureLane(lane PreparedLane, isDense bool) measuredLane {
	w := cardWidthDefault
	for _, c := range lane.Cards {
		cw := cardWidthFor(c)
		if cw > w {
			w = cw
		}
	}
	heights := make([]float64, len(lane.Cards))
	totalH := 0.0
	for i, c := range lane.Cards {
		h := measureCardHeight(c, w, isDense)
		heights[i] = h
		if i > 0 {
			totalH += laneCardGap
		}
		totalH += h
	}
	return measuredLane{
		Cards:      lane.Cards,
		CardH:      heights,
		W:          w,
		H:          totalH,
		CardWidths: w,
	}
}

func cardWidthFor(c PreparedCard) float64 {
	if c.ExtraWide {
		return cardWidthExtra
	}
	if c.Wide {
		return cardWidthWide
	}
	return cardWidthDefault
}

func measureCardHeight(c PreparedCard, width float64, isDense bool) float64 {
	innerW := width - 2*cardPadX - cardAccentW
	h := 2*cardPadY + 2 // top/bottom padding + border

	h += measureCardHeader(c, innerW, isDense)

	if len(c.Members) > 1 {
		h += cardSectionGap + measureCardMembers(c.Members, innerW, isDense)
	} else if c.RawName != "" {
		h += cardSectionGap + measureCardRawName(c.RawName, innerW, isDense)
	}

	if len(c.InlineMeta) > 0 {
		h += cardSectionGap + measureCardMeta(c.InlineMeta, innerW)
	}
	if len(c.Badges) > 0 {
		h += cardSectionGap + measureCardBadges(c.Badges, innerW, isDense)
	}
	if len(c.OffPageRefs) > 0 {
		h += cardSectionGap + measureCardRefs(c.OffPageRefs, innerW)
	}

	h += cardSafetyBuffer
	return math.Ceil(h/2) * 2
}

func measureCardHeader(c PreparedCard, innerW float64, isDense bool) float64 {
	textW := max(80.0, innerW-cardIconSize-cardIconGap)
	titleFS := 12.0
	subFS := 10.5
	if isDense {
		titleFS = 14.0
		subFS = 11.5
	}
	titleLines := wrapTextLines(c.Title, textW, titleFS, true, false)
	textH := float64(titleLines) * titleFS * 1.32
	if c.Subtitle != "" {
		subLines := wrapTextLines(c.Subtitle, textW, subFS, false, false)
		textH += 2 + float64(subLines)*subFS*1.32
	}
	return max(cardIconSize+2, textH)
}

func measureCardMembers(members []string, innerW float64, isDense bool) float64 {
	chipFS := 8.5
	if isDense {
		chipFS = 9.5
	}
	areaW := max(80.0, innerW-14)
	chipsH := measureWrappedChips(members, areaW, chipFS, 10, 4, 4, true)
	return 12 + 14 + 4 + chipsH
}

func measureCardRawName(rawName string, innerW float64, isDense bool) float64 {
	fs := 9.5
	if isDense {
		fs = 10.5
	}
	lines := wrapTextLines(rawName, max(80.0, innerW-14), fs, false, true)
	return float64(lines)*fs*1.38 + 10
}

func measureCardMeta(rows []manifest.InlineMeta, innerW float64) float64 {
	h := 6.0 // border-top + padding-top
	for i, row := range rows {
		if i > 0 {
			h += 3
		}
		labelW := estimateTextWidth(row.Label, 9, false, false)
		valW := estimateTextWidth(row.Value, 9, false, true)
		if labelW+8+valW <= innerW {
			h += 13
			continue
		}
		valAvail := max(innerW*0.55, innerW-labelW-8)
		lines := wrapTextLines(row.Value, valAvail, 9, false, true)
		h += float64(lines) * 13
	}
	return h
}

func measureCardBadges(badges []manifest.ComponentBadge, innerW float64, isDense bool) float64 {
	chipFS := 8.5
	if isDense {
		chipFS = 9.5
	}
	labels := make([]string, len(badges))
	for i, b := range badges {
		labels[i] = b.Label
	}
	return measureWrappedChips(labels, innerW, chipFS, 12, 4, 4, true)
}

func measureCardRefs(refs []manifest.OffPageRef, innerW float64) float64 {
	labels := make([]string, len(refs))
	for i, r := range refs {
		labels[i] = "← " + r.Label
	}
	return measureWrappedChips(labels, innerW, 8.5, 14, 4, 4, false)
}

func measureWrappedChips(items []string, availW, fs, chipPadX, gapX, gapY float64, mono bool) float64 {
	if len(items) == 0 {
		return 0
	}
	singleLineH := fs*1.38 + 6
	totalH := 0.0
	curX := 0.0
	curRowH := 0.0

	for _, txt := range items {
		singleW := estimateTextWidth(txt, fs, false, mono) + chipPadX
		if singleW > availW {
			totalH = appendStackedHeight(totalH, gapY, curRowH)
			curX, curRowH = 0, 0
			lines := wrapTextLines(txt, max(40.0, availW-chipPadX), fs, false, mono)
			totalH = appendStackedHeight(totalH, gapY, float64(lines)*fs*1.38+6)
			continue
		}
		if curX > 0 && curX+gapX+singleW > availW {
			totalH = appendStackedHeight(totalH, gapY, curRowH)
			curX, curRowH = 0, 0
		}
		if curX > 0 {
			curX += gapX
		}
		curX += singleW
		curRowH = max(curRowH, singleLineH)
	}
	return appendStackedHeight(totalH, gapY, curRowH)
}

func appendStackedHeight(totalH, gapY, rowH float64) float64 {
	if rowH <= 0 {
		return totalH
	}
	if totalH > 0 {
		totalH += gapY
	}
	return totalH + rowH
}

func measureOrphanGrid(cards []PreparedCard, cols int, isDense bool) *measuredOrphanGrid {
	if len(cards) == 0 {
		return nil
	}
	if cols <= 0 {
		cols = 1
	}
	if cols > len(cards) {
		cols = len(cards)
	}
	colW := make([]float64, cols)
	for i, c := range cards {
		col := i % cols
		if cw := cardWidthFor(c); cw > colW[col] {
			colW[col] = cw
		}
	}
	rows := (len(cards) + cols - 1) / cols
	rowH := make([]float64, rows)
	cardH := make([]float64, len(cards))
	for i, c := range cards {
		col := i % cols
		row := i / cols
		h := measureCardHeight(c, colW[col], isDense)
		cardH[i] = h
		if h > rowH[row] {
			rowH[row] = h
		}
	}
	totalW := 0.0
	for i, w := range colW {
		if i > 0 {
			totalW += orphanColGap
		}
		totalW += w
	}
	totalH := 0.0
	for i, h := range rowH {
		if i > 0 {
			totalH += orphanRowGap
		}
		totalH += h
	}
	return &measuredOrphanGrid{
		Cards:      cards,
		Cols:       cols,
		ColWidths:  colW,
		RowHeights: rowH,
		CardH:      cardH,
		W:          totalW,
		H:          totalH,
	}
}

func measureContainer(node PreparedContainerNode, isDense bool) *measuredContainer {
	mc := &measuredContainer{
		Node:        node,
		DirectLanes: measureLanes(node.DirectLanes, isDense),
		Orphans:     measureOrphanGrid(node.OrphanCards, node.OrphanCols, isDense),
	}

	if hasSplitChildren(node) {
		mc.PrimaryChildren = measureChildContainers(node.PrimaryChildren, isDense)
		mc.SecondaryChildren = measureChildContainers(node.SecondaryChildren, isDense)
	} else {
		mc.Children = measureChildContainers(node.Children, isDense)
	}

	maybeNarrowWideContainer(mc)
	mc.BodyW, mc.BodyH = measureContainerBody(mc)
	contentW := mc.BodyW
	if mc.Orphans != nil && mc.Orphans.W > contentW {
		contentW = mc.Orphans.W
	}

	singleLineHeaderW := estimateContainerHeaderSingleLineWidth(node, isDense) + 16
	minBoxW := max(260.0, contentW+2*boxPadX)
	if singleLineHeaderW+2*boxPadX > minBoxW {
		minBoxW = min(singleLineHeaderW+2*boxPadX, max(minBoxW, 460.0))
	}
	mc.W = math.Ceil(minBoxW/2) * 2
	mc.HeaderH = measureContainerHeaderHeight(node, mc.W, isDense)

	bodyTotalH := mc.BodyH
	if mc.Orphans != nil {
		if bodyTotalH > 0 {
			bodyTotalH += orphanShelfTopGap
		}
		bodyTotalH += orphanHeaderH + 10 + mc.Orphans.H
	}
	if bodyTotalH < 40 {
		bodyTotalH = 40
	}
	mc.H = math.Ceil((mc.HeaderH+bodyTotalH+boxPadBottom)/2) * 2
	return mc
}

func hasSplitChildren(node PreparedContainerNode) bool {
	return node.LayoutMode == LayoutSplitTwoColumn ||
		node.LayoutMode == LayoutSplitTopBottom ||
		node.LayoutMode == LayoutSplitSideStack
}

// maybeNarrowWideContainer switches an overly panoramic ORG, FOLDER, or PROJECT container
// from horizontal/side-split layout to vertical stacking when doing so yields a more balanced
// landscape aspect ratio (preventing 3x-5x panoramic strips on multi-folder/multi-project views).
func maybeNarrowWideContainer(mc *measuredContainer) {
	switch mc.Node.Kind {
	case manifest.ContainerOrg, manifest.ContainerFolder, manifest.ContainerProject:
	default:
		return
	}
	if mc.Node.LayoutMode == LayoutStackVertical || mc.Node.LayoutMode == LayoutSplitTopBottom {
		return
	}
	allKids := mc.Children
	if len(allKids) == 0 {
		allKids = make([]*measuredContainer, 0, len(mc.PrimaryChildren)+len(mc.SecondaryChildren))
		allKids = append(allKids, mc.PrimaryChildren...)
		allKids = append(allKids, mc.SecondaryChildren...)
	}
	if len(allKids) < 2 {
		return
	}

	curW, curH := measureContainerBody(mc)
	if curW <= 1800 || curH <= 0 || curW/curH <= 2.15 {
		return
	}
	stackW, stackH := measureVerticalStack(allKids, boxStackGap)
	if len(mc.DirectLanes) > 0 {
		lw, lh := measureDirectLanesBlock(mc.DirectLanes, 0)
		stackW = max(stackW, lw)
		stackH += lh + boxStackGap
	}
	if stackH <= 0 {
		return
	}
	if aspectBalanceScore(stackW, stackH) < aspectBalanceScore(curW, curH) {
		mc.Node.LayoutMode = LayoutStackVertical
		mc.Children = allKids
		mc.PrimaryChildren = nil
		mc.SecondaryChildren = nil
	}
}

func aspectBalanceScore(w, h float64) float64 {
	const targetAR = 1.65
	ar := w / max(h, 1.0)
	if ar >= targetAR {
		return ar / targetAR
	}
	return targetAR / ar
}

func measureChildContainers(kids []PreparedContainerNode, isDense bool) []*measuredContainer {
	out := make([]*measuredContainer, len(kids))
	for i, k := range kids {
		out[i] = measureContainer(k, isDense)
	}
	return out
}

func measureContainerBody(mc *measuredContainer) (w, h float64) {
	if len(mc.Children) == 0 && len(mc.PrimaryChildren) == 0 && len(mc.SecondaryChildren) == 0 {
		return measureDirectLanesBlock(mc.DirectLanes, mc.Node.WrapLaneCols)
	}

	lanesW, lanesH := measureDirectLanesBlock(mc.DirectLanes, 0)
	var kidsW, kidsH float64

	switch mc.Node.LayoutMode {
	case LayoutStackVertical:
		kidsW, kidsH = measureVerticalStack(mc.Children, boxStackGap)
	case LayoutSplitTwoColumn, LayoutSplitSideStack:
		pW, pH := measureHorizontalRow(mc.PrimaryChildren, boxBodyGap)
		sW, sH := measureVerticalStack(mc.SecondaryChildren, boxStackGap)
		kidsW, kidsH = combineHorizontal(pW, pH, sW, sH, boxBodyGap)
	case LayoutSplitTopBottom:
		pW, pH := measureHorizontalRow(mc.PrimaryChildren, boxBodyGap)
		maxRowW := max(pW*1.12, 900.0)
		sW, sH := measureWrappedRow(mc.SecondaryChildren, maxRowW, boxProjectsRowGap, boxStackGap)
		kidsW = max(pW, sW)
		if pH > 0 && sH > 0 {
			kidsH = pH + boxStackGap + sH
		} else {
			kidsH = pH + sH
		}
	default:
		kidsW, kidsH = measureHorizontalRow(mc.Children, boxBodyGap)
	}

	if lanesW == 0 {
		return kidsW, kidsH
	}
	if mc.Node.LayoutMode == LayoutStackVertical || mc.Node.LayoutMode == LayoutSplitTopBottom {
		return max(lanesW, kidsW), lanesH + boxStackGap + kidsH
	}
	return combineHorizontal(lanesW, lanesH, kidsW, kidsH, boxBodyGap)
}

func measureDirectLanesBlock(lanes []measuredLane, wrapCols int) (w, h float64) {
	if len(lanes) == 0 {
		return 0, 0
	}
	if wrapCols <= 0 || len(lanes) <= wrapCols {
		return measureDirectLanesRow(lanes)
	}
	colW, rowH := measureLaneGridDims(lanes, wrapCols)
	return sumWithGap(colW, boxWrapColGap), sumWithGap(rowH, boxWrapRowGap)
}

func measureDirectLanesRow(lanes []measuredLane) (w, h float64) {
	for i, ml := range lanes {
		if i > 0 {
			w += boxBodyGap
		}
		w += ml.W
		h = max(h, ml.H)
	}
	return w, h
}

func measureLaneGridDims(lanes []measuredLane, cols int) (colW, rowH []float64) {
	colW = make([]float64, cols)
	rowH = make([]float64, (len(lanes)+cols-1)/cols)
	for i, ml := range lanes {
		c := i % cols
		r := i / cols
		colW[c] = max(colW[c], ml.W)
		rowH[r] = max(rowH[r], ml.H)
	}
	return colW, rowH
}

func sumWithGap(values []float64, gap float64) float64 {
	total := 0.0
	for i, v := range values {
		if i > 0 {
			total += gap
		}
		total += v
	}
	return total
}

func measureHorizontalRow(kids []*measuredContainer, gap float64) (w, h float64) {
	for i, k := range kids {
		if i > 0 {
			w += gap
		}
		w += k.W
		if k.H > h {
			h = k.H
		}
	}
	return w, h
}

func measureVerticalStack(kids []*measuredContainer, gap float64) (w, h float64) {
	for i, k := range kids {
		if i > 0 {
			h += gap
		}
		if k.W > w {
			w = k.W
		}
		h += k.H
	}
	return w, h
}

func measureWrappedRow(kids []*measuredContainer, maxRowW, colGap, rowGap float64) (w, h float64) {
	curX, curRowH := 0.0, 0.0
	for _, k := range kids {
		if curX > 0 && curX+colGap+k.W > maxRowW {
			w, h = commitWrappedRow(w, h, curX, curRowH, rowGap)
			curX, curRowH = 0, 0
		}
		if curX > 0 {
			curX += colGap
		}
		curX += k.W
		curRowH = max(curRowH, k.H)
	}
	if curRowH > 0 {
		w, h = commitWrappedRow(w, h, curX, curRowH, rowGap)
	}
	return w, h
}

func commitWrappedRow(w, h, rowW, rowH, rowGap float64) (float64, float64) {
	w = max(w, rowW)
	if h > 0 {
		h += rowGap
	}
	return w, h + rowH
}

func combineHorizontal(w1, h1, w2, h2, gap float64) (float64, float64) {
	if w1 == 0 {
		return w2, h2
	}
	if w2 == 0 {
		return w1, h1
	}
	return w1 + gap + w2, max(h1, h2)
}

func estimateContainerHeaderSingleLineWidth(node PreparedContainerNode, isDense bool) float64 {
	titleFS := 12.5
	if isDense {
		titleFS = 14.0
	}
	w := estimateTextWidth(node.KindPill, 9.5, true, true) + 14
	w += 8 + estimateTextWidth(node.Title, titleFS, true, false)
	if node.Subtitle != "" {
		w += 8 + estimateTextWidth(node.Subtitle, 10, false, true)
	}
	for _, b := range node.Badges {
		w += 8 + estimateTextWidth(b, 9.5, false, true) + 14
	}
	return w
}

func measureContainerHeaderHeight(node PreparedContainerNode, containerW float64, isDense bool) float64 {
	availW := max(140.0, containerW-2*boxPadX)
	titleFS := 12.5
	rowH := 21.0
	if isDense {
		titleFS = 14.0
		rowH = 23.0
	}

	items := make([]float64, 0, 3+len(node.Badges))
	items = append(items, estimateTextWidth(node.KindPill, 9.5, true, true)+14)
	items = append(items, estimateTextWidth(node.Title, titleFS, true, false))
	if node.Subtitle != "" {
		items = append(items, estimateTextWidth(node.Subtitle, 10, false, true))
	}
	for _, b := range node.Badges {
		items = append(items, estimateTextWidth(b, 9.5, false, true)+14)
	}

	rows := 1
	curX := 0.0
	for _, iw := range items {
		var added int
		added, curX = advanceHeaderRow(curX, iw, availW, 8)
		rows += added
	}

	headerBlock := boxPadTop + float64(rows)*rowH + float64(rows-1)*4 + 9
	return math.Ceil(headerBlock + boxHeaderGap)
}

func advanceHeaderRow(curX, iw, availW, gap float64) (addedRows int, nextX float64) {
	if iw > availW {
		if curX > 0 {
			addedRows++
		}
		extra := int(math.Ceil(iw / availW))
		return addedRows + max(0, extra-1), availW
	}
	if curX > 0 && curX+gap+iw > availW {
		return 1, iw
	}
	if curX > 0 {
		curX += gap
	}
	return 0, curX + iw
}

func (vl *viewLayout) placeLane(ml measuredLane, parentID string, relX, relY, absX, absY float64) {
	y := 0.0
	for i, c := range ml.Cards {
		r := rect{X: relX, Y: relY + y, W: ml.W, H: ml.CardH[i]}
		a := rect{X: absX, Y: absY + y, W: ml.W, H: ml.CardH[i]}
		vl.Cards = append(vl.Cards, laidOutCard{
			Card:     c,
			ParentID: parentID,
			Rel:      r,
			Abs:      a,
		})
		vl.NodeAbs[c.ComponentID] = a
		vl.NodeParent[c.ComponentID] = parentID
		y += ml.CardH[i] + laneCardGap
	}
}

func (vl *viewLayout) placeContainer(mc *measuredContainer, parentID string, relX, relY, absX, absY float64) {
	cRel := rect{X: relX, Y: relY, W: mc.W, H: mc.H}
	cAbs := rect{X: absX, Y: absY, W: mc.W, H: mc.H}
	lc := laidOutContainer{
		Node:     mc.Node,
		ParentID: parentID,
		Rel:      cRel,
		Abs:      cAbs,
		HeaderH:  mc.HeaderH,
	}

	bodyRelX := boxPadX
	bodyRelY := mc.HeaderH
	if mc.Orphans != nil {
		shelfRelY := bodyRelY
		if mc.BodyH > 0 {
			shelfRelY += mc.BodyH + orphanShelfTopGap
		}
		lc.HasOrphanShelf = true
		lc.OrphanHeaderRel = rect{
			X: boxPadX,
			Y: shelfRelY,
			W: mc.W - 2*boxPadX,
			H: orphanHeaderH,
		}
	}

	vl.Containers = append(vl.Containers, lc)
	vl.ContAbs[mc.Node.ID] = cAbs
	vl.NodeAbs[mc.Node.ID] = cAbs
	vl.NodeParent[mc.Node.ID] = parentID

	vl.placeContainerBody(mc, bodyRelX, bodyRelY, absX, absY)
	if mc.Orphans != nil {
		gridRelY := lc.OrphanHeaderRel.bottom() + 10
		vl.placeOrphanGrid(mc.Orphans, mc.Node.ID, boxPadX, gridRelY, absX+boxPadX, absY+gridRelY)
	}
}

func (vl *viewLayout) placeContainerBody(mc *measuredContainer, relX, relY, parentAbsX, parentAbsY float64) {
	pid := mc.Node.ID
	if len(mc.Children) == 0 && len(mc.PrimaryChildren) == 0 && len(mc.SecondaryChildren) == 0 {
		vl.placeDirectLanes(mc.DirectLanes, mc.Node.WrapLaneCols, pid, relX, relY, parentAbsX+relX, parentAbsY+relY)
		return
	}

	curX, curY := relX, relY
	if len(mc.DirectLanes) > 0 {
		lanesW, lanesH := measureDirectLanesBlock(mc.DirectLanes, 0)
		vl.placeDirectLanes(mc.DirectLanes, 0, pid, curX, curY, parentAbsX+curX, parentAbsY+curY)
		if mc.Node.LayoutMode == LayoutStackVertical || mc.Node.LayoutMode == LayoutSplitTopBottom {
			curY += lanesH + boxStackGap
		} else {
			curX += lanesW + boxBodyGap
		}
	}

	switch mc.Node.LayoutMode {
	case LayoutStackVertical:
		vl.placeVerticalStack(mc.Children, pid, curX, curY, parentAbsX, parentAbsY, boxStackGap)
	case LayoutSplitTwoColumn, LayoutSplitSideStack:
		pW, _ := measureHorizontalRow(mc.PrimaryChildren, boxBodyGap)
		vl.placeHorizontalRow(mc.PrimaryChildren, pid, curX, curY, parentAbsX, parentAbsY, boxBodyGap)
		secX := curX
		if pW > 0 {
			secX += pW + boxBodyGap
		}
		vl.placeVerticalStack(mc.SecondaryChildren, pid, secX, curY, parentAbsX, parentAbsY, boxStackGap)
	case LayoutSplitTopBottom:
		pW, pH := measureHorizontalRow(mc.PrimaryChildren, boxBodyGap)
		vl.placeHorizontalRow(mc.PrimaryChildren, pid, curX, curY, parentAbsX, parentAbsY, boxBodyGap)
		secY := curY
		if pH > 0 {
			secY += pH + boxStackGap
		}
		maxRowW := max(pW*1.12, 900.0)
		vl.placeWrappedRow(mc.SecondaryChildren, pid, wrappedRowSpec{
			relX:       curX,
			relY:       secY,
			parentAbsX: parentAbsX,
			parentAbsY: parentAbsY,
			maxRowW:    maxRowW,
			colGap:     boxProjectsRowGap,
			rowGap:     boxStackGap,
		})
	default:
		vl.placeHorizontalRow(mc.Children, pid, curX, curY, parentAbsX, parentAbsY, boxBodyGap)
	}
}

func (vl *viewLayout) placeDirectLanes(lanes []measuredLane, wrapCols int, parentID string, relX, relY, absX, absY float64) {
	if len(lanes) == 0 {
		return
	}
	if wrapCols <= 0 || len(lanes) <= wrapCols {
		x := 0.0
		for _, ml := range lanes {
			vl.placeLane(ml, parentID, relX+x, relY, absX+x, absY)
			x += ml.W + boxBodyGap
		}
		return
	}
	colW, rowH := measureLaneGridDims(lanes, wrapCols)
	rows := len(rowH)
	colX := make([]float64, wrapCols)
	for c := 1; c < wrapCols; c++ {
		colX[c] = colX[c-1] + colW[c-1] + boxWrapColGap
	}
	rowY := make([]float64, rows)
	for r := 1; r < rows; r++ {
		rowY[r] = rowY[r-1] + rowH[r-1] + boxWrapRowGap
	}
	for i, ml := range lanes {
		c := i % wrapCols
		r := i / wrapCols
		vl.placeLane(ml, parentID, relX+colX[c], relY+rowY[r], absX+colX[c], absY+rowY[r])
	}
}

func (vl *viewLayout) placeHorizontalRow(kids []*measuredContainer, parentID string, relX, relY, parentAbsX, parentAbsY, gap float64) {
	x := relX
	for _, k := range kids {
		vl.placeContainer(k, parentID, x, relY, parentAbsX+x, parentAbsY+relY)
		x += k.W + gap
	}
}

func (vl *viewLayout) placeVerticalStack(kids []*measuredContainer, parentID string, relX, relY, parentAbsX, parentAbsY, gap float64) {
	y := relY
	for _, k := range kids {
		vl.placeContainer(k, parentID, relX, y, parentAbsX+relX, parentAbsY+y)
		y += k.H + gap
	}
}

type wrappedRowSpec struct {
	relX, relY             float64
	parentAbsX, parentAbsY float64
	maxRowW                float64
	colGap, rowGap         float64
}

func (vl *viewLayout) placeWrappedRow(kids []*measuredContainer, parentID string, spec wrappedRowSpec) {
	curX, curY, rowH := 0.0, spec.relY, 0.0
	for _, k := range kids {
		if curX > 0 && curX+spec.colGap+k.W > spec.maxRowW {
			curY += rowH + spec.rowGap
			curX, rowH = 0, 0
		}
		x := spec.relX + curX
		vl.placeContainer(k, parentID, x, curY, spec.parentAbsX+x, spec.parentAbsY+curY)
		curX += k.W + spec.colGap
		if k.H > rowH {
			rowH = k.H
		}
	}
}

func (vl *viewLayout) placeOrphanGrid(g *measuredOrphanGrid, parentID string, relX, relY, absX, absY float64) {
	colX := make([]float64, g.Cols)
	for c := 1; c < g.Cols; c++ {
		colX[c] = colX[c-1] + g.ColWidths[c-1] + orphanColGap
	}
	rowY := make([]float64, len(g.RowHeights))
	for r := 1; r < len(g.RowHeights); r++ {
		rowY[r] = rowY[r-1] + g.RowHeights[r-1] + orphanRowGap
	}
	for i, c := range g.Cards {
		col := i % g.Cols
		row := i / g.Cols
		r := rect{X: relX + colX[col], Y: relY + rowY[row], W: g.ColWidths[col], H: g.CardH[i]}
		a := rect{X: absX + colX[col], Y: absY + rowY[row], W: g.ColWidths[col], H: g.CardH[i]}
		vl.Cards = append(vl.Cards, laidOutCard{
			Card:     c,
			ParentID: parentID,
			Rel:      r,
			Abs:      a,
		})
		vl.NodeAbs[c.ComponentID] = a
		vl.NodeParent[c.ComponentID] = parentID
	}
}

// estimateTextWidth conservatively estimates pixel width for Inter / JetBrains Mono text
// across Linux, macOS, and Windows fallback fonts to prevent text clipping inside draw.io cards.
func estimateTextWidth(s string, fontSize float64, bold, mono bool) float64 {
	if s == "" {
		return 0
	}
	if mono {
		factor := 0.65
		if bold {
			factor = 0.68
		}
		return float64(utf8.RuneCountInString(s)) * fontSize * factor
	}
	sum := 0.0
	for _, r := range s {
		switch {
		case r == ' ':
			sum += 0.30
		case strings.ContainsRune("ilI1.,:;|!'`tfrj", r):
			sum += 0.36
		case strings.ContainsRune("mwMW@#%&", r):
			sum += 0.88
		case unicode.IsUpper(r):
			sum += 0.68
		default:
			sum += 0.56
		}
	}
	if bold {
		sum *= 1.13
	}
	return sum * fontSize
}

func wrapTextLines(s string, availW, fontSize float64, bold, mono bool) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if availW <= 0 {
		return 1
	}
	tokens := splitWrapTokens(s)
	lines := 1
	curW := 0.0
	spaceW := estimateTextWidth(" ", fontSize, bold, mono)

	for _, tok := range tokens {
		tokW := estimateTextWidth(tok, fontSize, bold, mono)
		var added int
		added, curW = advanceWrappedLine(curW, tokW, availW, spaceW, strings.HasSuffix(tok, "_"))
		lines += added
	}
	return lines
}

func advanceWrappedLine(curW, tokW, availW, spaceW float64, noLeadingSpace bool) (addedLines int, nextW float64) {
	if tokW > availW {
		if curW > 0 {
			addedLines++
		}
		parts := int(math.Ceil(tokW / availW))
		addedLines += max(0, parts-1)
		rem := math.Mod(tokW, availW)
		if rem == 0 {
			return addedLines, availW
		}
		return addedLines, rem
	}
	need := tokW
	if curW > 0 && !noLeadingSpace {
		need += spaceW
	}
	if curW > 0 && curW+need > availW {
		return 1, tokW
	}
	return 0, curW + need
}

// splitWrapTokens splits s on whitespace and after '-' or '_' boundaries so long GCP identifiers
// estimate wrapping closely to CSS overflow-wrap: anywhere / break-word.
func splitWrapTokens(s string) []string {
	var out []string
	for _, field := range strings.Fields(s) {
		start := 0
		for i, r := range field {
			if r == '-' || r == '_' || r == '/' {
				end := i + utf8.RuneLen(r)
				out = append(out, field[start:end])
				start = end
			}
		}
		if start < len(field) {
			out = append(out, field[start:])
		}
	}
	return out
}

func formatFloat(v float64) string {
	rounded := math.Round(v*100) / 100
	if rounded == math.Trunc(rounded) {
		return fmt.Sprintf("%.0f", rounded)
	}
	s := fmt.Sprintf("%.2f", rounded)
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}
