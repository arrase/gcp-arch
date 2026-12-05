# Manifest Schema & Validation Reference

`architecture.yaml` (`schema_version: v1`) is the **Git-tracked source of truth** of the `gcp-arch` pipeline. It forms a clean contract between cloud-connected synthesis ([Stage 2 — Gemini 4 Synthesis & Day-2 Reconciliation](synthesis.md)) and 100% offline verification and diagram generation ([Stage 3 — Offline Rendering & Routing](rendering.md)).

Every `backed_by` entry (on components, containers, and transversal items) and every `excluded_resources` entry embeds its full `{uri, asset_type, project_id}` tuple directly inside `architecture.yaml`. Because of this self-contained design, `gcp-arch validate` and `gcp-arch render` operate completely offline in clean Git checkouts and pull-request CI pipelines—requiring **no `facts.json`**, **no GCP credentials**, and **zero network access**.

---

## Complete Annotated `architecture.yaml` Example

The example below illustrates the current `schema_version: v1`, `archetype: layered_flow` structure emitted by Stage 2 synthesis: `metadata`, `components` (with `service_project_id`, `topo_rank`, `sub_rank`, `notes`, 1:1 folded `backed_by`, `members`, `badges`, `folded_edge_ids`, and `inline_meta`), unlimited-depth `containers` (with `exposure`, `badges`, `order_hint`, `folded_edge_ids`, and container `backed_by`), `transversal_items`, `structural_edges`, `suppressed_plumbing_counts`, `excluded_resources`, `rejected_edges`, `acknowledged_edges`, `view_0_system_index` (placing 100% of components with `focus_summary`, `include_transversal_panel`, and evidence-backed `VERIFIED` edges), and vertical end-to-end functional-flow detail views featuring `off_page_refs`, `semantic_tag`, `is_retry_or_dlq`, `VERIFIED` and `INFERRED` edges, and shared `via_bus_id` bus spines. Legacy archetypes (`landscape_matrix`, `stage_pipeline`, and `hub_spoke`) remain supported for backward compatibility with existing `v1` manifests.

```yaml
schema_version: v1

metadata:
  generated_at: "2026-11-23T02:00:00Z"
  scopes:
    - projects/acme-cicd

components:
  - id: acme_tfstate
    title: Terraform State Bucket
    subtitle: GCS bucket · europe-southwest1
    icon_key: cloud_storage
    component_kind: DATASTORE
    project_id: acme-cicd
    topo_rank: 5
    sub_rank: 0
    backed_by:
      - uri: //storage.googleapis.com/acme-tfstate
        asset_type: storage.googleapis.com/Bucket
        project_id: acme-cicd
    members:
      - acme-tfstate
    inline_meta:
      - label: Class
        value: STANDARD

  - id: atlantis
    title: Atlantis PR Automation
    subtitle: GKE workload · +2 folded
    icon_key: k8s_workload
    component_kind: WORKLOAD
    project_id: acme-cicd
    service_project_id: acme-cicd
    topo_rank: 2
    sub_rank: 0
    # Human curation notes preserved across Day-2 --reconcile
    notes: Curated Terraform PR runner boundary; reviewed in ADR-014.
    # 1:1 folded Deployment + k8s.io/Service + networking.k8s.io/Ingress under one workload card
    backed_by:
      - uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/apps/deployments/atlantis
        asset_type: apps.k8s.io/Deployment
        project_id: acme-cicd
      - uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/networking.k8s.io/ingresses/atlantis
        asset_type: networking.k8s.io/Ingress
        project_id: acme-cicd
      - uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/services/atlantis
        asset_type: k8s.io/Service
        project_id: acme-cicd
    members:
      - atlantis
    badges:
      - kind: ingress
        label: "ing: atlantis"
      - kind: project
        label: acme-cicd
      - kind: sa
        label: "SA: atlantis"
      - kind: secret
        label: "Secret: github-webhook-secret"
      - kind: svc
        label: "svc: atlantis"
    folded_edge_ids:
      - 2d646bade955f34c
      - bb189d721e6415c1
    # Up to 4 rows rendered inside the card in exact YAML order
    inline_meta:
      - label: Namespace
        value: atlantis

  - id: atlantis_https_lb
    title: Atlantis HTTPS Ingress
    subtitle: External HTTPS Load Balancer
    icon_key: cloud_load_balancing
    component_kind: INGRESS
    project_id: acme-cicd
    topo_rank: 1
    sub_rank: 0
    backed_by:
      - uri: //compute.googleapis.com/projects/acme-cicd/global/forwardingRules/k8s2-fs-demo1234-atlantis-ingress-0001
        asset_type: compute.googleapis.com/GlobalForwardingRule
        project_id: acme-cicd
    members:
      - k8s2-fs-demo1234-atlantis-ingress-0001
    badges:
      - kind: exposure
        label: PUBLIC
    inline_meta:
      - label: VIP
        value: 203.0.113.41:443
      - label: Scheme
        value: EXTERNAL_MANAGED

  - id: github_acme
    title: GitHub (github-acme)
    subtitle: acme-corp/platform-services
    icon_key: github
    component_kind: EXTERNAL_CALLER
    project_id: external
    topo_rank: 0
    sub_rank: 0
    backed_by:
      - uri: //github.com/acme-corp/platform-services
        asset_type: external.github.com/Repository
        project_id: external
    members:
      - acme-corp/platform-services
    badges:
      - kind: exposure
        label: EXTERNAL

  - id: sonarqube_db
    title: Cloud SQL (sonarqube)
    subtitle: POSTGRES_16 · private PSA
    icon_key: cloud_sql
    component_kind: DATASTORE
    project_id: acme-cicd
    topo_rank: 5
    sub_rank: 1
    backed_by:
      - uri: //sqladmin.googleapis.com/projects/acme-cicd/instances/sonarqube
        asset_type: sqladmin.googleapis.com/Instance
        project_id: acme-cicd
    members:
      - sonarqube
    badges:
      - kind: psa
        label: PSA Peering
    inline_meta:
      - label: Engine
        value: POSTGRES_16
      - label: Private IP
        value: 10.100.0.5

  - id: webhook_dlq
    title: Webhook DLQ Topic
    subtitle: Pub/Sub dead-letter topic
    icon_key: pubsub
    component_kind: MESSAGING
    project_id: acme-cicd
    topo_rank: 4
    sub_rank: 0
    backed_by:
      - uri: //pubsub.googleapis.com/projects/acme-cicd/topics/webhook-dlq
        asset_type: pubsub.googleapis.com/Topic
        project_id: acme-cicd
    members:
      - webhook-dlq

containers:
  - id: ext_source
    title: External Source Control
    subtitle: GitHub SaaS
    kind: EXTERNAL_ZONE
    exposure: EXTERNAL
    order_hint: 0

  # Unlimited-depth containment: proj_acme_cicd -> vpc_cicd -> gke_cicd
  - id: gke_cicd
    title: "GKE Cluster: cicd"
    subtitle: europe-southwest1-b (Standard)
    kind: GKE_CLUSTER
    exposure: PRIVATE
    parent_container_id: vpc_cicd
    order_hint: 1
    backed_by:
      - uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd
        asset_type: container.googleapis.com/Cluster
        project_id: acme-cicd

  - id: proj_acme_cicd
    title: "Project: acme-cicd"
    subtitle: europe-southwest1
    kind: PROJECT
    order_hint: 1

  - id: psa_tenant
    title: Google PSA Backing Zone
    subtitle: p1234567890abcdef-tp
    kind: PSA_ZONE
    exposure: PRIVATE
    parent_container_id: proj_acme_cicd
    badges:
      - PSA Peering
    order_hint: 2
    folded_edge_ids:
      - 44e5d4dcd096c550

  - id: vpc_cicd
    title: "VPC Network: cicd"
    subtitle: 10.10.0.0/20
    kind: VPC
    exposure: PRIVATE
    parent_container_id: proj_acme_cicd
    badges:
      - "Peering: servicenetworking"
    order_hint: 1
    folded_edge_ids:
      - 44e5d4dcd096c550
    backed_by:
      - uri: //compute.googleapis.com/projects/acme-cicd/global/networks/cicd
        asset_type: compute.googleapis.com/Network
        project_id: acme-cicd

# Transversal governance/security resources tracked for conservation accounting (surfaced visually via card badges)
transversal_items:
  - id: tr_acme_cicd_serviceaccount_atlantis
    category: IAM_SA
    asset_type: iam.googleapis.com/ServiceAccount
    display_name: atlantis@acme-cicd.iam.gserviceaccount.com
    detail: ServiceAccount
    project_id: acme-cicd
    owner_container_id: proj_acme_cicd
    attached_node_ids:
      - atlantis
    backed_by:
      - uri: //iam.googleapis.com/projects/acme-cicd/serviceAccounts/atlantis@acme-cicd.iam.gserviceaccount.com
        asset_type: iam.googleapis.com/ServiceAccount
        project_id: acme-cicd
    backed_edge_ids:
      - 9f3c11d4a0210011
    roles:
      - roles/storage.objectAdmin

  - id: tr_acme_cicd_secret_github_webhook_secret
    category: SECRET
    asset_type: secretmanager.googleapis.com/Secret
    display_name: github-webhook-secret
    detail: automatic
    project_id: acme-cicd
    owner_container_id: proj_acme_cicd
    attached_node_ids:
      - atlantis
    backed_by:
      - uri: //secretmanager.googleapis.com/projects/acme-cicd/secrets/github-webhook-secret
        asset_type: secretmanager.googleapis.com/Secret
        project_id: acme-cicd
    backed_edge_ids:
      - 9f3c11d4a0210012

# Non-drawn structural, containment, and 1:1 folding edges recorded for 100% edge conservation
structural_edges:
  - edge_id: 2d646bade955f34c
    kind: K8S_SERVICE_SELECTOR
    from_uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/services/atlantis
    to_uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/apps/deployments/atlantis
    reason: 1to1_plumbing_fold
    target_id: atlantis
  - edge_id: 44e5d4dcd096c550
    kind: PSA_PEERING
    from_uri: //compute.googleapis.com/projects/acme-cicd/global/networks/cicd
    to_uri: //sqladmin.googleapis.com/projects/acme-cicd/instances/sonarqube
    reason: psa_container_boundary
    target_id: psa_tenant
  - edge_id: bb189d721e6415c1
    kind: K8S_INGRESS_BACKEND
    from_uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/networking.k8s.io/ingresses/atlantis
    to_uri: //container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-b/clusters/cicd/k8s/namespaces/atlantis/services/atlantis
    reason: 1to1_plumbing_fold
    target_id: atlantis

# Stage 1 plumbing asset counts suppressed before synthesis
suppressed_plumbing_counts:
  compute.googleapis.com/UrlMap: 1
  k8s.io/Endpoints: 3

# Active resources deliberately excluded from visual cards with audit rationale
excluded_resources:
  - uri: //compute.googleapis.com/projects/acme-cicd/global/networks/default
    asset_type: compute.googleapis.com/Network
    project_id: acme-cicd
    reason: Unused default GCP VPC network suppressed as boilerplate

# Curated tombstones forbidding specific directed edges across all views
rejected_edges:
  - from: atlantis_https_lb
    to: acme_tfstate
    reason: Ingress never accesses Terraform state directly; traffic terminates at Atlantis

# Non-heuristic FactEdge component pairs already offered to synthesis and intentionally left undrawn
acknowledged_edges:
  - from: github_acme
    to: webhook_dlq

views:
  # Always at views[0]; in layered_flow, places 100% of primary components with strict VERIFIED evidence
  - id: view_0_system_index
    title: System Architecture Overview
    subtitle: 6 components · 5 flows · 2 governance items
    focus_summary: GitHub PR webhooks enter via HTTPS Load Balancing into GKE Atlantis, persisting Terraform state, metadata, and failed events.
    include_transversal_panel: true
    archetype: layered_flow
    accent_mode: MIXED
    container_ids:
      - ext_source
      - gke_cicd
      - proj_acme_cicd
      - psa_tenant
      - vpc_cicd
    placements:
      - component_id: github_acme
        container_id: ext_source
        column: 0
      - component_id: atlantis_https_lb
        container_id: proj_acme_cicd
        column: 1
      - component_id: atlantis
        container_id: gke_cicd
        column: 2
      - component_id: webhook_dlq
        container_id: proj_acme_cicd
        column: 4
      - component_id: acme_tfstate
        container_id: proj_acme_cicd
        column: 5
      - component_id: sonarqube_db
        container_id: psa_tenant
        column: 5
    edges:
      - from: atlantis
        to: acme_tfstate
        verb: Locks tfstate
        flow_kind: CICD
        semantic_tag: cicd
        provenance: VERIFIED
        evidence_edge_ids:
          - c21876e6fb659711
        via_bus_id: atlantis_egress
      - from: atlantis
        to: sonarqube_db
        verb: Schema check
        flow_kind: ADMIN
        semantic_tag: data
        provenance: INFERRED
        inference_rationale: Migration verification hooks query Postgres metadata during release dry-runs.
        via_bus_id: atlantis_egress
      - from: atlantis
        to: webhook_dlq
        verb: Dead-letter
        flow_kind: RUNTIME
        semantic_tag: dlq
        is_retry_or_dlq: true
        provenance: VERIFIED
        evidence_edge_ids:
          - 7a09c41f002211ee
      - from: atlantis_https_lb
        to: atlantis
        verb: HTTPS /events
        flow_kind: RUNTIME
        semantic_tag: ingress
        provenance: VERIFIED
        evidence_edge_ids:
          - 8d41f3c0aa192011
      - from: github_acme
        to: atlantis_https_lb
        verb: Webhook POST
        flow_kind: RUNTIME
        semantic_tag: ingress
        provenance: VERIFIED
        evidence_edge_ids:
          - 190f6dfb3f1fa702

  - id: view_1
    title: Ingress & PR Automation Runtime
    subtitle: External webhook ingestion and GKE Atlantis runtime
    focus_summary: Public HTTPS ingress terminates GitHub webhooks and routes traffic into the private GKE Atlantis workload.
    include_transversal_panel: true
    archetype: layered_flow
    accent_mode: MIXED
    notes: Primary runtime entry point for PR automation webhooks.
    container_ids:
      - ext_source
      - gke_cicd
      - proj_acme_cicd
      - vpc_cicd
    placements:
      - component_id: github_acme
        container_id: ext_source
        column: 0
      - component_id: atlantis_https_lb
        container_id: proj_acme_cicd
        column: 1
      - component_id: atlantis
        container_id: gke_cicd
        column: 2
        off_page_refs:
          - target_view_id: view_2
            label: Terraform State Bucket (+2 in view_2)
            direction: OUT
    edges:
      - from: atlantis_https_lb
        to: atlantis
        verb: HTTPS /events
        flow_kind: RUNTIME
        semantic_tag: ingress
        provenance: VERIFIED
        evidence_edge_ids:
          - 8d41f3c0aa192011
      - from: github_acme
        to: atlantis_https_lb
        verb: Webhook POST
        flow_kind: RUNTIME
        semantic_tag: ingress
        provenance: VERIFIED
        evidence_edge_ids:
          - 190f6dfb3f1fa702

  - id: view_2
    title: Persistence & Dead-Letter Handling
    subtitle: Terraform state, Cloud SQL PSA datastore, and webhook DLQ
    focus_summary: Downstream storage, PSA-backed Postgres, and dead-letter queueing for PR automation runs.
    include_transversal_panel: true
    archetype: layered_flow
    accent_mode: MIXED
    container_ids:
      - proj_acme_cicd
      - psa_tenant
    placements:
      - component_id: webhook_dlq
        container_id: proj_acme_cicd
        column: 4
        off_page_refs:
          - target_view_id: view_1
            label: Atlantis PR Automation (view_1)
            direction: IN
      - component_id: acme_tfstate
        container_id: proj_acme_cicd
        column: 5
        off_page_refs:
          - target_view_id: view_1
            label: Atlantis PR Automation (view_1)
            direction: IN
      - component_id: sonarqube_db
        container_id: psa_tenant
        column: 5
        off_page_refs:
          - target_view_id: view_1
            label: Atlantis PR Automation (view_1)
            direction: IN
```

