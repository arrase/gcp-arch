package render

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arrase/gcp-arch/internal/atomicfile"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

// Format identifies an output artifact produced by Render.
type Format string

// Supported render output formats.
const (
	FormatPDF  Format = "pdf"
	FormatPNG  Format = "png"
	FormatHTML Format = "html"
)

// RenderOptions configures offline rendering and artifact emission.
type RenderOptions struct {
	Formats             []Format
	OutputDir           string
	ChromePath          string
	ConfigChromePath    string
	Runner              BrowserRunner
	FindRunner          func(explicitPath, configPath string) (BrowserRunner, error)
	WarningWriter       io.Writer
	Conservation        *manifest.ConservationReport
	WriteGeometryReport bool
}

// RenderSummary reports the written files and geometry report after Render runs.
type RenderSummary struct {
	HTMLPath       string
	PDFPath        string
	PNGPaths       []string
	GeometryPath   string
	GeometryReport *GeometryReport
	UsedChrome     bool
}

// ParseFormats parses a comma-separated format specification (pdf, png, html) into a
// deduplicated list of Format values.
func ParseFormats(raw string) ([]Format, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("render format cannot be empty (allowed: pdf, png, html)")
	}
	var out []Format
	seen := make(map[Format]bool, 3)
	for _, part := range strings.Split(raw, ",") {
		f := Format(strings.ToLower(strings.TrimSpace(part)))
		switch f {
		case FormatPDF, FormatPNG, FormatHTML:
		default:
			return nil, fmt.Errorf("unsupported render format %q (allowed: pdf, png, html)", part)
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out, nil
}

// Render validates m structurally, resolves Chrome/BrowserRunner before generating the offline
// HTML bundle (falling back gracefully when only FormatHTML is requested without Chrome),
// verifies all rendered PNGs with streaming pixel checks, and atomically writes all requested
// artifacts into opts.OutputDir.
func Render(ctx context.Context, m *manifest.Manifest, reg *icons.Registry, opts RenderOptions) (*RenderSummary, error) {
	if err := manifest.ValidateStructure(m, reg); err != nil {
		return nil, err
	}
	outDir := strings.TrimSpace(opts.OutputDir)
	if outDir == "" {
		outDir = "out"
	}

	wantPDF, wantPNG, wantHTML, err := parseFormats(opts.Formats)
	if err != nil {
		return nil, err
	}

	runner, chromePath, err := resolveRenderRunner(opts)
	if err != nil {
		if strings.TrimSpace(opts.ChromePath) != "" {
			return nil, err
		}
		if wantHTML && !wantPDF && !wantPNG {
			rawHTML, htmlErr := BuildHTML(m, reg)
			if htmlErr != nil {
				return nil, htmlErr
			}
			return writeHTMLOnlyFallback(outDir, rawHTML, opts.WarningWriter, err)
		}
		return nil, fmt.Errorf("Chrome/Chromium binary required for pdf/png output: %w", err)
	}

	rawHTML, err := BuildHTML(m, reg)
	if err != nil {
		return nil, err
	}

	var streamed pngStreamCollector
	var onPNG func(filename string, pngData []byte, vr *ViewReport) error
	if wantPNG {
		streamed.outDir = outDir
		streamed.viewsDir = filepath.Join(outDir, "views")
		defer streamed.cleanup()
		onPNG = streamed.handlePNG
	}

	out, err := runner.Render(ctx, BrowserRenderRequest{
		HTML:       rawHTML,
		WantHTML:   wantHTML,
		WantPNG:    wantPNG,
		WantPDF:    wantPDF,
		ChromePath: chromePath,
		OnPNG:      onPNG,
	})
	if err != nil {
		return nil, err
	}
	if !out.Result.OK {
		return nil, &LayoutCollisionError{Collisions: out.Result.Collisions}
	}

	summary := &RenderSummary{UsedChrome: true}
	if err := writeRenderArtifacts(&renderArtifactContext{
		outDir:   outDir,
		rawHTML:  rawHTML,
		out:      out,
		streamed: &streamed,
		opts:     opts,
		wantHTML: wantHTML,
		wantPNG:  wantPNG,
		wantPDF:  wantPDF,
	}, summary); err != nil {
		return nil, err
	}
	if summary.GeometryReport != nil && !summary.GeometryReport.AllPass() {
		return summary, &GeometryReportError{
			Path:   summary.GeometryPath,
			Detail: summarizeGeometryFailures(summary.GeometryReport),
		}
	}
	return summary, nil
}

func safeViewPNGFilename(index int, viewID string) string {
	var b strings.Builder
	trimmed := strings.TrimSpace(viewID)
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	clean := b.String()
	for strings.Contains(clean, "..") {
		clean = strings.ReplaceAll(clean, "..", "_")
	}
	clean = strings.Trim(clean, "._")
	if clean == "" {
		clean = "view"
	}
	return fmt.Sprintf("%02d-%s.png", index, clean)
}

func validatePNGFilename(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid view PNG filename %q", name)
	}
	if strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) || strings.Contains(name, "..") {
		return fmt.Errorf("invalid view PNG filename %q: path traversal not allowed", name)
	}
	if filepath.Base(name) != name {
		return fmt.Errorf("invalid view PNG filename %q: must be a base filename", name)
	}
	if !strings.EqualFold(filepath.Ext(name), ".png") {
		return fmt.Errorf("invalid view PNG filename %q: must end with .png", name)
	}
	return nil
}

