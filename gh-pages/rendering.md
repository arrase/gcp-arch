# Stage 3 — Offline Rendering & Routing

Stage 3 (`gcp-arch render`) compiles a validated, Git-tracked `architecture.yaml` manifest into a single self-contained, multi-page **draw.io** diagram file (`architecture.drawio`) containing one `<diagram>` tab per architecture view.

Rendering operates **100% offline in pure Go (`CGO_ENABLED=0`)** with zero external runtime binaries, zero headless browser, zero network calls, and zero required `facts.json` dependency. All **85** validated inline GCP SVG icons are embedded directly inside the static `gcp-arch` binary via Go `//go:embed`, so the emitted `.drawio` file opens cleanly offline in draw.io Desktop, [app.diagrams.net](https://app.diagrams.net/), and the VS Code Draw.io extension.

---

## Compilation Pipeline

[`render.Render`](https://github.com/arrase/gcp-arch/blob/main/internal/render/render.go) ([`internal/render/render.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/render.go)), invoked by [`cmd/gcp-arch/render.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/render.go), orchestrates structural validation, logical view preparation, bottom-up deterministic box layout, obstacle-avoiding orthogonal edge routing, uncompressed multi-page `<mxfile>` XML serialization, and crash-safe atomic output:

```mermaid
flowchart LR
    YAML["architecture.yaml (v1)"] --> Validate["manifest.ValidateStructure\n(strict schema + 85 icon keys)"]
    Validate --> Prepare["PrepareDocument (prepare*.go)\n• Nested container tree & split modes\n• Cards, lanes & orphan shelf\n• Dynamic per-view legends"]
    Prepare --> Layout["Box Layout (layout.go)\n• Card wrapping & width tiers\n• Recursive bottom-up container sizing\n• Header, legend & stage bounds"]
    Layout --> Router["Orthogonal Router (router.go)\n• Even side-port distribution\n• Obstacle-avoiding corridor paths\n• NCA parenting & verb pills"]
    Router --> Emit["draw.io XML Emitter (drawio.go)\n• Multi-page uncompressed <mxfile>\n• Embedded base64 SVG data URIs\n• Editable container=1 hierarchy"]
    Emit --> Write["atomicfile.Write (0644)\narchitecture.drawio"]
```

1. **Structural Gate ([`manifest.ValidateStructure`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L96-L102)):** Rejects schema, archetype, container nesting, verb length, bus group, transversal item, structural edge, or icon key errors before any rendering work begins (exit `2`). When `--facts <facts.json>` is passed on a `layered_flow` manifest, `cmd/gcp-arch/render.go` also enforces `manifest.VerifyConservation` before rendering (exit `2` on failure). See [Manifest Schema & Validation](manifest_schema.md).
2. **Logical Layout Preparation ([`PrepareDocument`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare.go) across [`prepare.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare.go), [`prepare_cards.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_cards.go), [`prepare_containers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_containers.go)):** Resolves duplicate card title disambiguation, card width tiers, single-project badge deduplication, and `maxCardsPerLane = 6` lanes; builds the unlimited-depth container hierarchy (`ORG > FOLDER > PROJECT > VPC > SHARED_HUB > REGION > SUBNET / EXPOSURE_ZONE / GKE_CLUSTER / PSA_ZONE / HYBRID_ZONE / EXTERNAL_ZONE`) with standalone orphan shelves and left/right uncontained lanes; generates dynamic per-view connection legends; and derives canonical semantic edge tags.
3. **Deterministic Pure-Go Box Layout ([`internal/render/layout.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/layout.go)):** Measures card content blocks (title wrapping, subtitle, cohort member chips, inline metadata rows, color-coded badge chips, and off-page ref pills) with conservative font-metric sizing buffers, then computes bottom-up recursive relative `(x, y, w, h)` geometries for every lane, orphan grid, nested container, stage frame, and view header/legend bar.
4. **Pure-Go Orthogonal Edge Router ([`internal/render/router.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/router.go)):** Distributes connection ports evenly along card faces (`exitX`/`exitY`/`entryX`/`entryY`), routes orthogonal obstacle-avoiding polylines through inter-column, inter-row, and perimeter corridors with parallel wire spacing, parents each edge to the nearest common ancestor (NCA) container with NCA-relative waypoints, and places non-overlapping rounded edge verb pills.
5. **Uncompressed Multi-Page `<mxfile>` Emission & Atomic Write ([`internal/render/drawio.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/drawio.go), [`render.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/render.go), [`atomicfile.go`](https://github.com/arrase/gcp-arch/blob/main/internal/atomicfile/atomicfile.go)):** `BuildDrawio` serializes clean, uncompressed `<mxfile>` XML (one `<diagram>` tab per view, `page="0"`, `#f8fafc` canvas, HTML-escaped labels, and embedded `data:image/svg+xml;base64,...` icon URIs) and `Render` commits the file atomically (`0644` file / `0755` dir).

---

## Multi-Page `.drawio` XML Format & Output Path

`gcp-arch render` emits a single uncompressed `<mxfile>` file containing one `<diagram>` tab per view in `manifest.views` (supporting both single-view and multi-view architectures):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<mxfile host="gcp-arch" version="1.0">
  <diagram id="view_0_system_index" name="System Architecture Overview">
    <mxGraphModel grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" pageScale="1" math="0" shadow="0" background="#f8fafc">
      <root>
        <mxCell id="0"/>
        <mxCell id="1" parent="0"/>
        <!-- View header + dynamic legend, stage frame, nested containers, cards, orthogonal edges -->
      </root>
    </mxGraphModel>
  </diagram>
</mxfile>
```

| Output Option (`-o` / `--out`) | Resolved Output Path | Behavior |
| :--- | :--- | :--- |
| Directory path (default `out`) | `<dir>/architecture.drawio` (`render.DefaultOutputFilename`) | Creates parent directories (`0755`) and writes `architecture.drawio` atomically (`0644`). |
| Explicit `.drawio` path (case-insensitive suffix) | `<path>` (e.g. `docs/payments.drawio`) | Writes directly to the specified `.drawio` file path atomically (`0644`). |

Key format guarantees:

* **Human-Readable & Diffable:** Uses uncompressed `<mxGraphModel>` XML with deterministic cell IDs per diagram tab, natively supported by draw.io Desktop, [app.diagrams.net](https://app.diagrams.net/), VS Code Draw.io Integration, and the `drawio` CLI.
* **Editable Native Hierarchy:** Every container is a true draw.io container vertex (`container=1;collapsible=0;recursiveResize=0;rounded=1;absoluteArcSize=1;arcSize=10`), so dragging a VPC, Project, or Subnet moves all nested children and internal edges together.
* **Infinite Clean Canvas (`page="0"`):** Avoids A4 page-break lines slicing across large multi-project diagrams; users can export PNG, SVG, or PDF at any scale directly from draw.io if needed.
* **100% Offline & Safe:** All manifest strings are escaped with Go's `html.EscapeString` and `encoding/xml`, and icons are embedded inline as `data:image/svg+xml;base64,...` URIs — zero external URLs or network calls.

---

## Layout Preparation, Visual System & Orthogonal Routing

### Logical Layout Preparation (`prepare*.go`)

* **Card Title Disambiguation, Width Tiers & Lane Cap ([`prepare_cards.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_cards.go)):**
  * **Title Disambiguation:** When two or more cards in a view share a lowercased `Title`, `disambiguateTitleGroup` appends ` (<suffix>)` from the icon-key disambiguator map (or `ComponentKind` fallback, skipping a sole `WORKLOAD` card) and recomputes width tiers.
  * **Three Card & Lane Width Tiers:** Standard cards are **`244px`** wide; `Wide` cards widen the card and its vertical lane to **`320px`** (long titles/raw names/members, or dense member/badge lists); `ExtraWide` cards widen to **`372px`** so long underscore/hyphenated tokens and cohort member chips wrap cleanly without overflowing.
  * **Lane Chunking:** Vertical topological lanes cap at **`maxCardsPerLane = 6`** (`chunkSortedCardsByRank`), sorted deterministically by `(TopoRank, SubRank, PlacementOrder, Title, ComponentID)`.
* **Nested Containers, Adaptive Layout Modes & Orphan Shelf ([`prepare_containers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_containers.go)):**
  * **Unlimited-Depth Container Tree:** `buildViewParents` handles skipped ancestors and breaks parent cycles; `sortContainersForLayout` orders left/right `EXTERNAL_ZONE`s (`OrderHint < 0` / `>= 500`), VPC-bearing `FOLDER`s before non-VPC `FOLDER`s, then `OrderHint`, `Title`, and `ID`.
  * **Adaptive Container Layout Modes (`ContainerLayoutMode`):** Selects horizontal rows (`LayoutHorizontal`), multi-column wrapped lane grids (`WrapLaneCols` for dense leaf containers), vertical stacking (`LayoutStackVertical`), two-column `VPC`/`REGION` splits (`LayoutSplitTwoColumn`), and `ORG`/`FOLDER` splits (`LayoutSplitTopBottom`, `LayoutSplitSideStack`).
  * **Orphan Shelf & Uncontained Lanes:** Leaf containers (except `EXTERNAL_ZONE`) with both connected and disconnected cards separate disconnected cards into a compact `STANDALONE / CROSS-VIEW RESOURCES` grid (`OrphanCols`), keeping active flow lanes clean. Uncontained cards split into `LeftUncontainedLanes` and `RightUncontainedLanes`.
* **Focused Diagram Sheet, Badge Deduplication & Dynamic Legends ([`prepare.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare.go)):**
  * **Clean View Sheet:** Each `<diagram>` tab renders only the top header bar (view title + compact right-aligned dynamic legend) and the white rounded diagram stage (`#ffffff`). Separate governance sidebars, stage banners, view kickers/subtitles, and footnote footers are omitted; transversal controls appear inline as color-coded card badge chips while `transversal_items`, `suppressed_plumbing_counts`, `excluded_resources`, and `inference_rationale` remain validated in `architecture.yaml`.
  * **Single-Project Badge Deduplication:** Omits redundant `project` badges when every non-external card in a view belongs to the same GCP project, while keeping project/service-project badges on multi-project views.
  * **Dynamic Per-View Legend:** Renders legend swatches strictly for semantic tags (and `Inferred` whenever any routed edge has `provenance: INFERRED`) actually present in that view.

### Semantic Flow Palette

[`CanonicalSemanticTags`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L78-L122) and [`internal/render/drawio.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/drawio.go) define **9** connector styles; `deriveSemanticTag` maps `flow_kind: ADMIN` (and any non-explicit tag) via retry/DLQ/CICD/endpoint rules and falls back to `traffic`. `provenance: INFERRED` edges render with a dotted/dashed stroke (`3 3` when the semantic tag has no native dash) and activate the `Inferred` legend swatch:

| Semantic Tag | Color | Stroke / Dash | Architectural Meaning |
| :--- | :---: | :---: | :--- |
| `ingress` | `#2563eb` (blue) | `2.0px` solid | Public / edge ingress traffic |
| `traffic` | `#475569` (slate) | `1.6px` solid | Internal service-to-service runtime and fallback (`ADMIN` / default) traffic |
| `data` | `#0d9488` (teal) | `1.6px` solid | Database, storage, warehouse, and analytics flows |
| `async` | `#6366f1` (indigo) | `1.6px` solid | Pub/Sub, Eventarc, Workflows, and task queues |
| `retry` | `#d97706` (amber) | `2.0px` dashed (`6 4`) | Retry push / replay paths |
| `dlq` | `#dc2626` (red) | `2.0px` dashed (`6 4`) | Dead-letter queue flows |
| `cicd` | `#7c3aed` (violet) | `1.6px` solid | CI/CD build, artifact, and deployment pipelines |
| `peering` | `#9333ea` (purple) | `1.8px` dashed (`6 4`) | VPC peering, PSA, and PSC fabric links |
| `hybrid` | `#0891b2` (cyan) | `1.8px` dashed (`5 3`) | Dedicated Interconnect, HA VPN, and NCC hybrid links |

### Pure-Go Orthogonal Router (`router.go`)

Because `layout.go` computes exact absolute and relative bounding boxes for every card and container directly in Go, [`internal/render/router.go`](https://github.com/arrase/gcp-arch/blob/main/internal/render/router.go) routes connectors deterministically without DOM measurement:

* **Even Side-Port Distribution:** Multiple edges attaching to the same face of a card receive evenly spaced `exitX`/`exitY`/`entryX`/`entryY` ports sorted by neighbor geometry, preventing stacked arrowheads.
* **Obstacle-Avoiding Corridor Paths:** Routes orthogonal segments through inter-column, inter-row, and perimeter corridors avoiding intermediate cards, offsetting parallel wires so adjacent edges stay visually distinct.
* **NCA Container Parenting:** Assigns each edge's `parent` cell to the nearest common ancestor container of its source and target cards and expresses `<Array as="points">` waypoints in NCA-relative coordinates, so moving any enclosing container in draw.io moves its internal edges cleanly.
* **Rounded Edge Verb Pills:** Emits each edge verb as an independently movable `edgeLabel` child cell styled as a crisp white rounded pill with a semantic-colored border, staggered along shared corridors to prevent label overlap.

---

## Embedded Icon Registry ([`internal/icons/`](https://github.com/arrase/gcp-arch/tree/main/internal/icons))

`gcp-arch` embeds **85** curated inline SVG icons in [`internal/icons/assets/icons.yaml`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/assets/icons.yaml) (`schema_version: v1`), loaded lazily via [`icons.Load()`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go). Every `component.icon_key` in `architecture.yaml` must match one of these 85 keys.

### Complete 85-Icon Reference

| Category | Count | Registered `icon_key` Values |
| :--- | :---: | :--- |
| **Standard GCP2 Services** | **57** | `compute_engine`, `google_kubernetes_engine`, `anthos`, `cloud_run`, `cloud_functions`, `app_engine`, `batch`, `virtual_private_cloud`, `cloud_load_balancing`, `cloud_armor`, `cloud_router`, `cloud_vpn`, `cloud_interconnect`, `cloud_dns`, `cloud_external_ip_addresses`, `cloud_firewall_rules`, `certificate_manager`, `network_connectivity_center`, `private_service_connect`, `api_gateway`, `apigee_api_platform`, `identity_aware_proxy`, `cloud_storage`, `persistent_disk`, `filestore`, `cloud_sql`, `cloud_spanner`, `firestore`, `cloud_bigtable`, `memorystore`, `pubsub`, `eventarc`, `cloud_tasks`, `cloud_scheduler`, `workflows`, `bigquery`, `data_transfer`, `dataflow`, `datastream`, `dataproc`, `cloud_composer`, `dataplex`, `cloud_data_fusion`, `looker`, `vertexai`, `dialogflow`, `document_ai`, `identity_and_access_management`, `secret_manager`, `key_management_service`, `data_loss_prevention_api`, `artifact_registry`, `cloud_build`, `cloud_deploy`, `cloud_logging`, `cloud_monitoring`, `cloud_trace` |
| **Newer AI / Data / DB Services** | **12** | `alloydb`, `managed_kafka`, `dataproc_metastore`, `dataform`, `analytics_hub`, `vertex_agent_engine`, `vertex_vector_search`, `vertex_search`, `vertex_rag`, `foundation_model`, `mcp_server`, `model_armor` |
| **Generic Family Fallbacks** | **8** | `family_compute`, `family_network`, `family_storage`, `family_data`, `family_ai`, `family_integration`, `family_transversal`, `unclassified_warning` |
| **Governance & Hierarchy (L0)** | **3** | `gcp_organization`, `gcp_folder`, `project_cohort` |
| **External, PSA & Kubernetes** | **5** | `github`, `external_client`, `private_services_access`, `k8s_workload`, `k8s_ingress` |

### SVG Security Validation & Offline Data-URI Embedding

At load time, every icon in `icons.yaml` passes through two deterministic phases:

1. **Strict XML/XSS Validation ([`ValidateSVG`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/validate.go#L88-L90)):**
   - Requires well-formed XML with a single `<svg>` root element and zero trailing content.
   - Rejects XML directives (`<!DOCTYPE ...>`, preventing XXE) and processing instructions (`<?xml-stylesheet ...?>`).
   - Rejects forbidden elements: `<script>`, `<foreignObject>`, `<iframe>`, `<embed>`, `<object>`.
   - Rejects all `on*` event handler attributes and any `xmlns` other than `http://www.w3.org/2000/svg` (including arbitrary prefixed `xmlns:*`).
   - Rejects dangerous URI schemes (`javascript:`, `vbscript:`, `data:`), `http://` / `https://` external URLs, protocol-relative `//` refs (including whitespace- and control-character-obfuscated variants), CSS `@import`, `expression()`, backslash escapes, any CSS `url(...)` not targeting a local `#id`, and — via [`validateLocalHref`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/validate.go#L179-L188) — **all** non-local `href` values (empty, bare `#`, relative paths such as `/foo` or `icon.svg`, or invalid local IDs).
2. **Base64 Data-URI Precomputation ([`internal/icons/registry.go`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go)):**
   - Stores each validated raw SVG (`Registry.SVG(key)`) and precomputes an offline `data:image/svg+xml;base64,...` URI (`Registry.DataURI(key)`, falling back to `DefaultIconKey = "family_compute"` for unknown keys).
   - Stage 3 embeds icons directly inside card HTML labels with `object-fit:contain`, preserving aspect ratios of non-square SVGs and covering modern GCP services (`alloydb`, `vertex_agent_engine`, `model_armor`, `managed_kafka`, `mcp_server`, `dataform`, etc.) absent from draw.io's built-in GCP2 stencil pack.

---

## Next Steps

- **Browse Rendered Output:** Inspect all 20 diagram views across all 6 reference architectures in [Examples & Visual Gallery](examples.md).
- **Manifest Rules:** Review every schema constraint enforced before rendering in [Manifest Schema & Validation](manifest_schema.md).
- **Extend Icons or Renderer:** Follow the icon-addition and pure-Go test workflows in the [Developer Guide](developer_guide.md).
