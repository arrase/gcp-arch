# Stage 2 — Gemini 4 Synthesis & Day-2 Reconciliation

Stage 2 (`gcp-arch synthesize <facts.json>`) transforms a sanitized, read-only `v3` `facts.json` snapshot produced by [Stage 1 — Read-Only Extraction](extraction.md) into a Git-tracked, deterministic `v1` `architecture.yaml` manifest ([`internal/manifest/types.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go)). Rather than prompting an LLM to invent graph topology or raw URIs, Stage 2 executes a **single unified synthesis pipeline**: Go deterministically builds the complete GCP containment skeleton, enriches it with **one bounded Vertex AI Gemini 4 call** (`google.golang.org/genai` with `cloud.google.com/go/auth`), assembles `View 0` plus vertical end-to-end functional-flow detail views, and enforces 100% resource/edge conservation and directed-walk provenance.

On Day 2, `gcp-arch synthesize --reconcile` synchronizes fresh cloud facts into your curated `architecture.yaml` in place—finishing in **`< 5 ms` with `0` Vertex AI calls** when unchanged, and preserving human-curated titles, subtitles, and `notes` when infrastructure deltas trigger re-synthesis.

---

## Quick Usage

=== "Day-1 Synthesis"

    Generate a brand-new multi-view `architecture.yaml` from an extracted `v3` `facts.json`:
    ```bash
    gcp-arch synthesize facts.json \
      --vertex-project my-vertex-project \
      -o architecture.yaml
    ```

=== "Day-2 Reconciliation"

    Reconcile fresh `facts.json` into an existing Git-tracked manifest in place (omitting `-o/--out` updates `--reconcile` atomically in place):
    ```bash
    gcp-arch synthesize facts.json \
      --reconcile architecture.yaml \
      --vertex-project my-vertex-project
    ```

=== "Model & Reasoning Tuning"

    Override the default Gemini 4 model, Vertex location, or reasoning effort:
    ```bash
    gcp-arch synthesize facts.json \
      --vertex-project my-vertex-project \
      --vertex-location global \
      --model gemini-4-carbon \
      --thinking-level high \
      -o architecture.yaml
    ```

### CLI Flags & Config Precedence

Settings resolve in standard precedence order: **CLI flags > `$XDG_CONFIG_HOME/gcp-arch/config.yaml` (or `~/.config/gcp-arch/config.yaml`) > built-in defaults** ([`cmd/gcp-arch/synthesize.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/synthesize.go), [`cmd/gcp-arch/config.go#L58-L67`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/config.go#L58-L67); see [CLI & Configuration](cli_configuration.md)).

| Flag | Config Key (`config.yaml`) | Default | Description |
| :--- | :--- | :--- | :--- |
| `--vertex-project <ID>` | `vertex_project` | `""` | GCP billing project ID for Vertex AI Gemini calls. Required for Day-1 synthesis; optional on the 0-LLM Day-2 `--reconcile` fast path. |
| `--vertex-location <LOC>` | `vertex_location` | `global` | Vertex AI endpoint location (`synth.DefaultVertexLocation`). |
| `--model <ID>` | `model` | `gemini-4-carbon` | Vertex AI model identifier (`synth.DefaultVertexModel`). |
| `--thinking-level <LVL>` | `thinking_level` | `""` *(model default)* | Gemini thinking/effort level: `minimal`, `low`, `medium`, `high`, or `xhigh`. Omit to let Vertex AI apply the model default. |
| `--reconcile <FILE>` | — | `""` | Existing `architecture.yaml` file for Day-2 delta reconciliation. |
| `-o`, `--out <FILE>` | — | `architecture.yaml` *(or `--reconcile` path)* | Output manifest path. When `--reconcile` is set and `-o/--out` is omitted, updates write atomically in place. |
| `-q`, `--quiet` | — | `false` | Suppress informational stdout summary lines. |

---

## Pre-Synthesis Guardrail (`MaxActiveResources = 500`)

Both `synth.Synthesize` (Day 1, [`internal/synth/synth.go#L36-L66`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth.go#L36-L66)) and `synth.Reconcile` (Day 2, [`internal/synth/reconcile.go#L22-L57`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L22-L57)) enforce a hard ceiling of **`500` active resources** ([`MaxActiveResources = 500`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth.go#L14)):

* If `len(facts.Resources) > 500`, Stage 2 returns `*synth.ScaleLimitError`, which maps directly to **CLI exit code `2`**.
* **Zero wasted Vertex ADC calls:** [`cmd/gcp-arch/synthesize.go#L25-L56`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/synthesize.go#L25-L56) wraps the Vertex AI client in a `lazyModelClient` (`sync.Once`) that defers `NewVertexClient` initialization until `GenerateJSON` / `GenerateJSONWithUsage` is actually called. Scale-limit checks run *before* any Vertex AI credentials are loaded or billed.

!!! warning "Exceeding the 500-Resource Ceiling"
    `gcp-arch` is engineered for focused, readable application-domain architecture dossiers rather than organization-wide inventory dumps. If extraction produces more than `500` active resources after Stage 1 plumbing folding, narrow your Stage 1 scope with `--projects` or `--folder` to a single application domain or platform boundary and re-run `gcp-arch extract`.

---

## Unified Synthesis Pipeline Architecture

```mermaid
flowchart TD
    Facts["facts.json (v3)"] --> Cap{"len(resources) <= 500?"}
    Cap -- "No (> 500)" --> ErrCap["ScaleLimitError (exit 2)\n0 Vertex AI calls"]
    Cap -- "Yes" --> Skel["Stage 2A: Go Deterministic Skeleton\nskeleton.go · assets.go · containers.go\nedges.go · ranking.go"]

    Skel -->|"Compact JSON summary\n(nodes, edges, target views)"| Annot["Stage 2B: Single Bounded Vertex AI GenAI SDK Call\nannotate.go · client.go\n(gemini-4-carbon, *genai.Schema)"]
    Annot -->|"focus_summary, detail_views,\nnode subtitles, edge verbs/tags"| Assemble["assembleManifest (Go)\nLock titles, view IDs, hierarchy,\nView 0 + detail views + OffPageRefs"]
    Assemble --> Gate["Stage 2C: Conservation & Provenance Gate\nValidateWithFactsAndConservation\n(100% URIs & functional edges)"]
    Gate --> Write["manifest.Write (0644 atomic)\narchitecture.yaml (v1)"]
```

### Stage 2A — Deterministic Containment Skeleton

Without making any LLM call, [`buildSkeleton`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L72-L138) constructs the complete topological and visual skeleton directly from `facts.json`:

| Module | Source File | Deterministic Responsibilities |
| :--- | :--- | :--- |
| **Asset Classification** | [`internal/synth/assets.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go) | Maps `72` internal and `5` external asset types (plus defaults) to `ComponentKind`, `roleTag`, `baseLayer`, and `iconKey` (with `"family_compute"` fallback in [`classifyAssetSpec`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L149-L170)), promotes triggerless Cloud Build projects (`isTriggerlessCloudBuildProject`), defines `3` structural container asset types, separates `16` transversal asset types across `7` categories (`IAM_SA`, `KMS`, `SECRET`, `OBSERVABILITY`, `NAT_ROUTER`, `FIREWALL_ARMOR`, `VPC_ACCESS`), and applies retry/DLQ role overrides. |
| **1:1 Plumbing Folds & Cohorts** | [`internal/synth/skeleton.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go) | Folds 1:1 plumbing (`k8s.io/Service -> apps.k8s.io/Deployment`, `networking.k8s.io/Ingress -> apps.k8s.io/Deployment` directly or via a folded `k8s.io/Service`, `compute.googleapis.com/BackendService -> GlobalForwardingRule / ForwardingRule`, both `compute.googleapis.com/VpnGateway` and `compute.googleapis.com/TargetVpnGateway -> VpnTunnel`, `pubsub.googleapis.com/Subscription -> Topic`), promotes pure-network candidates when primary workloads are absent (`promotePureNetworkCandidates`) and Eventarc ingress buckets (`markIngressBuckets`), groups homogeneous cohorts (such as Cloud Build triggers and identically wired sibling workloads with 100% `members` retention), attaches badges and `inline_meta`, and separates transversal governance items. |
| **Containment Tree & Exposure** | [`internal/synth/containers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go) | Resolves exposure (`PUBLIC`, `INTERNAL`, `PRIVATE`, `EXTERNAL`) via `ensureSubnet`, `ensureExternalZone`, `placeInSubnetZone`, `placeLoadBalancerResource`, and `classifyResourceExposure`; builds unlimited-depth containment (`EXTERNAL_ZONE` top-level; `ORG > FOLDER > PROJECT` omitting `IsPSATenant` projects; `SHARED_HUB` under `PROJECT`; `VPC > REGION > SUBNET`; `HYBRID_ZONE` under `REGION`; `PSA_ZONE` under `REGION` or `PROJECT`; `GKE_CLUSTER` under `SUBNET` or `PROJECT`; `EXPOSURE_ZONE` under `VPC`, `REGION`, `SUBNET`, or `PROJECT`); keeps Shared VPC hosts consolidated when the host `Network` exists (creating per-service-project stub VPCs via `ensureStubVPC` when absent) with host/service-project badges on `PROJECT` containers, `"Shared VPC (<N> svc projects)"` on the VPC container, and `project` badges on components; scopes container IDs by region; and retains containers with `BackedBy` or `FoldedEdgeIDs` in `finalizeContainers`. |
| **Edge Wiring & Orphan Bridging** | [`internal/synth/edges.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go) | Maps `FactEdge`s to component-to-component flows, attaches transversal badges/references, records strict `structural_edges` (`1to1_plumbing_fold`, `intra_component_fold`, `psa_container_boundary`, `vpc_peering`, `vpc_peering_container_link`, `container_attachment`, `heuristic_correlation`, `structural_link`), and bridges structural orphans (pure-network Routers/Subnets/VPCs, Private DNS, NCC Hub spokes, Hybrid VPN/Interconnect, and shared-SA orphans emitting `"Build staging"` / `CICD` or `"Shared SA"` / `RUNTIME`) with explicit `INFERRED` rationale. |
| **Topological Ranking & Ordering** | [`internal/synth/ranking.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/ranking.go) | Excludes `IsRetryOrDLQ` edges and self-loops (`filterActiveTopoEdges`, `buildTopoAdjacency`), runs Tarjan SCC detection (`tarjanCyclicSCCs`) and `betterFeedbackEdge` heuristics (breaking datastore read-backs, messaging push callbacks, and backward edges first), applies longest-path `TopoRank` propagation (`propagateLongestTopoRank`), and runs 3-pass barycenter sub-ranking (`refineSubRanks`) to minimize wire crossings. |

#### Key Stage 2A Rules & Heuristics

* **Pure-Network Fallback (`promotePureNetworkCandidates` & `connectPureNetworkNodes`):** When `primaryCandidates` is empty, [`promotePureNetworkCandidates`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L234-L277) promotes `compute.googleapis.com/Router`, `compute.googleapis.com/Subnetwork`, and `compute.googleapis.com/Network` resources to primary nodes, and [`connectPureNetworkNodes`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L514-L566) synthesizes `INFERRED` `"Routes NAT"`, `"Cloud Router"`, and `"In VPC"` edges.
* **Eventarc Ingress Bucket Promotion (`markIngressBuckets`):** Non-DLQ/archive/backup `storage.googleapis.com/Bucket` components feeding an `eventarc.googleapis.com/Trigger` (or `eventarc.bucket` edge) are pinned to `TopoRank = 1` before `computeTopoRanks` ([`internal/synth/skeleton.go#L565-L603`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L565-L603)).
* **Triggerless Cloud Build Projects (`isTriggerlessCloudBuildProject`):** Projects with a truthy `triggerless_builds` attribute are promoted to `WORKLOAD` (`roleTag: "cicd"`, `baseLayer: 1`, `iconKey: "cloud_build"`), titled `"Cloud Build (Ad-hoc)"` with `"Ad-hoc builds · <project_id>"` subtitle and optional `Builds` `inline_meta` ([`assets.go#L131-L137`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L131-L137), [`skeleton.go#L409-L411`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L409-L411), [`#L940-L942`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L940-L942), [`#L961-L966`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L961-L966)).
* **Shared-SA Orphan Bridging (`connectSharedSAOrphans`):** Degree-0 components sharing an `IAM_SA` transversal item are linked to the highest-priority co-attached component (`"Build staging"` / `FlowCICD` when `from.RoleTag == "cicd"`, or `"Shared SA"` / `FlowRuntime` otherwise; [`internal/synth/edges.go#L606-L720`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L606-L720)).
* **Shared VPC & Stub VPC Placement:** When the host `compute.googleapis.com/Network` exists in `facts.json`, [`ensureVPC`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L208-L235) keeps one consolidated `VPC` container with `"Shared VPC (<N> svc projects)"`; when absent, [`ensureStubVPC`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L577-L601) creates per-service-project stub `VPC` containers. `PROJECT` containers carry `"Shared VPC Host"` / `"Shared VPC Service Project"` badges ([`containers.go#L140-L144`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L140-L144)), and service-project components carry `Kind: "project"` badges ([`skeleton.go#L372-L375`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L372-L375), [`#L477-L479`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L477-L479)).
* **Ranking Cycle-Breaking (`betterFeedbackEdge`):** Inside cyclic Tarjan SCCs, [`betterFeedbackEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/ranking.go#L197-L227) prefers breaking (1) datastore read-backs (`KindDatastore` at `baseRank <= 1`), (2) messaging push callbacks, (3) backward edges (`baseRank[from] >= baseRank[to]`), and larger `baseRank` deltas.

---

## Vertex AI Gemini 4 SDK Client ([`internal/synth/client.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go))

Stage 2 uses the official Google GenAI Go SDK (`google.golang.org/genai`, configured with `genai.BackendVertexAI`) authenticated with `cloud.google.com/go/auth`:

| Property | Value / Behavior | Source |
| :--- | :--- | :--- |
| **SDK & Backend** | `google.golang.org/genai` (`genai.NewClient` with `Backend: genai.BackendVertexAI`, `Project`, `Location`, and optional `HTTPOptions.BaseURL`) | [`internal/synth/client.go#L131-L145`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L131-L145) |
| **OAuth Scope & ADC Detection** | `credentials.DetectDefault` scoped to `https://www.googleapis.com/auth/cloud-platform` via `cloud.google.com/go/auth/credentials` | [`internal/synth/client.go#L120-L129`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L120-L129); strictly separated from Stage 1's `cloud-platform.read-only` target discovery credentials |
| **Default Model & Location** | `gemini-4-carbon` (`DefaultVertexModel`) in `global` (`DefaultVertexLocation`) | [`internal/synth/client.go#L22-L23`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L22-L23) |
| **Sampling, Prompts & Schema** | `Temperature: 0.1`, `ResponseMIMEType: "application/json"`, `ResponseSchema: annotationSchema()` (`*genai.Schema`), `SystemInstruction` (`genai.RoleUser` when `systemPrompt != ""`), and optional `ThinkingConfig` | [`internal/synth/client.go#L188-L201`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L188-L201) |
| **Timeouts & Transient Retries** | `240s` per-attempt timeout (`defaultVertexAttemptTimeout`), up to **`3` attempts** (`maxVertexAttempts = 3`) with exponential backoff (`2s`, `4s`) on `genai.APIError` `429`/`503`/`504`, `io.EOF`/`io.ErrUnexpectedEOF`, or timeout | [`internal/synth/client.go#L24-L27`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L24-L27), [`#L210-L228`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L210-L228), [`#L258-L270`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L258-L270) |
| **Thought Filtering & Telemetry** | `resp.Text()` excludes thought parts before JSON decoding; `UsageStats` captures prompt, candidate, thoughts, and total token counts from `resp.UsageMetadata` | [`internal/synth/client.go#L231-L248`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L231-L248) |
| **Zero-Token Model Probe** | [`ProbeVertexModel`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L274-L295) calls `google.golang.org/genai` `Models.Get(probeCtx, model, nil)` (`30s` timeout) | Plugged into `gcp-arch preflight` via `extract.VertexPreflightOptions.ModelProbe` at **0 token cost** |

### Thinking Level Options

[`ParseThinkingLevel`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L33-L50) normalizes case-insensitively and accepts five explicit levels plus the empty default:

| `--thinking-level` Value | SDK Enum (`genai.ThinkingLevel`) | Behavior |
| :--- | :--- | :--- |
| *(omitted / empty)* | `""` | Omits `ThinkingConfig` so Vertex AI applies the model's built-in default reasoning budget. |
| `minimal` | `genai.ThinkingLevelMinimal` | Minimal reasoning tokens for fastest latency. |
| `low` | `genai.ThinkingLevelLow` | Light reasoning for small, straightforward topologies. |
| `medium` | `genai.ThinkingLevelMedium` | Balanced reasoning depth and latency. |
| `high` | `genai.ThinkingLevelHigh` | Deep architectural reasoning for complex multi-project or Shared VPC graphs. |
| `xhigh` | `genai.ThinkingLevelXhigh` | Maximum reasoning depth. |

Passing any unrecognized value fails immediately with CLI exit code `2` before loading `facts.json` or initializing Vertex AI.

---

## Stage 2B — Bounded Annotation & Manifest Assembly ([`internal/synth/annotate.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go))

[`annotateSkeleton`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L170-L245) sends a compact summary of the deterministic skeleton (`scopes`, `target_detail_view_count`, `transversal_count`, `nodes`, `edges`) to Gemini 4 using [`annotationSchema`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L87-L130) and [`annotationSystemPrompt`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L132-L153). The model is strictly bounded to returning:

1. `focus_summary` — concise architectural overview sentence for `View 0`.
2. `detail_views` — vertical end-to-end functional flow groupings (`view_slot` in `view_1..view_3`, `title`, `subtitle`, `focus_summary`, `node_ids`); horizontal `topo_rank` stage slicing is explicitly forbidden.
3. `node_enrichments` — concise subtitles per `node_id`.
4. `edge_enrichments` — action `verb` (prompted `<= 14` chars, clamped to `<= 14` UTF-8 runes, and defaulted to `"Calls"` when empty/punctuation-only by [`clampVerb`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L1376-L1399) at [`#L399`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L399) and [`#L419`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L419), staying within the `16`-rune `maxEdgeVerbRunes` schema ceiling in [`validate.go#L79`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L79)), `flow_kind` (`RUNTIME`, `CICD`, `ADMIN`), and `semantic_tag` (`ingress`, `traffic`, `data`, `async`, `retry`, `dlq`, `cicd`, `peering`, `hybrid`).

### Deterministic Locking & Multi-View Assembly

[`assembleManifest`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L247-L314) enforces structural stability in Go so repeated Vertex AI runs preserve identical containment, titles, view IDs, and connectivity:

* **Locked Structural Identity & Overrides:** Node IDs, canonical titles, `backed_by` URIs, container tree, `TopoRank`, `SubRank`, `members`, `badges`, `transversal_items`, and `structural_edges` are owned by Go and cannot be altered or dropped by the model. Unknown `icon_key` values fall back to `"family_compute"` ([`annotate.go#L334-L337`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L334-L337)). In [`buildManifestEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L392-L427), Go rejects non-`dlq`/`retry` `semantic_tag`s when `IsRetryOrDLQ` is true ([`#L410-L412`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L410-L412)) and forces `flow_kind: ADMIN` for `VERIFIED` edges backed solely by permission edges (`allKindsPermissionOnly`, [`#L413-L415`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L413-L415)).
* **Annotation Sanitization (`cleanAnnotation`):** Rejects strings containing `"..."` or Unicode ellipsis `…` (`U+2026`, returning `""`), collapses duplicate parenthetical counts, and strips stray trailing punctuation/quotes before writing titles/subtitles into YAML ([`internal/synth/annotate.go#L1327-L1374`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L1327-L1374)); by contrast, `clampVerb` strips `"..."`/`…` and falls back to `"Calls"`.
* **Deterministic `View 0` (`view_0_system_index`):** Always placed at `views[0]` with `archetype: layered_flow`, placing **100%** of primary components sorted by `(TopoRank, SubRank, ID)` together with all functional edges and `include_transversal_panel: true`.
* **Vertical End-to-End Functional Flow Detail Views (`targetDetailViewCount` & `partitionDetailViewNodes`):** Emits `0` detail views when `<= 14` primary nodes exist, `2` detail views (`view_1`, `view_2`) for `15..28` nodes, and `3` detail views (`view_1..view_3`) for `> 28` nodes ([`internal/synth/annotate.go#L155-L164`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L155-L164)). [`partitionDetailViewNodes`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L495-L539) precomputes deterministic vertical-flow partitions via [`computeVerticalFlowPartitions`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L624-L638) (`fallbackSlices`), replaces any LLM slot with `< 2` valid nodes ([`#L520-L524`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L520-L524)), assigns omitted nodes to their highest-affinity flow view via [`assignRemainingNodesByFlowAffinity`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L557-L572) / [`bestAffinitySlot`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L574-L592), falls back entirely to `fallbackSlices` (with deterministic labels from [`fallbackDetailViewSpec`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L1088-L1152)) when `hasAvoidableZeroEdgeView` triggers ([`#L533-L535`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L533-L535), [`#L541-L545`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L541-L545)), and replicates shared external hubs via [`bridgeSharedHubsForViews`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L974-L1054) ([`#L537`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L537)).
* **Symmetric Cross-View `off_page_refs` (`populateOffPageRefs`):** Automatically derives matching `OUT` and `IN` badges on placements whenever an edge crosses between detail views ([`internal/synth/annotate.go#L1227-L1325`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L1227-L1325)).

---

## Stage 2C — Deterministic Conservation & Provenance Gate

Before `Synthesize` returns, [`manifest.ValidateWithFactsAndConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L128-L140) and [`manifest.VerifyConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L192-L244) mathematically verify the output manifest:

1. **100% Resource Accounting & Conservation:** [`validateFactResourceAccounting`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L264-L287) and [`validateAccountedURIUniqueness`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L376-L386) require every `FactResource` URI to appear **exact-once** across the four accounting buckets (`components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, and `excluded_resources`). Separately, [`VerifyConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L295-L365) (which does not accept `excluded_resources`) requires zero missing or hallucinated primary/transversal URIs across `components[].backed_by`, structural `containers[].backed_by`, and `transversal_items[].backed_by`, distinguishing the `5` core [`TransversalAccountingAssetTypes`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L13-L19) (`unrepresented_transversal_uris`) from the `11` [`transversalEligiblePrimaryAssetTypes`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L33-L45) that count toward `represented_primary_count`.
2. **100% Functional & Transversal Edge Accounting:** Every functional `FactEdge` in `facts.json` must be represented in `View 0` edges, component/container folded edges, `structural_edges`, or transversal item attachments—never silently dropped.
3. **100% `View 0` Coverage (`view0=1.00`):** Every primary component in `manifest.components` is placed in `view_0_system_index`.
4. **Strict Directed-Walk Provenance ([`EvidenceIndex.WalkIssue`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L83-L120)):** Every `VERIFIED` edge's `evidence_edge_ids` must form a connected, non-heuristic directed walk in `facts.Edges` from `from.backed_by` to `to.backed_by` without traversing container-backed or third-component URIs (and requiring `flow_kind: ADMIN` when backed solely by IAM/Workload Identity edges).

---

## Day-2 Reconciliation (`--reconcile`)

Implemented in [`internal/synth/reconcile.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go): infrastructure evolves continuously while `architecture.yaml` accumulates human curation in Git (curated component and view titles, subtitles, and `notes`). `synth.Reconcile` implements two clean paths:

```mermaid
flowchart TD
    Start["Inputs: fresh facts.json (v3)\n+ curated architecture.yaml (v1)"] --> Cap{"len(resources) <= 500?"}
    Cap -- "No" --> ErrScale["ScaleLimitError (exit 2)"]
    Cap -- "Yes" --> FastCheck{"resourcesMatch &&\nconservation PASS?"}

    FastCheck -- "Yes (Zero Deltas)" --> FastPath["Zero-Delta Fast Path\n0 LLM calls (< 5 ms)\nrefreshEdgeProvenance + ValidateWithFactsAndConservation"]
    FastPath --> EqualCheck{"manifestsEqualInPlace?"}
    EqualCheck -- "Yes (byte-identical)" --> NoTouch["Leave file untouched on disk\nPrint: Unchanged ... (0 deltas)"]
    EqualCheck -- "No (provenance updated or -o diff)" --> WriteFast["Atomic Write (0644)"]

    FastCheck -- "No (Delta Detected)" --> ClientCheck{"--vertex-project\nconfigured?"}
    ClientCheck -- "No" --> ErrClient["Usage error (exit 2)\npass --vertex-project"]
    ClientCheck -- "Yes" --> DeltaSynth["Synthesize (1 bounded Vertex AI call)\n+ preserveCuratedEdits (component & view titles, subtitles, notes)\n+ ValidateWithFactsAndConservation"]
    DeltaSynth --> WriteDelta["Atomic Write (0644)"]
```

### 1. Zero-Delta Fast Path (`< 5 ms`, `0` LLM Calls)

Implemented in [`tryZeroDeltaFastPath`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L75-L106):

* Verifies that the set of accounted URIs across `components`, `containers`, `transversal_items`, and `excluded_resources` matches `facts.Resources` 1:1 (`resourcesMatch`).
* Runs [`refreshEdgeProvenance`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L176-L211) in place:
  * Valid `VERIFIED` edges remain untouched.
  * If a `VERIFIED` edge's `FactEdge.ID` shifted or broke, Go searches `idx.ShortestWalk(e.From, e.To)`; if a valid walk exists, `evidence_edge_ids` updates silently; otherwise the edge is downgraded to `INFERRED` with `"Not verifiable from facts.json: " + msg` rather than deleted.
  * Previously downgraded edges whose walk recovers are automatically restored to `VERIFIED`. Human-curated `INFERRED` edges are untouched.
* Validates conservation (`ValidateWithFactsAndConservation` for `layered_flow` manifests, or `hasUnsettledProjectedPair` + `ValidateWithFacts` for legacy `v1` manifests).
* Because `cmd/gcp-arch/synthesize.go` uses `lazyModelClient`, Vertex AI credentials are never loaded and `--vertex-project` is not required. When canonical marshaled YAML is unchanged in place (`manifestsEqualInPlace`), the file on disk is left untouched and stdout prints `Unchanged <file> (0 deltas)`.

### 2. Delta Re-Synthesis with Curated Edit Preservation

When added/removed resources or new structural/functional edges are detected:

* Runs `Synthesize` (deterministic skeleton + single bounded Vertex AI Gemini 4 call) to guarantee 100% resource and edge conservation against the updated `facts.json`.
* Calls [`preserveCuratedEdits`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L213-L261) to carry forward human-curated `Title`, `Subtitle`, and `Notes` on every matching component ID, plus `Title`, `Notes`, and non-auto-generated `Subtitle` on every matching view ID (`view_0_system_index`'s auto-generated `overviewSubtitle` refreshes automatically unless manually customized; `focus_summary` is regenerated from the latest synthesis rather than carried forward).
* Validates with `ValidateWithFactsAndConservation` and writes atomically via `manifest.Write` (`0644`).

---

## Related Documentation

* [Manifest Schema & Validation](manifest_schema.md) — Complete `architecture.yaml` (`v1`) specification and validation error codes.
* [Stage 3 — Offline Rendering & Routing](rendering.md) — Nested Flexbox rendering, Hanan-grid A* router, streaming PNG verification, and 1:1 vector PDF export.
* [CLI & Configuration](cli_configuration.md) — Exact `synthesize` flags, `config.yaml` defaults, and exit codes.
* [Security, IAM & Preflight](security_iam.md) — OAuth scope isolation between read-only discovery and `--vertex-project`.
