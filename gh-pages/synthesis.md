# Stage 2 — Gemini 4 Synthesis & Day-2 Reconciliation

Stage 2 (`gcp-arch synthesize <facts.json>`) transforms a sanitized, read-only `v3` `facts.json` snapshot produced by [Stage 1 — Read-Only Extraction](extraction.md) into a Git-tracked, deterministic `v1` `architecture.yaml` manifest ([`internal/manifest/types.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go)). Rather than prompting an LLM to invent graph topology or raw URIs, Stage 2 executes a **single unified synthesis pipeline**: Go deterministically builds the complete GCP containment skeleton, enriches it with **one bounded Vertex AI Gemini 4 call** (`google.golang.org/genai` with `cloud.google.com/go/auth`), assembles `View 0` plus vertical end-to-end functional-flow detail views, and enforces 100% resource/edge conservation and directed-walk provenance.

On Day 2, `gcp-arch synthesize --reconcile` synchronizes fresh cloud facts into your curated `architecture.yaml` in place—finishing in **`< 5 ms` with `0` Vertex AI calls** when unchanged, and preserving human-curated component/view titles, subtitles, non-auto `focus_summary`, `notes`, and valid governance lists (`acknowledged_edges`, `rejected_edges`, `excluded_resources`) when infrastructure deltas trigger re-synthesis.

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

Settings resolve in standard precedence order: **CLI flags > `$XDG_CONFIG_HOME/gcp-arch/config.yaml` (or `~/.config/gcp-arch/config.yaml`) > built-in defaults** ([`cmd/gcp-arch/synthesize.go#L102-L115`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/synthesize.go#L102-L115), [`cmd/gcp-arch/config.go#L61-L70`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/config.go#L61-L70); see [CLI & Configuration](cli_configuration.md)).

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

Both `synth.Synthesize` (Day 1, [`internal/synth/synth.go#L36-L76`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth.go#L36-L76)) and `synth.Reconcile` (Day 2, [`internal/synth/reconcile.go#L27-L60`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L27-L60)) enforce a hard ceiling of **`500` active resources** ([`MaxActiveResources = 500`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/synth.go#L14)):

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
    Cap -- "Yes" --> Skel["Stage 2A: Go Deterministic Skeleton\nskeleton.go · assets.go · folding.go · cohorts.go\ncontainers.go · edges.go · ranking.go"]

    Skel -->|"Compact JSON summary\n(nodes, edges, target views)"| Annot["Stage 2B: Single Bounded Vertex AI GenAI SDK Call\nannotate.go · partition.go · client.go\n(gemini-4-carbon, *genai.Schema)"]
    Annot -->|"focus_summary, detail_views,\nnode subtitles, edge verbs/tags"| Assemble["assembleManifest (Go)\nLock titles, view IDs, hierarchy,\nView 0 + detail views + OffPageRefs"]
    Assemble --> Gate["Stage 2C: Conservation & Provenance Gate\nValidateWithFactsAndConservation\n(100% URIs, functional & transversal edges)"]
    Gate --> Write["manifest.Write (0644 atomic)\narchitecture.yaml (v1)"]
```

### Stage 2A — Deterministic Containment Skeleton

Without making any LLM call, [`buildSkeleton`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L71-L137) constructs the complete topological and visual skeleton directly from `facts.json`:

| Module | Source File(s) | Deterministic Responsibilities |
| :--- | :--- | :--- |
| **Asset & Transversal Taxonomy** | [`internal/synth/assets.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go), [`internal/manifest/taxonomy.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go) | `assets.go` maps `73` `internalAssetSpecs` ([`#L32-L106`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L32-L106)) and `5` `externalAssetSpecs` ([`#L21-L27`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L21-L27)) plus defaults ([`#L29-L30`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L29-L30)) to `ComponentKind`, `roleTag`, `baseLayer`, and `iconKey` (with `isPSCForwardingRule` `"private_service_connect"` overrides [`#L159-L169`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L159-L169), `applyRetryDLQRoleOverride` [`#L171-L190`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L171-L190), `isTriggerlessCloudBuildProject` [`#L125-L131`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L125-L131), and `"family_compute"` fallback in [`classifyAssetSpec`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L133-L157)). `taxonomy.go` defines the `3` `StructuralContainerAssetTypes` ([`#L125-L129`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L125-L129)) and `22` `transversalAssetSpecs` ([`#L144-L170`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L144-L170)) across `7` categories (`IAM_SA`, `KMS`, `SECRET`, `FIREWALL_ARMOR`, `NAT_ROUTER`, `VPC_ACCESS`, `OBSERVABILITY`): `5` accounting types ([`IsTransversalAccountingAssetType`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L186-L188)) and `17` transversal-eligible primary types ([`IsTransversalEligiblePrimaryAssetType`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L192-L195)). |
| **1:1 Plumbing Folds** | [`internal/synth/folding.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go), [`internal/synth/skeleton.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go) | [`detectOneToOneFolds`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L42-L57) collapses `k8s.io/Service -> apps.k8s.io/Deployment` ([`#L59-L84`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L59-L84)), `networking.k8s.io/Ingress -> apps.k8s.io/Deployment` directly or through a folded `k8s.io/Service` ([`#L86-L115`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L86-L115)), `compute.googleapis.com/BackendService -> GlobalForwardingRule / ForwardingRule` ([`#L117-L145`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L117-L145)), `compute.googleapis.com/VpnGateway` / `TargetVpnGateway -> VpnTunnel` ([`#L147-L167`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L147-L167)), and `pubsub.googleapis.com/Subscription -> Topic` ([`#L169-L197`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L169-L197)). [`makeFoldResolver`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L11-L22) chases transitive fold chains up to **4 hops** for [`groupFoldedChildren`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/folding.go#L24-L40), and [`foldedChildBadge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L463-L478) emits `svc:`, `ing:`, `be:`, `sub:`, and `gw:` badges on the representative node. |
| **Homogeneous Cohorts & Node Materialization** | [`internal/synth/cohorts.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go), [`internal/synth/skeleton.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go) | [`buildHomogeneousCohorts`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L20-L66) folds `10` non-external cohort-eligible asset types ([`isCohortEligibleResource`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L202-L221), including `bigquery.googleapis.com/Dataset` at `minCohort = 4` and `dataform.googleapis.com/Repository`, alongside `BuildTrigger` at `minCohort = 2` when `>= 3` triggers exist in the project and `minCohort = 3` otherwise) grouped by `ProjectID \| AssetType \| containerID \| in=... \| out=...` ([`buildCohortEdgeSignatures`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L151-L182), [`cohortSignature`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L223-L233)), skipping heuristic/intra-fold edges and transversal endpoints except `IAM_SA` inbound edges on `bigquery.googleapis.com/Dataset`; synthesizes titles via [`buildCohortTitle`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L235-L255) and disambiguates 100% `members` via [`buildCohortMemberNames`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L73-L149). `skeleton.go` handles pure-network promotion (`promotePureNetworkCandidates`), Eventarc ingress buckets (`markIngressBuckets`), `"Firestore (default)"` renaming, `inline_meta`/`SA:`/`KMS:` badges (`attachResourceBadges`), and transversal items (`buildSkeletonTransversalItems`). |
| **Containment Tree & Exposure** | [`internal/synth/containers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go) | Resolves exposure (`PUBLIC`, `INTERNAL`, `PRIVATE`, `EXTERNAL`) via `ensureSubnet`, `ensureExternalZone` (`ext_sources` `OrderHint: -100` and `ext_targets` `OrderHint: 900`, [`#L388-L409`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L388-L409)), `placeInSubnetZone`, `placeLoadBalancerResource`, and `classifyResourceExposure`; builds unlimited-depth containment (`EXTERNAL_ZONE` top-level; two-pass `ORG > FOLDER > PROJECT` with [`createsParentCycle`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L162-L179) cycle guards and `IsPSATenant` omission; `SHARED_HUB` under `PROJECT`; `VPC > REGION > SUBNET`; `HYBRID_ZONE` under `REGION`; `PSA_ZONE` under `REGION` or `PROJECT`; `GKE_CLUSTER` under `SUBNET`, stub `SUBNET`, `REGION`, or `PROJECT` via [`resolveClusterParentContainer`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L357-L366); `EXPOSURE_ZONE` under `VPC`, `REGION`, `SUBNET`, or `PROJECT`); consolidates Shared VPC hosts or creates stub VPCs/subnets (`ensureStubVPC`, `ensureStubSubnetFromURI`); and retains containers with `BackedBy` or `FoldedEdgeIDs` in [`finalizeContainers`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L759-L810). |
| **Edge Wiring, Badges & Orphan Bridging** | [`internal/synth/edges.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go) | Maps `FactEdge`s to component-to-component flows, extracts `roles/...` details into `ti.Roles` ([`#L143-L145`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L143-L145)), formats `WIF:`/`Role:`/`Auth:`/`SA:`/`KMS:`/`API Key:`/`Secret:`/`WAF:`/`VPC-Conn:`/`Router:`/`Obs:` component badges ([`transversalBadge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L259-L293)) and `NAT:` container badges ([`#L119-L123`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L119-L123)), strips external and noisy non-execution SA badges (`shouldSkipSABadgeOrAttachment`), records strict `structural_edges` (`1to1_plumbing_fold`, `intra_component_fold`, `psa_container_boundary`, `vpc_peering`, `vpc_peering_container_link`, `container_attachment`, `heuristic_correlation`, `structural_link`), and bridges structural orphans (`connectOrphanSkeletonNodes`) with explicit `INFERRED` rationale. |
| **Topological Ranking & Ordering** | [`internal/synth/ranking.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/ranking.go) | [`filterActiveTopoEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/ranking.go#L32-L52) excludes `IsRetryOrDLQ` edges, self-loops, edges from `EXTERNAL_TARGET`, and edges to `EXTERNAL_CALLER` (isolating external components from internal `topo_rank`), builds adjacency (`buildTopoAdjacency`), runs Tarjan SCC detection (`tarjanCyclicSCCs`) and `betterFeedbackEdge` cycle breaking, applies longest-path `TopoRank` propagation (`propagateLongestTopoRank`), and runs 3-pass barycenter sub-ranking (`refineSubRanks`) to minimize wire crossings. |

#### Key Stage 2A Rules & Heuristics

* **Pure-Network Fallback (`promotePureNetworkCandidates` & `connectPureNetworkNodes`):** When `primaryCandidates` is empty, [`promotePureNetworkCandidates`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L205-L248) promotes `compute.googleapis.com/Router`, `compute.googleapis.com/Subnetwork`, and `compute.googleapis.com/Network` resources to primary nodes, and [`connectPureNetworkNodes`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L641-L655) synthesizes `INFERRED` `"Routes NAT"`, `"Cloud Router"`, and `"In VPC"` edges.
* **Eventarc Ingress Bucket Promotion (`markIngressBuckets`):** Non-DLQ/archive/backup `storage.googleapis.com/Bucket` components feeding an `eventarc.googleapis.com/Trigger` (or `eventarc.bucket` edge) are pinned to `TopoRank = 1` before `computeTopoRanks` ([`internal/synth/skeleton.go#L690-L707`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L690-L707)).
* **Triggerless Cloud Build Projects, Default Firestore, & PSC Overrides:** Projects with a truthy `triggerless_builds` attribute become `WORKLOAD` (`roleTag: "cicd"`, `baseLayer: 1`, `iconKey: "cloud_build"`), titled `"Cloud Build (Ad-hoc)"` with `"Ad-hoc builds · <project_id>"` subtitle and optional `Builds` `inline_meta` ([`assets.go#L125-L131`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L125-L131), [`skeleton.go#L379-L380`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L379-L380), [`#L388-L390`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L388-L390), [`#L731-L733`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L731-L733), [`#L752-L757`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L752-L757)). Default Firestore databases (`DisplayName == "(default)"`) are titled `"Firestore (default)"` ([`skeleton.go#L381-L383`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L381-L383)). [`isPSCForwardingRule`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L159-L169) overrides `GlobalForwardingRule`/`ForwardingRule` icons to `"private_service_connect"` when `target` is `all-apis`, `vpc-sc`, or `/serviceattachments/`, or when `load_balancing_scheme` is empty and the display name contains `"psc"` ([`assets.go#L149-L151`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L149-L151)).
* **Transversal Badge Formatting & SA Badge Stripping:** Both [`attachResourceBadges`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L662-L664) and [`attachTransversalEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L150-L153) skip external components; [`attachTransversalEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L143-L145) records `roles/...` details in `ti.Roles`, [`handleTransversalFactEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L119-L123) adds `NAT:` container badges, and [`transversalBadge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L259-L293) formats `WIF:`, `Role:`, `Auth:`, `API Key:`, `WAF:`, etc. [`shouldSkipSABadgeOrAttachment`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L190-L223) keeps execution-SA badges/attachments ([`isExecSAEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L172-L175)), drops non-execution SA attachments/badges on `WORKLOAD`/`PIPELINE`, drops `deployer`/`terraform`/`gitlab`, `atlantis`/`cloudbuild`, and cross-project admin IAM SAs on `INGRESS`, and on `MESSAGING`/`DATASTORE` drops `deployer`/`terraform`/`gitlab` and cross-project admin IAM SAs while preserving same-project `atlantis`/`cloudbuild` attachments without noisy SA badges.
* **Shared-SA Orphan Bridging (`connectSharedSAOrphans`):** [`internal/synth/edges.go#L737-L935`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L737-L935) considers non-external components with `functionalInternalDeg[n.ID] == 0` (excluding `ADMIN` edges and `EXTERNAL_TARGET` endpoints, [`isFunctionalInternalEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L538-L548)) sharing an `iam.googleapis.com/ServiceAccount` transversal item. Candidate pairs require at least one active actor (`WORKLOAD`, `PIPELINE`, or `INGRESS`; [`isActiveSharedSAActor`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L901-L908)), execution-SA ownership on `from` (and not `to`), unique execution ownership (`execOwnerCount[ti.ID] == 1`, with a same-project `COHORT` `cicd` + `cloudbuild` -> `DATASTORE` exception; [`hasUniqueExecutionOwner`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L831-L846)), no `deployer`/`terraform`/`gitlab` SA match, and same-project `DATASTORE` target restrictions for `atlantis` (requiring `"atlantis"` in `from.Title`) and `cloudbuild` (`from.RoleTag == "cicd"`) SAs ([`isBlockedSharedSA`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L864-L880)), emitting `"Build staging"` / `FlowCICD` when `from.RoleTag == "cicd"`, or `"Shared SA"` / `FlowRuntime` otherwise.
* **Shared VPC, Stub VPC/Subnet, & Hierarchy Placement:** When the host `compute.googleapis.com/Network` exists in `facts.json`, [`ensureVPC`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L233-L260) keeps one consolidated `VPC` container with `"Shared VPC (<N> svc projects)"`; when absent, [`ensureStubVPC`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L630-L651) and [`ensureStubSubnetFromURI`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L606-L628) create per-service-project stub `VPC`/`SUBNET` containers. [`resolveClusterParentContainer`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L357-L366) nests `GKE_CLUSTER` under a real `SUBNET`, a stub `SUBNET`, or `REGION`/`PROJECT`. Folder hierarchy resolves in two passes with [`createsParentCycle`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L120-L179) cycle guards, [`ensureExternalZone`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L388-L409) pins `ext_sources` (`OrderHint: -100`) and `ext_targets` (`OrderHint: 900`), `PROJECT` containers carry `"Shared VPC Host"` / `"Shared VPC Service Project"` badges ([`containers.go#L145-L150`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/containers.go#L145-L150)), and service-project components carry `Kind: "project"` badges ([`skeleton.go#L452-L454`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L452-L454)).
* **External Rank Isolation & Cycle-Breaking (`filterActiveTopoEdges` & `betterFeedbackEdge`):** [`filterActiveTopoEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/ranking.go#L32-L52) excludes `KindExternalTarget` sources and `KindExternalCaller` targets so external nodes never distort internal `TopoRank`; inside cyclic Tarjan SCCs, [`betterFeedbackEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/ranking.go#L199-L223) prefers breaking (1) datastore read-backs (`KindDatastore` at `baseRank <= 1`), (2) messaging push callbacks, (3) backward edges (`baseRank[from] >= baseRank[to]`), and larger `baseRank` deltas.

---

## Vertex AI Gemini 4 SDK Client ([`internal/synth/client.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go))

Stage 2 uses the official Google GenAI Go SDK (`google.golang.org/genai`, configured with `genai.BackendVertexAI`) authenticated with `cloud.google.com/go/auth`:

| Property | Value / Behavior | Source |
| :--- | :--- | :--- |
| **SDK & Backend** | `google.golang.org/genai` (`genai.NewClient` with `Backend: genai.BackendVertexAI`, `Project`, `Location`, and optional `HTTPOptions.BaseURL`) | [`internal/synth/client.go#L134-L149`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L134-L149) |
| **OAuth Scope & ADC Detection** | `credentials.DetectDefault` scoped to `https://www.googleapis.com/auth/cloud-platform` via `cloud.google.com/go/auth/credentials` | [`internal/synth/client.go#L120-L132`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L120-L132); strictly separated from Stage 1's `cloud-platform.read-only` target discovery credentials |
| **Default Model & Location** | `gemini-4-carbon` (`DefaultVertexModel`) in `global` (`DefaultVertexLocation`) | [`internal/synth/client.go#L22-L23`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L22-L23) |
| **Sampling, Prompts & Schema** | `Temperature: 0.1`, `ResponseMIMEType: "application/json"`, `ResponseSchema: annotationSchema()` (`*genai.Schema`), `SystemInstruction` (`genai.RoleUser` when `systemPrompt != ""`), and optional `ThinkingConfig` | [`internal/synth/client.go#L191-L204`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L191-L204) |
| **Timeouts, Retries & Response Guards** | `240s` per-attempt timeout (`defaultVertexAttemptTimeout`), up to **`3` attempts** (`maxVertexAttempts = 3`) with exponential backoff (`2s`, `4s`) on `genai.APIError` **`429`/`500`/`502`/`503`/`504`**, `context.DeadlineExceeded`, `io.EOF`/`io.ErrUnexpectedEOF`, or timeout `net.Error`; [`checkGenerateResponse`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L259-L283) rejects `nil` responses, `PromptFeedback.BlockReason` safety/prompt blocks, and non-`Stop` `FinishReason` truncation (`genai.FinishReasonMaxTokens`), followed by an empty-text guard | [`internal/synth/client.go#L24-L27`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L24-L27), [`#L213-L241`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L213-L241), [`#L291-L309`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L291-L309) |
| **Thought Filtering & Telemetry** | `resp.Text()` excludes thought parts before JSON decoding; `UsageStats` captures prompt, candidate, thoughts, and total token counts from `resp.UsageMetadata` | [`internal/synth/client.go#L238-L256`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L238-L256) |
| **Zero-Token Model Probe** | [`ProbeVertexModel`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/client.go#L313-L334) calls `google.golang.org/genai` `Models.Get(probeCtx, model, nil)` (`30s` timeout) | Plugged into `gcp-arch preflight` via `extract.VertexPreflightOptions.ModelProbe` at **0 token cost** |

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

## Stage 2B — Bounded Annotation, Partitioning & Manifest Assembly ([`internal/synth/annotate.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go), [`internal/synth/partition.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go))

[`annotateSkeleton`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L195-L270) sends a compact summary of the deterministic skeleton (`scopes`, `target_detail_view_count`, `transversal_count`, `nodes`, `edges`) to Gemini 4 using [`annotationSchema`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L90-L133) and [`annotationSystemPrompt`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L135-L156). The model is strictly bounded to returning:

1. `focus_summary` — concise architectural overview sentence for `View 0`.
2. `detail_views` — vertical end-to-end functional flow groupings (`view_slot` in `view_1..view_3`, `title`, `subtitle`, `focus_summary`, `node_ids`); horizontal `topo_rank` stage slicing is explicitly forbidden.
3. `node_enrichments` — concise subtitles per `node_id`.
4. `edge_enrichments` — action `verb` (prompted `<= 14` chars, clamped to `<= 14` UTF-8 runes, and defaulted to `"Calls"` when empty/punctuation-only by [`sanitizeVerb`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L783-L803) / [`clampVerb`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L805-L810) at [`#L419`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L419) and [`#L439`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L439), staying within the `16`-rune `maxEdgeVerbRunes` schema ceiling in [`validate.go#L91`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L91)), `flow_kind` (`RUNTIME`, `CICD`, `ADMIN`), and `semantic_tag` (`ingress`, `traffic`, `data`, `async`, `retry`, `dlq`, `cicd`, `peering`, `hybrid`).

### Deterministic Locking & Multi-View Assembly

[`assembleManifest`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L272-L338) enforces structural stability in Go so repeated Vertex AI runs preserve identical containment, titles, view IDs, and connectivity:

* **Locked Structural Identity & Overrides:** Node IDs, canonical titles, `backed_by` URIs, container tree, `TopoRank`, `SubRank`, `members`, `badges`, `transversal_items`, and `structural_edges` are owned by Go and cannot be altered or dropped by the model. Unknown `icon_key` values fall back to `"family_compute"` ([`annotate.go#L358-L361`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L358-L361)). In [`buildManifestEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L413-L447), Go rejects non-`dlq`/`retry` `semantic_tag`s when `IsRetryOrDLQ` is true ([`#L430-L432`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L430-L432)) and forces `flow_kind: ADMIN` for `VERIFIED` edges backed solely by permission edges ([`allKindsPermissionOnly`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/edges.go#L1045-L1055), [`annotate.go#L433-L435`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L433-L435)).
* **Annotation Sanitization & Rune Caps (`cleanAnnotation`, `cleanBoundedAnnotation`, `clampVerb`):** [`cleanAnnotation`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L717-L731) rejects strings containing `"..."` or Unicode ellipsis `…` (`U+2026`, returning `""`), collapses duplicate parenthetical counts, and strips stray trailing punctuation/quotes before writing titles/subtitles into YAML. [`cleanBoundedAnnotation`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L733-L748) applies word-boundary rune caps ([`annotate.go#L22-L27`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L22-L27)): `maxNodeSubtitleRunes = 96`, `maxViewTitleRunes = 80`, `maxViewSubtitleRunes = 120`, and `maxViewFocusSummaryRunes = 240`; by contrast, [`clampVerb`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L805-L810) (via `sanitizeVerb`) strips `"..."`/`…`, caps at `maxEdgeVerbRunes = 14`, and falls back to `"Calls"`.
* **Deterministic `View 0` (`view_0_system_index`):** Always placed at `views[0]` with `archetype: layered_flow`, placing **100%** of primary components sorted by `(TopoRank, SubRank, ID)` together with all functional edges and `include_transversal_panel: true` ([`annotate.go#L287-L321`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L287-L321)).
* **Vertical End-to-End Functional Flow Detail Views (`targetDetailViewCount` & `partitionDetailViewNodes`):** Emits `0` detail views when `<= 14` primary nodes exist, `2` detail views (`view_1`, `view_2`) for `15..28` nodes, and `3` detail views (`view_1..view_3`) for `> 28` nodes ([`annotate.go#L158-L167`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L158-L167)). [`partitionDetailViewNodes`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L12-L67) precomputes deterministic vertical-flow slices via [`computeVerticalFlowPartitions`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L152-L166) (extracting flow WCCs via `extractFlowWCCs`, bisecting oversized clusters by 2-BFS graph diameter via `bisectFlowCluster` + `rebalanceStarBisection`, packing clusters via `packFlowClustersIntoViews`, distributing isolated nodes, rebalancing `< 2`-node views, and replicating shared hubs via `bridgeSharedHubsForViews` / [`addSharedHubsToSingleView`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L508-L535) up to 2 passes when `viewEdgeCount == 0 && totalLinks >= 1` or `orphanLinks >= 3`). When `llmPopulatedSlots == 0`, it short-circuits directly to `fallbackSlices` without double-bridging ([`partition.go#L55-L58`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L55-L58)); otherwise it replaces `< 2`-node LLM slots, assigns omitted nodes via [`assignRemainingNodesByFlowAffinity`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L85-L100) / [`bestAffinitySlot`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L102-L120), runs `bridgeSharedHubsForViews`, and falls back entirely to `fallbackSlices` if [`hasAvoidableZeroEdgeView`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L69-L73) triggers ([`#L63-L65`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L63-L65)). [`resolveDetailViewLabels`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L600-L629) applies independent per-field fallback labels (`title`, `subtitle`, `focus_summary`) via [`fallbackDetailViewSpec`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L631-L659) and [`dominantFlowBaseTitle`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/partition.go#L661-L703).
* **Symmetric Cross-View `off_page_refs` (`populateOffPageRefs`):** Automatically derives matching `OUT` and `IN` badges on placements whenever an edge crosses between detail views ([`internal/synth/annotate.go#L560-L715`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L560-L715)).

---

## Stage 2C — Deterministic Conservation & Provenance Gate

Before `Synthesize` returns, [`manifest.ValidateWithFactsAndConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L122-L134) and [`manifest.VerifyConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L149-L201) mathematically verify the output manifest:

1. **100% Resource Accounting, Placement & Conservation:** [`validateFactResourceAccounting`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L271-L310) and [`validateAccountedURIUniqueness`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L412-L422) require every `FactResource` URI to appear **exact-once** across the four accounting buckets (`components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, and `excluded_resources`), and [`validatePlacementContainers`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L162-L188) ensures components placed inside resource-backed containers (or child zones under them) declare matching `parent_uri` ancestry (`PLACEMENT_CONTAINER_MISMATCH`). Separately, [`buildConservationManifestIndex`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L257-L296) inspects `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, **and `m.ExcludedResources`** ([`#L287-L294`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L287-L294)) to flag nonexistent URIs in `hallucinated_primary_uris`, while `VerifyConservation` requires zero missing primary/transversal URIs across `components[].backed_by`, the `3` [`StructuralContainerAssetTypes`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L125-L129) in `containers[].backed_by`, and `transversal_items[].backed_by`—using [`transversalAssetSpecs`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L144-L170) (`22` transversal types across `7` categories) to distinguish the `5` core accounting types ([`IsTransversalAccountingAssetType`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L186-L188) -> `unrepresented_transversal_uris`) from the `17` transversal-eligible primary types ([`IsTransversalEligiblePrimaryAssetType`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L192-L195), which count toward `represented_primary_count`).
2. **100% Functional & Transversal Edge Accounting:** Every non-heuristic functional `FactEdge` (`missing_edge_ids`) and every non-heuristic transversal `FactEdge` (excluding `extract.EdgeMonitoringTraffic` / `"MONITORING_TRAFFIC"`, [`conservation.go#L240-L245`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L240-L245)) must be represented in `View 0` edges, component/container `folded_edge_ids`, `structural_edges`, or `transversal_items[].backed_edge_ids` (`missing_transversal_edge_ids`, [`collectMissingTransEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L551-L568))—never silently dropped.
3. **100% `View 0` Coverage (`view0=1.00`):** Every primary component in `manifest.components` is placed in `view_0_system_index`.
4. **Strict Directed-Walk Provenance ([`EvidenceIndex.WalkIssue`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L118-L146)):** Every `VERIFIED` edge's `evidence_edge_ids` must form a connected, non-heuristic directed walk in `facts.Edges` from `from.backed_by` to `to.backed_by` without passing through third-component URIs, `containerURIs`, or `transversalURIs` (`NewEvidenceIndexForManifest` / `BlockTransversals`, [`evidence.go#L23`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L23), [`#L79-L109`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L79-L109)) and requiring `flow_kind: ADMIN` when backed solely by IAM/Workload Identity edges.

---

## Day-2 Reconciliation (`--reconcile`)

Implemented in [`internal/synth/reconcile.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go): infrastructure evolves continuously while `architecture.yaml` accumulates human curation in Git (curated component and view titles, subtitles, non-auto `focus_summary`, `notes`, and governance lists). `synth.Reconcile` implements two clean paths:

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
    ClientCheck -- "Yes" --> DeltaSynth["Synthesize (1 bounded Vertex AI call)\n+ preserveCuratedEdits (titles, subtitles, non-auto focus_summary, notes, governance lists)\n+ ValidateWithFactsAndConservation"]
    DeltaSynth --> WriteDelta["Atomic Write (0644)"]
```

### 1. Zero-Delta Fast Path (`< 5 ms`, `0` LLM Calls)

Implemented in [`tryZeroDeltaFastPath`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L72-L100):

* Verifies that the set of accounted URIs across `components`, `containers`, `transversal_items`, and `excluded_resources` matches `facts.Resources` 1:1 (`resourcesMatch`).
* Runs [`refreshEdgeProvenance`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L146-L210) in place:
  * Valid `VERIFIED` edges remain untouched.
  * If a `VERIFIED` edge with `>= 2` parallel `evidence_edge_ids` partially breaks, [`filterValidParallelDirectEvidence`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L188-L210) prunes invalid IDs and preserves the surviving valid direct evidence if the subset passes `idx.WalkIssue`.
  * Otherwise, Go searches [`idx.ShortestWalkForFlow(e.From, e.To, e.FlowKind)`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L200-L207) (preferring a non-permission-only walk when `e.FlowKind != ADMIN`); if a valid walk exists, `evidence_edge_ids` updates silently; otherwise the edge is downgraded to `INFERRED` with `"Not verifiable from facts.json: " + msg` rather than deleted.
  * Previously downgraded edges whose walk recovers are automatically restored to `VERIFIED`. Human-curated `INFERRED` edges are untouched.
* Validates conservation (`ValidateWithFactsAndConservation` for `layered_flow` manifests, or `hasUnsettledProjectedPair` + `ValidateWithFacts` for legacy `v1` manifests).
* Because `cmd/gcp-arch/synthesize.go` uses `lazyModelClient`, Vertex AI credentials are never loaded and `--vertex-project` is not required. When canonical marshaled YAML is unchanged in place (`manifestsEqualInPlace`), the file on disk is left untouched and stdout prints `Unchanged <file> (0 deltas)`.

### 2. Delta Re-Synthesis with Curated Edit Preservation

When added/removed resources or new structural/functional edges are detected:

* Runs `Synthesize` (deterministic skeleton + single bounded Vertex AI Gemini 4 call) to guarantee 100% resource and edge conservation against the updated `facts.json`.
* Calls [`preserveCuratedEdits`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L212-L370) to carry forward:
  * **Component curation (`preserveCuratedComponentEdits`, [`#L218-L232`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L218-L232)):** non-empty `Title`, `Subtitle`, and `Notes` on every matching component ID.
  * **Governance lists (`preserveCuratedGovernanceLists`, [`#L234-L326`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L234-L326)):** deduplicated `acknowledged_edges` between surviving components, valid `rejected_edges` with non-empty `Reason` (omitting `VERIFIED` non-`ADMIN` functional pairs in `View 0` on `layered_flow` manifests and stripping matching view edges via `stripRejectedEdgesFromViews`), and valid `excluded_resources` present in `facts.Resources` with a non-empty `Reason` and not already accounted elsewhere.
  * **View curation (`preserveCuratedViewEdits`, [`#L328-L370`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L328-L370)):** non-empty `Title`, `Notes`, non-auto `Subtitle` (`isAutoViewSubtitle`), and curated non-auto `FocusSummary` (`isAutoViewFocusSummary`) on every matching view ID (`View 0`'s auto-generated `overviewSubtitle` / `overviewAutoFocusSummary` and detail-view `autoDetailSubtitleRe` / `autoDetailFocusRe` strings refresh automatically unless manually customized).
* Validates with `ValidateWithFactsAndConservation` and writes atomically via `manifest.Write` (`0644`).

---

## Related Documentation

* [Manifest Schema & Validation](manifest_schema.md) — Complete `architecture.yaml` (`v1`) specification and validation error codes.
* [Stage 3 — Offline Rendering & Routing](rendering.md) — Pure-Go nested container box layout, orthogonal corridor routing, and multi-page `.drawio` XML generation.
* [CLI & Configuration](cli_configuration.md) — Exact `synthesize` flags, `config.yaml` defaults, and exit codes.
* [Security, IAM & Preflight](security_iam.md) — OAuth scope isolation between read-only discovery and `--vertex-project`.
