package extract

import "strings"

const (
	// Service hosts.
	svcCompute             = "compute.googleapis.com"
	svcStorage             = "storage.googleapis.com"
	svcBigQuery            = "bigquery.googleapis.com"
	svcBigQueryConnection  = "bigqueryconnection.googleapis.com"
	svcPubSub              = "pubsub.googleapis.com"
	svcRun                 = "run.googleapis.com"
	svcVPCAccess           = "vpcaccess.googleapis.com"
	svcDatastream          = "datastream.googleapis.com"
	svcCloudKMS            = "cloudkms.googleapis.com"
	svcWorkflows           = "workflows.googleapis.com"
	svcWorkflowExecutions  = "workflowexecutions.googleapis.com"
	svcDataform            = "dataform.googleapis.com"
	svcIAM                 = "iam.googleapis.com"
	svcContainer           = "container.googleapis.com"
	svcSecretManager       = "secretmanager.googleapis.com"
	svcSQLAdmin            = "sqladmin.googleapis.com"
	svcCloudFunctions      = "cloudfunctions.googleapis.com"
	svcAppEngine           = "appengine.googleapis.com"
	svcCRM                 = "cloudresourcemanager.googleapis.com"
	svcSpanner             = "spanner.googleapis.com"
	svcNetApp              = "netapp.googleapis.com"
	svcNetworkConnectivity = "networkconnectivity.googleapis.com"
	svcDiscoveryEngine     = "discoveryengine.googleapis.com"
	svcFirestore           = "firestore.googleapis.com"
	svcMonitoring          = "monitoring.googleapis.com"
	googleapisSuffix       = ".googleapis.com"

	// Asset types.
	assetTypeOrganization         = "cloudresourcemanager.googleapis.com/Organization"
	assetTypeFolder               = "cloudresourcemanager.googleapis.com/Folder"
	assetTypeProject              = "cloudresourcemanager.googleapis.com/Project"
	assetTypeServiceAccount       = "iam.googleapis.com/ServiceAccount"
	assetTypeNetwork              = "compute.googleapis.com/Network"
	assetTypeSubnetwork           = "compute.googleapis.com/Subnetwork"
	assetTypeForwardingRule       = "compute.googleapis.com/ForwardingRule"
	assetTypeGlobalForwardingRule = "compute.googleapis.com/GlobalForwardingRule"
	assetTypeNetworkAttachment    = "compute.googleapis.com/NetworkAttachment"
	assetTypeRunService           = "run.googleapis.com/Service"
	assetTypeRunJob               = "run.googleapis.com/Job"
	assetTypeRunWorkerPool        = "run.googleapis.com/WorkerPool"
	assetTypeCloudFunction        = "cloudfunctions.googleapis.com/CloudFunction"
	assetTypeBuildTrigger         = "cloudbuild.googleapis.com/BuildTrigger"
	assetTypeSecret               = "secretmanager.googleapis.com/Secret"
	assetTypeCryptoKey            = "cloudkms.googleapis.com/CryptoKey"
	assetTypeDataformRepo         = "dataform.googleapis.com/Repository"
	assetTypeLogBucket            = "logging.googleapis.com/LogBucket"
	assetTypeLogSink              = "logging.googleapis.com/LogSink"
	assetTypeBucket               = "storage.googleapis.com/Bucket"

	// URI prefixes, path segments, schemes, and CLI prefixes.
	prefixProjects               = "projects/"
	prefixFolders                = "folders/"
	prefixOrganizations          = "organizations/"
	prefixHTTPS                  = "https://"
	prefixStorageURI             = "//storage.googleapis.com/"
	prefixRunProjects            = "//run.googleapis.com/projects/"
	prefixRunV1Namespaces        = "//run.googleapis.com/apis/run.googleapis.com/v1/namespaces/"
	prefixSQLProjects            = "//sqladmin.googleapis.com/projects/"
	prefixComputeProjects        = "//compute.googleapis.com/projects/"
	prefixBQProjects             = "//bigquery.googleapis.com/projects/"
	prefixCRMProjects            = "//cloudresourcemanager.googleapis.com/projects/"
	prefixCloudFunctionsProjects = "//cloudfunctions.googleapis.com/projects/"
	segLocations                 = "/locations/"
	segServices                  = "/services/"
	segInstances                 = "/instances/"
	segClusters                  = "/clusters/"
	segDatasets                  = "/datasets/"
	segRepositories              = "/repositories/"
	segDockerImages              = "/dockerImages/"
	segPackages                  = "/packages/"
	segFunctions                 = "/functions/"
	segVersions                  = "/versions/"
	segServiceAccounts           = "/serviceAccounts/"
	flagProjectPrefix            = "--project="
	flagClusterPrefix            = "--cluster="
	prefixRunDeploy              = "run-deploy:"
	prefixGCR                    = "gcr.io/"
	prefixServiceDash            = "service-"
	prefixServiceAccount         = "serviceaccount:"
	hostGitHub                   = "github.com"
	hostGitLab                   = "gitlab.com"
	hostBitbucket                = "bitbucket.org"
	detailEventarcDest           = "eventarc.destination"
	labelResourceProjectID       = "resource.labels.project_id"

	// Preflight roles and probe sources.
	roleFolderViewer   = "roles/resourcemanager.folderViewer"
	sourceCAIFolders   = "cai.folders"
	roleAIPlatformUser = "roles/aiplatform.user"
	sourceVertexIAM    = "vertex.iam"
)

func cutHTTPURLScheme(s string) (string, bool) {
	scheme, rest, ok := strings.Cut(s, "://")
	if ok && (strings.EqualFold(scheme, "https") || strings.EqualFold(scheme, "http")) {
		return rest, true
	}
	return s, false
}

func hasHTTPURLScheme(s string) bool {
	_, ok := cutHTTPURLScheme(s)
	return ok
}

func stripHTTPURLScheme(s string) string {
	rest, _ := cutHTTPURLScheme(s)
	return rest
}