type streamedPNGItem struct {
	stagePath string
	filename  string
	vr        *ViewReport
}

type pngStreamCollector struct {
	outDir   string
	viewsDir string
	stageDir string
	items    []streamedPNGItem
}

func (c *pngStreamCollector) handlePNG(filename string, pngData []byte, vr *ViewReport) error {
	if err := validatePNGFilename(filename); err != nil {
		return err
	}
	if c.stageDir == "" {
		if err := os.MkdirAll(c.outDir, 0o755); err != nil {
			return fmt.Errorf("create output directory %s: %w", c.outDir, err)
		}
		dir, err := os.MkdirTemp(c.outDir, ".views-staging-*")
		if err != nil {
			return fmt.Errorf("create PNG staging directory: %w", err)
		}
		c.stageDir = dir
	}
	stagePath := filepath.Join(c.stageDir, filename)
	if err := atomicfile.Write(stagePath, pngData, 0o644, 0o755); err != nil {
		return err
	}
	for i := range c.items {
		if c.items[i].filename == filename {
			c.items[i].stagePath = stagePath
			c.items[i].vr = vr
			return nil
		}
	}
	c.items = append(c.items, streamedPNGItem{stagePath: stagePath, filename: filename, vr: vr})
	return nil
}

func (c *pngStreamCollector) commit() ([]writtenPNG, []string, error) {
	if err := os.MkdirAll(c.viewsDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("create views directory %s: %w", c.viewsDir, err)
	}
	keep := make(map[string]bool, len(c.items))
	written := make([]writtenPNG, 0, len(c.items))
	paths := make([]string, 0, len(c.items))
	for _, item := range c.items {
		finalPath := filepath.Join(c.viewsDir, item.filename)
		if err := os.Rename(item.stagePath, finalPath); err != nil {
			return nil, nil, fmt.Errorf("commit view PNG %s: %w", item.filename, err)
		}
		keep[item.filename] = true
		paths = append(paths, finalPath)
		written = append(written, writtenPNG{
			filename: item.filename,
			path:     finalPath,
			vr:       item.vr,
		})
	}
	cleanStalePNGsExcept(c.viewsDir, keep)
	c.cleanup()
	slices.Sort(paths)
	return written, paths, nil
}

func (c *pngStreamCollector) cleanup() {
	if c.stageDir != "" {
		_ = os.RemoveAll(c.stageDir)
		c.stageDir = ""
	}
}

func cleanStalePNGsExcept(viewsDir string, keep map[string]bool) {
	if existing, err := filepath.Glob(filepath.Join(viewsDir, "*.png")); err == nil {
		for _, old := range existing {
			if keep[filepath.Base(old)] {
				continue
			}
			_ = os.Remove(old)
		}
	}
}

func resolveRenderRunner(opts RenderOptions) (BrowserRunner, string, error) {
	if opts.Runner != nil {
		return opts.Runner, opts.ChromePath, nil
	}
	if opts.FindRunner != nil {
		r, err := opts.FindRunner(opts.ChromePath, opts.ConfigChromePath)
		if err != nil {
			return nil, "", err
		}
		return r, opts.ChromePath, nil
	}
	found, err := FindChrome(opts.ChromePath, opts.ConfigChromePath)
	if err != nil {
		return nil, "", err
	}
	return &ChromeDPRunner{ChromePath: found}, found, nil
}

func writeHTMLOnlyFallback(outDir string, rawHTML []byte, warnW io.Writer, findErr error) (*RenderSummary, error) {
	htmlPath := filepath.Join(outDir, "architecture.html")
	if err := atomicfile.Write(htmlPath, rawHTML, 0o644, 0o755); err != nil {
		return nil, err
	}
	if warnW == nil {
		warnW = os.Stderr
	}
	_, _ = fmt.Fprintf(warnW, "warning: Chrome/Chromium not found (%v); wrote self-contained %s without CLI collision verification\n", findErr, htmlPath)
	return &RenderSummary{HTMLPath: htmlPath, UsedChrome: false}, nil
}

