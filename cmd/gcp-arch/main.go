package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/manifest"
	"github.com/arrase/gcp-arch/internal/render"
	"github.com/arrase/gcp-arch/internal/synth"
)

const (
	exitOK      = 0
	exitRuntime = 1
	exitUsage   = 2
)

var version = "dev"

type cliError struct {
	code int
	err  error
}

func (e *cliError) Error() string { return e.err.Error() }
func (e *cliError) Unwrap() error { return e.err }

func usageErr(err error) error {
	return &cliError{code: exitUsage, err: err}
}

func runtimeErr(err error) error {
	return &cliError{code: exitRuntime, err: err}
}

// appDeps injects live GCP, Vertex AI, config loading, and headless browser hooks so tests run deterministically offline.
type appDeps struct {
	loadConfig        func() (appConfig, error)
	newExtractClients func(ctx context.Context, opts extract.ClientOptions) (*extract.Clients, error)
	runPreflight      func(ctx context.Context, clients *extract.Clients, scopes []string, vertexOpts extract.VertexPreflightOptions) (*extract.PreflightReport, error)
	probeVertexModel  func(ctx context.Context, project, location, model string) error
	extractFacts      func(ctx context.Context, clients *extract.Clients, opts extract.ExtractOptions) (*extract.FactsFile, error)
	newModelClient    func(ctx context.Context, opts synth.VertexClientOptions) (synth.ModelClient, error)
	newBrowserRunner  func(chromePath, configChromePath string) (render.BrowserRunner, error)
}

func defaultDeps() appDeps {
	return appDeps{
		loadConfig:        loadDefaultConfig,
		newExtractClients: extract.NewClients,
		runPreflight:      extract.RunPreflight,
		probeVertexModel:  synth.ProbeVertexModel,
		extractFacts:      extract.Extract,
		newModelClient: func(ctx context.Context, opts synth.VertexClientOptions) (synth.ModelClient, error) {
			return synth.NewVertexClient(ctx, opts)
		},
		newBrowserRunner: func(chromePath, configChromePath string) (render.BrowserRunner, error) {
			found, err := render.FindChrome(chromePath, configChromePath)
			if err != nil {
				return nil, err
			}
			return &render.ChromeDPRunner{ChromePath: found}, nil
		},
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, defaultDeps()))
}

func run(args []string, stdout, stderr io.Writer, deps appDeps) int {
	root := newRootCmd(stdout, stderr, deps)
	root.SetArgs(args)

	if err := root.ExecuteContext(context.Background()); err != nil {
		code := classifyExitCode(err)
		_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
		return code
	}
	return exitOK
}

func newRootCmd(stdout, stderr io.Writer, deps appDeps) *cobra.Command {
	var cfg appConfig

	root := &cobra.Command{
		Use:     "gcp-arch",
		Version: version,
		Short:   "Extract GCP architecture facts, synthesize multi-view manifests, and render PDF/PNG/HTML diagrams",
		Long: `Three-stage semantic multi-view GCP architecture pipeline:
  1. extract     Capture read-only multi-project facts into facts.json (v3, 0600)
  2. synthesize  Decompose facts via Vertex AI Gemini 4 into Git-tracked architecture.yaml (v1)
  3. validate    Verify architecture.yaml structure offline or with --facts provenance
  4. render      Export vector PDF, high-DPI PNG, and standalone HTML via headless Chrome

Optional defaults are read from ~/.config/gcp-arch/config.yaml
(or $XDG_CONFIG_HOME/gcp-arch/config.yaml) when present.
Precedence: CLI flags > environment variables > config.yaml > built-in defaults.

Exit Codes:
  0  Success
  1  Runtime or external I/O failure (GCP auth/quota, Vertex AI RPC, missing Chrome for pdf/png)
  2  CLI usage error, > 500 active-resource cap overflow, schema/validation error, or layout collision`,
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if deps.loadConfig == nil || cmd.Name() == "validate" || cmd.Name() == "help" {
				return nil
			}
			loaded, err := deps.loadConfig()
			if err != nil {
				return err
			}
			cfg = loaded
			return nil
		},
	}
	root.SetOut(stdout)
	root.SetErr(stderr)

	root.AddCommand(
		newPreflightCmd(stdout, stderr, deps, &cfg),
		newExtractCmd(stdout, stderr, deps, &cfg),
		newSynthesizeCmd(stdout, deps, &cfg),
		newValidateCmd(stdout),
		newRenderCmd(stdout, stderr, deps, &cfg),
	)
	return root
}

func classifyExitCode(err error) int {
	if err == nil {
		return exitOK
	}
	var ve *manifest.ValidationError
	if errors.As(err, &ve) {
		return exitUsage
	}
	var sle *synth.ScaleLimitError
	if errors.As(err, &sle) {
		return exitUsage
	}
	var lce *render.LayoutCollisionError
	if errors.As(err, &lce) {
		return exitUsage
	}
	var gre *render.GeometryReportError
	if errors.As(err, &gre) {
		return exitUsage
	}
	var ce *cliError
	if errors.As(err, &ce) {
		return ce.code
	}
	// Errors not wrapped by RunE come from Cobra flag/argument validation.
	return exitUsage
}

type scopeFlags struct {
	orgs     []string
	folders  []string
	projects []string
}

