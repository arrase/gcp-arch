package render

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/arrase/gcp-arch/internal/atomicfile"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

// DefaultOutputFilename is the default draw.io file written when OutputPath is a directory.
const DefaultOutputFilename = "architecture.drawio"

// RenderOptions configures draw.io diagram rendering output.
type RenderOptions struct {
	OutputPath string
}

// RenderResult reports the written draw.io file path, page count, and byte size.
type RenderResult struct {
	DrawioPath string
	PageCount  int
	ByteSize   int
}

// BuildDrawio compiles a validated architecture manifest into an uncompressed multi-page
// draw.io (.drawio) XML document with embedded offline SVG icons.
func BuildDrawio(m *manifest.Manifest, reg *icons.Registry) ([]byte, error) {
	doc, err := PrepareDocument(m, reg)
	if err != nil {
		return nil, err
	}
	return emitDrawioXML(doc, reg)
}

// Render builds a multi-page draw.io diagram from m and writes it atomically to opts.OutputPath.
// If opts.OutputPath ends with ".drawio" (case-insensitively), it is used as the file path;
// otherwise opts.OutputPath is treated as an output directory and DefaultOutputFilename is written inside it.
func Render(m *manifest.Manifest, reg *icons.Registry, opts RenderOptions) (*RenderResult, error) {
	outPath := strings.TrimSpace(opts.OutputPath)
	if outPath == "" {
		return nil, fmt.Errorf("output path must not be empty")
	}

	doc, err := PrepareDocument(m, reg)
	if err != nil {
		return nil, err
	}
	data, err := emitDrawioXML(doc, reg)
	if err != nil {
		return nil, err
	}

	target := resolveDrawioOutputPath(outPath)
	if err := atomicfile.Write(target, data, 0o600, 0o750); err != nil {
		return nil, fmt.Errorf("write drawio output %q: %w", target, err)
	}

	return &RenderResult{
		DrawioPath: target,
		PageCount:  len(doc.Views),
		ByteSize:   len(data),
	}, nil
}

func resolveDrawioOutputPath(outputPath string) string {
	clean := filepath.Clean(outputPath)
	if strings.EqualFold(filepath.Ext(clean), ".drawio") {
		return clean
	}
	return filepath.Join(clean, DefaultOutputFilename)
}