---

## Strict YAML Codec & Canonical Serialization

[`internal/manifest/types.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go) implements strict decoding and deterministic serialization so human edits in Git stay clean, minimal, and free of silent typos.

### Strict Decoding (`manifest.Load`)

1. **`KnownFields(true)`:** [`manifest.Load`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L328-L346) decodes YAML with `gopkg.in/yaml.v3` and `dec.KnownFields(true)`. Any unknown or misspelled field name (such as `icon:` instead of `icon_key:`) fails immediately rather than being silently ignored.
2. **Single-Document Guard:** After decoding `Manifest`, `manifest.Load` attempts a second decode and asserts `errors.Is(err, io.EOF)`. Multi-document YAML streams (`---`) are rejected with `unexpected trailing YAML document`.
3. **CLI Error Handling:** Under `gcp-arch validate --json` ([`cmd/gcp-arch/validate.go#L47-L51`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L47-L51), [`handleValidateLoadError`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L112-L130)), manifest YAML decode errors emit a `ValidationReport` containing code `YAML_DECODE_ERROR` and exit with code **`2`** (while `--facts` JSON/schema decode errors emit `FACTS_DECODE_ERROR` and also exit with code **`2`**). Filesystem read errors (`*os.PathError`, such as a missing file) return CLI exit code **`1`**.

### Canonical Serialization (`manifest.Marshal` & `manifest.Write`)

[`manifest.Marshal`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L348-L368) clones `m` (never mutating the caller's struct) and encodes deterministic **2-space indented UTF-8 YAML**. [`manifest.Write`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L370-L377) persists the output atomically ([`atomicfile.Write`](https://github.com/arrase/gcp-arch/blob/main/internal/atomicfile/atomicfile.go#L19-L26)) with mode **`0644`** (creating parent directories with **`0755`**).

To produce stable Git diffs while preserving meaningful visual and cryptographic ordering, [`normalizedManifestCopy`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L379-L398) (and its helpers in [`internal/manifest/types.go#L400-L638`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L400-L638)) sorts structural collections deterministically and explicitly preserves three ordered slices:

| Path | Behavior on `Marshal` | Sort Key / Preservation Reason |
| :--- | :--- | :--- |
| `metadata.scopes` | **Sorted** | Lexicographical ascending ([`types.go#L396`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L396)). |
| `components` | **Sorted** | By `id` ([`normalizeComponents`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L411-L429)). |
| `components[].backed_by` | **Sorted** | By `(uri, asset_type, project_id)` ([`sortedBackedResources`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L625-L638)). |
| `components[].members` | **Sorted & Deduplicated** | Lexicographical ascending, duplicates collapsed via `extract.UniqueSortedStrings` ([`sortedUniqueStrings`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L497-L502)). |
| `components[].badges` | **Sorted & Deduplicated** | By `(kind, label)`, duplicates collapsed via `slices.Compact` ([`normalizeComponentBadges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L431-L440)). |
| `components[].folded_edge_ids` | **Sorted & Deduplicated** | Lexicographical ascending (`sortedUniqueStrings`). |
| `containers` | **Sorted** | By `id` ([`normalizeContainers`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L442-L458)). |
| `containers[].badges` | **Sorted & Deduplicated** | Lexicographical ascending (`sortedUniqueStrings`). |
| `containers[].folded_edge_ids` | **Sorted & Deduplicated** | Lexicographical ascending (`sortedUniqueStrings`). |
| `containers[].backed_by` | **Sorted** | By `(uri, asset_type, project_id)` (`sortedBackedResources`). |
| `transversal_items` | **Sorted** | By `(category, id)` ([`normalizeTransversalItems`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L460-L477)). |
| `transversal_items[].attached_node_ids`, `backed_edge_ids`, `roles` | **Sorted & Deduplicated** | Lexicographical ascending (`sortedUniqueStrings`). |
| `transversal_items[].backed_by` | **Sorted** | By `(uri, asset_type, project_id)` (`sortedBackedResources`). |
| `structural_edges` | **Sorted** | By `(edge_id, kind, from_uri, to_uri, reason, target_id)` ([`normalizeStructuralEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L479-L495)). |
| `suppressed_plumbing_counts` | **Map Cloned (Key-Sorted YAML)** | Cloned via `maps.Clone` ([`types.go#L390`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L390)); `gopkg.in/yaml.v3` emits map keys in lexicographical order. |
| `excluded_resources` | **Sorted** | By `(uri, asset_type, project_id, reason)` ([`normalizeExcludedResources`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L504-L518)). |
| `rejected_edges` | **Sorted** | By `(from, to, reason)` ([`normalizeRejectedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L520-L533)). |
| `acknowledged_edges` | **Sorted & Deduplicated** | By `(from, to)`, with adjacent duplicates collapsed via `slices.Compact` ([`normalizeComponentPairs`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L400-L409)). |
| `views` | **Sorted** | `view_0_system_index` pinned at `views[0]`; all other views sorted by `id` ([`normalizeViews`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L535-L554)). |
| `views[].container_ids` | **Sorted** | Lexicographical ascending ([`normalizeView`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L556-L563)). |
| `views[].placements[].off_page_refs` | **Sorted** | By `(target_view_id, direction, label)` ([`normalizePlacements`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L565-L585)). |
| `views[].edges` | **Sorted** | By `(from, to, flow_kind, verb, semantic_tag, is_retry_or_dlq, provenance, via_bus_id, inference_rationale, evidence_edge_ids)` with `false < true` ([`normalizeEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L587-L612), [`compareBool`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L614-L623)). |
| **`components[].inline_meta`** | **Order Preserved** | Controls top-to-bottom metadata row order inside rendered component cards. |
| **`views[].placements`** | **Order Preserved** | Preserves deterministic placement sequence (emitted by Stage 2 sorted by `(TopoRank, SubRank, ID)` and consumed in order by [`PrepareDocument`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare.go#L51-L98) / [`prepareView`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare.go#L109-L135) / [`sortCardsByRank`](https://github.com/arrase/gcp-arch/blob/main/internal/render/prepare_cards.go#L161-L173)). |
| **`views[].edges[].evidence_edge_ids`** | **Order Preserved** | Preserves the human-readable directed-walk hop sequence from source to target. |

---

## Exhaustive Schema & Enum Reference

### Struct Field Reference

#### Root `Manifest` ([`types.go#L100-L125`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L100-L125))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `schema_version` | `string` | **Yes** | Must equal `"v1"` ([`manifest.SchemaVersion`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L22)). |
| `metadata` | `Metadata` | Optional | Generation timestamp and scanned GCP scopes. Always serialized by `manifest.Marshal` (no `omitempty`), but optional in `ValidateStructure` (omitting `metadata` passes both `manifest.Load` and `manifest.ValidateStructure`). |
| `components` | `[]Component` | **Yes** | Global logical architecture blocks referenced by views. |
| `containers` | `[]Container` | Optional | Global visual grouping frames (`omitempty`). |
| `transversal_items` | `[]TransversalItem` | Optional | IAM, KMS, Secret, Observability, NAT/Router, Firewall/Armor, and VPC Access governance items separated from primary graph wire routing for schema validation and conservation accounting (`omitempty`). Stage 3 surfaces transversal controls inline via card `badges` rather than a separate governance sidebar. |
| `structural_edges` | `[]StructuralEdge` | Optional | Explicit record of non-drawn structural, containment, and 1:1 folding edges ensuring 100% functional-edge conservation (`omitempty`). |
| `suppressed_plumbing_counts` | `map[string]int` | Optional | Counts of Stage 1 suppressed boilerplate/plumbing asset types preserved in `architecture.yaml` for audit transparency and conservation accounting (`omitempty`; not rendered in Stage 3 diagram sheets). Keys must be non-empty and counts must be `>= 0` (`INVALID_SUPPRESSED_PLUMBING`). |
| `excluded_resources` | `[]ExcludedResource` | Optional | Active resources intentionally omitted from cards with audit reasons for validation and URI accounting (`omitempty`; not rendered in Stage 3 diagram footers). |
| `rejected_edges` | `[]RejectedEdge` | Optional | Curated tombstones suppressing directed `(from, to)` component edges (`omitempty`). |
| `acknowledged_edges` | `[]ComponentPair` | Optional | Directed `(from, to)` component pairs projected from non-heuristic `FactEdge`s that were already offered to synthesis and intentionally left undrawn, preventing repeated legacy Day-2 reconciliation churn (`omitempty`, [`internal/manifest/types.go#L111`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L111)). |
| `views` | `[]View` | **Yes** | One or more diagram views (`views[0]` must be `view_0_system_index` when `>= 2` detail views exist, and may stand alone when `0` detail views exist; max `16` detail views). |

[`(*Manifest).IsLayeredFlow()`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L115-L125) returns `true` when `m != nil` and any of the following hold: `(len(m.Views) > 0 && m.Views[0].Archetype == "layered_flow")`, `len(m.TransversalItems) > 0`, `len(m.StructuralEdges) > 0`, or `len(m.SuppressedPlumbingCounts) > 0`. Both `gcp-arch validate --facts` and `synth.Reconcile`'s zero-delta fast path gate full conservation enforcement on `m.IsLayeredFlow()`.

!!! note "Validated `v1` Schema Fields vs. Stage 3 Diagram Sheets"
    `transversal_items`, `suppressed_plumbing_counts`, `excluded_resources`, `views[].include_transversal_panel`, `views[].subtitle`, `views[].focus_summary`, and `views[].edges[].inference_rationale` remain first-class validated fields in the `v1` manifest schema—used for conservation accounting, auditability, Day-2 `--reconcile`, and backward compatibility. Stage 3 (`gcp-arch render`) renders clean diagram sheets consisting of the view title, dynamic connection legend, and architecture graph with inline card badges, omitting separate governance sidebars, stage banners, view kickers/subtitles, and footnote footers.

#### `Metadata` ([`types.go#L127-L131`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L127-L131))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `generated_at` | `string` | Optional | RFC 3339 timestamp (populated from UTC clock during synthesis). |
| `scopes` | `[]string` | Optional | Canonical GCP scopes scanned (e.g., `projects/acme-cicd`, `folders/12345`, `organizations/67890`). |

#### `Component` ([`types.go#L152-L169`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L152-L169))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `id` | `string` | **Yes** | Unique, non-empty canonical slug (conventionally `snake_case`). |
| `title` | `string` | **Yes** | Non-empty human-readable card title. |
| `subtitle` | `string` | Optional | Concise technical sublabel (`omitempty`). |
| `icon_key` | `string` | **Yes** | Registered icon slug present in the 85-icon embedded registry ([`internal/icons/assets/icons.yaml`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/assets/icons.yaml)). |
| `component_kind` | `ComponentKind` | **Yes** | Architectural role enum (8 allowed values). |
| `project_id` | `string` | **Yes** | Non-empty owning GCP project ID (or `"external"` for external actors/targets). |
| `service_project_id` | `string` | Optional | Shared VPC service project ID when the component resides inside a consolidated host VPC container (`omitempty`). |
| `topo_rank` | `int` | Optional | Deterministic left-to-right topological stage rank computed by Stage 2 (`omitempty`). |
| `sub_rank` | `int` | Optional | Deterministic vertical ordering rank within a topological stage after barycenter refinement (`omitempty`). |
| `notes` | `string` | Optional | Free-form human curation notes stored in Git and preserved across Day-2 `--reconcile` (`omitempty`). |
| `backed_by` | `[]BackedResource` | **Yes** | At least 1 resource (`len >= 1`); must satisfy stateful datastore homogeneity. |
| `members` | `[]string` | Optional | Member resource display names retained for 1:1 folded children and homogeneous `COHORT` cards (`omitempty`). |
| `badges` | `[]ComponentBadge` | Optional | Compact security, governance, exposure, service-project, or folded-service chips rendered on the card (`omitempty`). |
| `folded_edge_ids` | `[]string` | Optional | `FactEdge.ID`s absorbed inside this component via 1:1 plumbing folds or intra-component edges (`omitempty`). |
| `inline_meta` | `[]InlineMeta` | Optional | `0..4` key-value detail rows rendered inside the card in exact YAML order (`omitempty`). |

#### `ComponentBadge` ([`types.go#L146-L150`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L146-L150))

Carries both `yaml:"..."` and `json:"..."` struct tags (`kind`, `label`).

| YAML / JSON Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `kind` | `string` | Optional | Badge category slug controlling chip styling (e.g., `exposure`, `project`, `sa`, `kms`, `secret`, `armor`, `vpc_conn`, `nat`, `log`, `svc`, `ingress`, `backend`, `sub`, `vpn`, `psa`, `peering`, `dns`, `psc`, `ncc`, `transit`). |
| `label` | `string` | Optional | Concise display text shown inside the chip (e.g., `PUBLIC`, `SA: atlantis`, `svc: atlantis`). |

#### `BackedResource` ([`types.go#L133-L138`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L133-L138))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `uri` | `string` | **Yes** | Non-empty canonical AIP-122 GCP resource URI (or synthetic external URI). |
| `asset_type` | `string` | **Yes** | Non-empty GCP CAI asset type (e.g., `run.googleapis.com/Service`, `sqladmin.googleapis.com/Instance`). |
| `project_id` | `string` | **Yes** | Non-empty owning GCP project ID (or `"external"`). |

#### `InlineMeta` ([`types.go#L140-L144`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L140-L144))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `label` | `string` | **Yes** | Non-empty metadata row key (e.g., `VIP`, `Namespace`, `Engine`). |
| `value` | `string` | **Yes** | Non-empty metadata row value. |

#### `Container` ([`types.go#L171-L183`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L171-L183))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `id` | `string` | **Yes** | Unique, non-empty container slug. |
| `title` | `string` | **Yes** | Non-empty container frame title. |
| `subtitle` | `string` | Optional | Region, network CIDR, or scope subtitle (`omitempty`). |
| `kind` | `ContainerKind` | **Yes** | Grouping boundary kind enum (**12** allowed values, [`types.go#L44-L58`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L44-L58)). |
| `exposure` | `string` | Optional | Network exposure zone classification (e.g., `PUBLIC`, `PRIVATE`, `INTERNAL`, `EXTERNAL`; `omitempty`). |
| `parent_container_id` | `string` | Optional | ID of an existing parent container; must be acyclic (`CONTAINER_CYCLE`); nesting depth is **unlimited** (`omitempty`). |
| `badges` | `[]string` | Optional | Container-level annotation chips such as VPC peering, PSA peering, NAT router, DNS, or service-project badges (`omitempty`). |
| `order_hint` | `int` | Optional | Deterministic rendering sort hint among sibling containers (`omitempty`). |
| `folded_edge_ids` | `[]string` | Optional | `FactEdge.ID`s absorbed at this container boundary (e.g., PSA peering, VPC peering, NAT/router, private DNS, PSC attachments; `omitempty`). |
| `backed_by` | `[]BackedResource` | Optional | Optional resources accounted for by this container (e.g., `container.googleapis.com/Cluster`, `compute.googleapis.com/Network`, `compute.googleapis.com/Subnetwork`). Every entry requires non-empty `uri`, `asset_type`, and `project_id` (`omitempty`). |

#### `TransversalItem` ([`types.go#L185-L199`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L185-L199))

Carries both `yaml:"..."` and `json:"..."` struct tags on all 11 fields. [`validateStructureIssues`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L386) validates every item via [`validateTransversalItems`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L574-L620):

| YAML / JSON Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `id` | `string` | **Yes** | Unique, non-empty transversal item slug (`EMPTY_TRANSVERSAL_ID`, `DUPLICATE_TRANSVERSAL_ID`; e.g., `tr_<project>_<type>_<name>`). |
| `category` | `string` | **Yes** | Governance group (`INVALID_TRANSVERSAL_CATEGORY`); must satisfy [`IsValidTransversalCategory`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L39-L42) (**7** values: `IAM_SA`, `KMS`, `SECRET`, `FIREWALL_ARMOR`, `NAT_ROUTER`, `VPC_ACCESS`, `OBSERVABILITY`). |
| `asset_type` | `string` | **Yes** | Non-empty underlying GCP CAI asset type (`INVALID_TRANSVERSAL_ITEM`). Must **not** be one of the 21 stateful datastore types (`TRANSVERSAL_DATASTORE`). |
| `display_name` | `string` | **Yes** | Non-empty human-readable resource name recorded for governance inventory and conservation accounting (`INVALID_TRANSVERSAL_ITEM`; not rendered as a separate Stage 3 panel). |
| `detail` | `string` | Optional | Compact summary metadata (location, purpose, CIDR, replication, or direction; `omitempty`). |
| `project_id` | `string` | **Yes** | Non-empty owning GCP project ID (`INVALID_TRANSVERSAL_ITEM`). |
| `owner_container_id` | `string` | Optional | Enclosing project/VPC/region container ID; if non-empty, must reference a declared `containers[].id` (`UNKNOWN_TRANSVERSAL_CONTAINER`; `omitempty`). |
| `attached_node_ids` | `[]string` | Optional | Primary component IDs referencing or governed by this item; each entry must reference a declared `components[].id` (`UNKNOWN_TRANSVERSAL_NODE`; `omitempty`). |
| `backed_by` | `[]BackedResource` | Optional | Underlying GCP resources accounted for by this transversal item (`omitempty`). Every entry requires non-empty `uri`, `asset_type`, and `project_id` (`INVALID_BACKED_RESOURCE`), a globally unique `uri` (`DUPLICATE_ACCOUNTED_URI`), and a non-datastore `asset_type` (`TRANSVERSAL_DATASTORE`). |
| `backed_edge_ids` | `[]string` | Optional | Transversal `FactEdge.ID`s (e.g., IAM bindings, CMEK, secret refs, NAT/router links) absorbed by this item and verified during `--facts` conservation (`omitempty`). |
| `roles` | `[]string` | Optional | IAM `roles/...` strings observed on attached edges (`omitempty`). |

#### `StructuralEdge` ([`types.go#L201-L210`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L201-L210))

Carries both `yaml:"..."` and `json:"..."` struct tags on all 6 fields. Offline [`validateStructureIssues`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L387) validates structural fields via [`validateStructuralEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L622-L649), and `--facts` conservation validates `kind`, endpoints, and reason-specific constraints via [`isValidStructuralEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L445-L500):

| YAML / JSON Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `edge_id` | `string` | **Yes** | Non-empty `FactEdge.ID` hash (`INVALID_STRUCTURAL_EDGE`). Must exist in `facts.Edges` for `--facts` conservation. |
| `kind` | `string` | Non-`omitempty` *(checked on `--facts` when set)* | Original `FactEdgeKind` string (e.g., `K8S_SERVICE_SELECTOR`, `PSA_PEERING`, `VPC_PEERING`). Not checked offline; during `--facts` conservation, when `kind != ""`, it must equal `string(fe.Kind)`. |
| `from_uri` | `string` | **Yes** | Non-empty source URI (`INVALID_STRUCTURAL_EDGE`); must match `FactEdge.FromURI` for `--facts` conservation. |
| `to_uri` | `string` | **Yes** | Non-empty target URI (`INVALID_STRUCTURAL_EDGE`); must match `FactEdge.ToURI` for `--facts` conservation. |
| `reason` | `string` | **Yes** | Conservation classification (`INVALID_STRUCTURAL_EDGE`); must satisfy [`IsValidStructuralEdgeReason`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L72-L75) (**8** `StructuralReason*` values in [`taxonomy.go#L49-L70`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L49-L70)). |
| `target_id` | `string` | Conditional (`omitempty`) | Associated container, component, or transversal item ID. Offline, any non-empty `target_id` must match a declared `containers[].id`, `components[].id`, or `transversal_items[].id` ([`isKnownStructuralTarget`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L640-L649)). Under `--facts` conservation, [`isValidStructuralEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L445-L500) enforces reason-specific `target_id` rules (required valid container/transversal ID for `structural_link`; required valid container ID for `vpc_peering_container_link`; optional matching/valid target for fold/attachment/peering reasons). |

#### `ExcludedResource` ([`types.go#L212-L218`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L212-L218))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `uri` | `string` | **Yes** | Non-empty canonical resource URI. Must be unique across `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, and `excluded_resources` (`DUPLICATE_ACCOUNTED_URI`). |
| `asset_type` | `string` | **Yes** | Non-empty CAI asset type. Must **not** be one of the **21** stateful datastore asset types (`EXCLUDED_DATASTORE`). |
| `project_id` | `string` | **Yes** | Non-empty owning project ID. |
| `reason` | `string` | **Yes** | Non-empty audit justification explaining why the resource is excluded from cards. |

#### `RejectedEdge` ([`types.go#L220-L226`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L220-L226))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `from` | `string` | **Yes** | Non-empty source ID referencing a declared top-level `components[].id` ([`validateRejectedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L682-L694) -> [`validatePairComponents`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L430-L436)). Naming a detail `view.id` fails validation (`UNKNOWN_PAIR_COMPONENT`, because `VIEW_COMPONENT_ID_COLLISION` forbids sharing IDs between views and components). |
| `to` | `string` | **Yes** | Non-empty target ID referencing a declared top-level `components[].id` (`UNKNOWN_PAIR_COMPONENT` otherwise). |
| `reason` | `string` | **Yes** | Non-empty rationale explaining why this directed `(from, to)` edge is suppressed across all views. |

#### `ComponentPair` (`acknowledged_edges[]`, [`types.go#L228-L234`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L228-L234))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `from` | `string` | **Yes** | Source ID referencing a declared top-level `components[].id` ([`validateAcknowledgedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L424-L436)). |
| `to` | `string` | **Yes** | Target ID referencing a declared top-level `components[].id` (`UNKNOWN_PAIR_COMPONENT` otherwise). |

#### `View` ([`types.go#L236-L249`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L236-L249))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `id` | `string` | **Yes** | Unique, non-empty safe view slug (`view_0_system_index` pinned at `views[0]` when `>= 2` detail views exist, or as the sole view when `0` detail views exist). Must not equal `"."` or contain `".."`, `/`, `\`, whitespace, or control characters (`INVALID_VIEW_ID`). |
| `title` | `string` | **Yes** | Non-empty diagram page title. |
| `subtitle` | `string` | Optional | One-line diagram summary retained in `architecture.yaml` metadata and Day-2 reconciliation (`omitempty`; omitted from Stage 3 view sheet headers, though still used on legacy `view_0_system_index` detail-view cards). |
| `focus_summary` | `string` | Optional | One-line architectural focus summary preserved in `architecture.yaml` metadata and Day-2 reconciliation (`omitempty`; not rendered as a Stage 3 stage banner). |
| `include_transversal_panel` | `bool` | Optional | Validated `v1` schema flag emitted by Stage 2 for manifest compatibility (`omitempty`); Stage 3 renders clean diagram sheets with inline card badges and omits separate governance sidebars regardless of this flag. |
| `archetype` | `Archetype` | **Yes** | Visual layout archetype enum (`layered_flow`, `landscape_matrix`, `stage_pipeline`, or `hub_spoke`). |
| `accent_mode` | `AccentMode` | **Yes** | Color palette emphasis enum (`RUNTIME`, `CICD`, or `MIXED`). |
| `notes` | `string` | Optional | Human curation notes for the view (`omitempty`). |
| `container_ids` | `[]string` | Optional | Active global container IDs drawn in this view; unlimited acyclic nesting depth (`omitempty`). |
| `placements` | `[]Placement` | **Yes** | At least **`1`** placement (`len >= 1`, no upper cap). Order preserved. |
| `edges` | `[]Edge` | Optional | Directed edges between components placed in this view (`omitempty`). |

#### `Placement` ([`types.go#L251-L257`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L251-L257))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `component_id` | `string` | **Yes** | References a global `Component.ID` (on detail views and `layered_flow` `View 0`) or a `Component.ID` / detail `View.ID` (on legacy `view_0_system_index`). Unique per view. |
| `container_id` | `string` | Optional | Active container ID; if set, MUST appear in the enclosing `view.container_ids` (`omitempty`). |
| `column` | `int` | **Yes** | 0-based stage/column index: topological rank `>= 0` (`0..N`) for `layered_flow`; `0..4` for `landscape_matrix`/`stage_pipeline`; `0..2` for `hub_spoke`. |
| `off_page_refs` | `[]OffPageRef` | Optional | Cross-view navigation badges displayed on the card (`omitempty`). |

#### `OffPageRef` ([`types.go#L259-L264`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L259-L264))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `target_view_id` | `string` | **Yes** | ID of another existing view in `manifest.views` (must not equal the current view's ID). |
| `label` | `string` | **Yes** | Non-empty concise badge label populated symmetrically across detail views by [`populateOffPageRefs`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L560-L586). |
| `direction` | `string` | **Yes** | `"IN"` or `"OUT"`. |

#### `Edge` ([`types.go#L266-L278`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L266-L278))

| YAML Key | Type | Required | Description |
| :--- | :--- | :---: | :--- |
| `from` | `string` | **Yes** | Placed source `component_id` in this view. |
| `to` | `string` | **Yes** | Placed target `component_id` in this view. |
| `verb` | `string` | **Yes** | Non-empty action verb, maximum **`16` UTF-8 runes** (`maxEdgeVerbRunes = 16`). Stage 2 clamps generated verbs to `14` runes. |
| `flow_kind` | `FlowKind` | **Yes** | Operational flow category (`RUNTIME`, `CICD`, or `ADMIN`). |
| `semantic_tag` | `string` | Optional | Semantic flow tag controlling connector styling; [`CanonicalSemanticTags`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L77-L122) defines the **9** canonical values enforced by Stage 2 annotation ([`annotate.go#L118`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L118), [`annotate.go#L156`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L156)): `ingress`, `traffic`, `data`, `async`, `retry`, `dlq`, `cicd`, `peering`, `hybrid` (`omitempty`). |
| `is_retry_or_dlq` | `bool` | Optional | Marks retry/replay or dead-letter queue (DLQ) back-edges so ranking and routing treat them cleanly without distorting topological stages (`omitempty`). |
| `provenance` | `Provenance` | **Yes** | Evidence classification (`VERIFIED` or `INFERRED`). |
| `evidence_edge_ids` | `[]string` | Conditional | Required non-empty list of non-blank `FactEdge.ID` hashes for every `VERIFIED` edge — exempt **only** on legacy non-`layered_flow` `view_0_system_index` rollup views when `>= 2` detail views exist ([`validate.go#L928-L955`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L928-L955)). On `layered_flow` `view_0_system_index`, `VERIFIED` edges **are** strictly validated. Order preserved. |
| `inference_rationale` | `string` | Conditional | Required non-empty audit explanation in `architecture.yaml` when `provenance == INFERRED` (`omitempty`; validated offline and preserved for human review, not rendered as a Stage 3 footer footnote). |
| `via_bus_id` | `string` | Optional | Shared orthogonal bus spine group ID. All edges sharing one `via_bus_id` in a view must share either one common `from` (1-to-N) or one common `to` (N-to-1) (`omitempty`). |

#### `ConservationReport` (JSON Diagnostic Struct, [`conservation.go#L16-L30`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L16-L30))

Emitted inside `ValidationReport.conservation` by `gcp-arch validate --facts --json` and inside `geometry_report.json` by `gcp-arch render --facts --geometry-report`:

| JSON Key | Type | Description |
| :--- | :--- | :--- |
| `status` | `string` | `"PASS"` when all conservation arrays are empty; `"FAIL"` otherwise. |
| `facts_primary_count` | `int` | Count of primary `FactResource`s in `facts.json` (all external resources plus all non-external resources outside the 5 core transversal accounting asset types). |
| `represented_primary_count` | `int` | Count of primary `FactResource`s validly represented in `components[].backed_by`, non-external `StructuralContainerAssetTypes` in `containers[].backed_by`, or non-external transversal-eligible primary `transversal_items[].backed_by`. |
| `missing_primary_uris` | `[]string` | Sorted primary `FactResource` URIs missing from valid component, structural container, or transversal-eligible representation. |
| `hallucinated_primary_uris` | `[]string` | Sorted manifest URIs across `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, **and** `excluded_resources` that do not exist in `facts.Resources` ([`buildConservationManifestIndex`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L257-L296)). |
| `facts_functional_edge_count` | `int` | Count of non-heuristic functional edges classified by [`isManifestFunctionalEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L91-L110). |
| `missing_edge_ids` | `[]string` | Sorted functional `FactEdge.ID`s missing from `View 0` (required exclusively for distinct component-to-component edges) or valid folded/structural/transversal accounting. |
| `unrepresented_transversal_uris` | `[]string` | Sorted non-external core transversal resource URIs (`ServiceAccount`, `CryptoKey`, `Secret`, `LogSink`, `AlertPolicy`) missing from `transversal_items[].backed_by`. |
| `missing_transversal_edge_ids` | `[]string` | Sorted non-heuristic, non-`MONITORING_TRAFFIC` non-functional `FactEdge.ID`s missing from `transversal_items[].backed_edge_ids`, `View 0`, and (when neither endpoint is in the 22-type non-external transversal URI set `fi.transversalURIs`) structural/folded accounting (`components[].folded_edge_ids`, `containers[].folded_edge_ids`, or valid `structural_edges`). |
| `view0_coverage` | `float64` | Fraction (`0.0..1.0`) of `manifest.components` placed in `views[0]` (must be `1.0` for `"PASS"`). |
| `view0_missing_node_ids` | `[]string` | Sorted `component.id`s absent from `views[0].placements`. |

---

### Enumerations Reference

#### `ComponentKind` (8 Values, [`types.go#L29-L39`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L29-L39))

| Value | Architectural Role |
| :--- | :--- |
| `EXTERNAL_CALLER` | External user, client, SaaS webhook, on-prem datacenter, or upstream repository initiating flows (Stage 2 base layer **`0`** in [`internal/synth/assets.go#L21-L24`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L21-L24)). |
| `INGRESS` | Load balancers, Cloud Armor/WAF frontends, API Gateways, Cloud DNS, Ingress/NEG front doors, and hybrid VPN/Interconnect/NCC gateways. |
| `WORKLOAD` | Application runtime services (GKE Deployments/StatefulSets, Cloud Run services/jobs, Compute Engine workloads, Cloud Functions, Vertex AI endpoints). |
| `PIPELINE` | Batch/streaming data pipelines and CI/CD execution runners (Cloud Build triggers, Cloud Deploy, Dataflow jobs, Dataproc, Cloud Composer, Workflows). |
| `MESSAGING` | Asynchronous brokers and event buses (Pub/Sub topics/subscriptions, Eventarc triggers, Cloud Tasks, Managed Kafka). |
| `DATASTORE` | Persistent databases, object storage, caches, warehouses, vector/search stores, and artifact registries. |
| `COHORT` | Homogeneous workload, pipeline, or datastore cohorts collapsed with 100% `members` retention (Cloud Build triggers, identically wired Deployments, Cloud Run Services/Jobs/WorkerPools, Cloud Functions, CronJobs, Gemini Data Analytics `DataAgent`s, BigQuery `Dataset`s, or Dataform `Repository` resources in [`internal/synth/cohorts.go#L20-L66`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L20-L66), [`cohorts.go#L202-L221`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/cohorts.go#L202-L221), and [`internal/synth/skeleton.go#L309-L369`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go#L309-L369)), or grouped infrastructure cohorts in legacy manifests. |
| `EXTERNAL_TARGET` | Downstream out-of-scope GCP projects, external networks, payment PSPs, BI SaaS endpoints, or third-party sinks (Stage 2 base layer **`6`** in [`internal/synth/assets.go#L25-L29`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/assets.go#L25-L29)). |

#### `ContainerKind` (12 Values, [`types.go#L44-L58`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L44-L58))

| Value | Grouping Boundary |
| :--- | :--- |
| `ORG` | GCP Organization root boundary. |
| `FOLDER` | GCP Resource Manager Folder boundary. |
| `PROJECT` | GCP Project boundary. |
| `VPC` | VPC Network boundary (including consolidated single-host Shared VPCs). |
| `REGION` | GCP Region boundary nested inside a VPC or Project. |
| `SUBNET` | VPC Subnetwork boundary (with CIDR subtitle). |
| `EXPOSURE_ZONE` | Public/Private/Internal network exposure grouping. |
| `GKE_CLUSTER` | Google Kubernetes Engine cluster boundary. |
| `PSA_ZONE` | Google-managed Private Service Access (PSA) tenant or Private Service Connect (PSC) zone. |
| `EXTERNAL_ZONE` | Boundary grouping external SaaS, public internet, or out-of-scope GCP targets. |
| `SHARED_HUB` | Shared VPC host project or centralized networking hub boundary. |
| `HYBRID_ZONE` | On-premises / hybrid connectivity zone (Dedicated Interconnect, HA VPN, NCC transit). |

#### `Archetype` (4 Values, [`types.go#L63-L69`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L63-L69))

| Value | Valid `column` Bounds | Layout Semantics |
| :--- | :---: | :--- |
| `layered_flow` | `>= 0` *(topological ranks `0..N`)* | Unified nested Flexbox containment tree with left-to-right topological flow, inline card badges, dynamic connection legend, and DOM-measured Hanan-grid A* orthogonal routing (default emitted by Stage 2 synthesis). |
| `landscape_matrix` | `0..4` *(max 5 columns)* | Legacy application/ingress matrix archetype. |
| `stage_pipeline` | `0..4` *(max 5 columns)* | Legacy sequential left-to-right pipeline archetype. |
| `hub_spoke` | `0..2` *(fixed 3 columns)* | Legacy 3-column networking archetype (`spoke` col `0` -> `hub` col `1` -> `peered zone` col `2`). |

#### `AccentMode` (3 Values, [`types.go#L74-L79`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L74-L79))

| Value | Visual Emphasis |
| :--- | :--- |
| `RUNTIME` | Production request/data plane emphasis (default runtime visual palette). |
| `CICD` | Delivery pipeline / automation emphasis. |
| `MIXED` | Views combining runtime and CI/CD or cross-cutting flows. |

#### `FlowKind`, `Provenance` & `OffPageRef.Direction`

| Enum | Allowed Values | Notes |
| :--- | :--- | :--- |
| **`FlowKind`** (3) | `RUNTIME`, `CICD`, `ADMIN` | Drives edge styling and semantic palette in Stage 3 ([`types.go#L84-L89`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L84-L89)). |
| **`Provenance`** (2) | `VERIFIED`, `INFERRED` | `VERIFIED` renders as a solid evidence-backed connector; `INFERRED` renders dashed (`3 3` when the semantic tag has no native dash) and activates the `Inferred` header legend swatch, while `inference_rationale` is validated and stored in `architecture.yaml` rather than rendered as a footer footnote ([`types.go#L94-L98`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L94-L98)). |
| **`OffPageRef.Direction`** (2) | `IN`, `OUT` | Symmetric cross-view navigation badges derived deterministically in [`populateOffPageRefs`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/annotate.go#L560-L586) linking components across vertical-flow detail views. |

#### Transversal Categories, Structural Reasons & Semantic Tags ([`taxonomy.go#L8-L122`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L8-L122))

[`internal/manifest/taxonomy.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go) defines the canonical string constants and validation predicates shared by synthesis, validation, conservation, and rendering:

| Taxonomy | Constants & Helpers | Canonical Values |
| :--- | :--- | :--- |
| **`TransversalItem.Category`** (7) | `TransversalCategory*`, [`IsValidTransversalCategory`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L39-L42), [`CanonicalTransversalCategories`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L44-L47) | `IAM_SA`, `KMS`, `SECRET`, `FIREWALL_ARMOR`, `NAT_ROUTER`, `VPC_ACCESS`, `OBSERVABILITY` |
| **`StructuralEdge.Reason`** (8) | `StructuralReason*`, [`IsValidStructuralEdgeReason`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L72-L75) | `intra_component_fold`, `1to1_plumbing_fold`, `container_attachment`, `structural_link`, `psa_container_boundary`, `vpc_peering`, `vpc_peering_container_link`, `heuristic_correlation` |
| **`Edge.SemanticTag`** (9) | `SemanticTag*`, [`IsValidSemanticTag`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L114-L117), [`CanonicalSemanticTags`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L119-L122) | `ingress`, `traffic`, `data`, `async`, `retry`, `dlq`, `cicd`, `peering`, `hybrid` |

#### Asset Partition Taxonomies (`StructuralContainerAssetTypes` & `transversalAssetSpecs`)

1. **Structural Container Asset Types (3, [`StructuralContainerAssetTypes`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L124-L134) / `IsStructuralContainerAssetType`):** Non-external resources of these 3 types may be represented directly in `containers[].backed_by`:
   * `compute.googleapis.com/Network`
   * `compute.googleapis.com/Subnetwork`
   * `container.googleapis.com/Cluster`
2. **Transversal Asset Taxonomy (22, [`transversalAssetSpecs`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L141-L195)):** Unified single source of truth queried via `TransversalAssetCategory`, `IsTransversalAssetType`, `IsTransversalAccountingAssetType`, and `IsTransversalEligiblePrimaryAssetType`:
   * **5 Core Governance / Transversal Accounting Types** (`IsTransversalAccountingAssetType` — excluded from `facts_primary_count` when `!IsExternal` and required in `transversal_items[].backed_by` under `unrepresented_transversal_uris`):
     * `iam.googleapis.com/ServiceAccount` (`IAM_SA`)
     * `cloudkms.googleapis.com/CryptoKey` (`KMS`)
     * `secretmanager.googleapis.com/Secret` (`SECRET`)
     * `logging.googleapis.com/LogSink` (`OBSERVABILITY`)
     * `monitoring.googleapis.com/AlertPolicy` (`OBSERVABILITY`)
   * **17 Transversal-Eligible Primary Types** (`IsTransversalEligiblePrimaryAssetType` — counted in `facts_primary_count`, and when `!IsExternal` may be represented in `transversal_items[].backed_by` instead of `components[].backed_by`):
     * `IAM_SA`: `iam.googleapis.com/Role`, `iam.googleapis.com/WorkloadIdentityPool`, `iam.googleapis.com/WorkloadIdentityPoolProvider`, `identitytoolkit.googleapis.com/Config`
     * `SECRET`: `apikeys.googleapis.com/Key`
     * `OBSERVABILITY`: `logging.googleapis.com/LogBucket`, `monitoring.googleapis.com/NotificationChannel`, `monitoring.googleapis.com/UptimeCheckConfig`
     * `NAT_ROUTER`: `compute.googleapis.com/Router`
     * `FIREWALL_ARMOR`: `compute.googleapis.com/Firewall`, `compute.googleapis.com/Policy`, `compute.googleapis.com/SecurityPolicy`, `compute.googleapis.com/Route`, `modelarmor.googleapis.com/Template`, `dlp.googleapis.com/InspectTemplate`, `dlp.googleapis.com/DeidentifyTemplate`
     * `VPC_ACCESS`: `vpcaccess.googleapis.com/Connector`

### Programmatic Manifest Helpers ([`taxonomy.go#L227-L364`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L227-L364))

| Function | Signature / Behavior |
| :--- | :--- |
| **`(*Manifest).IsLayeredFlow`** | [`types.go#L117-L125`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L117-L125) — returns `true` when `views[0].archetype == "layered_flow"` or any of `transversal_items`, `structural_edges`, or `suppressed_plumbing_counts` is non-empty. |
| **`CloneManifest`** | [`taxonomy.go#L227-L249`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L227-L249) — returns a deep copy of `m` (cloning all nested slices and maps), or `nil` when `m == nil`. |
| **`ForEachAccountedURI`** | [`taxonomy.go#L328-L338`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L328-L338) — invokes `fn(uri)` for every non-empty URI across the 4 accounting buckets (`components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, `excluded_resources`). |
| **`ContainerParentMap`** | [`taxonomy.go#L340-L349`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L340-L349) — builds `map[containerID]parentContainerID` for containers with non-empty `id` and `parent_container_id`. |
| **`WalkContainerAncestors`** | [`taxonomy.go#L351-L364`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L351-L364) — visits `cid` and its ancestor chain in `parentOf` safely (cycle-guarded via `seen`, stopping early if `fn` returns `false`). |

---

## Stateful Datastore Homogeneity

To prevent architectural diagrams from collapsing fundamentally different persistence technologies (for example, Cloud SQL + Cloud Storage + BigQuery) into a single ambiguous "Databases" box, both Stage 2 ([`internal/synth/skeleton.go`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/skeleton.go)) and offline validation ([`internal/manifest/taxonomy.go#L197-L225`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L197-L225)) enforce **stateful datastore homogeneity** across the following **21** exact GCP CAI asset types (`statefulDatastoreAssetTypes`, queried via `IsStatefulDatastoreAssetType`):

| # | Exact GCP CAI Asset Type | GCP Product |
| :---: | :--- | :--- |
| 1 | `sqladmin.googleapis.com/Instance` | Cloud SQL Instance |
| 2 | `alloydb.googleapis.com/Cluster` | AlloyDB Cluster |
| 3 | `alloydb.googleapis.com/Instance` | AlloyDB Instance |
| 4 | `spanner.googleapis.com/Instance` | Cloud Spanner Instance |
| 5 | `spanner.googleapis.com/Database` | Cloud Spanner Database |
| 6 | `bigtableadmin.googleapis.com/Instance` | Cloud Bigtable Instance |
| 7 | `firestore.googleapis.com/Database` | Firestore Database |
| 8 | `redis.googleapis.com/Instance` | Memorystore for Redis Instance |
| 9 | `redis.googleapis.com/Cluster` | Memorystore for Redis Cluster |
| 10 | `memcache.googleapis.com/Instance` | Memorystore for Memcached Instance |
| 11 | `storage.googleapis.com/Bucket` | Cloud Storage Bucket |
| 12 | `bigquery.googleapis.com/Dataset` | BigQuery Dataset |
| 13 | `artifactregistry.googleapis.com/Repository` | Artifact Registry Repository |
| 14 | `file.googleapis.com/Instance` | Cloud Filestore Instance |
| 15 | `pubsub.googleapis.com/Topic` | Pub/Sub Topic |
| 16 | `dataplex.googleapis.com/Lake` | Dataplex Lake |
| 17 | `metastore.googleapis.com/Service` | Dataproc Metastore Service |
| 18 | `aiplatform.googleapis.com/FeatureOnlineStore` | Vertex AI Feature Online Store |
| 19 | `aiplatform.googleapis.com/IndexEndpoint` | Vertex AI Vector Search Index Endpoint |
| 20 | `aiplatform.googleapis.com/PublisherModel` | Vertex AI Publisher Model |
| 21 | `discoveryengine.googleapis.com/DataStore` | Vertex AI Search Data Store |

**How the checks work:**

* **Component Homogeneity (`HETEROGENEOUS_DATASTORE`):** For each component, [`validateComponentBackedBy`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L473-L492) collects the set of distinct `br.AssetType` values in `component.backed_by` that satisfy `IsStatefulDatastoreAssetType`. If `len(datastoreTypes) > 1`, validation emits **`HETEROGENEOUS_DATASTORE`**.
  * **Allowed:** One stateful datastore type folded with non-datastore helper resources (e.g., `pubsub.googleapis.com/Topic` + `pubsub.googleapis.com/Subscription`, `sqladmin.googleapis.com/Instance` + `cloudkms.googleapis.com/CryptoKey`, or `storage.googleapis.com/Bucket` + `iam.googleapis.com/ServiceAccount`), or multiple resources of the *same* datastore asset type inside one component (e.g., two `storage.googleapis.com/Bucket` resources grouped into a `COHORT`), because `len(datastoreTypes) == 1`.
  * **Rejected (`HETEROGENEOUS_DATASTORE`):** Mixing two distinct asset types from the 21-entry table inside one `backed_by` list—such as `sqladmin.googleapis.com/Instance` + `storage.googleapis.com/Bucket`, or `alloydb.googleapis.com/Cluster` + `alloydb.googleapis.com/Instance`, or `spanner.googleapis.com/Instance` + `spanner.googleapis.com/Database`.
* **No Excluded Datastores (`EXCLUDED_DATASTORE`):** [`validateExcludedResources`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L664-L680) rejects placing any resource whose `asset_type` is in the 21-type set into `excluded_resources`. Stateful datastores must be diagrammed in a component (folding several of the same asset type into a `COHORT` if needed), never suppressed.
* **No Transversal Datastores (`TRANSVERSAL_DATASTORE`):** [`validateTransversalItemFields`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L591-L620) rejects any `transversal_items` entry whose `asset_type` or `backed_by[].asset_type` belongs to the 21-type datastore set. Stateful datastores must be diagrammed as primary `Component`s, never hidden in `transversal_items`.

---

## Icon Registry Contract & Valid `icon_key` Values

Every `component.icon_key` must match one of the **85** registered slugs embedded in [`internal/icons/assets/icons.yaml`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/assets/icons.yaml) (`INVALID_ICON_KEY`).

### Registry & Inline SVG Security Contract ([`internal/icons`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go))

1. **Strict Registry Loading (`icons.Load`, [`registry.go#L49-L93`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go#L49-L93)):** Decodes the embedded `icons.yaml` once (`sync.Once`) using `KnownFields(true)` with required `schema_version: "v1"`, non-empty `icons` map (`map[string]{svg}`), and non-whitespace keys. Exposes `(*Registry).Has(key)`, `(*Registry).ValidKeys()`, and `(*Registry).SymbolSprite(keys)` ([`registry.go#L95-L153`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go#L95-L153)).
2. **Strict Inline SVG Validation (`icons.ValidateSVG`, [`validate.go#L84-L285`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/validate.go#L84-L285)):** Every icon is parsed with `encoding/xml` and must be well-formed XML with a single `<svg>` root element, no XML directives or processing instructions, no forbidden elements (`script`, `foreignObject`, `iframe`, `embed`, `object`), no `on*` event handlers, only `xmlns="http://www.w3.org/2000/svg"` (no `xmlns:*` prefix attributes), no `javascript:`/`vbscript:`/`data:` schemes or `http://`/`https://` URLs, no CSS backslash escapes/`@import`/`expression()`, and strictly local `#id` fragments on every `href` (`validateLocalHref`) and CSS `url(...)` (`validateLocalCSSURLs`).
3. **Sprite Compilation (`SymbolSprite`, [`registry.go#L106-L153`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go#L106-L153), [`validateAndCompileSVG`](https://github.com/arrase/gcp-arch/blob/main/internal/icons/registry.go#L261-L279)):** Deduplicates and sorts requested keys into `<svg style="display:none">`, hoists `<defs>`, `<filter>`, `<mask>`, `<linearGradient>`, `<radialGradient>`, `<clipPath>`, and `<pattern>` tags into a shared root `<defs>`, namespaces internal element `id`, `href="#..."`, and `url(#...)` references with `icon-<key>-`, emits `<symbol id="gcp-icon-<key>" viewBox="...">` (defaulting `preserveAspectRatio="xMidYMid meet"` when omitted and falling back to `"0 0 24 24"` if `viewBox` and valid `width`/`height` are missing).

### Registered `icon_key` Slugs (85 Total)

* **Standard GCP2 Icons (57):** `anthos`, `api_gateway`, `apigee_api_platform`, `app_engine`, `artifact_registry`, `batch`, `bigquery`, `certificate_manager`, `cloud_armor`, `cloud_bigtable`, `cloud_build`, `cloud_composer`, `cloud_data_fusion`, `cloud_deploy`, `cloud_dns`, `cloud_external_ip_addresses`, `cloud_firewall_rules`, `cloud_functions`, `cloud_interconnect`, `cloud_load_balancing`, `cloud_logging`, `cloud_monitoring`, `cloud_router`, `cloud_run`, `cloud_scheduler`, `cloud_spanner`, `cloud_sql`, `cloud_storage`, `cloud_tasks`, `cloud_trace`, `cloud_vpn`, `compute_engine`, `data_loss_prevention_api`, `data_transfer`, `dataflow`, `dataplex`, `dataproc`, `datastream`, `dialogflow`, `document_ai`, `eventarc`, `filestore`, `firestore`, `google_kubernetes_engine`, `identity_and_access_management`, `identity_aware_proxy`, `key_management_service`, `looker`, `memorystore`, `network_connectivity_center`, `persistent_disk`, `private_service_connect`, `pubsub`, `secret_manager`, `vertexai`, `virtual_private_cloud`, `workflows`
* **Newer Services (AI / Agents / Data / DB, 12):** `alloydb`, `analytics_hub`, `dataform`, `dataproc_metastore`, `foundation_model`, `managed_kafka`, `mcp_server`, `model_armor`, `vertex_agent_engine`, `vertex_rag`, `vertex_search`, `vertex_vector_search`
* **Generic Family Fallbacks (8):** `family_ai`, `family_compute`, `family_data`, `family_integration`, `family_network`, `family_storage`, `family_transversal`, `unclassified_warning`
* **Governance & Hierarchy Icons (3):** `gcp_folder`, `gcp_organization`, `project_cohort`
* **External, PSA & Kubernetes Pipeline Icons (5):** `external_client`, `github`, `k8s_ingress`, `k8s_workload`, `private_services_access`

---

## Offline Structural Validation (`ValidateStructure`)

Running `gcp-arch validate <architecture.yaml>` executes strict YAML decoding followed by [`manifest.ValidateStructure`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L94-L102) ([`internal/manifest/validate.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go)) completely offline with zero network calls.

### Hard Structural Limits

| Constant ([`internal/manifest/validate.go#L88-L92`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L88-L92)) | Limit | Scope |
| :--- | :---: | :--- |
| `maxInlineMetaRows` | **`4`** | Maximum `inline_meta` key-value rows per component card. |
| `maxDetailViews` | **`16`** | Maximum number of detail views in `manifest.views`. |
| `maxEdgeVerbRunes` | **`16`** | Maximum UTF-8 rune count (`1..16`) for `edge.verb`. |

!!! note "Unbounded Placements & Unlimited Container Nesting"
    Each view requires **`>= 1` placement** (`VIEW_PLACEMENT_COUNT`) with **no upper placement cap**, and container parent-child nesting depth is **unlimited** (containers are checked only for existence and acyclicity via `UNKNOWN_PARENT_CONTAINER` and `CONTAINER_CYCLE`).

### Exhaustive Offline Validation Error Codes

All **63** offline structural error codes in [`internal/manifest/validate.go#L15-L86`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L15-L86) (**69** total constants in `validate.go` including the **6** `--facts` codes below, plus `YAML_DECODE_ERROR` and `FACTS_DECODE_ERROR` from [`cmd/gcp-arch/validate.go#L50, L112-L139`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L112-L139) and **7** `CONSERVATION_*` codes from [`internal/manifest/conservation.go#L34-L89`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L34-L89)) are listed below:

#### YAML Decode & Schema

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `YAML_DECODE_ERROR` | *(CLI `validate --json`)* Invalid YAML syntax, unknown field rejected by `KnownFields(true)`, or trailing multi-document YAML stream. | `view_id: ""`, `subject: <manifestPath>` |
| `INVALID_SCHEMA_VERSION` | Manifest is `nil` or `schema_version != "v1"`. | `view_id: ""`, `subject: <schema_version>` |

#### Components

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `EMPTY_COMPONENT_ID` | `component.id` is empty or whitespace. | `subject: components[i]` |
| `DUPLICATE_COMPONENT_ID` | Two components share the same `id`. | `subject: <component.id>` |
| `EMPTY_COMPONENT_TITLE` | `component.title` is empty or whitespace. | `subject: <component.id>` |
| `INVALID_COMPONENT_KIND` | `component.component_kind` is not one of the 8 valid `ComponentKind` values. | `subject: <component.id>` |
| `EMPTY_PROJECT_ID` | `component.project_id` is empty or whitespace. | `subject: <component.id>` |
| `INVALID_ICON_KEY` | `component.icon_key` is blank or not registered in the 85-icon embedded `icons.Registry`. | `subject: <component.id>` |
| `EMPTY_BACKED_BY` | `component.backed_by` has `0` entries. | `subject: <component.id>` |
| `INVALID_BACKED_RESOURCE` | A `backed_by` entry (on a component, container, **or** transversal item) has an empty `uri`, `asset_type`, or `project_id` ([`validate.go#L480-L482, L533-L535, L612-L614`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L480-L482)). | `subject: <component.id \| container.id \| transversal.id \| indexed fallback>` |
| `INLINE_META_LIMIT` | `len(component.inline_meta) > 4`. | `subject: <component.id>` |
| `INVALID_INLINE_META` | An `inline_meta` row has an empty `label` or `value`. | `subject: <component.id>` |
| `HETEROGENEOUS_DATASTORE` | `component.backed_by` mixes `> 1` distinct asset types from the **21**-type `statefulDatastoreAssetTypes` set ([`taxonomy.go#L197-L225`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L197-L225)). | `subject: <component.id>` |
| `UNPLACED_COMPONENT` | A global component is not placed in at least one detail view—or, when `len(detailViewIDs) == 0`, is not placed in `view_0_system_index` ([`validateAllComponentsPlaced`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L957-L974)). | `subject: <component.id>` |

#### Containers

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `EMPTY_CONTAINER_ID` | `container.id` is empty or whitespace. | `subject: containers[i]` |
| `DUPLICATE_CONTAINER_ID` | Two containers share the same `id`. | `subject: <container.id>` |
| `EMPTY_CONTAINER_TITLE` | `container.title` is empty or whitespace. | `subject: <container.id>` |
| `INVALID_CONTAINER_KIND` | `container.kind` is not one of the **12** valid `ContainerKind` values. | `subject: <container.id>` |
| `UNKNOWN_PARENT_CONTAINER` | `container.parent_container_id` does not match any defined container ID. | `subject: <container.id \| containers[i]>` |
| `CONTAINER_CYCLE` | Walking `parent_container_id` links forms a cycle. | `subject: <container.id \| containers[i]>` |

#### Transversal Items, Structural Edges & Suppressed Plumbing

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `EMPTY_TRANSVERSAL_ID` | `transversal_items[i].id` is empty or whitespace ([`validateTransversalItems`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L574-L589)). | `view_id: ""`, `subject: transversal_items[i]` |
| `DUPLICATE_TRANSVERSAL_ID` | Two `transversal_items` share the same `id`. | `view_id: ""`, `subject: <transversal.id>` |
| `INVALID_TRANSVERSAL_CATEGORY` | `transversal.category` fails `IsValidTransversalCategory` (not one of the 7 canonical categories). | `view_id: ""`, `subject: <transversal.id \| transversal_items[i]>` |
| `INVALID_TRANSVERSAL_ITEM` | `transversal.asset_type`, `display_name`, or `project_id` is empty or whitespace ([`validateTransversalItemFields`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L591-L620)). | `view_id: ""`, `subject: <transversal.id \| transversal_items[i]>` |
| `TRANSVERSAL_DATASTORE` | `transversal.asset_type` or a `transversal.backed_by[].asset_type` is in the **21**-type `statefulDatastoreAssetTypes` set. | `view_id: ""`, `subject: <transversal.id \| transversal_items[i]>` |
| `UNKNOWN_TRANSVERSAL_NODE` | An entry in `transversal.attached_node_ids` does not match any declared `components[].id`. | `view_id: ""`, `subject: <transversal.id \| transversal_items[i]>` |
| `UNKNOWN_TRANSVERSAL_CONTAINER` | Non-empty `transversal.owner_container_id` does not match any declared `containers[].id`. | `view_id: ""`, `subject: <transversal.id \| transversal_items[i]>` |
| `INVALID_STRUCTURAL_EDGE` | `structural_edges[i]` has empty `edge_id`/`from_uri`/`to_uri`, fails `IsValidStructuralEdgeReason`, or has a non-empty `target_id` not matching any container, component, or transversal item ([`validateStructuralEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L622-L649)). | `view_id: ""`, `subject: <edge_id \| structural_edges[i]>` |
| `INVALID_SUPPRESSED_PLUMBING` | A `suppressed_plumbing_counts` entry has an empty/whitespace key or a negative integer count `< 0` ([`validateSuppressedPlumbingCounts`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L651-L662)). | `view_id: ""`, `subject: <key \| suppressed_plumbing_counts>` |

#### Exclusions, Resource Accounting & Component Pairs

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `INVALID_EXCLUDED_RESOURCE` | An `excluded_resources` entry has an empty `uri`, `asset_type`, or `project_id`. | `subject: <uri \| excluded_resources[i]>` |
| `MISSING_EXCLUSION_REASON` | An `excluded_resources` entry has an empty `reason`. | `subject: <uri \| excluded_resources[i]>` |
| `EXCLUDED_DATASTORE` | An `excluded_resources` entry has an `asset_type` in the **21**-type `statefulDatastoreAssetTypes` set ([`validateExcludedResources`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L664-L680)). | `subject: <uri \| excluded_resources[i]>` |
| `DUPLICATE_ACCOUNTED_URI` | The same non-empty resource URI appears more than once across the 4 accounting buckets: `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, and `excluded_resources` ([`forEachAccountedURI`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L246-L261), [`validateAccountedURIUniqueness`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L410-L422)). | `view_id: ""`, `subject: <uri>` |
| `INVALID_REJECTED_EDGE` | A `rejected_edges` entry has an empty `from`, `to`, or `reason`. | `subject: rejected_edges[i]` |
| `UNKNOWN_PAIR_COMPONENT` | A `rejected_edges[i]` or `acknowledged_edges[i]` entry references a `from` or `to` ID not declared in top-level `components` ([`validateAcknowledgedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L424-L436), [`validateRejectedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L682-L694)). | `view_id: ""`, `subject: rejected_edges[i] \| acknowledged_edges[i]` |

#### Views & System Index (`View 0`)

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `NO_VIEWS` | `manifest.views` is empty (`0` views). | `view_id: ""`, `subject: ""` |
| `EMPTY_VIEW_ID` | `view.id` is empty or whitespace. | `subject: views[i]` |
| `INVALID_VIEW_ID` | Non-empty `view.id` equals `"."` or contains `".."`, `/`, `\`, whitespace, or control characters ([`isSafeViewID`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L738-L748)). | `view_id: <view.id>`, `subject: <view.id>` |
| `DUPLICATE_VIEW_ID` | Two views share the same `id`. | `view_id: <view.id>`, `subject: <view.id>` |
| `EMPTY_VIEW_TITLE` | `view.title` is empty or whitespace. | `view_id: <view.id>`, `subject: <view.id \| views[i]>` |
| `VIEW_COMPONENT_ID_COLLISION` | A `view.id` collides with a top-level `component.id` (disallowed because `view_0_system_index` placements can reference both namespaces; [`validateViewIndex`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L725-L729)). | `view_id: <view.id>`, `subject: <view.id>` |
| `TOO_MANY_DETAIL_VIEWS` | Manifest defines more than `16` (`maxDetailViews`) detail views ([`validateViewIndex`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L731-L733)). | `view_id: ""`, `subject: ""` |
| `MISSING_SYSTEM_INDEX_VIEW` | `>= 2` detail views exist, but `view_0_system_index` is absent. | `view_id: ""`, `subject: view_0_system_index` |
| `UNEXPECTED_SYSTEM_INDEX_VIEW` | Exactly `1` detail view exists (`detailCount == 1`), yet `view_0_system_index` is present. Having `0` detail views with `view_0_system_index` alone is valid ([`validateSystemIndexPosition`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L750-L760)). | `view_id: view_0_system_index`, `subject: view_0_system_index` |
| `MISPLACED_SYSTEM_INDEX_VIEW` | `view_0_system_index` exists at an index `> 0` instead of `views[0]`. | `view_id: view_0_system_index`, `subject: view_0_system_index` |
| `INVALID_ARCHETYPE` | `view.archetype` is not `layered_flow`, `landscape_matrix`, `stage_pipeline`, or `hub_spoke`. | `view_id: <view.id>`, `subject: <archetype>` |
| `INVALID_ACCENT_MODE` | `view.accent_mode` is not `RUNTIME`, `CICD`, or `MIXED`. | `view_id: <view.id>`, `subject: <accent_mode>` |
| `UNKNOWN_CONTAINER_REF` | `view.container_ids` lists an ID not declared in top-level `containers`. | `view_id: <view.id>`, `subject: <container_id>` |

#### Placements & Off-Page References

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `VIEW_PLACEMENT_COUNT` | View has `< 1` placement ([`validatePlacementCount`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L820-L824); no upper cap). | `view_id: <view.id>`, `subject: <view.id>` |
| `DUPLICATE_PLACEMENT` | The same `component_id` appears more than once in `view.placements`. | `view_id: <view.id>`, `subject: <component_id>` |
| `UNKNOWN_COMPONENT_REF` | On a detail view: `component_id` not found in `components`. On `view_0_system_index`: `component_id` matches neither a `component.id` nor a detail `view.id`. | `view_id: <view.id>`, `subject: <component_id>` |
| `PLACEMENT_CONTAINER_NOT_IN_VIEW` | `placement.container_id` is non-empty but absent from `view.container_ids`. | `view_id: <view.id>`, `subject: <component_id>` |
| `COLUMN_OUT_OF_BOUNDS` | `placement.column < 0` (any archetype), `> 4` (`landscape_matrix`/`stage_pipeline`), or `> 2` (`hub_spoke`). For `layered_flow`, any `column >= 0` is valid ([`archetypeMaxColumn`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L1049-L1059)). | `view_id: <view.id>`, `subject: <component_id>` |
| `INVALID_OFF_PAGE_REF` | `target_view_id` does not exist or equals the current view ID; `direction` is not `"IN"` or `"OUT"`; or `label` is blank. | `view_id: <view.id>`, `subject: <component_id>` |

#### Edges & Shared Bus Groups

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `EDGE_ENDPOINT_NOT_PLACED` | `edge.from` or `edge.to` is not present in `view.placements`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `REJECTED_EDGE_PRESENT` | `(edge.from, edge.to)` matches an entry in top-level `rejected_edges`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `EMPTY_EDGE_VERB` | `edge.verb` is empty or whitespace. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `EDGE_VERB_TOO_LONG` | `utf8.RuneCountInString(edge.verb) > 16`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `INVALID_FLOW_KIND` | `edge.flow_kind` is not `RUNTIME`, `CICD`, or `ADMIN`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `INVALID_PROVENANCE` | `edge.provenance` is not `VERIFIED` or `INFERRED`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `MISSING_EVIDENCE_EDGE_IDS` | `VERIFIED` edge has empty `evidence_edge_ids` or contains a blank ID string — exempt **only** on legacy non-`layered_flow` `view_0_system_index` when `>= 2` detail views exist ([`validate.go#L928-L955`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L928-L955)). `layered_flow` `view_0_system_index` `VERIFIED` edges are strictly enforced. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `MISSING_INFERENCE_RATIONALE` | `INFERRED` edge has an empty or whitespace `inference_rationale`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `INCONSISTENT_CROSS_VIEW_EDGE` | The same `(from, to, flow_kind)` edge appears across multiple checked views (all detail views **plus** `layered_flow` `view_0_system_index`, [`validateViewEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L869-L871)) with a different `verb` or `provenance` ([`validateCrossViewConsistency`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L894-L906)). | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `INVALID_BUS_GROUP` | Edges sharing one `via_bus_id` within a view contain both `> 1` distinct `from` sources AND `> 1` distinct `to` targets. | `view_id: <view.id>`, `subject: <via_bus_id>` |

---

## `--facts` Provenance, Coverage & Conservation Validation

Passing `--facts <facts.json>` runs all **63** offline structural rules, **6** facts-coupled rules (**69** constants in [`internal/manifest/validate.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go)), **and** deterministic conservation verification via [`manifest.ValidateWithFactsAndConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L120-L134), [`manifest.VerifyConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L146-L201), and [`EvidenceIndex.WalkIssue`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L116-L146):

```bash
gcp-arch validate architecture.yaml --facts facts.json
```

### `--facts` Provenance & Accounting Codes (`ValidateWithFacts` & CLI)

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `FACTS_DECODE_ERROR` | *(CLI `validate --facts --json`)* Invalid `facts.json` JSON syntax or unsupported `schema_version` (`!= "v3"`; [`cmd/gcp-arch/validate.go#L137-L140`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L137-L140), [`handleValidateLoadError`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L112-L130)). | `view_id: ""`, `subject: <factsPath>` |
| `NIL_FACTS` | `facts` argument passed to `ValidateWithFacts` / `ValidateWithFactsAndConservation` is `nil`. | `view_id: ""`, `subject: ""` |
| `UNACCOUNTED_FACT_RESOURCE` | A resource URI in `facts.Resources` does not appear in any of the 4 buckets: `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, or `excluded_resources` ([`validateFactResourceAccounting`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L271-L310)). | `view_id: ""`, `subject: <resource.uri>` |
| `UNKNOWN_FACT_RESOURCE` | A manifest URI in `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, or `excluded_resources` does not exist in `facts.Resources` ([`validateFactResourceAccounting`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L278-L309)). | `view_id: ""`, `subject: <uri>` |
| `UNKNOWN_EVIDENCE_EDGE` | A `VERIFIED` edge cites an `evidence_edge_ids` entry that does not exist in `facts.Edges` (enforced on all detail views and on `layered_flow` `view_0_system_index`; exempt only on legacy non-`layered_flow` `view_0_system_index` edges with empty `evidence_edge_ids`, [`validateFactEdgeProvenance`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L312-L330)). | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `INVALID_EDGE_PROVENANCE` | A `VERIFIED` edge fails [`EvidenceIndex.WalkIssue`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L116-L146): cites a `Heuristic: true` `FactEdge`, touches a container-backed, transversal-item, or third-component URI, fails the dual-BFS directed walk, or uses permission-only evidence (`IAM_RESOURCE_BINDING` / `WORKLOAD_IDENTITY`) on a non-`ADMIN` edge. Enforced on detail views and `layered_flow` `view_0_system_index`. | `view_id: <view.id>`, `subject: "<from> -> <to>"` |
| `PLACEMENT_CONTAINER_MISMATCH` | A placement in **any view** (including `view_0_system_index`) assigns a component to a container whose effective backed URI set is non-empty (either its own `backed_by` or its nearest resource-backed ancestor via [`effectiveContainerBackedURIs`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L190-L215)—so unbacked child containers like `EXPOSURE_ZONE` nested under a backed `SUBNET`, `GKE_CLUSTER`, or `VPC` inherit enforcement), and the component's resources declare `parent_uri` metadata in `facts.json`, yet neither a component URI nor its `parent_uri` ancestor chain reaches that URI set ([`validatePlacementContainers`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L159-L188) -> [`parentIndex`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L217-L226) / [`componentInsideBackedURIs`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L228-L244)). Containers with no backed ancestor and components with no `parent_uri` metadata pass. | `view_id: <view.id>`, `subject: <component_id>` |

### `EvidenceIndex` API & How the Dual-BFS Directed-Walk Proof Works

[`internal/manifest/evidence.go`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go) provides the graph-walk verification and shortest-path query API shared by validation, synthesis, and Day-2 reconciliation:

* **`NewEvidenceIndex(components, containers, edges)` / `NewEvidenceIndexForManifest(m, edges)` ([`evidence.go#L27-L86`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L27-L86)):** Indexes component ownership, container URIs, `FactEdge` adjacency (backfilling empty `fe.ID` via `extract.EdgeID`), and—in `NewEvidenceIndexForManifest`—calls `BlockTransversals(m.TransversalItems)`.
* **`(*EvidenceIndex).BlockTransversals(items)` ([`evidence.go#L88-L100`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L88-L100)):** Marks every non-empty `ti.BackedBy[].URI` as ineligible for component-to-component evidence walks.
* **`(*EvidenceIndex).ShortestWalk(from, to)` / `ShortestWalkForFlow(from, to, flowKind)` ([`evidence.go#L190-L207`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L190-L207)):** Finds the shortest usable directed walk from `from.backed_by` to `to.backed_by`. `ShortestWalk` delegates to `ShortestWalkForFlow(from, to, FlowRuntime)`. When `flowKind != FlowAdmin`, `ShortestWalkForFlow` prefers a shortest walk containing at least one non-permission-only edge (`shortestNonPermissionWalk`), falling back to `shortestAnyWalk` (or `nil`) if only permission walks exist.
* **`(*EvidenceIndex).ProjectedPairs()` ([`evidence.go#L278-L291`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L278-L291)):** Returns every ordered `(from, to)` pair of distinct components directly connected by a non-heuristic `FactEdge`.

[`EvidenceIndex.WalkIssue`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L116-L146) verifies every `VERIFIED` edge (including `layered_flow` `view_0_system_index` edges) against `facts.Edges` and the manifest's component/container/transversal ownership before accepting it:

1. **No Heuristic Evidence (`fe.Heuristic`):** Rejects any cited `FactEdge` with `Heuristic: true` (for example, `MONITORING_TRAFFIC`, shared-SA BigQuery jobs, or single-target project IAM bindings) with `INVALID_EDGE_PROVENANCE`; heuristic edges may only inform `INFERRED` edges.
2. **No Container, Transversal, or Third-Component Shortcuts (`EvidenceIndex.blocked`, [`evidence.go#L102-L109`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L102-L109)):** Rejects any cited edge whose `FromURI` or `ToURI` belongs to a container's `backed_by` set (`x.containerURIs`), a transversal item's `backed_by` set (`x.transversalURIs`, populated by `BlockTransversals`), or a third component's `backed_by` set (`owner != from && owner != to`). Walks may only traverse URIs owned by `from`, `to`, or unowned/excluded helper resources, preventing edges from routing through a shared VPC/cluster container, laundering flows through a `ServiceAccount`, or bypassing an intermediate component.
3. **Dual-BFS Directed Walk (`isValidDirectedWalk`):** Proves via [`isValidDirectedWalk`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L986-L1008) that the cited `evidence_edge_ids` form an authentic, unbroken causal chain from `from.backed_by` to `to.backed_by` without extraneous padding:

```mermaid
flowchart LR
    subgraph Valid ["Valid Multi-Hop Walk (PASS)"]
        A1["from.backed_by\n(GlobalForwardingRule)"] -->|"e1: K8S_INGRESS_BACKEND"| B1["Bridge / Folded\n(k8s.io/Service)"]
        B1 -->|"e2: K8S_SERVICE_SELECTOR"| C1["to.backed_by\n(apps.k8s.io/Deployment)"]
    end

    subgraph Invalid ["Extraneous Cited Edge (FAIL: INVALID_EDGE_PROVENANCE)"]
        A2["from.backed_by\n(Cloud Run Service)"] -->|"e3: IAM_RESOURCE_BINDING"| C2["to.backed_by\n(GCS Bucket)"]
        X2["Unrelated URI\n(not reachable from from.backed_by)"] -->|"e4: cited extra edge"| Y2["Dead-End URI\n(cannot reach to.backed_by)"]
    end
```

   * **Subgraph Construction:** Build forward adjacency (`fe.FromURI -> fe.ToURI`) and reverse adjacency (`fe.ToURI -> fe.FromURI`) using **only** the `FactEdge`s listed in `edge.evidence_edge_ids`.
   * **Forward BFS (`fwdReach`):** Seed BFS with every URI in `from.backed_by` and follow forward edges.
   * **Reverse BFS (`bwdReach`):** Seed BFS with every URI in `to.backed_by` and follow reverse edges.
   * **Universal Walk Check:** Every cited edge `fe` MUST satisfy **both** `fwdReach[fe.FromURI]` and `bwdReach[fe.ToURI]`. Because every cited edge is checked individually, a single disconnected or unrelated `FactEdge.ID` inside `evidence_edge_ids` fails validation with `INVALID_EDGE_PROVENANCE` even if another subset of cited edges connects `from` to `to`.

4. **Permission-Only Evidence Requires `flow_kind: ADMIN`:** If every cited `FactEdge` satisfies [`extract.IsPermissionOnlyEdgeKind`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L141-L145) (`IAM_RESOURCE_BINDING` or `WORKLOAD_IDENTITY`, checked by [`permissionOnly`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/evidence.go#L148-L155)), `edge.flow_kind` MUST equal `ADMIN` (IAM/identity grants prove access rather than live runtime traffic or CI/CD delivery).

Only legacy non-`layered_flow` `view_0_system_index` rollup edges with empty `evidence_edge_ids` are exempt from `evidence_edge_ids` and `WalkIssue` checks.

### Deterministic Conservation Verification (`VerifyConservation`)

[`manifest.ValidateWithFactsAndConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/validate.go#L120-L134) shares a single `EvidenceIndex` between `ValidateWithFacts` and [`manifest.VerifyConservation`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L146-L201). Under `gcp-arch validate --facts`, any conservation failure (`Status != "PASS"`) is appended as `CONSERVATION_*` validation errors (exit code **`2`**) whenever `m.IsLayeredFlow()` is true ([`cmd/gcp-arch/validate.go#L62-L72`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L62-L72)):

1. **Primary Resource Conservation:** Every `FactResource` that is either external (`IsExternal: true` — even if its `asset_type` is in `transversalAssetSpecs`) or non-external outside the 5 core transversal accounting types must be represented without hallucinations in `components[].backed_by`, in structural `containers[].backed_by` (non-external `StructuralContainerAssetTypes`: `compute.googleapis.com/Network`, `compute.googleapis.com/Subnetwork`, `container.googleapis.com/Cluster`, [`taxonomy.go#L124-L134`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L124-L134)), or in `transversal_items[].backed_by` for the **17** non-external transversal-eligible primary types ([`taxonomy.go#L152-L195`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L152-L195), [`recordConservedURI`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L315-L339)). `excluded_resources` does **not** satisfy primary representation, and any URI in `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, or `excluded_resources` absent from `facts.Resources` is flagged in `hallucinated_primary_uris` ([`conservation.go#L287-L295`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L287-L295)).
2. **Core Transversal Resource Conservation:** Every non-external resource of the 5 core transversal accounting types (`iam.googleapis.com/ServiceAccount`, `cloudkms.googleapis.com/CryptoKey`, `secretmanager.googleapis.com/Secret`, `logging.googleapis.com/LogSink`, `monitoring.googleapis.com/AlertPolicy`, [`taxonomy.go#L145-L150`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/taxonomy.go#L145-L150)) must be represented in `transversal_items[].backed_by` (`excluded_resources` and `containers[].backed_by` do not satisfy this check).
3. **Functional Edge Conservation:** Every edge classified by [`isManifestFunctionalEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L91-L110) (`extract.IsFunctionalFactEdge(e)`, both endpoints present in `facts.Resources`, neither endpoint a non-external core transversal accounting asset, and not `CONFIG_REF` with `Detail` in `{"cmek", "secret_ref", "service_account"}`) must be accounted for:
   * **Distinct component-to-component edges (`compFrom != "" && compTo != "" && compFrom != compTo`):** Must be satisfied **exclusively** by a `VERIFIED` edge in `views[0]` passing `WalkIssue` whose `(e.From, e.To)` match `(compFrom, compTo)` ([`recordView0EdgeEvidence`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L363-L381), [`collectMissingFunctionalEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L527-L549)).
   * **Remaining functional edges:** Must appear in `View 0`, `components[].folded_edge_ids` (only when both endpoints belong to `c.ID`, [`collectComponentFoldedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L399-L416)), `containers[].folded_edge_ids` (not both component-owned, and touching `ct.BackedBy` or `PSA_PEERING` on a `PSA_ZONE`, [`collectContainerFoldedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L418-L439)), `transversal_items[].backed_edge_ids` (not both component-owned, and touching `ti.BackedBy`, [`collectAccountedTransEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L502-L525)), or a valid `structural_edges` entry accepted by [`isValidStructuralEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L445-L500):
     * Must match an existing `FactEdge` on `edge_id`, `from_uri == fe.FromURI`, `to_uri == fe.ToURI`, `IsValidStructuralEdgeReason(se.Reason)`, and (when `se.Kind != ""`) `se.Kind == string(fe.Kind)`.
     * `heuristic_correlation`: requires `fe.Heuristic == true`.
     * `intra_component_fold` / `1to1_plumbing_fold`: both endpoints must belong to the same component (`compFrom != "" && compFrom == compTo`), and `target_id` must be empty or equal to `compFrom`.
     * All other 5 reasons forbid dual-component endpoints and transversal endpoints (`isTransversalEdgeEndpoint`), and enforce [`isValidNonFoldStructuralEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L478-L500):
       * `structural_link`: requires non-empty `target_id` referencing a valid container or transversal item.
       * `container_attachment`: requires at least one endpoint in `containerURIs` and `target_id` empty or a valid container ID.
       * `psa_container_boundary`: requires `fe.Kind == PSA_PEERING`, at least one endpoint in `containerURIs` (or `validContainers[target_id]`), and `target_id` empty or a valid container/component ID.
       * `vpc_peering`: requires `fe.Kind == VPC_PEERING`, at least one endpoint in `containerURIs`, and `target_id` empty or a valid container/component ID.
       * `vpc_peering_container_link`: requires `fe.Kind == VPC_PEERING`, **both** endpoints in `containerURIs`, and `target_id` referencing a valid container ID.
4. **Transversal Edge Conservation:** Every non-heuristic, non-`MONITORING_TRAFFIC` edge with both endpoints in `facts.Resources` not classified as functional must be accounted for in `transversal_items[].backed_edge_ids` (touching that item's `backed_by` and not connecting two primary components), in `View 0`, or—when neither endpoint is in `fi.transversalURIs` (the **22** non-external transversal asset types in `transversalAssetSpecs`)—in structural/folded accounting (`accountedStructural` via `components[].folded_edge_ids`, `containers[].folded_edge_ids`, or valid `structural_edges`, [`collectMissingTransEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L551-L568)).
5. **100% `View 0` Coverage (`view0_coverage == 1.0`):** Every declared component in `manifest.components` must be placed in `views[0].placements`.

#### Conservation Issue Codes (7 Codes, [`conservation.go#L32-L89`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/conservation.go#L32-L89))

| Error Code | Trigger Condition | `view_id` / `subject` |
| :--- | :--- | :--- |
| `CONSERVATION_MISSING_PRIMARY` | A primary `FactResource` URI is not represented in components, structural containers, or transversal-eligible `transversal_items`. | `view_id: ""`, `subject: <uri>` |
| `CONSERVATION_HALLUCINATED_PRIMARY` | A manifest URI in `components[].backed_by`, `containers[].backed_by`, `transversal_items[].backed_by`, or `excluded_resources` does not exist in `facts.Resources`. | `view_id: ""`, `subject: <uri>` |
| `CONSERVATION_MISSING_EDGE` | A functional `FactEdge.ID` is missing from `View 0` (for distinct component pairs) or valid folded/structural/transversal accounting. | `view_id: ""`, `subject: <edge_id>` |
| `CONSERVATION_UNREPRESENTED_TRANSVERSAL` | A non-external core transversal resource URI (`ServiceAccount`, `CryptoKey`, `Secret`, `LogSink`, `AlertPolicy`) is missing from `transversal_items[].backed_by`. | `view_id: ""`, `subject: <uri>` |
| `CONSERVATION_MISSING_TRANSVERSAL_EDGE` | A non-heuristic transversal `FactEdge.ID` is missing from `transversal_items[].backed_edge_ids`, `View 0`, and (when neither endpoint is in the 22-type non-external `fi.transversalURIs` set) structural/folded accounting (`accountedStructural`). | `view_id: ""`, `subject: <edge_id>` |
| `CONSERVATION_VIEW0_COVERAGE` | A declared component is missing from `views[0].placements` (`view0_coverage < 1.0`). | `view_id: view_0_system_index`, `subject: <component.id>` |
| `CONSERVATION_FAILED` | Fallback conservation error emitted if `Status != "PASS"` without a more specific list entry (e.g., `nil` manifest/facts). | `view_id: ""`, `subject: ""` |

---

## `--json` Output & Git PR CI Workflow

Passing `--json` to `gcp-arch validate` emits a structured [`ValidationReport`](https://github.com/arrase/gcp-arch/blob/main/internal/manifest/types.go#L280-L294):

```go
type ValidationReport struct {
    Valid         bool                `json:"valid"`
    ExcludedCount int                 `json:"excluded_count,omitempty"`
    Conservation  *ConservationReport `json:"conservation,omitempty"`
    Errors        []ValidationIssue   `json:"errors,omitempty"`
}

type ValidationIssue struct {
    Code    string `json:"code"`
    ViewID  string `json:"view_id,omitempty"`
    Subject string `json:"subject,omitempty"`
    Message string `json:"message"`
}
```

=== "Passing Manifest (Offline, Exit Code 0)"

    ```json
    {
      "valid": true,
      "excluded_count": 1
    }
    ```

    *(`excluded_count` is omitted when `excluded_resources` is empty; `conservation` is omitted unless `--facts` is supplied.)*

=== "Passing Manifest (With `--facts`, Exit Code 0)"

    ```json
    {
      "valid": true,
      "excluded_count": 1,
      "conservation": {
        "status": "PASS",
        "facts_primary_count": 39,
        "represented_primary_count": 39,
        "missing_primary_uris": [],
        "hallucinated_primary_uris": [],
        "facts_functional_edge_count": 42,
        "missing_edge_ids": [],
        "unrepresented_transversal_uris": [],
        "missing_transversal_edge_ids": [],
        "view0_coverage": 1,
        "view0_missing_node_ids": []
      }
    }
    ```

=== "Failing Manifest (Exit Code 2)"

    ```json
    {
      "valid": false,
      "errors": [
        {
          "code": "EDGE_VERB_TOO_LONG",
          "view_id": "view_1",
          "subject": "atlantis -> acme_tfstate",
          "message": "edge verb \"reads and writes terraform state\" has 32 chars (max 16)"
        },
        {
          "code": "REJECTED_EDGE_PRESENT",
          "view_id": "view_0_system_index",
          "subject": "atlantis_https_lb -> acme_tfstate",
          "message": "edge (atlantis_https_lb -> acme_tfstate) is forbidden by rejected_edges"
        }
      ]
    }
    ```

| Exit Code | Meaning ([`cmd/gcp-arch/validate.go#L73-L143`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L73-L143)) |
| :---: | :--- |
| `0` | Manifest is valid. Text mode prints `Valid: <file> (<V> views, <C> components)`—appending `, <E> excluded` when `len(excluded_resources) > 0` and `, conservation=<STATUS> primary=<R>/<F>, view0=<V0>` (e.g., `, conservation=PASS primary=39/39, view0=1.00`) when `--facts` is provided ([`cmd/gcp-arch/validate.go#L97-L109`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L97-L109)). Under `--json`, prints `{"valid": true}` with optional `"excluded_count"` and `"conservation"` fields ([`cmd/gcp-arch/validate.go#L86-L95`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/validate.go#L86-L95)). |
| `1` | Runtime / I/O failure (e.g., unreadable or missing `architecture.yaml` or `--facts` file). |
| `2` | YAML decode failure (`YAML_DECODE_ERROR`), invalid `--facts` JSON/schema version (`FACTS_DECODE_ERROR`), or one or more structural, provenance, or `CONSERVATION_*` `ValidationError` issues. |

### GitHub Actions PR Validation Gate

Because `gcp-arch validate` needs zero GCP credentials and zero Chrome installation, it makes an ideal fast pull-request gate whenever engineers curate `architecture.yaml`:

```yaml
name: Validate Architecture Manifest

on:
  pull_request:
    paths:
      - "docs/architecture.yaml"

permissions:
  contents: read

jobs:
  validate-manifest:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Download gcp-arch static binary
        run: |
          curl -fL "https://github.com/arrase/gcp-arch/releases/latest/download/gcp-arch-linux-amd64" -o gcp-arch
          chmod +x gcp-arch

      - name: Validate architecture.yaml offline
        run: ./gcp-arch validate docs/architecture.yaml --json
```

---

## Day-2 Manual Curation Guide

Teams are encouraged to review and polish `architecture.yaml` in Git pull requests. [`synth.Reconcile`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L22-L60) executes one of **two paths** when synchronizing fresh `facts.json` into a curated manifest:

1. **Zero-Delta Fast Path (`< 5 ms`, `0` LLM calls, [`tryZeroDeltaFastPath`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L72-L100)):** When active `facts.Resources` URIs match the manifest 1:1, [`refreshEdgeProvenance`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L146-L155) succeeds, and `ValidateWithFactsAndConservation` passes (`Status == "PASS"` for `layered_flow`, or no unsettled projected pairs for legacy manifests), **every manual edit in the file is retained untouched** (only broken/recovered `VERIFIED` edge walks are refreshed; if canonical YAML is byte-identical in place, the file on disk is not rewritten).
2. **Delta Re-Synthesis + Curated Edit Preservation ([`preserveCuratedEdits`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L212-L216)):** When resources are added/removed or functional/transversal edges drift, `Reconcile` runs `Synthesize` against the new `facts.json` to guarantee 100% resource and edge conservation, then copies forward curated component text, customized view fields, and valid governance lists onto matching IDs/URIs:

| Editable Field | Validation Rules to Respect | Zero-Delta Fast Path (`0` LLM) | Delta Re-Synthesis (`preserveCuratedEdits`) |
| :--- | :--- | :--- | :--- |
| **`components[].title`, `subtitle`, `notes`** | `title` must remain non-empty. | **Preserved** | **Preserved** on every matching `component.id` ([`reconcile.go#L218-L232`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L218-L232)). |
| **`views[].title`, `notes`** | `title` must remain non-empty. | **Preserved** | **Preserved** on every matching `view.id` ([`reconcile.go#L328-L355`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L328-L355)). |
| **`views[].subtitle`** | Any valid YAML string. | **Preserved** | **Preserved** on matching `view.id`, **except** when still matching auto-generated counts (`overviewSubtitle` / `autoOverviewSubtitleRe` for `view_0_system_index`, or `detailViewAutoSubtitle` / `autoDetailSubtitleRe` for detail views, in which case counts refresh automatically; [`reconcile.go#L347-L363`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L347-L363)). |
| **`views[].focus_summary`** | Any valid YAML string. | **Preserved** | **Preserved** on matching `view.id` whenever non-empty and customized (not matching `overviewAutoFocusSummary` on `view_0_system_index` or `autoDetailFocusRe` on detail views; [`reconcile.go#L350-L352`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L350-L352), [`reconcile.go#L365-L370`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L365-L370)). |
| **`acknowledged_edges`** | Endpoints must be declared `components[].id` (`UNKNOWN_PAIR_COMPONENT`). | **Preserved** | **Preserved & deduplicated** for pairs whose `from` and `to` both exist in synthesized `components` ([`preserveAcknowledgedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L244-L253)). |
| **`rejected_edges`** | Endpoints must be declared `components[].id` (`UNKNOWN_PAIR_COMPONENT`); non-empty `reason`; cannot remain in `views[].edges` (`REJECTED_EDGE_PRESENT`). | **Preserved** | **Preserved** for entries with non-empty `reason` and valid synthesized `components`, stripping matching edges from `views[].edges` (except pairs with a required `VERIFIED` non-`ADMIN` functional edge on `views[0]` in `layered_flow`; [`preserveRejectedEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L255-L284), [`stripRejectedEdgesFromViews`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L306-L326)). |
| **`excluded_resources`** | Non-empty `reason`; cannot exclude any of the **21** stateful datastores (`EXCLUDED_DATASTORE`) or duplicate a URI (`DUPLICATE_ACCOUNTED_URI`). | **Preserved** | **Preserved** for entries present in `facts.Resources` with non-empty `reason` that are not already accounted in synthesized `components`, `containers`, or `transversal_items` ([`preserveExcludedResources`](https://github.com/arrase/gcp-arch/blob/main/internal/synth/reconcile.go#L286-L304)). |
| **`components[].inline_meta` & `icon_key`** | Max **`4`** `inline_meta` rows (non-empty `label`/`value`); `icon_key` in the 85-icon embedded registry (`INVALID_ICON_KEY`). | **Preserved** | **Regenerated** from `facts.json` during re-synthesis. |
| **`views[].placements` order & `column`** | `column >= 0` (`layered_flow`), `0..4` (`landscape_matrix`/`stage_pipeline`), `0..2` (`hub_spoke`); `>= 1` placement per view; every component placed in `>= 1` detail view (or `view_0_system_index` when `0` detail views exist). | **Preserved** | **Regenerated** deterministically from topological ranking and vertical-flow partitioning. |
| **Manual `INFERRED` edges** | Require non-empty `inference_rationale` and `1..16` rune `verb`. | **Preserved** | **Regenerated** from `facts.json` during re-synthesis (re-apply custom `INFERRED` annotations in PR review if infrastructure deltas triggered a full re-synthesis). |

!!! warning "Edits That Trigger Reconciliation Deltas"
    * **Removing URIs from `backed_by`:** Deleting an active GCP resource URI from `components[].backed_by`, `containers[].backed_by`, or `transversal_items[].backed_by` fails `validate --facts` (`UNACCOUNTED_FACT_RESOURCE` if omitted entirely, or `CONSERVATION_MISSING_PRIMARY` / `CONSERVATION_UNREPRESENTED_TRANSVERSAL` if placed only in `excluded_resources`, since `excluded_resources` does not satisfy `VerifyConservation` representation) and forces the next `--reconcile` off the Zero-Delta Fast Path into full Delta Re-Synthesis.
    * **Breaking `layered_flow` conservation:** Removing a primary component from `view_0_system_index` or dropping a required functional edge causes `VerifyConservation` to return `Status: "FAIL"`, which also exits the Zero-Delta Fast Path and triggers Delta Re-Synthesis.

---

## Next Steps

* **Stage 2 Pipeline Internals:** Understand the deterministic containment skeleton, single bounded Vertex AI call, conservation gate, and Day-2 `--reconcile` in [Stage 2 — Gemini 4 Synthesis & Day-2 Reconciliation](synthesis.md).
* **Stage 3 Offline Rendering:** See how `architecture.yaml` drives nested Flexbox containers, Hanan-grid A* orthogonal routing, streaming PNG verification, and 1:1 vector PDF pagination in [Stage 3 — Offline Rendering & Routing](rendering.md).
* **Visual Reference Bundles:** Inspect complete real-world `architecture.yaml` manifests and their Retina rendered diagrams in [Examples & Visual Gallery](examples.md).
* **CLI & Configuration:** Review all flags, exit codes, and `config.yaml` defaults in [CLI & Configuration](cli_configuration.md).