type renderArtifactContext struct {
	outDir   string
	rawHTML  []byte
	out      *BrowserOutput
	streamed *pngStreamCollector
	opts     RenderOptions
	wantHTML bool
	wantPNG  bool
	wantPDF  bool
}

func writeRenderArtifacts(a *renderArtifactContext, summary *RenderSummary) error {
	if a.wantHTML {
		htmlBytes := []byte(a.out.Result.HTML)
		if len(htmlBytes) == 0 {
			htmlBytes = a.rawHTML
		}
		htmlPath := filepath.Join(a.outDir, "architecture.html")
		if err := atomicfile.Write(htmlPath, htmlBytes, 0o644, 0o755); err != nil {
			return err
		}
		summary.HTMLPath = htmlPath
		a.out.Result.HTML = ""
	}

	if a.wantPNG {
		if err := finalizePNGAndGeometry(a.outDir, a.out, a.streamed, a.opts.Conservation, a.opts.WriteGeometryReport, summary); err != nil {
			return err
		}
	} else if a.opts.WriteGeometryReport || a.opts.Conservation != nil {
		views := buildNonPNGViewReports(a.out)
		if len(views) > 0 || a.opts.Conservation != nil {
			rep := &GeometryReport{
				Views:        views,
				Conservation: normalizeConservationCopy(a.opts.Conservation),
			}
			if err := finalizeGeometryReport(a.outDir, rep, a.opts.WriteGeometryReport, summary); err != nil {
				return err
			}
		}
	}

	if a.wantPDF {
		pdfPath := filepath.Join(a.outDir, "architecture.pdf")
		if err := atomicfile.Write(pdfPath, a.out.PDF, 0o644, 0o755); err != nil {
			return err
		}
		summary.PDFPath = pdfPath
		a.out.PDF = nil
	}
	return nil
}

type writtenPNG struct {
	filename string
	path     string
	data     []byte
	vr       *ViewReport
}

func finalizePNGAndGeometry(
	outDir string,
	out *BrowserOutput,
	streamed *pngStreamCollector,
	conservation *manifest.ConservationReport,
	writeReport bool,
	summary *RenderSummary,
) error {
	var (
		written []writtenPNG
		paths   []string
		err     error
	)
	if len(streamed.items) > 0 {
		written, paths, err = streamed.commit()
	} else {
		written, paths, err = writeBufferedPNGs(filepath.Join(outDir, "views"), out.PNGs)
	}
	if err != nil {
		return err
	}
	summary.PNGPaths = paths

	views := buildVerifiedViewReports(out, written)
	if len(views) == 0 && conservation == nil {
		return nil
	}
	rep := &GeometryReport{
		Views:        views,
		Conservation: normalizeConservationCopy(conservation),
	}
	return finalizeGeometryReport(outDir, rep, writeReport, summary)
}

func finalizeGeometryReport(outDir string, rep *GeometryReport, writeReport bool, summary *RenderSummary) error {
	if rep == nil {
		return nil
	}
	if rep.Views == nil {
		rep.Views = []ViewReport{}
	}
	summary.GeometryReport = rep
	if !writeReport {
		return nil
	}
	repBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal geometry report: %w", err)
	}
	repBytes = append(repBytes, '\n')
	repPath := filepath.Join(outDir, "geometry_report.json")
	if err := atomicfile.Write(repPath, repBytes, 0o644, 0o755); err != nil {
		return err
	}
	summary.GeometryPath = repPath
	return nil
}

func writeBufferedPNGs(viewsDir string, pngs map[string][]byte) ([]writtenPNG, []string, error) {
	names := make([]string, 0, len(pngs))
	for name := range pngs {
		if err := validatePNGFilename(name); err != nil {
			return nil, nil, err
		}
		names = append(names, name)
	}
	slices.Sort(names)

	keep := make(map[string]bool, len(names))
	written := make([]writtenPNG, 0, len(names))
	paths := make([]string, 0, len(names))
	for _, name := range names {
		pngPath := filepath.Join(viewsDir, name)
		if err := atomicfile.Write(pngPath, pngs[name], 0o644, 0o755); err != nil {
			return nil, nil, err
		}
		keep[name] = true
		paths = append(paths, pngPath)
		written = append(written, writtenPNG{
			filename: name,
			path:     pngPath,
			data:     pngs[name],
		})
	}
	cleanStalePNGsExcept(viewsDir, keep)
	return written, paths, nil
}

