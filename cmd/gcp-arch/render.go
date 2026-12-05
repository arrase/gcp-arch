package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
	"github.com/arrase/gcp-arch/internal/render"
)

type renderCmdOpts struct {
	outPath   string
	factsPath string
	quiet     bool
}

func newRenderCmd(stdout io.Writer) *cobra.Command {
	var opts renderCmdOpts

	cmd := &cobra.Command{
		Use:   "render <architecture.yaml>",
		Short: "Render architecture.yaml offline into a multi-page draw.io (.drawio) diagram",
		Long: `Validate architecture.yaml structurally and render a self-contained, multi-page
draw.io file (architecture.drawio) with one diagram tab per architecture view,
nested containers, embedded GCP SVG icons, and orthogonal connectors.

Requires no external tools or network calls. If -o/--out ends with .drawio,
writes directly to that file path; otherwise treats it as an output directory
and writes <dir>/architecture.drawio.`,
		Example: `  gcp-arch render architecture.yaml -o out/
  gcp-arch render architecture.yaml -o examples/platform-cicd/architecture.drawio`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return executeRender(stdout, args[0], opts)
		},
	}

	cmd.Flags().SortFlags = false
	cmd.Flags().StringVarP(&opts.outPath, "out", "o", "out", "Output directory or .drawio file `PATH`")
	cmd.Flags().StringVar(&opts.factsPath, "facts", "", "Optional facts.json `FILE` to verify conservation before rendering")
	cmd.Flags().BoolVarP(&opts.quiet, "quiet", "q", false, "Suppress informational stdout summary")
	return cmd
}

func executeRender(stdout io.Writer, manifestPath string, opts renderCmdOpts) error {
	outPath := strings.TrimSpace(opts.outPath)
	if outPath == "" {
		return usageErr(fmt.Errorf("-o/--out path cannot be empty"))
	}

	m, err := loadFile(manifestPath, manifest.Load)
	if err != nil {
		return err
	}
	reg, err := icons.Load()
	if err != nil {
		return runtimeErr(err)
	}
	if err := manifest.ValidateStructure(m, reg); err != nil {
		return err
	}

	if fp := strings.TrimSpace(opts.factsPath); fp != "" {
		facts, err := loadFile(fp, extract.LoadFacts)
		if err != nil {
			return err
		}
		if m.IsLayeredFlow() {
			rep := manifest.VerifyConservation(m, facts)
			if rep.Status != "PASS" {
				return &manifest.ValidationError{Issues: rep.Issues()}
			}
		}
	}

	res, err := render.Render(m, reg, render.RenderOptions{
		OutputPath: outPath,
	})
	if err != nil {
		return runtimeErr(err)
	}

	if !opts.quiet {
		writeRenderSummary(stdout, res)
	}
	return nil
}

func writeRenderSummary(w io.Writer, res *render.RenderResult) {
	_, _ = fmt.Fprintf(w, "Wrote %s (%d view(s), %d bytes)\n", res.DrawioPath, res.PageCount, res.ByteSize)
}
