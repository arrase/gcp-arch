package render

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"strings"

	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

const (
	colorSlate50   = "#f8fafc"
	colorSlate100  = "#f1f5f9"
	colorSlate300  = "#cbd5e1"
	colorSlate600  = "#475569"
	colorSlate800  = "#1e293b"
	colorIndigo500 = "#6366f1"
	colorBlue600   = "#2563eb"
	colorSky600    = "#0284c7"
	colorCyan600   = "#0891b2"
	colorViolet600 = "#7c3aed"
	colorAmber600  = "#d97706"
	colorTeal600   = "#0d9488"
)

type mxFile struct {
	XMLName  xml.Name    `xml:"mxfile"`
	Host     string      `xml:"host,attr"`
	Version  string      `xml:"version,attr"`
	Diagrams []mxDiagram `xml:"diagram"`
}

type mxDiagram struct {
	ID    string       `xml:"id,attr"`
	Name  string       `xml:"name,attr"`
	Model mxGraphModel `xml:"mxGraphModel"`
}

type mxGraphModel struct {
	DX         string `xml:"dx,attr"`
	DY         string `xml:"dy,attr"`
	Grid       string `xml:"grid,attr"`
	GridSize   string `xml:"gridSize,attr"`
	Guides     string `xml:"guides,attr"`
	Tooltips   string `xml:"tooltips,attr"`
	Connect    string `xml:"connect,attr"`
	Arrows     string `xml:"arrows,attr"`
	Fold       string `xml:"fold,attr"`
	Page       string `xml:"page,attr"`
	PageScale  string `xml:"pageScale,attr"`
	PageWidth  string `xml:"pageWidth,attr"`
	PageHeight string `xml:"pageHeight,attr"`
	Math       string `xml:"math,attr"`
	Shadow     string `xml:"shadow,attr"`
	Background string `xml:"background,attr"`
	Root       mxRoot `xml:"root"`
}

type mxRoot struct {
	Cells []mxCell `xml:"mxCell"`
}

type mxCell struct {
	ID          string      `xml:"id,attr"`
	Value       string      `xml:"value,attr,omitempty"`
	Style       string      `xml:"style,attr,omitempty"`
	Vertex      string      `xml:"vertex,attr,omitempty"`
	Edge        string      `xml:"edge,attr,omitempty"`
	Connectable string      `xml:"connectable,attr,omitempty"`
	Parent      string      `xml:"parent,attr,omitempty"`
	Source      string      `xml:"source,attr,omitempty"`
	Target      string      `xml:"target,attr,omitempty"`
	Geometry    *mxGeometry `xml:"mxGeometry,omitempty"`
}

type mxGeometry struct {
	X        string   `xml:"x,attr,omitempty"`
	Y        string   `xml:"y,attr,omitempty"`
	Width    string   `xml:"width,attr,omitempty"`
	Height   string   `xml:"height,attr,omitempty"`
	Relative string   `xml:"relative,attr,omitempty"`
	As       string   `xml:"as,attr"`
	Points   *mxArray `xml:"Array,omitempty"`
	Offset   *mxPoint `xml:"mxPoint,omitempty"`
}

type mxArray struct {
	As     string    `xml:"as,attr"`
	Points []mxPoint `xml:"mxPoint"`
}

type mxPoint struct {
	X  string `xml:"x,attr,omitempty"`
	Y  string `xml:"y,attr,omitempty"`
	As string `xml:"as,attr,omitempty"`
}

type containerTheme struct {
	Fill        string
	Stroke      string
	StrokeWidth string
	Dashed      bool
	PillBG      string
}

type badgeTheme struct {
	BG     string
	Color  string
	Border string
}

type edgeTheme struct {
	Stroke      string
	StrokeWidth string
	DashPattern string
}

