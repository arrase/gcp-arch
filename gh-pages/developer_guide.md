# Developer Guide

Welcome to the `gcp-arch` developer guide. This page covers local setup, static builds, dependency architecture, race and draw.io layout/XML test suites, `golangci-lint` v2 configuration, CI/CD & security pipelines, and step-by-step extension workflows.

---

## Development Prerequisites

| Tool | Requirement | Purpose |
| :--- | :--- | :--- |
| **Go** | **`1.26.11`+** ([`go.mod`](https://github.com/arrase/gcp-arch/blob/main/go.mod)) | Compiling the static `CGO_ENABLED=0` binary and running all unit, race, draw.io layout, and E2E suites |
| **`golangci-lint`** | **v2** ([`.golangci.yml`](https://github.com/arrase/gcp-arch/blob/main/.golangci.yml) `version: "2"`) | Local static analysis and `gofmt` verification matching GitHub Actions CI |
| **MkDocs Material** | `mkdocs-material==9.7.7` (Python 3.14 in CI) | Live local preview (`mkdocs serve`) and strict documentation builds (`mkdocs build --strict`) |
| **draw.io Desktop / CLI** *(optional)* | Local `drawio` binary | Visual QA inspection and optional PNG preview export (`drawio -x -f png`) from generated `.drawio` files |

---

## Cloning & Static Builds

`gcp-arch` is built as a standalone static binary with CGO disabled (`CGO_ENABLED=0`).

```bash
# 1. Clone the repository
git clone https://github.com/arrase/gcp-arch.git
cd gcp-arch

# 2. Build a static local binary (version defaults to "dev")
CGO_ENABLED=0 go build -o ./bin/gcp-arch ./cmd/gcp-arch

# 3. Verify static compilation metadata
go version -m ./bin/gcp-arch | grep CGO_ENABLED=0

# 4. Check CLI version and help
./bin/gcp-arch --version
```

### Stripped Release Builds & Version Injection

[`cmd/gcp-arch/main.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/main.go#L27) declares `var version = "dev"` and wires it directly to Cobra's `--version` flag. Production release binaries strip build paths (`-trimpath`), symbol tables, and DWARF debug info (`-s -w`) while injecting the release tag via `-ldflags`:

```bash
VERSION="v1.0.0"
CGO_ENABLED=0 go build \
  -trimpath \
  -ldflags="-s -w -X main.version=${VERSION}" \
  -o ./bin/gcp-arch \
  ./cmd/gcp-arch

./bin/gcp-arch --version
# gcp-arch version v1.0.0
```

---

## Core Dependencies ([`go.mod`](https://github.com/arrase/gcp-arch/blob/main/go.mod))

Every direct dependency in [`go.mod`](https://github.com/arrase/gcp-arch/blob/main/go.mod#L5-L24) maps cleanly to one stage of the pipeline:

| Module | Version | Role in `gcp-arch` |
| :--- | :--- | :--- |
| `github.com/spf13/cobra` | `v1.10.2` | CLI root command, subcommands (`preflight`, `extract`, `synthesize`, `validate`, `render`), and `--version` |
| `github.com/spf13/pflag` | `v1.1.0` | POSIX flag parsing and `--project` → `--projects` flag normalization |
| `cloud.google.com/go/asset` | `v1.30.1` | Cloud Asset Inventory (`assetpb`) `ListAssets` gRPC streaming (`RESOURCE` & `IAM_POLICY`) |
| `cloud.google.com/go/monitoring` | `v1.32.1` | Cloud Monitoring (`monitoringpb`) 7-day `consumed_api` and Vertex `PublisherModel` queries |
| `cloud.google.com/go/auth` | `v0.24.4` | Unified ADC credential loading (`credentials.DetectDefault`) with isolated `cloud-platform.read-only` (Stage 1) and `cloud-platform` (Stage 2 / Vertex preflight), plus `QuotaProjectID` |
| `cloud.google.com/go/iam` | `v1.15.1` | IAM policy protobuf structures attached to CAI `IAM_POLICY` responses |
| `google.golang.org/api` | `v0.316.0` | Official BigQuery v2 (`jobs.list`), Dataflow v1b3 (`projects.locations.jobs.list` / `.get` with partial `Fields`), Cloud Resource Manager v1 (`projects.testIamPermissions`), `*googleapi.Error`, `option.WithAuthCredentials`/`option.WithQuotaProject`, and gRPC/HTTP transports |
| `google.golang.org/genai` | `v1.79.1` | Official Vertex AI Gemini 4 Go SDK (`BackendVertexAI`, `*genai.Schema`, `genai.ThinkingLevel`, `resp.UsageMetadata`, `Models.Get`) |
| `golang.org/x/sync` | `v0.25.0` | Bounded concurrency via `errgroup` (Stage 1 enricher workers) |
| `golang.org/x/time` | `v0.16.0` | Token-bucket `rate.Limiter` enforcing `80` RPM CAI and `10` QPS Monitoring/enricher caps |
| `google.golang.org/grpc` | `v1.85.0` | gRPC dial options, status code inspection, and `32 MiB` max recv message sizing |
| `google.golang.org/protobuf` | `v1.36.12` | `structpb.Struct` / `timestamppb.Timestamp` decoding for CAI assets and `ReadTime` pinning |
| `google.golang.org/genproto` / `googleapis/api` / `googleapis/rpc` | pinned commits | Structured `errdetails.ErrorInfo` unpacking (`QUOTA_FATAL`, `VPC_SC_BLOCKED`, `TARGET_SERVICE_DISABLED` via [`ErrorKind`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L68-L79)) |
| `gopkg.in/yaml.v3` | `v3.0.1` | Strict `KnownFields(true)` decoding and canonical 2-space encoding for `architecture.yaml`, `config.yaml`, and `icons.yaml` |

*(Stage 3 draw.io rendering uses only the Go standard library — `encoding/xml`, `encoding/base64`, `html`, and `internal/atomicfile` — requiring zero external rendering dependencies.)*

---

## Running Tests & Coverage

### Full Race & Coverage Run

Run the exact test command executed in CI:

```bash
go test -v -race -coverprofile=coverage.out -covermode=atomic ./...
```

Inspect per-package and per-function coverage:

```bash
go tool cover -func=coverage.out | tail -n 25
```

`gcp-arch` targets **`>= 85%`** test coverage across `internal/...` packages.

### Golden Test Fixtures ([`testdata/`](https://github.com/arrase/gcp-arch/tree/main/testdata))

| Fixture File | Format | Contents & Usage |
| :--- | :---: | :--- |
| [`testdata/acme_cicd_v3.facts.json`](https://github.com/arrase/gcp-arch/blob/main/testdata/acme_cicd_v3.facts.json) | `v3` JSON | Synthetic sanitized `acme-cicd` snapshot (**44** `FactResource` entries, **93** `FactEdge` entries) driving offline synthesis, validation, E2E pipeline tests, and [`examples/platform-cicd/`](https://github.com/arrase/gcp-arch/tree/main/examples/platform-cicd). |
| [`testdata/acme_cicd_expected.architecture.yaml`](https://github.com/arrase/gcp-arch/blob/main/testdata/acme_cicd_expected.architecture.yaml) | `v1` YAML | Frozen 4-view, 14-component reference manifest validating Day-2 `--reconcile` backward compatibility and multi-page `.drawio` export. |
| [`testdata/examples/*.facts.json`](https://github.com/arrase/gcp-arch/tree/main/testdata/examples) | `v3` JSON | **5** synthetic multi-project `v3` fixtures backing [`examples/retail-cloud-native/`](https://github.com/arrase/gcp-arch/tree/main/examples/retail-cloud-native), [`examples/fintech-global-payments/`](https://github.com/arrase/gcp-arch/tree/main/examples/fintech-global-payments), [`examples/enterprise-lakehouse-mlops/`](https://github.com/arrase/gcp-arch/tree/main/examples/enterprise-lakehouse-mlops), [`examples/agentic-ai-document-platform/`](https://github.com/arrase/gcp-arch/tree/main/examples/agentic-ai-document-platform), and [`examples/enterprise-zero-trust-mesh/`](https://github.com/arrase/gcp-arch/tree/main/examples/enterprise-zero-trust-mesh), plus offline skeleton, conservation, orphan, and detail-edge checks in [`internal/synth/synth_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth_test.go#L48-L72) and [`internal/synth/stage2_fixes_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/stage2_fixes_test.go#L47-L68). |
| [`testdata/catalog/*.facts.json`](https://github.com/arrase/gcp-arch/tree/main/testdata/catalog) | `v3` JSON | **10** synthetic catalog fixtures covering simple 3-tier workloads through 24-service meshes and IAM explosions, driving deterministic skeleton, conservation, orphan, detail-view, and Day-2 reconcile tests (including `TestReconcileDeltaPathPreservesCuratedEdits` at [`reconcile_test.go#L161-L250`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile_test.go#L161-L250)) in [`internal/synth/synth_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth_test.go#L35-L46), [`internal/synth/stage2_fixes_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/stage2_fixes_test.go#L47-L68), and [`internal/synth/reconcile_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile_test.go#L30-L250). |

### Pure-Go draw.io Layout, XML & Offline E2E Test Suites

All test suites run 100% offline in pure Go (`go test -race ./...`) with zero external binaries required:

* **draw.io XML, Layout & Routing Invariants ([`internal/render/render_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/render_test.go)):** Verify `PrepareDocument` logical grouping, uncompressed `<mxfile>` / `<diagram>` / `<mxGraphModel>` schema validity, unique cell IDs and acyclic parent chains, embedded `data:image/svg+xml;base64,...` icon URIs, strict child containment inside parent container bounds, zero pairwise overlap between sibling containers or sibling cards, valid port distribution (`[0, 1]`), obstacle-avoiding orthogonal edge routing with NCA parenting, and clean rendering across all 6 `examples/*/architecture.yaml` bundles.
* **Offline CLI End-to-End Acceptance ([`cmd/gcp-arch/e2e_test.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/e2e_test.go), [`cmd/gcp-arch/main_test.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/main_test.go), [`cmd/gcp-arch/remediation_test.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/remediation_test.go)):** Run the full offline CLI pipeline (`extract` → `synthesize` + `validate --facts` → `render` to both directory `<dir>/architecture.drawio` and explicit `<file>.drawio` paths + `--facts` conservation gating → Day-2 `--reconcile` 0-LLM fast path and curated edit preservation).
* **Synthesis & Cross-Stage Regression Suites:** [`internal/synth/synth_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth_test.go), [`internal/synth/stage2_fixes_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/stage2_fixes_test.go), and [`internal/synth/reconcile_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile_test.go) cover deterministic synthesis, conservation, and reconciliation across `testdata/acme_cicd_v3.facts.json`, all 10 `testdata/catalog/*.facts.json` fixtures, and all 5 `testdata/examples/*.facts.json` fixtures, complemented by cross-stage regression suites in `remediation_test.go` / `remediation_part2_test.go`.

---

## Linting & Formatting (`.golangci.yml`)

Code quality is enforced with **`golangci-lint` v2** (`version: "2"` in `.golangci.yml`), `gofmt`, and `go vet`:

```bash
# Check formatting
gofmt -l .

# Run standard static vet checks
go vet ./...

# Run golangci-lint v2 using repository .golangci.yml
golangci-lint run ./...
```

### Enabled Formatter & 11 Linters

`.golangci.yml` sets `default: none` and explicitly enables the **`gofmt`** formatter plus **11** targeted linters:

| Linter | Enforcement Focus |
| :--- | :--- |
| `bodyclose` | Guarantees all HTTP response bodies (`resp.Body.Close()`) are closed without leaks |
| `errcheck` | Flags unchecked returned errors across production and test code |
| `errorlint` | Enforces Go 1.13+ error wrapping (`%w`) and `errors.Is` / `errors.As` checks |
| `gocognit` | Caps cognitive complexity per function to keep pipeline stages clean and modular |
| `gocritic` | Catches subtle Go performance, style, and diagnostic pitfalls |
| `govet` | Official Go static analyzer (format strings, shadow/copylock/structtag issues) |
| `ineffassign` | Detects assignments to variables whose values are never read |
| `misspell` | Catches spelling errors in comments, identifiers, and error strings |
| `revive` | Enforces exported symbol doc comments (`exported` rule configured with `disable-stuttering-check`) |
| `staticcheck` | Deep static analysis for deprecated APIs, simplifications, and correctness bugs |
| `unused` | Flags dead functions, types, fields, variables, and constants |

---

## CI/CD, Security, Quality & Release Automation

Every GitHub Actions workflow pins actions to immutable full commit SHAs and declares least-privilege top-level `permissions: {}`.

### GitHub Actions Workflows ([`.github/workflows/`](https://github.com/arrase/gcp-arch/tree/main/.github/workflows))

| Workflow | Triggers | Jobs & Responsibilities |
| :--- | :--- | :--- |
| **[`ci.yml`](https://github.com/arrase/gcp-arch/blob/main/.github/workflows/ci.yml)** | `push` (`main`), `pull_request` | **1. `lint`:** `gofmt -l .`, `go vet ./...`, `golangci-lint-action` v9.<br>**2. `tests`:** `go test -v -race -coverprofile=coverage.out -covermode=atomic ./...`, `CGO_ENABLED=0 go build -v ./...`, uploads `coverage.out`.<br>**3. `sonarcloud`:** Downloads `coverage.out` and executes `SonarSource/sonarqube-scan-action` against SonarQube Cloud (`main` + non-fork PRs). |
| **[`codeql.yml`](https://github.com/arrase/gcp-arch/blob/main/.github/workflows/codeql.yml)** | `push` (`main`), `pull_request`, weekly Monday `04:17 UTC` | Runs CodeQL `security-and-quality` queries across both **`go`** (`build-mode: autobuild`) and **`actions`** (`build-mode: none`), uploading SARIF results to GitHub Security. |
| **[`security.yml`](https://github.com/arrase/gcp-arch/blob/main/.github/workflows/security.yml)** | `push` (`main`), `pull_request`, daily `05:41 UTC` | **1. `govulncheck`:** Installs `golang.org/x/vuln/cmd/govulncheck@v1.1.4` and scans `./...` for reachable Go CVEs.<br>**2. `dependency-review`:** Runs `actions/dependency-review-action` on pull requests.<br>**3. `zizmor`:** Static security auditing of all GitHub Actions workflow YAML files. |
| **[`release.yml`](https://github.com/arrase/gcp-arch/blob/main/.github/workflows/release.yml)** | `release` (`published`) | Cross-compiles **5** static `CGO_ENABLED=0` stripped binaries (`go build -trimpath -ldflags="-s -w -X main.version=${VERSION}"`): `gcp-arch-linux-amd64`, `gcp-arch-linux-arm64`, `gcp-arch-darwin-amd64`, `gcp-arch-darwin-arm64`, `gcp-arch-windows-amd64.exe`, then uploads them to GitHub Releases via `softprops/action-gh-release`. |
| **[`deploy.yml`](https://github.com/arrase/gcp-arch/blob/main/.github/workflows/deploy.yml)** | `push` (`main` touching `gh-pages/**`, `mkdocs.yml`, or `deploy.yml`), `workflow_dispatch` | Installs `mkdocs-material==9.7.7` (binary wheels only) on Python `3.14`, builds `mkdocs build --strict`, adds `.nojekyll`, and deploys `./site` to GitHub Pages via OIDC. |

### Dependabot & SonarQube Cloud Configuration

- **Dependabot ([`.github/dependabot.yml`](https://github.com/arrase/gcp-arch/blob/main/.github/dependabot.yml)):** Schedules weekly Monday `06:00` checks with a **7-day cooldown** for both `gomod` (up to `10` open PRs, prefix `chore(deps)`) and grouped `github-actions` (up to `5` open PRs, prefix `chore(ci)`).
- **SonarQube Cloud ([`sonar-project.properties`](https://github.com/arrase/gcp-arch/blob/main/sonar-project.properties)):** Configures organization `arrase`, project `arrase_gcp-arch`, `sonar.go.coverage.reportPaths=coverage.out`, `sonar.qualitygate.wait=true`, and source exclusions (`**/*_test.go`, `.github/**`, `examples/**`, `testdata/**`, `gh-pages/**`).

---

## Common Extension Workflows

### 1. Adding a New Embedded SVG Icon

1. **Add the inline `<svg>` entry** to [`internal/icons/assets/icons.yaml`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/assets/icons.yaml) under the appropriate category section (`schema_version: v1`):
   ```yaml
   icons:
     my_new_service:
       svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="#4285F4" d="..."/></svg>'
   ```
   Ensure the SVG complies strictly with `ValidateSVG` ([`internal/icons/validate.go`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/validate.go)): single `<svg>` root, no `<!DOCTYPE>` or processing instructions, no `<script>`/`<foreignObject>`/`on*` handlers, no external URLs, and only local `#id` references (the validated raw SVG is pre-encoded into a `data:image/svg+xml;base64,...` data URI at load time).
2. **Update the expected icon count** (`const wantCount = 85`) in [`internal/icons/icons_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/icons_test.go).
3. **Verify validation, data-URI encoding, and race safety:**
   ```bash
   go test -v -race ./internal/icons/...
   ```

### 2. Adding a Stage 1 Attribute Projector or Enricher

- **Allowlisted Asset Attribute Projector ([`internal/extract/project_attrs.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go#L11)):**
  1. Write a focused `project<Service>Attrs(p *attrProjector, data *structpb.Struct)` function extracting *only* non-sensitive architectural metadata using `p.setStr`, `p.setBool`, `p.setInt`, and `p.setURI` (never forwarding raw `env`, `args`, `command`, `script`, or `ConfigMap` payload keys).
  2. Register the `asset_type` key in the `assetAttrProjectors` map in [`internal/extract/project_attrs.go#L123-L201`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go#L123-L201).
  3. Add unit tests in [`internal/extract/extract_test.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/extract_test.go) covering both extracted attributes and secret scrubbing guarantees.
- **Runtime API Enricher ([`internal/extract/enrichers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go)):**
  1. Gate the new enricher on `st.enabledProjects(candidates, "<service>.googleapis.com")`, fan out across projects with `errgroup.WithContext` bounded by `g.SetLimit(maxEnrichWorkers)` (`maxEnrichWorkers = 8`), and follow the per-enricher rate-limiter pattern on `Clients` (`clients.BQLimiter`, `clients.DataflowLimiter`, `clients.MonitoringLimiter` — each initialized at `DefaultEnricherQPS = 10` / `DefaultMonitoringQPS = 10` in [`internal/extract/client.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go)).
  2. Record degraded outcomes (`IAM_DENIED`, `VPC_SC_BLOCKED`, `SERVICE_DISABLED`, `TRUNCATING_CAP`) in `CoverageLedger` rather than aborting the entire extraction on non-fatal target permissions.
  3. Wire an optional readiness probe in `RunPreflight` ([`internal/extract/preflight.go#L486`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L486)) and document the minimum read-only IAM role in [Security, IAM & Preflight](security_iam.md).

### 3. Regenerating & Verifying Reference Examples

After modifying [`prepare.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare.go), [`prepare_cards.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_cards.go), [`prepare_containers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_containers.go), [`layout.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/layout.go), [`router.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/router.go), [`drawio.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/drawio.go), [`icons.yaml`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/assets/icons.yaml), or any example manifest/fixture, regenerate and verify all 6 bundles offline (100% pure Go with zero external runtime binaries; `--facts` enforces conservation before rendering):

```bash
CGO_ENABLED=0 go build -o ./bin/gcp-arch ./cmd/gcp-arch

for pair in \
  "platform-cicd:testdata/acme_cicd_v3.facts.json" \
  "retail-cloud-native:testdata/examples/retail_cloud_native_v3.facts.json" \
  "fintech-global-payments:testdata/examples/fintech_global_payments_v3.facts.json" \
  "enterprise-lakehouse-mlops:testdata/examples/enterprise_lakehouse_mlops_v3.facts.json" \
  "agentic-ai-document-platform:testdata/examples/agentic_ai_document_platform_v3.facts.json" \
  "enterprise-zero-trust-mesh:testdata/examples/enterprise_zero_trust_mesh_v3.facts.json"
do
  slug="${pair%%:*}"
  facts="${pair#*:}"
  ./bin/gcp-arch validate "examples/$slug/architecture.yaml" --facts "$facts"
  ./bin/gcp-arch render "examples/$slug/architecture.yaml" --facts "$facts" -o "examples/$slug/"
done

# Run offline synthesis, pure-Go draw.io render/layout, and CLI acceptance suites
go test -v -race ./internal/synth/... ./internal/render/... ./cmd/gcp-arch
```

!!! tip "Keeping Gallery Previews Synchronized"
    If you have the optional `drawio` desktop CLI installed and want to refresh the static documentation gallery previews in `gh-pages/assets/img/<slug>/`, export each `<diagram>` page from `examples/<slug>/architecture.drawio` via `drawio -x -f png -s 2 -p <page> -o <out>.png examples/<slug>/architecture.drawio`.

### 4. Previewing & Building Documentation Locally

Install MkDocs Material matching `.github/workflows/deploy.yml` in a local virtual environment:

```bash
python3 -m venv .venv
.venv/bin/pip install --only-binary :all: mkdocs-material==9.7.7

# Start live-reloading preview at http://127.0.0.1:8000/
.venv/bin/mkdocs serve

# Run strict verification (fails on broken links or missing assets)
.venv/bin/mkdocs build --strict
```

---

## Pre-PR Verification Checklist

Before opening a pull request against `main`, run the full local validation suite:

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -v -race -coverprofile=coverage.out -covermode=atomic ./...
CGO_ENABLED=0 go build -o ./bin/gcp-arch ./cmd/gcp-arch
```

If you edited documentation under `gh-pages/` or `mkdocs.yml`, also run `.venv/bin/mkdocs build --strict` and verify zero warnings.