type writtenPNGIndex struct {
	written []writtenPNG
	byName  map[string]int
	byPtr   map[*ViewReport]int
	matched []bool
}

func newWrittenPNGIndex(written []writtenPNG) *writtenPNGIndex {
	slices.SortFunc(written, func(a, b writtenPNG) int {
		return strings.Compare(a.filename, b.filename)
	})
	idx := &writtenPNGIndex{
		written: written,
		byName:  make(map[string]int, len(written)),
		byPtr:   make(map[*ViewReport]int, len(written)),
		matched: make([]bool, len(written)),
	}
	for i, w := range written {
		idx.byName[w.filename] = i
		if w.vr != nil {
			idx.byPtr[w.vr] = i
		}
	}
	return idx
}

func (idx *writtenPNGIndex) verifyReport(origPtr *ViewReport, pos int) ViewReport {
	wIdx := matchWrittenPNG(origPtr, origPtr.PNGPath, pos, idx.byPtr, idx.byName, idx.matched)
	nvr := normalizeViewReport(*origPtr)
	if wIdx >= 0 {
		idx.matched[wIdx] = true
		w := idx.written[wIdx]
		if nvr.PNGPath == "" {
			nvr.PNGPath = filepath.ToSlash(filepath.Join("views", w.filename))
		}
		verifyWrittenPNG(&nvr, w)
	} else {
		ValidateViewPNGReport(&nvr, nil)
	}
	applyViewDimensionChecks(&nvr)
	return nvr
}

func buildUnmatchedWrittenReport(w writtenPNG) ViewReport {
	var nvr ViewReport
	if w.vr != nil {
		nvr = normalizeViewReport(*w.vr)
		if nvr.PNGPath == "" {
			nvr.PNGPath = filepath.ToSlash(filepath.Join("views", w.filename))
		}
	} else {
		stem := strings.TrimSuffix(w.filename, filepath.Ext(w.filename))
		nvr = normalizeViewReport(ViewReport{
			ID:      stem,
			Title:   stem,
			PNGPath: filepath.ToSlash(filepath.Join("views", w.filename)),
			Status:  "PASS",
		})
	}
	verifyWrittenPNG(&nvr, w)
	applyViewDimensionChecks(&nvr)
	return nvr
}

func buildVerifiedViewReports(out *BrowserOutput, written []writtenPNG) []ViewReport {
	idx := newWrittenPNGIndex(written)
	views := make([]ViewReport, 0, max(len(out.Result.ViewReports), len(written)))
	for i := range out.Result.ViewReports {
		nvr := idx.verifyReport(&out.Result.ViewReports[i], i)
		out.Result.ViewReports[i] = nvr
		views = append(views, nvr)
	}
	for i, w := range idx.written {
		if idx.matched[i] {
			continue
		}
		views = append(views, buildUnmatchedWrittenReport(w))
	}
	return views
}

func matchWrittenPNG(
	origPtr *ViewReport,
	pngPath string,
	idx int,
	byPtr map[*ViewReport]int,
	byName map[string]int,
	matched []bool,
) int {
	if wIdx, ok := byPtr[origPtr]; ok && !matched[wIdx] {
		return wIdx
	}
	if pngPath != "" {
		base := filepath.Base(pngPath)
		if validatePNGFilename(base) == nil {
			if wIdx, ok := byName[base]; ok && !matched[wIdx] {
				return wIdx
			}
		}
	}
	if idx < len(matched) && !matched[idx] {
		return idx
	}
	return -1
}

func verifyWrittenPNG(vr *ViewReport, w writtenPNG) {
	if len(w.data) > 0 {
		ValidateViewPNGReport(vr, w.data)
		return
	}
	ValidateViewPNGFile(vr, w.path)
}

func buildNonPNGViewReports(out *BrowserOutput) []ViewReport {
	views := make([]ViewReport, len(out.Result.ViewReports))
	for i, vr := range out.Result.ViewReports {
		nvr := normalizeViewReport(vr)
		applyViewDimensionChecks(&nvr)
		views[i] = nvr
	}
	return views
}

func parseFormats(formats []Format) (pdf, png, html bool, err error) {
	if len(formats) == 0 {
		return true, true, true, nil
	}
	for _, f := range formats {
		switch Format(strings.ToLower(strings.TrimSpace(string(f)))) {
		case FormatPDF:
			pdf = true
		case FormatPNG:
			png = true
		case FormatHTML:
			html = true
		default:
			return false, false, false, fmt.Errorf("unsupported render format %q (allowed: pdf, png, html)", f)
		}
	}
	return pdf, png, html, nil
}