func (f *scopeFlags) register(cmd *cobra.Command) {
	cmd.Flags().SetNormalizeFunc(func(_ *pflag.FlagSet, name string) pflag.NormalizedName {
		if name == "project" {
			return "projects"
		}
		return pflag.NormalizedName(name)
	})
	cmd.Flags().StringArrayVar(&f.orgs, "org", nil, "GCP Organization `ID`(s) (small orgs <= 500 active resources; repeatable or comma-separated)")
	cmd.Flags().StringArrayVar(&f.folders, "folder", nil, "GCP Folder `ID`(s) (repeatable or comma-separated)")
	cmd.Flags().StringArrayVar(&f.projects, "projects", nil, "GCP Project `ID`(s) (repeatable or comma-separated; alias --project)")
}

func (f *scopeFlags) anyChanged(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("org") || cmd.Flags().Changed("folder") || cmd.Flags().Changed("projects")
}

func (f *scopeFlags) applyConfig(cfg *appConfig) {
	f.orgs = append([]string(nil), cfg.Org...)
	f.folders = append([]string(nil), cfg.Folder...)
	f.projects = append([]string(nil), cfg.Projects...)
}

type extractClientOpts struct {
	scopes         scopeFlags
	projectAliases []string
	quotaProject   string
	quiet          bool
}

func (o *extractClientOpts) applyConfigDefaults(cmd *cobra.Command, cfg *appConfig) {
	if !o.scopes.anyChanged(cmd) {
		o.scopes.applyConfig(cfg)
	}
	if !cmd.Flags().Changed("quota-project") && cfg.QuotaProject != "" {
		o.quotaProject = cfg.QuotaProject
	}
}

func bootstrapExtractClients(
	ctx context.Context,
	stderr io.Writer,
	deps appDeps,
	cfg *appConfig,
	opts extractClientOpts,
) ([]string, *extract.Clients, error) {
	scopes, err := opts.scopes.parse()
	if err != nil {
		return nil, nil, err
	}
	if len(scopes) == 0 {
		return nil, nil, usageErr(fmt.Errorf("at least one of --org, --folder, or --projects is required"))
	}
	aliases, err := mergeProjectAliases(cfg.ProjectAliases, opts.projectAliases)
	if err != nil {
		return nil, nil, err
	}
	progressW := stderr
	if opts.quiet {
		progressW = io.Discard
	}
	clients, err := deps.newExtractClients(ctx, extract.ClientOptions{
		QuotaProject:   opts.quotaProject,
		ProjectAliases: aliases,
		ProgressWriter: progressW,
	})
	if err != nil {
		return nil, nil, runtimeErr(err)
	}
	return scopes, clients, nil
}

func (f *scopeFlags) parse() ([]string, error) {
	var canonical []string
	var err error
	if canonical, err = appendScopeKind(canonical, f.orgs, "org", "organizations/"); err != nil {
		return nil, err
	}
	if canonical, err = appendScopeKind(canonical, f.folders, "folder", "folders/"); err != nil {
		return nil, err
	}
	if canonical, err = appendScopeKind(canonical, f.projects, "projects", "projects/"); err != nil {
		return nil, err
	}
	return canonical, nil
}

func appendScopeKind(dst, rawVals []string, flagName, prefix string) ([]string, error) {
	for _, raw := range rawVals {
		for _, part := range strings.Split(raw, ",") {
			id, err := parseScopeToken(part, flagName, prefix)
			if err != nil {
				return nil, err
			}
			dst = extract.AppendUnique(dst, prefix+id)
		}
	}
	return dst, nil
}

func parseScopeToken(part, flagName, prefix string) (string, error) {
	v := strings.TrimSpace(part)
	if v == "" {
		return "", usageErr(fmt.Errorf("empty value provided to --%s", flagName))
	}
	id := strings.TrimPrefix(v, prefix)
	if id == "" || strings.ContainsAny(id, "/ \t\r\n") {
		return "", usageErr(fmt.Errorf("invalid --%s value %q", flagName, v))
	}
	return id, nil
}

func setProjectAlias(aliases map[string]string, rawNum, rawID, source string) error {
	num := strings.TrimSpace(rawNum)
	id := strings.TrimSpace(rawID)
	if !extract.IsAllDigits(num) || !isValidProjectID(id) {
		return fmt.Errorf("invalid %s entry %q=%q (expected <NUMBER=ID>)", source, rawNum, rawID)
	}
	if prev, exists := aliases[num]; exists && prev != id {
		return fmt.Errorf("conflicting %s for project number %s (%q vs %q)", source, num, prev, id)
	}
	aliases[num] = id
	return nil
}

func parseProjectAliases(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	aliases := make(map[string]string, len(raw))
	for _, entry := range raw {
		num, id, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, usageErr(fmt.Errorf("invalid --project-alias %q (expected <NUMBER=ID>)", entry))
		}
		if err := setProjectAlias(aliases, num, id, "--project-alias"); err != nil {
			return nil, usageErr(err)
		}
	}
	return aliases, nil
}

func mergeProjectAliases(base map[string]string, rawCLI []string) (map[string]string, error) {
	cliAliases, err := parseProjectAliases(rawCLI)
	if err != nil {
		return nil, err
	}
	if len(base) == 0 {
		return cliAliases, nil
	}
	merged := make(map[string]string, len(base)+len(cliAliases))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range cliAliases {
		merged[k] = v
	}
	return merged, nil
}

func isValidProjectID(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func loadFile[T any](path string, fn func(string) (*T, error)) (*T, error) {
	v, err := fn(path)
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return nil, runtimeErr(err)
		}
		return nil, usageErr(err)
	}
	return v, nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
