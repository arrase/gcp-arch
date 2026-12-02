# Stage 1 — Read-Only Extraction (`facts.json` v3)

Stage 1 (`gcp-arch extract`) transforms raw, noisy, multi-project Google Cloud Platform inventories into a compact, deterministic, credential-scrubbed architectural fact graph (`facts.json`, schema `v3`).

Implemented in [`internal/extract/`](https://github.com/arrase/gcp-arch/tree/main/internal/extract) with CLI wiring in [`cmd/gcp-arch/extract.go`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go), Stage 1 runs strictly with `cloud-platform.read-only` credentials, collapses thousands of ephemeral plumbing resources (historical Cloud Build runs, Docker images, Kubernetes Pods/ReplicaSets, Load Balancer intermediates) into clean parent metrics and direct architectural edges, enriches structural topology with 7-day runtime telemetry at zero SQL slot cost, and writes atomically with `0600` permissions.

!!! note "CLI Scope Alias & Unconditional `stderr` Diagnostics"
    The `--project` flag is normalized as an alias for `--projects` ([`cmd/gcp-arch/main.go:176-181`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/main.go#L176-L181)). After writing `facts.json`, [`executeExtract`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go#L58-L94) always invokes [`writeOutOfScopeHints`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go#L87) ([`lines 96-111`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go#L96-L111)) and [`writeDegradedCoverage`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go#L88) ([`lines 113-134`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go#L113-L134)) on `stderr`—even when `-q`/`--quiet` suppresses progress and `stdout` summaries.

---

## `internal/extract/` Package Layout

| Module | Primary Responsibilities |
| :--- | :--- |
| [`constants.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/constants.go) | Shared GCP service hosts, asset types, URI/flag prefixes, and URL scheme helpers. |
| [`schema.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go) | `v3` `FactsFile` contract, `12` `FactEdgeKind`s, `6` `CoverageState`s, `EdgeID`, `LoadFacts`, and `WriteFacts`. |
| [`client.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go) | Read-only OAuth client bootstrap, quota project resolution, rate limiters, retry/jitter backoff, and `ClassifyGCPError`. |
| [`preflight.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go) | Lightweight `RunPreflight` probes across CAI scopes, folder names, Monitoring/BQ/Dataflow, and optional Vertex readiness. |
| [`cai.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go) | `Extract` 8-phase orchestrator, `ReadTime`-pinned CAI `RESOURCE` & `IAM_POLICY` streaming, dedup, and child folding. |
| [`cai_metadata.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go) | `retainedMetadataExtractors` (`45` asset types) extracting parent chains, private IPs, Workflow/Dataform/Cloud Function refs, and trigger structs. |
| [`cai_reconcile.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go) | Post-CAI re-canonicalization, `backfillSubnetVPC`, active Cloud Run/App Engine revision merging, Cloud Build resolution, fixed-point default pruning, and edge closure. |
| [`gke.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/gke.go) | K8s ConfigMap folding, Workload Identity (`WORKLOAD_IDENTITY`), Service selectors, Ingresses, and ForwardingRule L4/NEG/Ingress joins. |
| [`edges.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go) | GKE worker suppression, VPC/PSA peerings, Shared VPC, private IP & serverless HTTP resolution, absorbed bridges, env/secret refs, and IAM bindings. |
| [`enrichers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go) | Concurrent 7-day BigQuery `jobs.list`, active Dataflow `jobs.get`, and Cloud Monitoring (`consumed_api` + `PublisherModel`) enrichers. |
| [`sanitize.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go) | `119` `plumbingAssetTypes`, `5` prefixes, `16` plumbing services, `SanitizeURL`, and default sandbox/Google-managed SA classifiers. |
| [`project_attrs.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go) | Default-deny `assetAttrProjectors` (`77` asset types), `ProjectAttributes`, and `parseCloudBuildTriggerSource`. |
| [`refs.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go) | `ExtractSanitizedRefs`, `addExtractedRefs`, container/initContainer/volume scanning, and Cloud Build payload/step scanning. |
| [`canonical.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go) | `CanonicalizeAIP122` / `CanonicalizeAIP122WithService` URI normalization, project-number substitution, and `inferServiceFromRelative`. |

---

## 8-Phase Execution Pipeline

[`extract.Extract`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L346-L398) executes eight deterministic phases in strict order so that every downstream resolver operates over canonical project IDs, complete network indices, and deduplicated assets:

```mermaid
flowchart TD
    P0["Initialization: newExtractState (scopes, --project-alias, --cloudbuild-runs)"] --> P1["Phase 1: ReadTime-Pinned CAI Streaming (RESOURCE + 23-type IAM_POLICY)"]
    P1 --> P2["Phase 2: Post-CAI Reconciliation (re-canonicalize with full projIdx, dedup, fold counts, active Run/AE revisions)"]
    P2 --> P3["Phase 3: GKE Node Suppression, Network / Private IP Indexing, backfillSubnetVPC & Cloud Run Host Indexing"]
    P3 --> P4["Phase 4: GKE Resolution (ConfigMaps, Workload Identity, Service->Workload, Ingress, LB->NEG/L4/Ingress)"]
    P4 --> P5["Phase 5: Cloud Build Resolution (GitHub/GitLab/Bitbucket repos, inline steps, min-heap top-N builds)"]
    P5 --> P6["Phase 6: Structural, Absorbed Bridge, Env/Secret, and IAM Binding Resolution"]
    P6 --> P7["Phase 7: Concurrent 7-Day Enrichers (BigQuery, Dataflow + post-Dataflow Monitoring, sequential apply)"]
    P7 --> P8["Phase 8: Fixed-Point Default Sandbox Pruning, Edge Closure, Canonical Sorting & Atomic 0600 Write"]
```

---

## Phase 1: `ReadTime`-Pinned CAI Streaming, Rate Limiters & Retries

### Point-in-Time Snapshot Pinning

To eliminate mid-scan drift across paginated multi-project inventories:

1. `collectCAIResources` ([`cai.go#L434-L442`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L434-L442)) streams `AssetService.ListAssets` with `ContentType: RESOURCE` and `PageSize: 1000` (`caiPageSize`, [`cai.go#L17`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L17)) across every sorted target scope (`organizations/...`, `folders/...`, `projects/...`).
2. The first page response sets `*pinnedReadTime = resp.GetReadTime()` (and records `FactsFile.ReadTime` in UTC RFC3339).
3. Every subsequent `RESOURCE` page—and every `IAM_POLICY` page across all scopes—passes that exact `ReadTime` timestamp so resources and IAM bindings represent a single consistent point in time. Between `RESOURCE` and `IAM_POLICY`, `ensureExplicitProjectScopes` ([`cai.go#L485-L496`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L485-L496)) seeds `projects` and `inScopeProjects` for every explicit `projects/...` scope.
4. gRPC channels dial with a `32 MiB` max receive message size (`maxGRPCRecvMsgBytes = 32 << 20`, [`client.go#L51`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L51)) to handle large Kubernetes or IAM policy pages cleanly.

### 23-Type Scoped `IAM_POLICY` Listing

Instead of scanning IAM policies on every disk, route, or historical build, `collectCAIIAMPolicies` restricts `AssetTypes` to **23** architecturally significant resource types (`iamPolicyAssetTypes` in [`internal/extract/cai.go:31-55`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L31-L55)):

| Category | Scoped `IAM_POLICY` Asset Types (23 Total) |
| :--- | :--- |
| **Hierarchy & Identity (4)** | `cloudresourcemanager.googleapis.com/Organization`, `cloudresourcemanager.googleapis.com/Folder`, `cloudresourcemanager.googleapis.com/Project`, `iam.googleapis.com/ServiceAccount` *(Organization/Folder filtered in-stream to `broadAncestorRoles`)* |
| **Networking (1)** | `compute.googleapis.com/Subnetwork` *(filtered in-stream to attachment roles only)* |
| **Storage & Data (7)** | `storage.googleapis.com/Bucket`, `bigquery.googleapis.com/Dataset`, `spanner.googleapis.com/Instance`, `bigtableadmin.googleapis.com/Instance`, `artifactregistry.googleapis.com/Repository`, `cloudkms.googleapis.com/CryptoKey`, `dataform.googleapis.com/Repository` |
| **Messaging & Orchestration (4)** | `pubsub.googleapis.com/Topic`, `pubsub.googleapis.com/Subscription`, `cloudtasks.googleapis.com/Queue`, `workflows.googleapis.com/Workflow` |
| **Compute, AI & Secrets (7)** | `run.googleapis.com/Service`, `run.googleapis.com/Job`, `run.googleapis.com/WorkerPool`, `cloudfunctions.googleapis.com/CloudFunction`, `aiplatform.googleapis.com/Endpoint`, `aiplatform.googleapis.com/ReasoningEngine`, `secretmanager.googleapis.com/Secret` |

!!! note "In-Stream IAM Policy Filtering (`Subnetwork`, `Organization`, `Folder`)"
    [`ingestIAMPolicyAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L577-L615) unconditionally skips `roles/iam.workloadIdentityUser` (handled cleanly via GKE `WORKLOAD_IDENTITY`) and filters two noisy policy scopes in-stream:

    * **Subnetworks:** [`isSubnetAttachmentRole`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L627-L630) retains only roles containing `networkUser` or `compute.subnetworks.use` to surface Shared VPC host-subnet grants without cluttering `facts.json` with administrative bindings.
    * **Organizations & Folders:** [`ingestIAMPolicyAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L584) ([`lines 595-597`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L595-L597)) filters bindings in-stream to `broadAncestorRoles` (`roles/owner`, `roles/editor`, `roles/viewer`, `roles/browser`), unless a CEL condition pins specific resources.

### Rate Limiters, Quota Project Resolution & Error Classification

All discovery clients share token-bucket rate limiters (`golang.org/x/time/rate`) and exponential retry logic ([`internal/extract/client.go:34-52`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L34-L52), [`lines 356-442`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L356-L442), [`lines 584-611`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L584-L611)):

| Client / Enricher | Default Rate Limit | Burst | Retry Trigger | Retry Backoff |
| :--- | :--- | :---: | :--- | :--- |
| **Cloud Asset Inventory (`CAILimiter`)** | `80` RPM (`DefaultCAIRPM`, safely below GCP's 100 RPM ceiling) | `1` | gRPC `ResourceExhausted`, `RATE_LIMIT_EXCEEDED`, REST/GenAI HTTP `429` (`*googleapi.Error`, `genai.APIError`), `rateLimitExceeded`, `userRateLimitExceeded` | `maxRateLimitRetries = 5` retries, `defaultRetryBackoff = 1s` -> `maxRetryBackoff = 16s` (`1s -> 2s -> 4s -> 8s -> 16s`) with ±25% `jitterBackoff`, context-cancelable |
| **Cloud Monitoring (`MonitoringLimiter`)** | `10` QPS (`DefaultMonitoringQPS`) | `1` | Same | Same |
| **BigQuery (`BQLimiter`)** | `10` QPS (`DefaultEnricherQPS`) | `10` | Same | Same |
| **Dataflow (`DataflowLimiter`)** | `10` QPS (`DefaultEnricherQPS`) | `10` | Same | Same |

* **Quota Project Resolution ([`ResolveQuotaProject` / `ResolveQuotaProjectContext`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L528-L549)):** Uses explicit `--quota-project` (or `config.yaml` `quota_project`) when set; otherwise calls `creds.QuotaProjectID(ctx)` (evaluating `GOOGLE_CLOUD_QUOTA_PROJECT` before `quota_project_id` embedded in the ADC JSON). It never falls back to a target workload project.
* **Fatal vs. Degraded Error Classification ([`ClassifyGCPError`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L133-L354)):** Inspects REST `*googleapi.Error`, `genai.APIError`, and gRPC `*errdetails.ErrorInfo` details to separate fatal caller failures—`ErrorKindQuotaFatal` (`QUOTA_FATAL`, e.g. `USER_PROJECT_DENIED` or `SERVICE_DISABLED`/`BILLING_DISABLED` on the caller's quota project) and `ErrorKindUnauthenticated` (`UNAUTHENTICATED`, gRPC `Unauthenticated` / HTTP `401`)—from non-fatal target-scope degradations (`ErrorKindIAMDenied`, `ErrorKindVPCSCBlocked`, `ErrorKindTargetServiceDisabled`) that record a warning in `coverage_ledger` and allow extraction to continue.

### Preflight Readiness Probes ([`internal/extract/preflight.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go))

Before running full extraction, `gcp-arch preflight` executes [`RunPreflight`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L486-L506) with lightweight `PageSize: 1` probes (see [Security, IAM & Preflight](security_iam.md)):

* **`probeCAIScopes` ([`preflight.go:180-247`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L180-L247)):** Probes `ListAssets` on each scope (filtering org/folder scopes to `Project` and calling `sampleProjectFromScope` with an unfiltered fallback only when `!hasExplicitProjects && sampleProject == ""`, skipping PSA tenant projects via [`projectFromAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L289-L295)). On org/folder scopes, [`probeCAIFolderAccess`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L334-L367) verifies non-empty folder `displayName` for `roles/resourcemanager.folderViewer`.
* **`probeProjectEnrichers` ([`preflight.go:369-414`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L369-L414)):** Checks Cloud Monitoring (`HEADERS`), BigQuery `Jobs.List(MaxResults(1))`, and Dataflow `Jobs.List(Filter("ACTIVE"), PageSize(1))` on explicit/sampled projects.
* **`probeVertexReadiness` ([`preflight.go:416-471`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L416-L471)):** When `--vertex-project` is provided, runs `projects.testIamPermissions` (`aiplatform.endpoints.predict`) and a zero-token Vertex model `GET`, emitting dedicated [`vertexQuotaRemediation`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L606-L625) guidance on quota failures ([`preflight.go#L143-L147`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/preflight.go#L143-L147)).

---

## Hierarchy Discovery, Deduplication & Enabled-API Gating

Four control-plane asset types are intercepted during CAI streaming by [`ingestHierarchyAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L724-L738) and never emitted as active workload resources:

* **`Organization`, `Folder`, `Project`:** Populate `FactsFile.Hierarchy` (`OrgNode`, `FolderNode`, `ProjectNode`) and register discovered `ProjectNumber -> ProjectID` mappings in `projIdx` (overlaid with `--project-alias` / `config.yaml` `project_aliases`).
* **`serviceusage.googleapis.com/Service`:** Records every enabled API (`state == "ENABLED"` or empty) per project in `enabledServices` ([`cai.go#L1027-L1048`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L1027-L1048)). Phase 7 enrichers consult `isServiceMaybeEnabled` to skip BigQuery, Dataflow, Cloud Monitoring, and Vertex AI `PublisherModel` calls on projects where those APIs are confirmed disabled.
* **Cross-Scope Deduplication ([`isDuplicateAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L632-L660)):** Before attribute projection or plumbing counting, [`ingestAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L679) deduplicates streamed records across overlapping scopes by both `(assetType, rawName)` and `(assetType, canonURI)`.
* **PSA Tenant Project Detection ([`IsPSATenantProject`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L198-L200)):** Projects matching `^p[0-9a-f]{10,}-tp$` ([`psaTenantRe`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L14), strictly hexadecimal with length `>= 10` after `strings.ToLower(strings.TrimSpace(projectID))`) or discovered via `servicenetworking` VPC peerings are flagged `ProjectNode.IsPSATenant = true`, excluded from out-of-scope target warnings, and skipped by enrichers.
* **Shared VPC Host Tracking ([`recordSharedVPCHost`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L437-L451)):** Whenever an active resource in project `A` (including Dataflow jobs in Phase 7) references a VPC, subnet, or `subnet_project` belonging to a different non-PSA project `B`, `ProjectNode.SharedVPCHostProject` is populated with `B`. If `B` lies outside `inScopeProjects`, an external project stub is registered and linked via `CONFIG_REF` (`detail: "shared_vpc"`).

---

## Deterministic Plumbing Suppression, Sanitization & Child Folding

Real-world GCP projects routinely hold thousands of ephemeral or low-level resources that destroy diagram clarity and bloat synthesis prompts. Stage 1 deterministically filters them into `suppressed_plumbing_counts` while preserving their architectural signals via in-memory folding and bridge tables.

### Suppression Lists & Sanitization ([`sanitize.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go), [`project_attrs.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go), [`refs.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go))

1. **`119` explicit `plumbingAssetTypes` ([`sanitize.go:38-163`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L38-L163)):**
   * **Compute / VPC / LB intermediates (24):** `Route`, `Firewall`, `Policy`, `compute/Project`, `InstanceTemplate`, `Autoscaler`, `HealthCheck`, `Disk`, `Address`, `GlobalAddress`, `TargetHttpProxy`, `TargetHttpsProxy`, `TargetGrpcProxy`, `TargetTcpProxy`, `TargetSslProxy`, `SslCertificate`, `UrlMap`, `BackendService`, `BackendBucket`, `SecurityPolicy`, `NetworkEndpointGroup`, `ExternalVpnGateway`, `VpnTunnel`, `InstanceSettings`.
   * **Cloud Build history (1):** `cloudbuild.googleapis.com/Build` *(folded via min-heap before discard)*.
   * **GKE / Kubernetes plumbing (16):** `container/NodePool`, `gkehub/Membership`, `k8s.io/Namespace`, `ServiceAccount`, `Secret`, `ConfigMap`, `Endpoints`, `discovery.k8s.io/EndpointSlice`, `Pod`, `apps.k8s.io/ReplicaSet`, `Event`, `Node`, `ResourceQuota`, `PersistentVolume`, `PersistentVolumeClaim`, `storage.k8s.io/StorageClass`.
   * **Database, Storage, Analytics, AI, Workflows & Tasks absorbed children / plumbing (60):** Cloud SQL `BackupRun`/`Backup`, AlloyDB `Instance`, Spanner `Database`, Bigtable `Cluster`/`AppProfile`/`Table`, NetApp `Volume`, BigQuery `Table`/`Routine`/`Model`/`RowAccessPolicy`, Artifact Registry `DockerImage`/`Package`/`Version`, Cloud Run `Revision`/`Execution`/`Task`, App Engine `Application`/`Version`, Cloud DNS `ResourceRecordSet`, NCC `Spoke`, Certificate Manager `Certificate`/`CertificateMap`, API Gateway `Api`/`ApiConfig`, Apigee `Instance`/`EnvironmentGroup`/`Environment`/`EndpointAttachment`/`ApiProxy`, Datastream `ConnectionProfile`/`PrivateConnection`, Dataproc `AutoscalingPolicy`, Dataform `Workspace`/`ReleaseConfig`/`CompilationResult`/`WorkflowInvocation`/`WorkflowConfig`, Dataplex `Zone`/`Asset`/`EntryGroup`/`AspectType`/`EntryType`/`Entry`/`MetadataJob`/`Task`/`Environment`/`Glossary`/`GlossaryCategory`/`GlossaryTerm`, Analytics Hub `Listing`, Vertex AI `Model`/`Index`/`FeatureGroup`/`FeatureView`/`BatchPredictionJob`, Document AI `ProcessorVersion`, Workflows `Execution`, Cloud Tasks `Task`.
   * **Control plane, IAM/Secrets sub-resources, Logging/Observability/Firebase & misc plumbing (18):** `secretmanager/SecretVersion`, `iam/ServiceAccountKey`, Cloud Logging `RecentQuery`/`SavedQuery`/`View`/`Link`/`Settings`/`CmekSettings`, Cloud Observability `Dataset`/`View`/`Bucket`, Firebase Rules `Ruleset`/`Release`, `firebase.googleapis.com/FirebaseProject`, Access Context Manager `AccessPolicy`/`ServicePerimeter`, `servicenetworking/Connection`, `containeranalysis/Occurrence`. *(CRM `Organization`/`Folder`/`Project` and `serviceusage/Service` are handled earlier by `ingestHierarchyAsset` and are not in `plumbingAssetTypes`.)*
2. **`5` `plumbingAssetPrefixes` ([`sanitize.go:165-171`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L165-L171)):**
   * `admissionregistration.k8s.io/`
   * `rbac.authorization.k8s.io/`
   * `gateway.networking.k8s.io/`
   * `autoscaling.k8s.io/`
   * `servicedirectory.googleapis.com/`
3. **`16` `suppressedPlumbingServices` ([`sanitize.go:17-34`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L17-L34)):** Control-plane APIs suppressed from active assets (except retained types under `compute.googleapis.com`, `container.googleapis.com`, and `iam.googleapis.com`, so 13 of the 16 enter `suppressed_plumbing_counts` via [`IsPlumbingAssetType`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L176-L193)) and excluded from Cloud Monitoring attribution:
   `sts`, `iamcredentials`, `iam`, `oauth2`, `oslogin`, `serviceusage`, `servicemanagement`, `servicecontrol`, `cloudresourcemanager`, `compute`, `container`, `cloudasset`, `orgpolicy`, `cloudbilling`, `recommender`, and `cloudapis` (all `.googleapis.com`).
4. **Credential Scrubbing & Allowlist Projection:**
   * **Default-Deny Allowlist Projection (`77` `assetAttrProjectors`, [`project_attrs.go:123-201`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go#L123-L201)):** [`ProjectAttributes`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go#L206-L232) builds `FactResource.Attributes` strictly from per-`asset_type` allowlist projectors; raw CAI `resource.data` maps are never forwarded. Unconditional exclusion of all **22** sensitive payload keys (`startup-script`, `startup-script-url`, `shutdown-script`, `user-data`, `env`, `envvariables`, `secretenv`, `environmentvariables`, `buildenvironmentvariables`, `args`, `command`, `script`, `data`, `binarydata`, `stringdata`, `substitutions`, `query`, `rawquery`, `schema`, `webhookconfig`, `kubectl.kubernetes.io/last-applied-configuration`, `last-applied-configuration`) is regression-tested via `poisonPayload` and `forbiddenAttrKeys` ([`extract_test.go#L677-L707`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/extract_test.go#L677-L707), [`#L2229-L2236`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/extract_test.go#L2229-L2236)).
   * **`SanitizeURL` ([`sanitize.go:204-221`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L204-L221)):** Strips leading `jdbc:` prefixes (case-insensitive) alongside URL userinfo credentials, query strings, fragments, and trailing slashes.
   * **`ExtractSanitizedRefs` ([`refs.go:87-98`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L87-L98)):** Scans raw env/arg/command/script/ConfigMap strings through targeted regex extractors, retaining only Secret Manager refs, Cloud SQL `/cloudsql/` and bare connection names, Artifact Registry repos across **9 `*.pkg.dev` formats** (`docker`, `python`, `maven`, `npm`, `apt`, `yum`, `go`, `generic`, `kfp`; [`refs.go#L23`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L23)), GCR projects, `--project`/`--cluster`/`gcloud run deploy` flags, AIP-122 URIs, `googleapis.com` URLs, `gs://` buckets, `*.run.app` and `*.cloudfunctions.net` endpoints, relative `projects/...` resource paths, private IPv4s (from connection URLs or bare text), and `<project>.<dataset>` / `<project>:<dataset>` pairs filtered against **`23` `excludedDatasetSuffixes`** ([`refs.go:32-38`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L32-L38)).

### Child-to-Parent Folding & VPC Backfill

Before a suppressed child asset is discarded, its count and structural links are folded onto its parent resource ([`internal/extract/cai.go:740-817`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L740-L817), with retained `CryptoKey` counting in [`extractCryptoKeyMetadata`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L847-L851) and active Cloud Run / App Engine revision reconciliation in [`cai_reconcile.go:412-490`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L412-L490)). In Phase 3, after `indexVPCAndPrivateIPs` populates `subnetToVPC`, [`backfillSubnetVPC`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L52-L61) backfills `attributes.vpc` (when empty) from `subnetToVPC[subnet]` on all retained assets carrying `attributes.subnet`:

| Child Asset Type | Parent Resource | Folded Attribute Key & Additional Folding |
| :--- | :--- | :--- |
| `bigquery.googleapis.com/Table` | BigQuery `Dataset` | `table_count` + `externalDataConfiguration` (`sourceUris`, `connectionId`) folded for edge resolution |
| `bigquery.googleapis.com/Routine` | BigQuery `Dataset` | `routine_count` + `remoteFunctionOptions` (`connection`, `endpoint`) |
| `bigquery.googleapis.com/Model` | BigQuery `Dataset` | `model_count` + `remoteModelInfo` (`connection`, `endpoint`) |
| `artifactregistry.googleapis.com/DockerImage` | Artifact Registry `Repository` | `image_count` |
| `artifactregistry.googleapis.com/Package` | Artifact Registry `Repository` | `package_count` |
| `artifactregistry.googleapis.com/Version` | Artifact Registry `Repository` | `version_count` |
| `spanner.googleapis.com/Database` | Spanner `Instance` | `database_count` |
| `bigtableadmin.googleapis.com/Cluster` | Bigtable `Instance` | `cluster_count` |
| `bigtableadmin.googleapis.com/Table` | Bigtable `Instance` | `table_count` |
| `container.googleapis.com/NodePool` | GKE `Cluster` | `node_pool_count` + captures `instanceGroupUrls` for GKE worker suppression |
| `k8s.io/Namespace` | GKE `Cluster` | `namespace_count` |
| `cloudkms.googleapis.com/CryptoKey` *(retained)* | KMS `KeyRing` | `key_count` (also retained as an active `CryptoKey` resource) |
| `networkconnectivity.googleapis.com/Spoke` | NCC `Hub` | `spoke_count` + bridged to linked VPCs / VPN Gateways / Interconnects |
| `run.googleapis.com/Revision` | Cloud Run `Service` | Active traffic-split revisions (or `latestReadyRevisionName`) merge `service_account`, `vpc_connector`, `vpc`, `subnet`, Cloud SQL instances, and sanitized env/secret refs onto the parent Service |
| `appengine.googleapis.com/Version` | App Engine `Service` | Versions receiving `split.allocations > 0` merge `service_account`, `vpc_connector`, and sanitized env/secret refs onto the parent Service |

### System Namespaces, GKE Worker Infrastructure & Default Sandbox Pruning

* **System K8s Namespaces ([`isSystemK8sNamespace`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/gke.go#L82-L85)):** Retained Kubernetes workloads, Services, and Ingresses in `kube-system`, `gmp-system`, or any `gke-managed-*` namespace are dropped into `suppressed_plumbing_counts`.
* **GKE Worker MIG & VM Suppression ([`suppressGKENodeInfra`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L198-L229)):** Suppresses `compute.googleapis.com/InstanceGroupManager` assets matching cluster `instanceGroupUrls` or `gke-<cluster>-` / `gk3-<cluster>-` prefixes, and suppresses `compute.googleapis.com/Instance` worker VMs matching `created-by` MIG, `cluster-name` metadata, `goog-gke-cluster-name` / `goog-k8s-cluster-name` labels, or `gke-<cluster>-` / `gk3-<cluster>-` name prefixes.
* **Fixed-Point Default Sandbox Pruning ([`pruneDefaultSandboxAssets`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L558-L583)):** Executed in Phase 8 after all edges and enrichers complete ([`isDefaultSandboxAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L417-L450), [`shouldPruneDefaultAsset`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L656-L665)):
  * **Default VPC (`default`), Default Subnetworks (`default` on VPC `default`), Auto-Generated PSC DNS Zones (`dns.googleapis.com/ManagedZone` prefixed with `goog-psc-vpc-`, [`sanitize.go#L444-L446`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L444-L446)), and Default / Google-Managed Service Accounts** (`*-compute@developer.gserviceaccount.com`, `*@appspot.gserviceaccount.com`, `*@cloudservices.gserviceaccount.com`, `*@cloudbuild.gserviceaccount.com`, `*@system.gserviceaccount.com`, plus `<local>@<projSeg>.iam.gserviceaccount.com` where [`isGoogleManagedSAProject`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L472-L499) matches `gcp-sa-*`, `*.gserviceaccount.com`, or the **18** explicit Google-managed subdomains such as `serverless-robot-prod`, `container-engine-robot`, `cloudcomposer-accounts`, `dataproc-accounts`, `cloud-filer`, `compute-system`, `gs-project-accounts`, `dataflow-service-producer-prod`, `containerregistry`, `gcp-gae-service`, `cloud-redis`, `cloud-memcache-sa`, `sourcerepo-service-accounts`, `bigquery-encryption`, `cloudservices`, `cloudbuild`, `appspot`, `developer`; [`isDefaultServiceAccount`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L452-L470)) are suppressed **only if unreferenced** (`!used[a.uri]`).
  * **`logging.googleapis.com/LogSink` named `_Default` or `_Required`** and **Default Cloud Build `storage.googleapis.com/Bucket` (`*_cloudbuild`, `*-cloudbuild-logs`)** are suppressed unless referenced by a non-heuristic functional edge (`!functionalUsed[a.uri]`, excluding `IAM_RESOURCE_BINDING`, `WORKLOAD_IDENTITY`, `MONITORING_TRAFFIC`, and `heuristic: true` edges).
  * **`logging.googleapis.com/LogBucket` named `_Default` or `_Required`** is **unconditionally suppressed**.
  * **Transitive Fixed-Point Propagation ([`resolveKeptDefaultCandidates`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L597-L623), [`markAssetRefsUsed`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L697-L716)):** Seeds `used` from non-candidate assets' `parent_uri`, `vpc`, `subnet` (plus `subnetToVPC[subnet]`), and `service_account`, then iterates `markDefaultEdgeUsage` until convergence so any kept candidate default asset (e.g., a referenced `default` subnetwork) transitively preserves its own `default` VPC and `service_account` dependencies. [`dropEdgesTouching`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L667-L695) then drops edges touching pruned assets and cleans up orphaned `out_of_scope_targets` / external project stubs.

---

## In-Stream Cloud Build Resolution

Cloud Build projects can accumulate thousands of historical `cloudbuild.googleapis.com/Build` assets. Stage 1 extracts CI/CD deployment graphs in streaming memory with bounded heap size ([`internal/extract/cai.go:873-914`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L873-L914), [`internal/extract/cai_reconcile.go:492-556`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L492-L556)):

1. **External Git Repository Synthesis (`BuildTrigger`):** [`extractCloudBuildTriggerStruct`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L853-L865) delegates to [`parseCloudBuildTriggerSource`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go#L909-L1036), parsing `github`, `repositoryEventConfig` (2nd-gen GitHub, GitLab including nested subgroups like `gitlab.com/org/sub/repo`, and Bitbucket via `infer2ndGenRepoHost`, falling back to `//<host>/repo/<shortName>` when `remoteUri` is absent), `sourceToBuild` (capturing `sourceToBuild.ref`), and `triggerTemplate` (both `github_<owner>_<repo>` and `gitlab_<owner>_<repo>` Cloud Source mirror conventions) to synthesize external `external.<host>/Repository` (`external.github.com/Repository`, `external.gitlab.com/Repository`, `external.bitbucket.org/Repository`) resources (`project_id: "external"`, `is_external: true`) connected to the trigger via `CLOUDBUILD_TRIGGER_REPO` with `detail` capturing the trigger filter (`push:<branch>`, `tag:<tag>`, `pr:<branch>`, or `sourceToBuild.ref`). Inline `build` definitions on triggers are scanned immediately; triggers emit `CONFIG_REF` (`detail: "service_account"`) edges ([`cai_reconcile.go#L517-L519`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L517-L519)), whereas historical builds in [`flushCloudBuildHeap`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L551-L554) emit `service_account` `CONFIG_REF` edges **only when `st.assetsByURI[sourceURI] != nil`** (skipping triggerless project sources).
2. **Bounded Min-Heap Folding (`cbBuildMinHeap`):** As historical `cloudbuild.googleapis.com/Build` records stream past:
   * Only `status == "SUCCESS"` builds are considered; every `Build` asset increments `suppressed_plumbing_counts["cloudbuild.googleapis.com/Build"]`.
   * Builds are keyed by `{projectID, triggerID}` into a min-heap ordered by `(createTime, uri)`.
   * Triggered builds retain only the **latest `N` succeeded runs** (`--cloudbuild-runs`, default `3`).
   * Triggerless manual/ad-hoc builds (`buildTriggerId == ""`) are capped at `maxTriggerlessCloudBuildRuns = 5` per project, increment `cbTriggerless[projectID]`, and emit `CLOUDBUILD_STEP_REF` edges from `//cloudresourcemanager.googleapis.com/projects/<proj>` (causing [`maybeAddInScopeProjectResource`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L822-L842) to materialize the Project resource with `attributes.triggerless_builds`).
3. **Step & Artifact Scanning ([`extractCloudBuildPayloadRefs`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L332-L350)):** Scans `steps[].name`, `entrypoint`, `script`, `args` (including space-joined `args` prefixed with `entrypoint` or `gcloud` when the step image contains `gcloud` or `cloud-sdk`), `images[]`, and `artifacts.objects.location` via `ExtractSanitizedRefs`:
   * Extracts Artifact Registry repos, GCR projects, GCS buckets, Secret Manager refs, `--project=<id>`, `--cluster=<name>`, and `gcloud run deploy <svc>`.
   * **Step-Scoped Cluster Attribution ([`scopeStepClusterRefs`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L377-L388)):** Rewrites `--cluster=<name>` to `--cluster=<p1,p2>/<name>` whenever the same build step names `--project` targets, so bare cluster names resolve strictly within those target projects.
   * Resolves `--cluster` and `run-deploy:` against unique matching in-scope GKE Clusters or Cloud Run Services (scoped to explicit `--project` targets when present).
4. **Out-of-Scope Deployment Target Hints:** References to projects outside the scanned scopes (via `--project`, `gcr.io/<proj>`, or cross-project URIs) synthesize external `cloudresourcemanager.googleapis.com/Project` stubs, emit `CLOUDBUILD_STEP_REF` edges, and populate `out_of_scope_targets` (`source_kind: "cloudbuild_deploy_flag"`). Built-in public builder mirrors (`13` namespaces such as `cloud-builders`, `google-containers`, `distroless`, `gke-release`; [`edges.go#L43-L57`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L43-L57)) and PSA tenant projects are automatically excluded.

---

## GKE Resolution ([`internal/extract/gke.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/gke.go))

Stage 1 retains **7** Kubernetes asset types (non-system namespaces only) and sets `parent_uri` to their owning GKE cluster URI:

* **Workloads (5):** `apps.k8s.io/Deployment`, `apps.k8s.io/StatefulSet`, `apps.k8s.io/DaemonSet`, `batch.k8s.io/CronJob`, `batch.k8s.io/Job`
* **Networking (2):** `k8s.io/Service`, `networking.k8s.io/Ingress`

[`resolveGKE()`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/gke.go#L501-L507) links the complete Kubernetes traffic and identity stack across four deterministic joins:

```mermaid
flowchart LR
    FR["ForwardingRule / GlobalForwardingRule"] -- "K8S_NEG_BACKEND (via Proxy -> UrlMap -> BackendService -> NEG)" --> SVC["k8s.io/Service"]
    FR -- "K8S_INGRESS_BACKEND (L4 IP match)" --> SVC
    FR -. "K8S_INGRESS_BACKEND (detail: ingress, if no resolved Service)" .-> ING["networking.k8s.io/Ingress"]
    ING -- "K8S_INGRESS_BACKEND (host + path)" --> SVC
    SVC -- "K8S_SERVICE_SELECTOR (non-empty label match)" --> WL["K8s Workload (Deployment / StatefulSet / DaemonSet / CronJob / Job)"]
    WL -- "WORKLOAD_IDENTITY (iam.gke.io/gcp-service-account)" --> GSA["GCP ServiceAccount"]
```

1. **ConfigMap Reference Folding:** Suppressed `k8s.io/ConfigMap` `data` maps are scanned in memory with `ExtractSanitizedRefs`. Workloads referencing ConfigMaps via `envFrom.configMapRef`, `valueFrom.configMapKeyRef`, or `volumes[].configMap` inherit those sanitized env and secret references (scanning both `containers[]` and `initContainers[]` via [`extractContainerAndInitRefs`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L237-L249)).
2. **Workload Identity (`WORKLOAD_IDENTITY`):** Suppressed `k8s.io/ServiceAccount` annotations (`iam.gke.io/gcp-service-account`) map `(clusterURI, namespace, serviceAccountName)` (defaulting empty `serviceAccountName` to `"default"`) to the GCP Service Account email, setting `attributes.service_account` and emitting `WORKLOAD_IDENTITY` (`detail: "ksa:<ns>/<ksa>"`). Cross-project GSAs synthesize out-of-scope project stubs (`source_kind: "iam_cross_project"`), and in-scope GSAs absent from CAI are materialized on demand via [`ensureInScopeServiceAccount`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/gke.go#L555-L556) ([`edges.go#L1623-L1639`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1623-L1639)).
3. **`k8s.io/Service` Resolution (`K8S_SERVICE_SELECTOR`):**
   * Parses the `cloud.google.com/neg-status` JSON annotation (`network_endpoint_groups: {port: negName}`) and extracts `status.loadBalancer.ingress[].ip` into `attributes.load_balancer_ips`.
   * Matches `spec.selector` against pod template labels on workloads in the same cluster and namespace. **Explicitly requires a non-empty selector** so headless or `ExternalName` Services never match every workload in the namespace.
4. **`Ingress` & `ForwardingRule` Chains (`K8S_INGRESS_BACKEND`, `K8S_NEG_BACKEND`):**
   * Extracts `spec.tls[].hosts`, `spec.rules[].host`, `http.paths[].path`, `defaultBackend`/`backend`, and `ingress.kubernetes.io/{,https-}forwarding-rule` annotations, populating `ingress_hosts` and `ingress_paths` on both the Ingress and linked ForwardingRules.
   * `traceForwardingRule` walks suppressed intermediates (`ForwardingRule -> Target{Http,Https,Grpc,Tcp,Ssl}Proxy -> UrlMap -> BackendService -> NEG`), resolving GKE NEGs by `(project, negName)` (`K8S_NEG_BACKEND`, `detail: "<paths> port:<p>"`) and L4 Service IPs (`K8S_INGRESS_BACKEND`, `detail: "L4:<ip>"`), while propagating `tls: true` for HTTPS/SSL proxies. If a ForwardingRule matches an Ingress by annotation that has no resolved `k8s.io/Service` backends and `len(linkedSvcs) == 0`, [`linkAndCollectForwardingRuleIngresses`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/gke.go#L790-L792) falls back to emitting `K8S_INGRESS_BACKEND` (`detail: "ingress"`) directly to the Ingress.

---

## Network, PSA/PSC, Retained Metadata, Absorbed Bridges & IAM Resolution

Implemented in [`internal/extract/edges.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go) (with per-asset metadata extraction in [`internal/extract/cai_metadata.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go)), Phase 3 and Phase 6 resolve networking topology, retained structural metadata, absorbed resource bridges, sanitized references, and IAM relationships:

### VPC Peerings vs. PSA / PSC Connectivity

* **Active VPC Peerings (`indexVPCPeerings`):** Inspects `ACTIVE` peerings on `compute.googleapis.com/Network`.
  * **PSA Peerings (`PSA_PEERING`):** Peerings whose target project matches `^p[0-9a-f]{10,}-tp$` ([`IsPSATenantProject`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/sanitize.go#L198-L200)) or whose peering name contains `servicenetworking` record `psaTenants[vpcURI]`. PSA-managed services (`sqladmin/Instance`, `alloydb/Cluster`, `redis/Instance`, `memcache/Instance`, `file/Instance`) receive `PSA_PEERING` edges from their consumer VPC with `detail: "servicenetworking-googleapis-com (<tenants>)"` when tenant projects are recorded (plus attribute `psa_tenant_project`), or `"servicenetworking-googleapis-com"` otherwise ([`edges.go:453-463`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L453-L463)).
  * **Standard VPC Peerings (`VPC_PEERING`):** In-scope VPC pairs emit a single canonically ordered edge (`src < dst`, `detail: <peeringName>`); out-of-scope peer projects emit an edge to an external project stub.
  * **PSC Redis Clusters:** `redis.googleapis.com/Cluster` emits `CONFIG_REF` (`detail: "psc_network"`) from its consumer VPC ([`edges.go#L416-L418`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L416-L418)).

### Private IPv4 & Serverless HTTP Matching

* **Private IPv4 Matching (`parsePrivateIPv4`, `matchPrivateIP`):** Recognizes RFC 1918 (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`) and CGNAT (`100.64.0.0/10`) addresses. Indexes private IPs of Compute Instances, internal ForwardingRules, Cloud SQL, AlloyDB (folded from absorbed `alloydb.googleapis.com/Instance`), Redis Instance/Cluster, Memcache, and Filestore by `(networkURI, ip)`. Env vars, ConfigMaps, and Datastream CDC profiles resolve private IPs across the source asset's VPC and directly peered VPCs (`reachableNetworks`)—emitting an edge **only when unambiguous (`len(matches) == 1`)**.
* **Cloud Run / Cloud Functions HTTP Matching (`indexCloudRunHosts`, `resolveHTTPTarget`, `resolveRunAppHost`, `resolveGoogleAPIsResourceURI`):** Indexes sanitized URLs, hostnames, and short service names for retained `run.googleapis.com/Service` and `cloudfunctions.googleapis.com/CloudFunction` assets. Matches exact URLs, `*.run.app` hosts (both v1 `<service>-<hash>-<region>.a.run.app` via `runAppHostRe` and v2 `<service>-<projectNumber>.<region>.run.app` via `runAppV2HostRe`, [`edges.go#L39-L40`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L39-L40), [`#L623-L709`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L623-L709)), `*.cloudfunctions.net/<fnName>`, and `.googleapis.com/` URLs (normalizing Cloud Run v1 namespace Job URIs and Dataform repository subresource URIs via [`resolveGoogleAPIsResourceURI`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L768-L776)) across Pub/Sub push endpoints, Cloud Tasks, Cloud Scheduler, Dialogflow webhooks, BigQuery remote functions, and env vars.
* **Non-GKE Load Balancer & ForwardingRule Targets ([`resolveLoadBalancerNonGKEBackends`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L810-L829)):** Emits direct `ForwardingRule -> target` `CONFIG_REF` (`detail: "forwarding_rule.target"`, [`edges.go#L815-L823`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L815-L823)) for retained non-LB targets such as `TargetVpnGateway`, and resolves `BackendBucket` -> GCS Bucket, Serverless NEGs (Cloud Run, Cloud Functions, App Engine), PSC NEGs (`pscTargetService`), and MIG / InstanceGroup backends into `CONFIG_REF` edges.

### Retained Structural Metadata Extractors (`45` Asset Types)

During CAI ingestion, `extractRetainedMetadata` and its **`45` `retainedMetadataExtractors`** ([`internal/extract/cai_metadata.go:49-113`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L49-L113)) populate `parent_uri` chains, private IPs, and inbound/outbound structural `CONFIG_REF` edges:

* **CMEK & Database Replication:** Any retained asset carrying `kms_key_uri` emits `CONFIG_REF` (`cmek`); Cloud SQL instances with `masterInstanceName` emit `replica_of`.
* **Compute, Serverless & Workflows:** Cloud Run `Service`, `Job` ([`cai_metadata.go#L376-L398`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L376-L398), supporting both v2 `template` and v1 `spec.template` containers, Cloud SQL annotations, and `vpc_connector`), and `WorkerPool` ([`cai_metadata.go#L400-L403`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L400-L403)), App Engine `Service`, Cloud Functions (`event_trigger` for Pub/Sub, Storage, and Firestore `/databases/` triggers truncated before `/documents/`, [`cai_metadata.go#L428-L454`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L428-L454); plus `vpc_connector`), and `workflows.googleapis.com/Workflow` ([`cai_metadata.go#L574-L708`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L574-L708), scanning `sourceContents` for sanitized refs plus `workflow.run_job`, `workflow.run_service`, `workflow.dataform`, and `workflow.bigquery` targets).
* **Eventing, Queues & Schedules:** Pub/Sub Subscriptions (`subscription` inbound from Topic, plus `pubsub.push`, `pubsub.bigquery_sink`, `pubsub.gcs_sink`, `dead_letter`), Eventarc Triggers (`eventarc.transport`, `eventarc.bucket`, `eventarc.destination` to Cloud Run/Functions/Workflows/GKE), Cloud Tasks (`cloudtasks.http`, `cloudtasks.appengine`), and Cloud Scheduler (`scheduler.pubsub`, `scheduler.http`).
* **Data Pipelines, Analytics & AI:** Storage Transfer (`transfer.source`/`sink`/`notification`), BigQuery Data Transfer (`bqdt.destination`/`notification`), BigQuery Connections (`bqconnection.cloudsql`/`spanner`), Datastream (`datastream.source`/`dest`/`bigquery`), Dataproc Cluster/Batch & Metastore (`dataproc.*`, `metastore.artifacts`), Cloud Composer (`composer.gke`, `composer.dags`, env/secret refs), `dataform.googleapis.com/Repository` ([`cai_metadata.go#L710-L730`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L710-L730), `gitRemoteSettings` secret refs, `dataform.default_schema`, and `--project=<default_database>` fallback when `default_schema` is empty), Discovery Engine & DataStore (`discovery.datastore`, `discovery.source`), Dialogflow (`dialogflow.webhook`), and Vertex AI ReasoningEngine (sanitized `env` and `secretEnv` refs).
* **Networking & Identity:** VPC peerings, Subnetwork/Instance/Cluster/Router/Interconnect/ServiceAttachment parents, `NetworkAttachment` (`subnetworks[0]` -> `subnet` fallback to `subnetwork` in [`project_attrs.go#L332-L340`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/project_attrs.go#L332-L340), subnet/VPC `parent_uri` in [`cai_metadata.go#L217-L219`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L217-L219)), `TargetVpnGateway` ([`cai_metadata.go#L145-L150`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L145-L150), VPC parent and inbound `forwarding_rule.target` from `forwardingRules[]`), `Router` ([`cai_metadata.go#L200-L207`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L200-L207), VPC parent and outbound `vpn_tunnel` / `router.interconnect`), `InterconnectAttachment` ([`cai_metadata.go#L209-L211`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_metadata.go#L209-L211), inbound `router.interconnect`), `ServiceAttachment` (`psc.target`), plus ServiceAccount `email`/`uniqueId` indexing and KMS `CryptoKey` `key_count` folding.

### Absorbed Bridge & Sanitized Ref Resolution

Suppressed intermediate resources are stored in `absorbed` and transparently bridged into direct `CONFIG_REF` edges ([`internal/extract/edges.go:1012-1138`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1012-L1138)):

| Absorbed Resource / Folded Source | Emitted Direct Edge (`CONFIG_REF`) | `detail` |
| :--- | :--- | :--- |
| `compute.googleapis.com/VpnTunnel` | `Cloud Router -> VpnGateway` and `VpnGateway -> peerVpnGateway` ([`edges.go:1026-1032`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1026-L1032)) | `vpn_tunnel` |
| `networkconnectivity.googleapis.com/Spoke` | `NCC Hub -> linked VPC / VpnGateway / InterconnectAttachment` | `ncc_spoke` |
| `aiplatform.googleapis.com/FeatureView` | `BigQuery Dataset -> FeatureOnlineStore` | `feature_sync` |
| `analyticshub.googleapis.com/Listing` | `BigQuery Dataset -> DataExchange` | `analytics_hub_listing` |
| `dataplex.googleapis.com/Asset` | `Dataplex Lake -> resourceSpec.name` | `dataplex_asset` |
| `datastream.googleapis.com/ConnectionProfile` & `PrivateConnection` | `Datastream Stream -> GCS Bucket` and `Private-IP DB -> Datastream Stream` *(matched via `PrivateConnection` VPC)* | `datastream.gcs`, `datastream.cdc:<ip>` |
| `alloydb.googleapis.com/Instance` | Folds `private_ip` onto parent `AlloyDB Cluster` for private-IP resolution | *(attribute folding)* |
| Folded BigQuery external URIs (`Table` / `Routine` / `Model`) | `GCS Bucket -> BigQuery Dataset`, `BigQuery Dataset -> Run/Fn`, `BigQuery Dataset -> BQ Connection` | `biglake`, `bq_remote_fn`, `bq_external` |

During env/config ref resolution (`resolveEnvAndSecretRefs`, [`edges.go#L1140-L1225`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1140-L1225)), [`resolveAIP122ConfigRef`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1215-L1225) inverts references pointing to Pub/Sub subscriptions (`//pubsub.googleapis.com/.../subscriptions/...`) into inbound `subscription -> source` edges (`detail: "pubsub_subscription"`), and [`shortRefDetail`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1759-L1769) formats Artifact Registry edge details concisely as `<loc>-docker.pkg.dev/<proj>/<repo>`.

### IAM Binding Resolution (`resolveIAMBindings`)

Stage 1 processes `serviceAccount:<email>` bindings (excluding GKE Workload Identity Federation pool principals containing `[`) with strict anti-noise heuristics ([`internal/extract/edges.go:1361-1509`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1361-L1509)):

1. **CEL Condition-Pinned Ancestor Bindings (`Organization`, `Folder`, `Project`):** When an ancestor binding carries a CEL condition, [`resolveSingleIAMBindingMember`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1375-L1383) extracts `resource.name == "..."` / `.startsWith("...")` matches and sanitized refs, truncates `/versions/...` on Secret Manager secrets and `/tables/...` on BigQuery datasets via [`normalizeConditionPinnedURI`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1469-L1482), emits `IAM_RESOURCE_BINDING` (`heuristic: false`) for matched in-scope assets, and **returns early without heuristic fallback** whenever `pinnedURIs` are found or `conditionExpr` references `"resource.name"`.
2. **Broad Ancestor Roles -> `ProjectCapabilities`:** `roles/owner`, `roles/editor`, `roles/viewer`, and `roles/browser` bound on an Organization, Folder, or Project are **never** expanded into noisy edges—they are folded into `FactResource.ProjectCapabilities` on the Service Account.
3. **`roles/iam.workloadIdentityUser`:** Skipped in-stream (already captured cleanly via `WORKLOAD_IDENTITY`).
4. **Direct Resource-Level Bindings:** Policies attached directly to a retained resource (Bucket, Dataset, Topic, Secret, Cloud Run Service, etc.) emit `IAM_RESOURCE_BINDING` (`SA -> resource`, `detail: <role>`, `heuristic: false`).
5. **Non-Default Target Indexing & Single-Target 22-Service Heuristic ([`indexCandidateTargetsByProjType`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1349-L1359), `serviceRoleTargetTypes` [`edges.go:66-92`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L66-L92)):** Indexes only active, non-default assets (`!a.suppressed && !isCandidateDefaultAsset(a)`). For non-default Service Accounts granted a service-specific project-level role across **22** role prefixes (`roles/cloudsql.`, `roles/alloydb.`, `roles/spanner.`, `roles/datastore.`, `roles/firestore.`, `roles/bigtable.`, `roles/redis.`, `roles/memcache.`, `roles/file.`, `roles/storage.`, `roles/bigquery.`, `roles/pubsub.`, `roles/cloudtasks.`, `roles/workflows.`, `roles/secretmanager.`, `roles/artifactregistry.`, `roles/cloudkms.`, `roles/run.`, `roles/cloudfunctions.`, `roles/discoveryengine.`, `roles/dialogflow.`, `roles/documentai.`), an `IAM_RESOURCE_BINDING` edge is emitted **if and only if exactly 1** non-default active resource of that target type exists in the project, marked with **`heuristic: true`** ([`edges.go:1413`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1413), [`1453`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1453), [`1464`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1464)). Absent non-default in-scope Service Accounts are materialized on demand via [`ensureInScopeServiceAccount`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1623-L1639) (whereas absent default SAs are skipped; [`edges.go:1447-1460`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1447-L1460)).

---

## Phase 7: Concurrent 7-Day Enrichers ([`internal/extract/enrichers.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go))

All three enrichers fetch data in parallel via `errgroup.WithContext` over a `7`-day lookback window anchored to `ReadTime` (`enrichmentLookback = 7 * 24h`, [`enrichers.go#L249-L304`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L249-L304)). Each per-project fan-out bounds concurrency to `maxEnrichWorkers = 8`, sorts its collected records deterministically, applies Dataflow links first (running a **follow-up Cloud Monitoring pass** via [`unmonitoredDataflowProjects`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1541-L1554) for any project with active Dataflow jobs not yet queried by Monitoring; [`enrichers.go#L287-L296`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L287-L296)), and applies BigQuery and Monitoring mutations sequentially on the main goroutine.

### 1. Cloud Monitoring Enricher (`monitoring`)

[`monitoringCandidateProjects`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1515-L1539) selects non-PSA projects that have at least one non-default active asset, **plus** projects with `aiplatform.googleapis.com` or `dataflow.googleapis.com` enabled, **plus** explicit `projects/...` scopes whose `cai_resource` scan did not degrade (`!hasDegradedCAIResource`, [`enrichers.go#L1501-L1510`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1501-L1510)), filtered by `isServiceMaybeEnabled(..., "monitoring.googleapis.com")`. Time series are aggregated with `ALIGN_SUM` / `REDUCE_SUM` on an `86400s` (daily) alignment period:

* **`consumed_api` Traffic (`serviceruntime.googleapis.com/api/request_count`):**
  * Grouped by `resource.labels.project_id`, `resource.labels.service`, `resource.labels.credential_id`, and `resource.labels.method`.
  * **Read-Only Discovery Filtering & `22` Data-Plane Read Allowlist ([`IsReadOnlyDiscoveryMethod`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L186-L202), [`dataPlaneReadMethods`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L94-L109)):** Excludes control-plane discovery/refresh methods (`get*`, `list*`, `aggregatedlist*`, `batchget*`, `*testiampermissions`, `watch*`, `poll*`) so Terraform refreshes and monitoring scrapers do not create false runtime dependencies, while **explicitly retaining `22` data-plane read methods** via `isDataPlaneReadMethod` so real runtime reads are never filtered out:
    * **Cloud Storage (5):** `objects.get`, `objects.list`, `getobject`, `readobject`, `listobjects`
    * **Firestore (6):** `listen`, `batchgetdocuments`, `getdocument`, `listdocuments`, `runquery`, `runaggregationquery`
    * **Datastore (1):** `lookup`
    * **Bigtable & BigQuery Storage (1):** `readrows`
    * **Spanner (4):** `read`, `streamingread`, `executesql`, `executestreamingsql`
    * **BigQuery (3):** `getqueryresults`, `tabledata.list`, `tabledataservice.list`
    * **Pub/Sub (2):** `pull`, `streamingpull`
  * **6 Companion API Aliases (`companionAPIHostMap`):** Maps `storage-component` / `storage-api` -> `storage.googleapis.com`, `bigquerystorage` / `bigquerymigration` -> `bigquery.googleapis.com`, `containerfilesystem` -> `container.googleapis.com`, and `bigtable` -> `bigtableadmin.googleapis.com`.
  * **Exclusion Lists:** Drops all **16** `suppressedPlumbingServices` and **10** `transversalControlAPIs` (`modelarmor`, `cloudtrace`, `logging`, `monitoring`, `secretmanager`, `cloudkms`, `dlp`, `artifactregistry`, `cloudbuild`, `clouddeploy` `.googleapis.com`).
  * **Caller Attribution & Heuristic Flag ([`resolveMonitoringSource`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1301-L1308) -> [`resolvePrincipalSource`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L566-L575)):** Resolves `serviceaccount:<uniqueId>` callers to their unique workload when `len(wls) == 1`, and falls back to the unsuppressed Service Account URI for **both `0` and `> 1` workloads**. Emits `MONITORING_TRAFFIC` (`detail: "<host> (<N> reqs/7d)"`, **`heuristic: true`**, [`emitConsumedAPIEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1310-L1331), [`line 1329`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1329)) when `indexCandidateTargetsByProjType` yields **exactly 1** non-default active target resource in the project for any of the **17** `consumedAPITargetTypes`.
* **Vertex AI `PublisherModel` Metrics** *(gated on `aiplatform.googleapis.com` enabled)*:
  * Queries `aiplatform.googleapis.com/publisher/online_serving/model_invocation_count` and (when invocations `> 0`) `aiplatform.googleapis.com/publisher/online_serving/consumed_token_throughput`, grouped by `project_id`, `location`, `publisher`, `model_user_id`, and `metric.labels.request_type`, silently ignoring gRPC `NotFound` / `InvalidArgument` via [`isGRPCNotFoundOrInvalidArg`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1089) ([`lines 1448-1454`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1448-L1454)).
  * [`aggregatePublisherModels`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1197-L1234) and [`materializePublisherModels`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1162-L1195) deduplicate across locations by `(project, publisher, model)`—selecting `"global"` if present or the lexicographically first location (`canonicalPublisherLocation`) for the canonical URI `//aiplatform.googleapis.com/projects/<proj>/locations/<loc>/publishers/<pub>/models/<model>`, summing `invocations`, OR-ing `dedicated_throughput`, and recording comma-joined `attributes.locations` when observed in `> 1` location.
  * Attributes GenAI `consumed_api` SA calls matching [`isGenAIInferenceMethod`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1277-L1288) (`generateContent`, `embedContent`, `predict`, `rawpredict`, `streamrawpredict`) via `resolveMonitoringSource` to the project's `PublisherModel` via `MONITORING_TRAFFIC` (**`heuristic: true`**, [`emitPublisherModelEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1333-L1353), [`line 1351`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1351)) when a single `PublisherModel` exists in that project and no non-SA GenAI calls occurred.

### 2. BigQuery Job Lineage Enricher (`bq_jobs`)

Runs across all discovered non-PSA projects where `bigquery.googleapis.com` is enabled:

* Calls the metadata-only REST API `bigquery.jobs.list` ([`listBigQueryJobsPage`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L448-L466)) with `AllUsers(true)`, **`StateFilter("done")`**, `Projection("full")`, `MinCreationTime(readTime - 7d)`, **`MaxCreationTime(readTime)`** when `readTime` is pinned ([`enrichers.go#L330-L332`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L330-L332)), `MaxResults(1000)`, and a strict partial `Fields` selector—incurring **USD 0 BigQuery SQL slot cost** (never executes SQL or `INFORMATION_SCHEMA` queries).
* Capped at `maxBQJobPages = 20` pages (`20,000` jobs/project); hitting the cap records `TRUNCATING_CAP` in `coverage_ledger` and retains all jobs collected so far.
* [`recordBQJob`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L468-L494) skips failed jobs (`job.Status.ErrorResult != nil`) and extracts `statistics.query.referencedTables`, `configuration.query.destinationTable`, `configuration.load.destinationTable`, and `configuration.copy` source/destination tables.
* Filters out hidden/temporary artifacts: datasets prefixed with `_`, tables prefixed with `_script`, and anonymous temp tables matching `^anon[0-9a-f]{32,}$` ([`anonTableRe`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L45)).
* Emits two `BQ_LINEAGE` edge patterns:
  * **Dataset-to-Dataset ELT (`detail: "sql_elt"`):** `referencedDataset -> destinationDataset` whenever they differ (`heuristic: false`).
  * **Principal-to-Dataset (`detail: "bq_job"`):** Resolves `principal_subject` (`serviceAccount:<email>`) or `user_email` via [`resolvePrincipalSource`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L566-L575) to the unique workload (`len(wls) == 1`, `heuristic: false`) or the unsuppressed Service Account (`0` workloads -> `heuristic: false`; `> 1` shared workloads -> **`heuristic: true`**, [`enrichers.go:572`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L572)) -> touched Dataset.

### 3. Active Dataflow Enricher (`dataflow_jobs`)

Runs across all discovered non-PSA projects where `dataflow.googleapis.com` is enabled:

* Lists active streaming/batch pipelines across all locations (`Projects.Locations.Jobs.List(proj, "-").Filter("ACTIVE")`) and retrieves each job with `Jobs.Get(proj, loc, id).View("JOB_VIEW_DESCRIPTION")`, defaulting an empty `summary.Location` to `"us-central1"` and silently skipping HTTP `404` ([`isHTTPNotFound`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L664-L691)) if a job terminates before `Jobs.Get`.
* [`extractDataflowJobLink`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L703-L720) scans `environment.tempStoragePrefix`, `environment.dataset`, `pipelineDescription.displayData`, and `originalPipelineTransform[].displayData` (`strValue` and `url`) via [`addExtractedRefs`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/refs.go#L400-L411), collecting both `resourceURIs` (`envRefs`) and `secretRefs`.
* [`applyDataflowLinks`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L756-L773) materializes `dataflow.googleapis.com/Job` (`job_type`, `state`, `service_account`, `vpc`, `subnet`, `parent_uri`), emits `service_account` links, calls [`recordSharedVPCHost`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L764), emits `CONFIG_REF` edges for `resourceURIs`, and **retains `secretRefs`**—truncating `/versions/` and emitting `CONFIG_REF` (`detail: "secret_ref"`) edges ([`enrichers.go#L768-L771`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L768-L771)).

---

## Complete `FactEdgeKind` Reference (12 Values) & `heuristic` Flag

Every edge in `facts.json` is classified by one of **12** `FactEdgeKind` constants ([`internal/extract/schema.go:23-36`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L23-L36)) and carries an optional `heuristic` boolean ([`FactEdge.Heuristic`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L108-L117), `json:"heuristic,omitempty"`):

| `FactEdgeKind` | Direction (`from_uri -> to_uri`) | Typical `detail` Format | `heuristic: true`? | Producer Phase |
| :--- | :--- | :--- | :--- | :--- |
| `CONFIG_REF` | Source resource -> referenced resource *(or inverted for inbound triggers like `Topic -> Subscription` / `pubsub_subscription`)* | `cmek`, `vpc_connector`, `subscription`, `pubsub_subscription`, `secret_ref`, `service_account`, `shared_vpc`, `psc_network`, `forwarding_rule.target`, `vpn_tunnel`, `router.interconnect`, `ncc_spoke`, `biglake`, `bq_remote_fn`, `datastream.cdc:<ip>`, `<loc>-docker.pkg.dev/<proj>/<repo>`, private IP, `gs://<bucket>`, etc. | Never | Phase 3, Phase 6 & Phase 7 (Dataflow) |
| `K8S_INGRESS_BACKEND` | `Ingress` or `ForwardingRule` -> `k8s.io/Service` *(or `ForwardingRule -> Ingress` fallback)* | `<host><path>` (or `/*`), `L4:<ip>`, or `ingress` | Never | Phase 4 (GKE) |
| `K8S_NEG_BACKEND` | `ForwardingRule` -> `k8s.io/Service` (via Proxy -> UrlMap -> BackendService -> NEG) | `<paths> port:<port>` or `neg` | Never | Phase 4 (GKE) |
| `K8S_SERVICE_SELECTOR` | `k8s.io/Service` -> K8s Workload | Sorted selector `k1=v1,k2=v2` | Never | Phase 4 (GKE) |
| `WORKLOAD_IDENTITY` | K8s Workload -> GCP `ServiceAccount` *(or out-of-scope project stub)* | `ksa:<namespace>/<ksa>` *(or `ksa:<ns>/<ksa>-><email>`)* | Never | Phase 4 (GKE) |
| `CLOUDBUILD_TRIGGER_REPO` | External GitHub/GitLab/Bitbucket `Repository` -> `BuildTrigger` | `push:<branch>`, `tag:<tag>`, `pr:<branch>`, or `sourceToBuild.ref` | Never | Phase 5 (Cloud Build) |
| `CLOUDBUILD_STEP_REF` | `BuildTrigger` *(or Project for triggerless builds)* -> target repo / bucket / secret / cluster / Cloud Run / out-of-scope project | `--project=<id>`, `--cluster=<name>`, `run-deploy:<svc>`, `secret_ref`, `gcr.io/<proj>`, `<loc>-docker.pkg.dev/<proj>/<repo>` | Never | Phase 5 (Cloud Build) |
| `IAM_RESOURCE_BINDING` | `ServiceAccount` *(or out-of-scope project stub)* -> target resource | IAM role (e.g., `roles/storage.objectAdmin`, `roles/cloudsql.client`) | Single-target 22-service project bindings only ([`edges.go:1413`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1413), [`1453`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1453), [`1464`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/edges.go#L1464)) | Phase 6 (IAM) |
| `PSA_PEERING` | Consumer `VPC Network` -> PSA-managed service (`Cloud SQL`, `AlloyDB`, `Redis`, `Memcache`, `Filestore`) | `servicenetworking-googleapis-com (<tenant_project>)` or `servicenetworking-googleapis-com` | Never | Phase 3 (VPC/PSA) |
| `VPC_PEERING` | Lexicographically smaller `VPC Network` -> peer `VPC Network` *(or out-of-scope stub)* | Peering name | Never | Phase 3 (VPC/PSA) |
| `BQ_LINEAGE` | Source `Dataset` -> dest `Dataset`, or Workload/SA -> `Dataset` | `sql_elt` or `bq_job` | Shared-SA (`> 1` workloads) `bq_job` edges only ([`enrichers.go:553-575`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L553-L575)) | Phase 7 (BigQuery) |
| `MONITORING_TRAFFIC` | Workload or `ServiceAccount` -> single-target service resource or `PublisherModel` | `<service_host> (<N> reqs/7d)` | **Always** ([`enrichers.go:1329`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1329), [`1351`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/enrichers.go#L1351)) | Phase 7 (Monitoring) |

### Structural-Wins Deduplication Merge (`putEdge`)

`FactEdge.Heuristic` marks correlation-derived edges (single-instance project target joins, shared-SA attribution, and Cloud Monitoring traffic) that may back `INFERRED` diagram edges in Stage 2 but **never** `VERIFIED` ones (see [Stage 2 — Conservation & Directed-Walk Provenance](synthesis.md#stage-2c-deterministic-conservation-provenance-gate)). When the same `EdgeID` is emitted multiple times during extraction, [`putEdge`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai.go#L412-L423) merges duplicates with:

```go
st.edges[i].Heuristic = st.edges[i].Heuristic && e.Heuristic
```

so a direct structural edge (`Heuristic: false`) always overrides a heuristic duplicate (`Heuristic: true`).

---

## Complete `CoverageState` Reference (6 Values)

Every API scope queried during extraction—plus Phase 8 edge closure—is logged in `coverage_ledger` with one of **6** `CoverageState` constants ([`internal/extract/schema.go:42-49`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L42-L49)):

| `CoverageState` | Meaning | Trigger Condition | `extract` CLI Behavior |
| :--- | :--- | :--- | :--- |
| `OK` | Complete discovery for `(scope, source)`. | All pages succeeded without truncation or errors. | No warning printed. |
| `IAM_DENIED` | Caller lacked target IAM permission on this scope/source. | `IAM_PERMISSION_DENIED`, gRPC `PermissionDenied`, or HTTP `403`. | Printed under `Coverage warnings` on `stderr` (even with `-q`); exit `0`. |
| `VPC_SC_BLOCKED` | Blocked by a VPC Service Controls perimeter. | `VPC_SERVICE_CONTROLS`, `SECURITY_POLICY_VIOLATED`, or `vpcServiceControlsUniqueIdentifier`. | Printed under `Coverage warnings` on `stderr`; exit `0`. |
| `SERVICE_DISABLED` | API disabled on a distinct target child project, or an optional enricher API disabled in a single-project scan where target == caller quota project. | `SERVICE_DISABLED` / `BILLING_DISABLED` whose `consumer` matches a distinct target child project, **or** `SERVICE_DISABLED` for `optionalEnricherServices` (`bigquery.googleapis.com`, `dataflow.googleapis.com`, `monitoring.googleapis.com`) when target == caller quota project ([`client.go:308-318`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/client.go#L308-L318)). | Printed under `Coverage warnings` on `stderr`; exit `0`. |
| `TRUNCATING_CAP` | Safety pagination cap reached before exhausting records. | BigQuery `jobs.list` hit `maxBQJobPages = 20` (`20,000` jobs) within the 7-day window. | Printed under `Coverage warnings` on `stderr`; exit `0`. |
| `DANGLING_EDGES_DROPPED` | Residual edges referencing resources absent from `resources[]` were dropped during edge closure. | [`filterFactEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L799-L820) dropped `> 0` dangling edges after on-demand in-scope project materialization; logged under `Scope: "facts"`, `Source: "edge_closure"`. | Printed under `Coverage warnings` on `stderr` by [`writeDegradedCoverage`](https://github.com/arrase/gcp-arch/blob/main/cmd/gcp-arch/extract.go#L113-L134) (even with `-q`); exit `0`. |

### On-Demand Project Materialization & Edge Closure (`filterFactEdges`)

Before writing `facts.json`, [`filterFactEdges`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L799-L820) enforces strict edge closure so every emitted edge endpoint exists in `resources[]`:

1. For each edge's `FromURI` and `ToURI`, [`maybeAddInScopeProjectResource`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L822-L842) checks whether a missing `//cloudresourcemanager.googleapis.com/projects/<proj>` endpoint belongs to `inScopeProjects` (for example, triggerless Cloud Build runs or project-level references) and materializes a `cloudresourcemanager.googleapis.com/Project` node on demand (attaching `attributes.triggerless_builds` when `cbTriggerless[proj] > 0`).
2. Any edge whose endpoint still does not exist in `resources[]` is dropped, and a single `DANGLING_EDGES_DROPPED` (`CoverageDanglingEdges`) entry is appended to `coverage_ledger` (`Scope: "facts"`, `Source: "edge_closure"`).

---

## AIP-122 Canonicalization & `facts.json` `v3` Schema

### AIP-122 Normalization (`CanonicalizeAIP122`)

Because GCP APIs emit inconsistent resource identifiers (full REST `selfLink` URLs, `www.googleapis.com/<svc>/v1/...`, regional `us-central1-aiplatform.googleapis.com`, `gs://bucket`, numeric project IDs, and bare relative `projects/...` paths), every resource URI and edge endpoint passes through `CanonicalizeAIP122` / `CanonicalizeAIP122WithService` ([`internal/extract/canonical.go`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go)):

| Input Format | Canonical AIP-122 Output |
| :--- | :--- |
| `https://www.googleapis.com/compute/v1/projects/100200300401/locations/europe-southwest1/subnetworks/app` | `//compute.googleapis.com/projects/acme-cicd/regions/europe-southwest1/subnetworks/app` |
| `https://europe-southwest1-run.googleapis.com/v2/projects/100200300401/locations/europe-southwest1/services/api` | `//run.googleapis.com/projects/acme-cicd/locations/europe-southwest1/services/api` |
| `https://www.googleapis.com/sql/v1beta4/projects/100200300401/instances/sonarqube` | `//sqladmin.googleapis.com/projects/acme-cicd/instances/sonarqube` |
| `gs://acme-tfstate/prod/default.tfstate` | `//storage.googleapis.com/acme-tfstate` |
| `//container.googleapis.com/projects/acme-cicd/zones/europe-southwest1-a/clusters/ops` | `//container.googleapis.com/projects/acme-cicd/locations/europe-southwest1-a/clusters/ops` |
| `projects/100200300401/topics/events` | `//pubsub.googleapis.com/projects/acme-cicd/topics/events` |

Key normalization rules:

* Preserves `bq://` URIs verbatim ([`canonical.go#L42-L44`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L42-L44)); strips query strings (`?...`), fragments (`#...`), trailing slashes, leading `/download/` and `/upload/` REST path prefixes ([`canonical.go#L117-L119`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L117-L119), [`#L128-L130`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L128-L130)), regional/multi-regional host prefixes (`<region>-`, `global-`, `us-`, `eu-`, `asia-`, [`canonical.go#L10`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L10)), API version path segments (`alpha`, `beta`, `v1`, `v1beta1`, `v2alpha1`, `v1p1beta1`, etc., [`canonical.go#L11`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L11)), and AIP-136 `:verb` custom method suffixes while preserving `@sha256:` digests (`!strings.HasSuffix(resID, "@sha256")`, [`stripAIP136CustomMethod`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L176-L194)); maps `workflowexecutions.googleapis.com` to `workflows.googleapis.com` ([`canonical.go#L296-L298`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L296-L298)).
* Maps Compute Engine `/locations/global/...`, `/locations/<zone>/...`, and `/locations/<region>/...` into `/global/`, `/zones/`, and `/regions/`; maps GKE `/zones/.../clusters/` and `/regions/.../clusters/` into `/locations/.../clusters/`; collapses Workflows executions (`.../workflows/<w>/executions/...`), Cloud Run job executions (`.../jobs/<j>/executions/...`), Cloud Run v1 namespace job paths (when a regional host provides the region), and Dataform repository sub-collections (`compilationResults`, `workflowInvocations`, `releaseConfigs`, `workflowConfigs`, `workspaces`) to their parent resource URIs ([`canonical.go#L209-L278`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L209-L278)).
* Infers the owning service host for relative `projects/...`, `folders/...`, `organizations/...`, and `apps/...` paths when no explicit host or `defaultService` is supplied via [`inferServiceFromRelative`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L361-L503) (covering CRM, App Engine, top-level collections, Compute `global`/`regions`/`zones`, Spanner/Bigtable `instances`, and 26 `/locations/` families while excluding ambiguous `/locations/.../instances/...`).
* Substitutes every numeric project segment after `projects/`, `apps/`, or non-K8s `namespaces/` ([`mapProjectSegments`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/canonical.go#L333-L349)) using `projIdx` (discovered `ProjectNode`s + `--project-alias`), then re-runs canonicalization across all maps and slices in Phase 2 ([`reconcilePostCAI`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/cai_reconcile.go#L13-L40)) once every project number in scope has been discovered.

### Deterministic `EdgeID` Hashing & Canonical Sorting

Every `FactEdge.ID` is computed deterministically by [`extract.EdgeID`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L136-L139):

```text
EdgeID = hex(sha256(kind + ":" + fromURI + ":" + toURI + ":" + detail))[:16]
```

Before writing to disk, [`WriteFacts`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L174-L190) runs `normalizedFactsCopy` ([`schema.go#L192-L221`](https://github.com/arrase/gcp-arch/blob/main/internal/extract/schema.go#L192-L221)) to canonically sort `scopes`, `hierarchy.{organizations,folders,projects}`, `resources` (and each resource's `project_capabilities`), `edges` (backfilling any empty `id`), `out_of_scope_targets` (and each hint's `referenced_by_uris`), and `coverage_ledger`, then writes 2-space indented UTF-8 JSON atomically (`0600` file / `0700` dir).

### `FactsFile` (`v3`) Field Reference

| Top-Level Key | Type | Description |
| :--- | :--- | :--- |
| `schema_version` | `string` | Always `"v3"` (`extract.FactsSchemaVersion`). `LoadFacts` rejects any other version. |
| `read_time` | `string` | RFC3339 UTC timestamp pinned from the first CAI `ListAssets` response. |
| `scopes` | `[]string` | Sorted canonical target scopes scanned. |
| `hierarchy` | `Hierarchy` | Discovered `organizations[]`, `folders[]`, and `projects[]` (including `project_number`, `parent`, `is_psa_tenant`, `shared_vpc_host_project`). |
| `resources` | `[]FactResource` | Active retained, on-demand in-scope project/SA, and external resources (`uri`, `asset_type`, `project_id`, `location`, `display_name`, `parent_uri`, `is_external`, allowlisted `attributes`, and `project_capabilities`). |
| `edges` | `[]FactEdge` | Deduplicated directed edges (`id`, `from_uri`, `to_uri`, `kind`, `detail`, optional `heuristic`), closed over `resources` via `filterFactEdges` (structural edges override heuristic duplicates). |
| `suppressed_plumbing_counts` | `map[string]int` | Exact count of suppressed plumbing, folded child, system-namespace, GKE-worker, and pruned default assets grouped by `asset_type`. |
| `out_of_scope_targets` | `[]OutOfScopeHint` | *(omitempty)* Cross-project targets referenced outside scanned scopes (`target_project_id`, `synthetic_uri`, `referenced_by_uris`, `source_kind`). |
| `coverage_ledger` | `[]CoverageEntry` | Complete audit log of every `(scope, source)` API query (plus `edge_closure`) and its `CoverageState`. |

### Annotated `facts.json` (`v3`) Example

```json
{
  "schema_version": "v3",
  "read_time": "2026-11-23T02:00:00Z",
  "scopes": [
    "projects/acme-cicd"
  ],
  "hierarchy": {
    "projects": [
      {
        "project_id": "acme-cicd",
        "project_number": "100200300401",
        "display_name": "Acme Platform CICD"
      },
      {
        "project_id": "p1234567890abcdef-tp",
        "display_name": "p1234567890abcdef-tp",
        "is_psa_tenant": true
      }
    ]
  },
  "resources": [
    {
      "uri": "//artifactregistry.googleapis.com/projects/acme-cicd/locations/europe-southwest1/repositories/acme-apps",
      "asset_type": "artifactregistry.googleapis.com/Repository",
      "project_id": "acme-cicd",
      "location": "europe-southwest1",
      "display_name": "acme-apps",
      "attributes": {
        "format": "DOCKER",
        "image_count": 643,
        "mode": "STANDARD_REPOSITORY"
      }
    },
    {
      "uri": "//github.com/acme-corp/platform-services",
      "asset_type": "external.github.com/Repository",
      "project_id": "external",
      "display_name": "platform-services",
      "is_external": true
    }
  ],
  "edges": [
    {
      "id": "eeb34650563cea4f",
      "from_uri": "//iam.googleapis.com/projects/acme-cicd/serviceAccounts/cloudbuild-runner@acme-cicd.iam.gserviceaccount.com",
      "to_uri": "//artifactregistry.googleapis.com/projects/acme-cicd/locations/europe-southwest1/repositories/acme-apps",
      "kind": "IAM_RESOURCE_BINDING",
      "detail": "roles/artifactregistry.writer"
    }
  ],
  "suppressed_plumbing_counts": {
    "artifactregistry.googleapis.com/DockerImage": 643,
    "cloudbuild.googleapis.com/Build": 819,
    "k8s.io/ConfigMap": 14,
    "logging.googleapis.com/LogBucket": 2
  },
  "out_of_scope_targets": [
    {
      "target_project_id": "acme-prod",
      "synthetic_uri": "//cloudresourcemanager.googleapis.com/projects/acme-prod",
      "referenced_by_uris": [
        "//cloudbuild.googleapis.com/projects/acme-cicd/locations/europe-southwest1/triggers/deploy-api-prod"
      ],
      "source_kind": "cloudbuild_deploy_flag"
    }
  ],
  "coverage_ledger": [
    {
      "scope": "projects/acme-cicd",
      "source": "bq_jobs",
      "state": "OK"
    },
    {
      "scope": "projects/acme-cicd",
      "source": "cai_iam_policy",
      "state": "OK"
    },
    {
      "scope": "projects/acme-cicd",
      "source": "cai_resource",
      "state": "OK"
    },
    {
      "scope": "projects/acme-cicd",
      "source": "dataflow_jobs",
      "state": "OK"
    },
    {
      "scope": "projects/acme-cicd",
      "source": "monitoring",
      "state": "OK"
    }
  ]
}
```

---

## Related Documentation

* [CLI & Configuration](cli_configuration.md) — `gcp-arch extract` flags, `--project-alias`, `--cloudbuild-runs`, and `config.yaml` defaults.
* [Security, IAM & Preflight](security_iam.md) — Required IAM roles, `preflight` checks, per-asset attribute allowlist, and credential scrubbing.
* [Stage 2 — Gemini 4 Synthesis & Day-2](synthesis.md) — How `facts.json` is transformed into a deterministic Go containment skeleton and enriched via a single bounded Vertex AI Gemini 4 annotation into `architecture.yaml`.
* [Manifest Schema & Validation](manifest_schema.md) — How `gcp-arch validate --facts` checks 100% resource accounting and directed-walk `FactEdge` provenance.