func emitDrawioXML(doc *PreparedDocument, reg *icons.Registry) ([]byte, error) {
	file := mxFile{
		Host:     "gcp-arch",
		Version:  "1.0",
		Diagrams: make([]mxDiagram, len(doc.Views)),
	}

	usedNames := make(map[string]int, len(doc.Views))
	for i, view := range doc.Views {
		vl := layoutView(view)
		edges := routeViewEdges(vl)
		file.Diagrams[i] = buildViewDiagram(vl, edges, reg, usedNames)
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(file); err != nil {
		return nil, fmt.Errorf("encode drawio xml: %w", err)
	}
	if err := enc.Flush(); err != nil {
		return nil, fmt.Errorf("flush drawio xml: %w", err)
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func buildViewDiagram(vl viewLayout, edges []routedEdge, reg *icons.Registry, usedNames map[string]int) mxDiagram {
	name := strings.TrimSpace(vl.View.Title)
	if name == "" {
		name = vl.View.ID
	}
	usedNames[name]++
	if usedNames[name] > 1 {
		name = fmt.Sprintf("%s (%d)", name, usedNames[name])
	}

	cells := make([]mxCell, 0, 4+len(vl.Containers)*2+len(vl.Cards)+len(edges)*2)
	cells = append(cells,
		mxCell{ID: "0"},
		mxCell{ID: "1", Parent: "0"},
		buildStageCell(vl.StageRect),
		buildHeaderCell(vl.View, vl.HeaderRect),
	)

	cardSet := make(map[string]bool, len(vl.Cards))
	for _, c := range vl.Cards {
		cardSet[c.Card.ComponentID] = true
	}

	for _, ct := range vl.Containers {
		cells = append(cells, buildContainerCell(ct, vl.View.IsDense))
		if ct.HasOrphanShelf {
			cells = append(cells, buildOrphanHeaderCell(ct))
		}
	}

	for _, c := range vl.Cards {
		cells = append(cells, buildCardCell(c, vl.View.IsDense, reg))
	}

	for i, re := range edges {
		edgeCell, labelCell := buildEdgeCells(i, re, cardSet)
		cells = append(cells, edgeCell)
		if labelCell != nil {
			cells = append(cells, *labelCell)
		}
	}

	return mxDiagram{
		ID:   vl.View.ID,
		Name: name,
		Model: mxGraphModel{
			DX:         formatFloat(vl.CanvasW),
			DY:         formatFloat(vl.CanvasH),
			Grid:       "1",
			GridSize:   "10",
			Guides:     "1",
			Tooltips:   "1",
			Connect:    "1",
			Arrows:     "1",
			Fold:       "1",
			Page:       "0",
			PageScale:  "1",
			PageWidth:  formatFloat(vl.CanvasW),
			PageHeight: formatFloat(vl.CanvasH),
			Math:       "0",
			Shadow:     "0",
			Background: colorSlate50,
			Root:       mxRoot{Cells: cells},
		},
	}
}

func buildStageCell(r rect) mxCell {
	return mxCell{
		ID:          "stage",
		Value:       "",
		Style:       "rounded=1;absoluteArcSize=1;arcSize=12;fillColor=#ffffff;strokeColor=#cbd5e1;strokeWidth=1;pointerEvents=0;movable=0;resizable=0;",
		Vertex:      "1",
		Connectable: "0",
		Parent:      "1",
		Geometry:    rectGeometry(r),
	}
}

func buildHeaderCell(v PreparedView, r rect) mxCell {
	return mxCell{
		ID:          "hdr",
		Value:       buildHeaderHTML(v),
		Style:       "text;html=1;nl2Br=0;whiteSpace=wrap;overflow=fill;fillColor=none;strokeColor=none;verticalAlign=top;align=left;spacing=0;",
		Vertex:      "1",
		Connectable: "0",
		Parent:      "1",
		Geometry:    rectGeometry(r),
	}
}

func buildHeaderHTML(v PreparedView) string {
	var b strings.Builder
	b.WriteString(`<div style="box-sizing:border-box;width:100%;display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:12px 24px;padding-bottom:10px;border-bottom:2px solid #cbd5e1;font-family:Inter,Helvetica,Arial,sans-serif;">`)
	b.WriteString(`<div style="font-size:20px;font-weight:700;color:#0f172a;line-height:1.25;">`)
	b.WriteString(html.EscapeString(v.Title))
	b.WriteString(`</div>`)
	if len(v.LegendItems) > 0 {
		b.WriteString(`<div style="display:flex;flex-wrap:wrap;align-items:center;gap:12px;padding:7px 12px;background:#ffffff;border:1px solid #cbd5e1;border-radius:8px;">`)
		for _, item := range v.LegendItems {
			b.WriteString(`<span style="display:inline-flex;align-items:center;gap:6px;font-size:11px;font-weight:500;color:#334155;white-space:nowrap;">`)
			b.WriteString(`<span style="display:inline-block;width:18px;height:3px;border-radius:2px;background:`)
			b.WriteString(legendSwatchBackground(item.CSSClass))
			b.WriteString(`;"></span>`)
			b.WriteString(html.EscapeString(item.Label))
			b.WriteString(`</span>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func buildContainerCell(ct laidOutContainer, isDense bool) mxCell {
	theme := containerStyleTheme(ct.Node.Kind, ct.Node.ExposureLower)
	parent := "1"
	if ct.ParentID != "" {
		parent = containerCellID(ct.ParentID)
	}
	var style strings.Builder
	style.WriteString("rounded=1;absoluteArcSize=1;arcSize=10;whiteSpace=wrap;html=1;nl2Br=0;overflow=width;container=1;collapsible=0;recursiveResize=0;")
	fmt.Fprintf(&style, "fillColor=%s;strokeColor=%s;strokeWidth=%s;", theme.Fill, theme.Stroke, theme.StrokeWidth)
	if theme.Dashed {
		style.WriteString("dashed=1;dashPattern=6 4;")
	}
	style.WriteString("verticalAlign=top;align=left;spacing=0;pointerEvents=0;")

	return mxCell{
		ID:       containerCellID(ct.Node.ID),
		Value:    buildContainerHeaderHTML(ct.Node, theme.PillBG, isDense),
		Style:    style.String(),
		Vertex:   "1",
		Parent:   parent,
		Geometry: rectGeometry(ct.Rel),
	}
}

func buildContainerHeaderHTML(n PreparedContainerNode, pillBG string, isDense bool) string {
	titleFS := "12.5px"
	if isDense {
		titleFS = "14px"
	}
	var b strings.Builder
	b.WriteString(`<div style="box-sizing:border-box;width:100%;display:flex;flex-wrap:wrap;align-items:center;gap:4px 8px;padding:12px 20px 8px 20px;border-bottom:1px solid rgba(148,163,184,0.45);font-family:Inter,Helvetica,Arial,sans-serif;text-align:left;">`)
	fmt.Fprintf(&b, `<span style="font-family:JetBrains Mono,monospace;font-size:9.5px;font-weight:600;padding:2px 6px;border-radius:4px;background:%s;color:#ffffff;letter-spacing:0.04em;text-transform:uppercase;white-space:nowrap;">%s</span>`, pillBG, html.EscapeString(n.KindPill))
	fmt.Fprintf(&b, `<span style="font-size:%s;font-weight:700;color:#0f172a;overflow-wrap:anywhere;">%s</span>`, titleFS, html.EscapeString(n.Title))
	if n.Subtitle != "" {
		fmt.Fprintf(&b, `<span style="font-family:JetBrains Mono,monospace;font-size:10px;color:#475569;overflow-wrap:anywhere;">%s</span>`, html.EscapeString(n.Subtitle))
	}
	for _, badge := range n.Badges {
		fmt.Fprintf(&b, `<span style="font-family:JetBrains Mono,monospace;font-size:9.5px;padding:2px 6px;border-radius:4px;background:#ffffff;border:1px solid #cbd5e1;color:#334155;overflow-wrap:anywhere;">%s</span>`, html.EscapeString(badge))
	}
	b.WriteString(`</div>`)
	return b.String()
}

func buildOrphanHeaderCell(ct laidOutContainer) mxCell {
	val := `<div style="box-sizing:border-box;width:100%;padding-top:8px;border-top:1px dashed rgba(148,163,184,0.5);font-family:JetBrains Mono,monospace;font-size:9.5px;font-weight:500;text-transform:uppercase;letter-spacing:0.05em;color:#64748b;text-align:left;">STANDALONE / CROSS-VIEW RESOURCES</div>`
	return mxCell{
		ID:          "orphan_" + ct.Node.ID,
		Value:       val,
		Style:       "text;html=1;nl2Br=0;whiteSpace=wrap;overflow=fill;fillColor=none;strokeColor=none;verticalAlign=top;align=left;spacing=0;pointerEvents=0;",
		Vertex:      "1",
		Connectable: "0",
		Parent:      containerCellID(ct.Node.ID),
		Geometry:    rectGeometry(ct.OrphanHeaderRel),
	}
}

func buildCardCell(c laidOutCard, isDense bool, reg *icons.Registry) mxCell {
	parent := "1"
	if c.ParentID != "" {
		parent = containerCellID(c.ParentID)
	}
	return mxCell{
		ID:       cardCellID(c.Card.ComponentID),
		Value:    buildCardHTML(c.Card, isDense, reg),
		Style:    "rounded=1;absoluteArcSize=1;arcSize=8;whiteSpace=wrap;html=1;nl2Br=0;overflow=fill;fillColor=#ffffff;strokeColor=#cbd5e1;strokeWidth=1.5;shadow=1;verticalAlign=top;align=left;spacing=0;",
		Vertex:   "1",
		Parent:   parent,
		Geometry: rectGeometry(c.Rel),
	}
}

func buildCardHTML(c PreparedCard, isDense bool, reg *icons.Registry) string {
	titleFS, subFS, rawFS, chipFS := "12px", "10.5px", "9.5px", "8.5px"
	if isDense {
		titleFS, subFS, rawFS, chipFS = "14px", "11.5px", "10.5px", "9.5px"
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<div style="box-sizing:border-box;width:100%%;height:100%%;padding:9px 11px;border-left:4px solid %s;border-radius:7px;font-family:Inter,Helvetica,Arial,sans-serif;text-align:left;display:flex;flex-direction:column;gap:7px;">`, roleAccentColor(c.RoleTag))

	writeCardHeaderHTML(&b, c, reg, titleFS, subFS)
	writeCardMembersHTML(&b, c, rawFS, chipFS)
	writeCardInlineMetaHTML(&b, c.InlineMeta)
	writeCardBadgesHTML(&b, c.Badges, chipFS)
	writeCardOffPageRefsHTML(&b, c.OffPageRefs)

	b.WriteString(`</div>`)
	return b.String()
}

func writeCardHeaderHTML(b *strings.Builder, c PreparedCard, reg *icons.Registry, titleFS, subFS string) {
	b.WriteString(`<div style="display:flex;align-items:flex-start;gap:9px;">`)
	fmt.Fprintf(b, `<img src="%s" style="width:22px;height:22px;object-fit:contain;flex-shrink:0;margin-top:1px;"/>`, reg.DataURI(c.IconKey))
	b.WriteString(`<div style="min-width:0;flex:1;display:flex;flex-direction:column;gap:2px;">`)
	fmt.Fprintf(b, `<div style="font-size:%s;font-weight:700;color:#0f172a;line-height:1.25;overflow-wrap:break-word;word-break:normal;">%s</div>`, titleFS, formatBreakableHTML(c.Title))
	if c.Subtitle != "" {
		fmt.Fprintf(b, `<div style="font-size:%s;font-weight:500;color:#475569;line-height:1.25;overflow-wrap:anywhere;">%s</div>`, subFS, html.EscapeString(c.Subtitle))
	}
	b.WriteString(`</div></div>`)
}

func writeCardMembersHTML(b *strings.Builder, c PreparedCard, rawFS, chipFS string) {
	if len(c.Members) > 1 {
		b.WriteString(`<div style="display:flex;flex-direction:column;gap:4px;background:#eef2ff;border:1px solid #c7d2fe;border-radius:5px;padding:5px 6px;">`)
		fmt.Fprintf(b, `<div style="font-size:9px;font-weight:700;color:#3730a3;text-transform:uppercase;letter-spacing:0.04em;">%d resources</div>`, len(c.Members))
		b.WriteString(`<div style="display:flex;flex-wrap:wrap;gap:3px;">`)
		for _, m := range c.Members {
			fmt.Fprintf(b, `<span style="font-family:JetBrains Mono,monospace;font-size:%s;font-weight:500;color:#1e1b4b;background:#ffffff;border:1px solid #c7d2fe;border-radius:3px;padding:1px 4px;line-height:1.25;overflow-wrap:anywhere;max-width:100%%;">%s</span>`, chipFS, html.EscapeString(m))
		}
		b.WriteString(`</div></div>`)
		return
	}
	if c.RawName != "" {
		fmt.Fprintf(b, `<div style="font-family:JetBrains Mono,monospace;font-size:%s;color:#334155;background:#f8fafc;border:1px solid #e2e8f0;border-radius:4px;padding:3px 6px;line-height:1.3;overflow-wrap:break-word;word-break:normal;">%s</div>`, rawFS, formatBreakableHTML(c.RawName))
	}
}

func writeCardInlineMetaHTML(b *strings.Builder, meta []manifest.InlineMeta) {
	if len(meta) == 0 {
		return
	}
	b.WriteString(`<div style="border-top:1px solid #f1f5f9;padding-top:4px;display:flex;flex-direction:column;gap:2px;">`)
	for _, row := range meta {
		b.WriteString(`<div style="display:flex;justify-content:space-between;align-items:baseline;gap:6px;font-size:9px;line-height:1.25;">`)
		fmt.Fprintf(b, `<span style="color:#64748b;font-weight:500;flex-shrink:0;">%s</span>`, html.EscapeString(row.Label))
		fmt.Fprintf(b, `<span style="font-family:JetBrains Mono,monospace;font-size:9px;color:#334155;text-align:right;min-width:0;overflow-wrap:anywhere;">%s</span>`, html.EscapeString(row.Value))
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
}

func writeCardBadgesHTML(b *strings.Builder, badges []manifest.ComponentBadge, chipFS string) {
	if len(badges) == 0 {
		return
	}
	b.WriteString(`<div style="display:flex;flex-wrap:wrap;gap:4px;">`)
	for _, badge := range badges {
		bt := badgeStyleTheme(badge.Kind)
		fmt.Fprintf(b, `<span style="font-family:JetBrains Mono,monospace;font-size:%s;font-weight:500;padding:2px 5px;border-radius:4px;line-height:1.25;overflow-wrap:anywhere;max-width:100%%;background:%s;color:%s;border:1px solid %s;">%s</span>`, chipFS, bt.BG, bt.Color, bt.Border, html.EscapeString(badge.Label))
	}
	b.WriteString(`</div>`)
}

func writeCardOffPageRefsHTML(b *strings.Builder, refs []manifest.OffPageRef) {
	if len(refs) == 0 {
		return
	}
	b.WriteString(`<div style="display:flex;flex-wrap:wrap;gap:4px;">`)
	for _, ref := range refs {
		arrow := "&rarr;"
		if ref.Direction == "IN" {
			arrow = "&larr;"
		}
		fmt.Fprintf(b, `<span style="display:inline-block;font-size:8.5px;font-weight:600;line-height:1.25;color:#1d4ed8;background:#eff6ff;border:1px solid #bfdbfe;border-radius:999px;padding:1px 6px;max-width:100%%;overflow-wrap:anywhere;">%s %s</span>`, arrow, html.EscapeString(ref.Label))
	}
	b.WriteString(`</div>`)
}

func buildEdgeCells(idx int, re routedEdge, cardSet map[string]bool) (mxCell, *mxCell) {
	theme := edgeStyleTheme(re.Edge)
	parent := "1"
	if re.ParentID != "" {
		parent = containerCellID(re.ParentID)
	}
	srcID := nodeCellID(re.Edge.From, cardSet)
	dstID := nodeCellID(re.Edge.To, cardSet)
	edgeID := fmt.Sprintf("e_%d", idx)

	var style strings.Builder
	fmt.Fprintf(&style,
		"edgeStyle=orthogonalEdgeStyle;rounded=1;orthogonalLoop=1;jettySize=auto;html=1;exitX=%s;exitY=%s;exitDx=0;exitDy=0;entryX=%s;entryY=%s;entryDx=0;entryDy=0;strokeColor=%s;strokeWidth=%s;endArrow=block;endFill=1;endSize=5;",
		formatFloat(re.ExitX), formatFloat(re.ExitY),
		formatFloat(re.EntryX), formatFloat(re.EntryY),
		theme.Stroke, theme.StrokeWidth,
	)
	if theme.DashPattern != "" {
		fmt.Fprintf(&style, "dashed=1;dashPattern=%s;", theme.DashPattern)
	}

	geom := &mxGeometry{Relative: "1", As: "geometry"}
	if len(re.RelPoints) > 0 {
		pts := make([]mxPoint, len(re.RelPoints))
		for i, p := range re.RelPoints {
			pts[i] = mxPoint{X: formatFloat(p.X), Y: formatFloat(p.Y)}
		}
		geom.Points = &mxArray{As: "points", Points: pts}
	}

	edgeCell := mxCell{
		ID:       edgeID,
		Value:    "",
		Style:    style.String(),
		Edge:     "1",
		Parent:   parent,
		Source:   srcID,
		Target:   dstID,
		Geometry: geom,
	}

	if !re.HasLabel {
		return edgeCell, nil
	}

	labelVal := fmt.Sprintf(
		`<span style="display:inline-block;background:#ffffff;border:1.1px solid %s;border-radius:4px;padding:1px 6px;font-family:Inter,Helvetica,Arial,sans-serif;font-size:9px;font-weight:600;color:#0f172a;white-space:nowrap;">%s</span>`,
		theme.Stroke, html.EscapeString(re.Edge.Verb),
	)
	offset := &mxPoint{As: "offset"}
	if re.LabelOffX != 0 {
		offset.X = formatFloat(re.LabelOffX)
	}
	if re.LabelOffY != 0 {
		offset.Y = formatFloat(re.LabelOffY)
	}
	labelGeom := &mxGeometry{
		X:        formatFloat(re.LabelPos),
		Relative: "1",
		As:       "geometry",
		Offset:   offset,
	}
	labelCell := &mxCell{
		ID:          fmt.Sprintf("el_%d", idx),
		Value:       labelVal,
		Style:       "edgeLabel;html=1;nl2Br=0;align=center;verticalAlign=middle;resizable=0;points=[];labelBackgroundColor=none;labelBorderColor=none;",
		Vertex:      "1",
		Connectable: "0",
		Parent:      edgeID,
		Geometry:    labelGeom,
	}
	return edgeCell, labelCell
}

func rectGeometry(r rect) *mxGeometry {
	return &mxGeometry{
		X:      formatFloat(r.X),
		Y:      formatFloat(r.Y),
		Width:  formatFloat(r.W),
		Height: formatFloat(r.H),
		As:     "geometry",
	}
}

func containerCellID(id string) string { return "c_" + id }
func cardCellID(id string) string      { return "n_" + id }

func formatBreakableHTML(s string) string {
	return strings.ReplaceAll(html.EscapeString(s), "_", "_<wbr>")
}

func nodeCellID(id string, cardSet map[string]bool) string {
	if cardSet[id] {
		return cardCellID(id)
	}
	return containerCellID(id)
}

func containerStyleTheme(kind manifest.ContainerKind, exposure string) containerTheme {
	switch kind {
	case manifest.ContainerOrg:
		return containerTheme{Fill: colorSlate100, Stroke: colorSlate600, StrokeWidth: "2", PillBG: colorSlate800}
	case manifest.ContainerFolder:
		return containerTheme{Fill: "#eef2ff", Stroke: colorIndigo500, StrokeWidth: "1.5", Dashed: true, PillBG: "#4f46e5"}
	case manifest.ContainerProject:
		return containerTheme{Fill: "#eff6ff", Stroke: "#3b82f6", StrokeWidth: "1.5", PillBG: colorBlue600}
	case manifest.ContainerVPC:
		return containerTheme{Fill: "#f0f9ff", Stroke: colorSky600, StrokeWidth: "2", PillBG: "#0369a1"}
	case manifest.ContainerSharedHub:
		return containerTheme{Fill: "#ecfeff", Stroke: colorCyan600, StrokeWidth: "2", PillBG: "#0e7490"}
	case manifest.ContainerRegion:
		return containerTheme{Fill: "#ffffff", Stroke: "#94a3b8", StrokeWidth: "1.5", PillBG: colorSlate800}
	case manifest.ContainerGKECluster:
		return containerTheme{Fill: "#eff6ff", Stroke: colorBlue600, StrokeWidth: "1.5", PillBG: "#1d4ed8"}
	case manifest.ContainerPSAZone:
		return containerTheme{Fill: "#f5f3ff", Stroke: colorViolet600, StrokeWidth: "1.5", Dashed: true, PillBG: "#6d28d9"}
	case manifest.ContainerHybridZone:
		return containerTheme{Fill: "#ecfeff", Stroke: colorCyan600, StrokeWidth: "1.5", Dashed: true, PillBG: "#0e7490"}
	case manifest.ContainerExternalZone:
		return containerTheme{Fill: colorSlate100, Stroke: "#64748b", StrokeWidth: "1.5", Dashed: true, PillBG: colorSlate800}
	case manifest.ContainerSubnet, manifest.ContainerExposureZone:
		if exposure == "public" {
			return containerTheme{Fill: "#fffbeb", Stroke: colorAmber600, StrokeWidth: "1.5", PillBG: "#b45309"}
		}
		if exposure == "private" || exposure == "internal" {
			return containerTheme{Fill: "#ecfdf5", Stroke: "#059669", StrokeWidth: "1.5", PillBG: "#047857"}
		}
		return containerTheme{Fill: colorSlate50, Stroke: colorSlate300, StrokeWidth: "1.5", PillBG: colorSlate800}
	default:
		return containerTheme{Fill: colorSlate50, Stroke: colorSlate300, StrokeWidth: "1.5", PillBG: colorSlate800}
	}
}

func roleAccentColor(role string) string {
	switch role {
	case "ingress":
		return colorBlue600
	case "compute":
		return colorSky600
	case "async":
		return colorIndigo500
	case "retry":
		return colorAmber600
	case "dlq":
		return "#dc2626"
	case "data":
		return colorTeal600
	case "ai":
		return colorViolet600
	case "cicd":
		return "#8b5cf6"
	case "hybrid":
		return colorCyan600
	case "external_caller", "external_target":
		return "#64748b"
	default:
		return colorSky600
	}
}

var (
	badgeThemeIAM     = badgeTheme{BG: "#fef3c7", Color: "#92400e", Border: "#fcd34d"}
	badgeThemeNetwork = badgeTheme{BG: "#cffafe", Color: "#155e75", Border: "#67e8f9"}
	badgeThemePrivate = badgeTheme{BG: "#f3e8ff", Color: "#6b21a8", Border: "#d8b4fe"}
	badgeThemeDefault = badgeTheme{BG: colorSlate100, Color: "#334155", Border: colorSlate300}

	badgeThemes = map[string]badgeTheme{
		"armor":    {BG: "#ffedd5", Color: "#9a3412", Border: "#fdba74"},
		"backend":  {BG: "#e0f2fe", Color: "#0369a1", Border: "#7dd3fc"},
		"dns":      badgeThemeNetwork,
		"exposure": {BG: "#dbeafe", Color: "#1e40af", Border: "#93c5fd"},
		"iam":      badgeThemeIAM,
		"ingress":  {BG: "#dbeafe", Color: "#1d4ed8", Border: "#93c5fd"},
		"kms":      {BG: "#fae8ff", Color: "#86198f", Border: "#f0abfc"},
		"nat":      badgeThemeNetwork,
		"ncc":      badgeThemeNetwork,
		"peering":  badgeThemePrivate,
		"project":  {BG: "#dcfce7", Color: "#166534", Border: "#86efac"},
		"psa":      badgeThemePrivate,
		"psc":      badgeThemeNetwork,
		"sa":       badgeThemeIAM,
		"secret":   {BG: "#fee2e2", Color: "#991b1b", Border: "#fca5a5"},
		"sub":      {BG: "#ede9fe", Color: "#5b21b6", Border: "#c4b5fd"},
		"svc":      {BG: "#e0e7ff", Color: "#3730a3", Border: "#a5b4fc"},
		"transit":  badgeThemeNetwork,
		"vpc_conn": {BG: "#e0f2fe", Color: "#075985", Border: "#7dd3fc"},
		"vpn":      badgeThemeNetwork,
	}
)

func badgeStyleTheme(kind string) badgeTheme {
	if theme, ok := badgeThemes[strings.ToLower(strings.TrimSpace(kind))]; ok {
		return theme
	}
	return badgeThemeDefault
}

func edgeStyleTheme(e RoutingEdge) edgeTheme {
	t := edgeTheme{Stroke: colorSlate600, StrokeWidth: "1.6"}
	switch strings.ToLower(strings.TrimSpace(e.SemanticTag)) {
	case manifest.SemanticTagIngress:
		t = edgeTheme{Stroke: colorBlue600, StrokeWidth: "2"}
	case manifest.SemanticTagTraffic:
		t = edgeTheme{Stroke: colorSlate600, StrokeWidth: "1.6"}
	case manifest.SemanticTagData:
		t = edgeTheme{Stroke: colorTeal600, StrokeWidth: "1.6"}
	case manifest.SemanticTagAsync:
		t = edgeTheme{Stroke: colorIndigo500, StrokeWidth: "1.6"}
	case manifest.SemanticTagRetry:
		t = edgeTheme{Stroke: colorAmber600, StrokeWidth: "2", DashPattern: "6 4"}
	case manifest.SemanticTagDLQ:
		t = edgeTheme{Stroke: "#dc2626", StrokeWidth: "2", DashPattern: "6 4"}
	case manifest.SemanticTagCICD:
		t = edgeTheme{Stroke: colorViolet600, StrokeWidth: "1.6"}
	case manifest.SemanticTagPeering:
		t = edgeTheme{Stroke: "#9333ea", StrokeWidth: "1.8", DashPattern: "6 4"}
	case manifest.SemanticTagHybrid:
		t = edgeTheme{Stroke: colorCyan600, StrokeWidth: "1.8", DashPattern: "5 3"}
	}
	if e.Heuristic && t.DashPattern == "" {
		t.DashPattern = "3 3"
	}
	return t
}

func legendSwatchBackground(cssClass string) string {
	switch cssClass {
	case manifest.SemanticTagIngress:
		return colorBlue600
	case manifest.SemanticTagTraffic:
		return colorSlate600
	case manifest.SemanticTagData:
		return colorTeal600
	case manifest.SemanticTagAsync:
		return colorIndigo500
	case manifest.SemanticTagRetry:
		return "repeating-linear-gradient(90deg,#d97706 0 4px,transparent 4px 7px)"
	case manifest.SemanticTagDLQ:
		return "repeating-linear-gradient(90deg,#dc2626 0 4px,transparent 4px 7px)"
	case manifest.SemanticTagCICD:
		return colorViolet600
	case manifest.SemanticTagPeering:
		return "repeating-linear-gradient(90deg,#9333ea 0 5px,transparent 5px 8px)"
	case manifest.SemanticTagHybrid:
		return "repeating-linear-gradient(90deg,#0891b2 0 5px,transparent 5px 8px)"
	case "inferred":
		return "repeating-linear-gradient(90deg,#64748b 0 3px,transparent 3px 6px)"
	default:
		return colorSlate600
	}
}
