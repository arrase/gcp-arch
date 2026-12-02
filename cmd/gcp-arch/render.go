package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
	"github.com/arrase/gcp-arch/internal/render"
)

const wroteLineFmt = "Wrote %s\n"

type renderCmdOpts struct {
	formatSpec          string
	outDir              string
	factsPath           string
	chromePath          string
	configChromePath    string
	writeGeometryReport bool
	quiet               bool
}

type renderContext struct {
	stdout io.Writer
	stderr io.Writer
	deps   appDeps
	opts   renderCmdOpts
}

func newRenderCmd(stdout, stderr io.Writer, deps appDeps, cfg *appConfig) *cobra.Command {
	var opts renderCmdOpts

	cmd := &cobra.Command{
		Use:   "render <architecture.yaml>",
		Short: "Render architecture.yaml offline into vector PDF, high-DPI PNG, and standalone HTML",
		Long: `Validate architecture.yaml structurally and render vector architecture.pdf,
high-resolution per-view PNGs (out/views/00..NN-<view_id>.png), and standalone
offline architecture.html using local headless Chrome/Chromium with automated
zero-collision and pixel-integrity verification.

Requires no facts.json and makes zero external network calls. When --format html
is requested alone and Chrome/Chromium is absent, writes self-contained HTML with
the embedded JS router and prints a notice on stderr that CLI collision checks
were skipped.`,
		Example: `  gcp-arch render architecture.yaml --format pdf,png,html -o out/
  gcp-arch render architecture.yaml --format html -o examples/platform-cicd/`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("format") && cfg.Format != nil {
				opts.formatSpec = strings.Join(cfg.Format, ",")
			}
			if !cmd.Flags().Changed("chrome-path") {
				opts.configChromePath = cfg.ChromePath
			}
			rc := renderContext{stdout: stdout, stderr: stderr, deps: deps, opts: opts}
			return rc.execute(cmd.Context(), args[0])
		},
	}

	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&opts.formatSpec, "format", "pdf,png,html", "Comma-separated output formats (pdf, png, html)")
	cmd.Flags().StringVarP(&opts.outDir, "out", "o", "out", "Output directory `DIR`")
	cmd.Flags().StringVar(&opts.factsPath, "facts", "", "Optional facts.json `FILE` to include conservation status in geometry verification")
	cmd.Flags().BoolVar(&opts.writeGeometryReport, "geometry-report", false, "Write machine-readable geometry_report.json alongside rendered PNGs")
	cmd.Flags().StringVar(&opts.chromePath, "chrome-path", "", "Explicit path to Chrome or Chromium `BINARY`")
	cmd.Flags().BoolVarP(&opts.quiet, "quiet", "q", false, "Suppress informational stdout summary")
	return cmd
}

func (rc renderContext) execute(ctx context.Context, manifestPath string) error {
	formats, err := render.ParseFormats(rc.opts.formatSpec)
	if err != nil {
		return usageErr(err)
	}
	outDir := strings.TrimSpace(rc.opts.outDir)
	if outDir == "" {
		return usageErr(fmt.Errorf("-o/--out directory cannot be empty"))
	}

	m, err := loadFile(manifestPath, manifest.Load)
	if err != nil {
		return err
	}
	reg, err := icons.Load()
	if err != nil {
		return runtimeErr(err)
	}

	var conservation *manifest.ConservationReport
	if fp := strings.TrimSpace(rc.opts.factsPath); fp != "" {
		facts, err := loadFile(fp, extract.LoadFacts)
		if err != nil {
			return err
		}
		if m.IsLayeredFlow() {
			rep := manifest.VerifyConservation(m, facts)
			conservation = &rep
		}
	}

	summary, err := render.Render(ctx, m, reg, render.RenderOptions{
		Formats:             formats,
		OutputDir:           outDir,
		ChromePath:          strings.TrimSpace(rc.opts.chromePath),
		ConfigChromePath:    strings.TrimSpace(rc.opts.configChromePath),
		FindRunner:          rc.deps.newBrowserRunner,
		WarningWriter:       rc.stderr,
		Conservation:        conservation,
		WriteGeometryReport: rc.opts.writeGeometryReport,
	})
	if err != nil {
		return runtimeErr(err)
	}

	if !rc.opts.quiet {
		writeRenderSummary(rc.stdout, summary)
	}
	return nil
}

func writeRenderSummary(w io.Writer, summary *render.RenderSummary) {
	if summary.PDFPath != "" {
		_, _ = fmt.Fprintf(w, wroteLineFmt, summary.PDFPath)
	}
	if len(summary.PNGPaths) > 0 {
		_, _ = fmt.Fprintf(w, "Wrote %d view PNG(s) in %s\n", len(summary.PNGPaths), filepath.Dir(summary.PNGPaths[0]))
	}
	if summary.HTMLPath != "" {
		_, _ = fmt.Fprintf(w, wroteLineFmt, summary.HTMLPath)
	}
	if summary.GeometryPath != "" {
		_, _ = fmt.Fprintf(w, wroteLineFmt, summary.GeometryPath)
	}
}
