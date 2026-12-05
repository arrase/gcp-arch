<div align="center">

# gcp-arch

**Turn live Google Cloud environments into clean, presentation-ready architecture diagrams — automatically, safely, and tracked in Git.**

[![Docs](https://img.shields.io/badge/Docs-arrase.github.io%2Fgcp--arch-4f46e5?logo=materialformkdocs&logoColor=white)](https://arrase.github.io/gcp-arch/)
[![Release](https://img.shields.io/github/v/release/arrase/gcp-arch?logo=github&color=0ea5e9)](https://github.com/arrase/gcp-arch/releases)
[![Go](https://img.shields.io/badge/Go-1.26.11-00ADD8?logo=go&logoColor=white)](https://go.dev/)

[![Quality Gate Status](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=alert_status)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Coverage](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=coverage)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Bugs](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=bugs)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Vulnerabilities](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=vulnerabilities)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Code Smells](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=code_smells)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Technical Debt](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=sqale_index)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Duplicated Lines (%)](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=duplicated_lines_density)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Security Rating](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=security_rating)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Reliability Rating](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=reliability_rating)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Maintainability Rating](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=sqale_rating)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)
[![Lines of Code](https://sonarcloud.io/api/project_badges/measure?project=arrase_gcp-arch&metric=ncloc)](https://sonarcloud.io/summary/overall?id=arrase_gcp-arch)

[Documentation](https://arrase.github.io/gcp-arch/) · [Quick Start](#quick-start) · [Example Gallery](#example-gallery) · [Releases](https://github.com/arrase/gcp-arch/releases)

<br>

<a href="https://arrase.github.io/gcp-arch/examples/">
  <img src="gh-pages/assets/img/retail-cloud-native/00-view_0_system_index.png" alt="gcp-arch Retail Cloud-Native System Architecture Overview" width="100%">
</a>

*Generated automatically from GCP metadata — multi-project Shared VPC, Cloud Run, AlloyDB, Pub/Sub, Dataflow, BigQuery & Vertex AI.*

</div>

---

## Why `gcp-arch`?

Cloud architecture diagrams go stale the day they are drawn, while raw infrastructure exports dump hundreds of low-level routes and rules onto an unreadable canvas.

`gcp-arch` bridges the gap with a single static CLI binary:

| | |
| :--- | :--- |
| **Real infrastructure, zero guesswork** | Scans live projects, folders, and organizations in read-only mode — capturing real topology, IAM, GKE, CI/CD, and runtime traffic. |
| **Multi-view clarity** | Produces an executive **System Overview** plus focused detail views centered on the architecture graph — collapsing noisy plumbing while tracking IAM, KMS, Secrets, and Observability in `architecture.yaml` (`transversal_items`) and annotating them via compact badges/chips on workload cards. |
| **Git-tracked source of truth** | Compiles your cloud into a clean, readable `architecture.yaml` you can review in Pull Requests and enrich with your own titles and notes. |
| **Effortless Day-2 updates** | Re-run with `--reconcile` as your environment evolves — human edits are preserved, and unchanged topologies complete locally with zero AI calls. |
| **Editable draw.io output, 100% offline** | Renders a single multi-page **draw.io** file (`architecture.drawio`, one `<diagram>` tab per view) with embedded SVG icons and zero external runtime dependencies (`CGO_ENABLED=0`). |
| **Safe by design** | Strictly read-only target scanning, zero secret values collected, and Vertex AI synthesis billed separately to your own project. |

---

## How It Works

```mermaid
flowchart LR
    GCP["Google Cloud\n(Org / Folder / Projects)"] -->|"1. Read-only scan"| Extract["gcp-arch extract\n→ facts.json"]
    Extract -->|"2. Gemini 4 on Vertex AI"| Synth["gcp-arch synthesize\n→ architecture.yaml"]
    Synth -->|"3. 100% offline render"| Render["gcp-arch render\n→ architecture.drawio"]
```

1. **[Extract](https://arrase.github.io/gcp-arch/extraction/)** — Collects sanitized, read-only metadata and runtime signals from your GCP scopes into a local `facts.json` file.
2. **[Synthesize](https://arrase.github.io/gcp-arch/synthesis/)** — Builds a structured containment skeleton and annotates it with Gemini 4 on Vertex AI to produce a Git-tracked `architecture.yaml` with full resource conservation.
3. **[Render](https://arrase.github.io/gcp-arch/rendering/)** — Turns `architecture.yaml` into a multi-page **draw.io** diagram (`architecture.drawio`, one tab per view) completely offline in pure Go — no cloud credentials, `facts.json`, or browser required.

---

## Quick Start

### 1. Install

Download a pre-built binary for Linux, macOS, or Windows from [GitHub Releases](https://github.com/arrase/gcp-arch/releases):

```bash
# Example: Linux amd64
curl -fL "https://github.com/arrase/gcp-arch/releases/latest/download/gcp-arch-linux-amd64" -o gcp-arch
chmod +x gcp-arch
```

Or build from source (requires **Go 1.26.11**):

```bash
git clone https://github.com/arrase/gcp-arch.git
cd gcp-arch
CGO_ENABLED=0 go build -o ./bin/gcp-arch ./cmd/gcp-arch
```

### 2. Authenticate

Sign in with Google Cloud Application Default Credentials:

```bash
gcloud auth application-default login
```

> **Prerequisites:** Read-only access (`roles/cloudasset.viewer`) on your target GCP scope and `roles/aiplatform.user` on a Vertex AI project for synthesis. Offline validation and draw.io rendering require zero external runtime dependencies. See [Security & IAM](https://arrase.github.io/gcp-arch/security_iam/) and [CLI & Configuration](https://arrase.github.io/gcp-arch/cli_configuration/) for details.

### 3. Generate Your First Architecture

```bash
# Check permissions and Vertex AI readiness
gcp-arch preflight --projects my-gcp-project --vertex-project my-vertex-project

# 1. Extract read-only cloud metadata
gcp-arch extract --projects my-gcp-project -o facts.json

# 2. Synthesize a multi-view architecture manifest
gcp-arch synthesize facts.json --vertex-project my-vertex-project -o architecture.yaml

# 3. Render a multi-page draw.io diagram (out/architecture.drawio) offline
gcp-arch render architecture.yaml -o out/
```

### 4. Keep Diagrams Updated (Day 2)

After your team edits titles, subtitles, non-auto `focus_summary`, `notes`, or curated governance lists (`acknowledged_edges`, `rejected_edges`, `excluded_resources`) in `architecture.yaml`, sync infrastructure changes without losing manual curation:

```bash
gcp-arch extract --projects my-gcp-project -o facts.json
gcp-arch synthesize facts.json --reconcile architecture.yaml --vertex-project my-vertex-project
gcp-arch render architecture.yaml -o out/
```

---

## Example Gallery

Explore **6 complete multi-view reference architectures** (20 diagram views spanning 49 Google Cloud APIs) in [`examples/`](examples/README.md) or browse the full [Examples & Visual Gallery](https://arrase.github.io/gcp-arch/examples/).

| Platform CI/CD & GKE DevOps | Agentic AI & Document RAG |
| :---: | :---: |
| [![Platform CI/CD](gh-pages/assets/img/platform-cicd/00-view_0_system_index.png)](examples/platform-cicd/) | [![Agentic AI & Document Platform](gh-pages/assets/img/agentic-ai-document-platform/00-view_0_system_index.png)](examples/agentic-ai-document-platform/) |
| Cloud Build cohorts, GKE workloads, PSA Cloud SQL & multi-env deploys | Vertex AI Agent Engine, Vector Search, Dialogflow CX, Document AI & Eventarc |

| Global FinTech Payments | Enterprise Lakehouse & MLOps |
| :---: | :---: |
| [![FinTech Global Payments](gh-pages/assets/img/fintech-global-payments/00-view_0_system_index.png)](examples/fintech-global-payments/) | [![Enterprise Lakehouse & MLOps](gh-pages/assets/img/enterprise-lakehouse-mlops/00-view_0_system_index.png)](examples/enterprise-lakehouse-mlops/) |
| Hybrid NCC transit, PSC fabrics, Private GKE, Spanner, AlloyDB & Bigtable | Managed Kafka, Datastream CDC, Composer, Dataflow, Dataproc, BigQuery & Vertex AI |

Plus **[Retail Cloud-Native](examples/retail-cloud-native/)** *(shown above)* and **[Multi-Region Zero-Trust Mesh](examples/enterprise-zero-trust-mesh/)**.

---

## Documentation

Full technical guides, flag references, IAM matrices, schema specifications, and internals live in the **[GCP Arch Documentation](https://arrase.github.io/gcp-arch/)** (source in [`gh-pages/`](gh-pages/)).

| Guide | What You'll Find |
| :--- | :--- |
| **[CLI & Configuration](https://arrase.github.io/gcp-arch/cli_configuration/)** | All five subcommands, flags, `~/.config/gcp-arch/config.yaml` precedence, and exit codes |
| **[Security, IAM & Preflight](https://arrase.github.io/gcp-arch/security_iam/)** | Minimum read-only IAM roles, credential isolation, secret scrubbing, and preflight checks |
| **[Stage 1 — Read-Only Extraction](https://arrase.github.io/gcp-arch/extraction/)** | Cloud Asset Inventory, IAM, GKE, Cloud Build, Cloud Monitoring, BigQuery & Dataflow discovery |
| **[Stage 2 — Synthesis & Day-2](https://arrase.github.io/gcp-arch/synthesis/)** | Containment skeleton, Vertex AI Gemini 4 annotation, conservation guarantees, and `--reconcile` |
| **[Stage 3 — Offline Rendering](https://arrase.github.io/gcp-arch/rendering/)** | Pure-Go deterministic layout, orthogonal routing, 85 embedded SVG icons, and multi-page `.drawio` XML generation |
| **[Manifest Schema & Validation](https://arrase.github.io/gcp-arch/manifest_schema/)** | `architecture.yaml` (`v1`) schema, offline PR CI checks, and Day-2 curation guide |
| **[Examples & Visual Gallery](https://arrase.github.io/gcp-arch/examples/)** | Walkthrough of all 6 reference bundles and 20 multi-page `.drawio` diagram views |
| **[System Architecture](https://arrase.github.io/gcp-arch/architecture/)** & **[Developer Guide](https://arrase.github.io/gcp-arch/developer_guide/)** | Package map, design specification, local testing, linting, and release workflow |

