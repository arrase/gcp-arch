package extract

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

var (
	secretRefRe        = regexp.MustCompile(`(?://secretmanager\.googleapis\.com/)?projects/[^/\s"',\]\\]+(?:/locations/[^/\s"',\]\\]+)?/secrets/[^/\s"',?#)};\]\\` + "`" + `]+(?:/versions/[^/\s"',?#)};\]\\` + "`" + `]+)?`)
	aip122URIRe        = regexp.MustCompile(`//[a-z0-9.-]+\.googleapis\.com/[^\s"',?#)};\]\\` + "`" + `]+`)
	googleapisURLRe    = regexp.MustCompile(`https?://(?:www\.|[a-z0-9-]+\.)?googleapis\.com/[^\s"',?#)};\]\\` + "`" + `]+`)
	gcsBucketRe        = regexp.MustCompile(`gs://([a-z0-9][a-z0-9._-]{1,220}[a-z0-9])`)
	runAppURLRe        = regexp.MustCompile(`https?://(?:[^\s/@"',]+@)?([a-z0-9.-]+\.run\.app)(?::\d+)?(?:/[^\s"',]*)?`)
	cloudFuncURLRe     = regexp.MustCompile(`https?://(?:[^\s/@"',]+@)?([a-z0-9.-]+\.cloudfunctions\.net)(?::\d+)?(?:/([a-zA-Z0-9_-]+))?`)
	connURLRe          = regexp.MustCompile(`(?:jdbc:)?[a-z][a-z0-9+.-]*://[^\s"',]+`)
	cloudSQLPathRe     = regexp.MustCompile(`/cloudsql/([a-z0-9-]+):([a-z0-9-]+):([a-zA-Z0-9_-]+)`)
	bareCloudSQLRe     = regexp.MustCompile(`(?:^|[\s"',=;(:/])([a-z][a-z0-9-]{1,29}|[0-9]{3,}):((?:us|europe|asia|australia|northamerica|southamerica|me|africa)-[a-z]+\d+):([a-zA-Z0-9][a-zA-Z0-9_-]{0,97})`)
	artifactRegistryRe = regexp.MustCompile(`(?:^|[\s"',=;(/])([a-z0-9-]+)-(?:docker|python|maven|npm|apt|yum|go|generic|kfp)\.pkg\.dev/([a-z][a-z0-9-]{1,29}|[0-9]{3,})/([a-zA-Z0-9][a-zA-Z0-9._-]*)`)
	gcrImageRe         = regexp.MustCompile(`(?:^|[\s"',=;(/])((?:(?:us|eu|asia)\.)?gcr\.io)/([a-z][a-z0-9-]{1,29}|[0-9]{3,})/[^\s"',;)]+`)
	flagProjectRe      = regexp.MustCompile(`(?:^|[\s"'])--project(?:=|\s+)([a-z][a-z0-9-]{1,29}|[0-9]{3,})\b`)
	flagClusterRe      = regexp.MustCompile(`(?:^|[\s"'])--cluster(?:=|\s+)([a-zA-Z0-9][a-zA-Z0-9._-]{0,62})\b`)
	gcloudRunDeployRe  = regexp.MustCompile(`\bgcloud(?:\s+(?:beta|alpha))?\s+run\s+deploy\s+([a-z][a-z0-9-]{0,62})\b`)
	relResourceRe      = regexp.MustCompile(`\bprojects/[a-z0-9-]+/(?:topics|subscriptions|datasets|global|regions|zones|locations|instances)/[^\s"',?#)};\]\\` + "`" + `]+`)
	projDatasetRe      = regexp.MustCompile(`^([a-z][a-z0-9-]{4,28}[a-z0-9]|[0-9]{6,})[.:]([a-zA-Z_][a-zA-Z0-9_]*)(?:\.[a-zA-Z0-9_-]+)?$`)
	ipv4Re             = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

	excludedDatasetSuffixes = map[string]bool{
		"com": true, "net": true, "org": true, "io": true, "gov": true, "edu": true,
		"dev": true, "app": true, "internal": true, "local": true, "svc": true,
		"cluster": true, "json": true, "yaml": true, "yml": true, "txt": true,
		"csv": true, "parquet": true, "sql": true, "py": true, "go": true, "sh": true,
		"googleapis": true,
	}
)

type refCollector struct {
	seenEnv    map[string]struct{}
	seenSec    map[string]struct{}
	envRefs    []string
	secretRefs []string
}

func (c *refCollector) addEnv(v string) {
	if v == "" {
		return
	}
	if c.seenEnv == nil {
		c.seenEnv = make(map[string]struct{}, 4)
	}
	if _, dup := c.seenEnv[v]; !dup {
		c.seenEnv[v] = struct{}{}
		c.envRefs = append(c.envRefs, v)
	}
}

func (c *refCollector) addSec(v string) {
	if v == "" {
		return
	}
	if c.seenSec == nil {
		c.seenSec = make(map[string]struct{}, 2)
	}
	if _, dup := c.seenSec[v]; !dup {
		c.seenSec[v] = struct{}{}
		c.secretRefs = append(c.secretRefs, v)
	}
}

func (c *refCollector) addCanonical(canon string) {
	if strings.HasPrefix(canon, "//secretmanager.googleapis.com/") {
		c.addSec(canon)
	} else if strings.HasPrefix(canon, "//") {
		c.addEnv(canon)
	}
}

// ExtractSanitizedRefs scans raw config/env/arg/command/script/ConfigMap strings and retains
// ONLY recognized sanitized references (AIP-122 URIs, Artifact Registry repos, GCR projects,
// gs://<bucket>, Cloud SQL Unix/bare connection names, --project/--cluster/gcloud run deploy,
// *.run.app, *.cloudfunctions.net, <project>.<dataset>, private IPv4s, and Secret Manager names),
// unconditionally discarding raw secrets, credentials, and scripts.
func ExtractSanitizedRefs(raw string, projIdx map[string]string) (envRefs []string, secretRefs []string) {
	s := strings.TrimSpace(raw)
	if s == "" || (!strings.ContainsAny(s, "/:.-") && !strings.Contains(s, "gcloud")) {
		return nil, nil
	}
	var c refCollector
	scanSecretAndSQLRefs(s, projIdx, &c)
	scanRegistryAndCLIFlagRefs(s, projIdx, &c)
	scanURIAndEndpointRefs(s, projIdx, &c)
	scanNetworkAndDatasetRefs(s, projIdx, &c)
	return c.envRefs, c.secretRefs
}

func isBareCloudSQLTrailingDelim(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', ',', ';', ')', '/', '?', '=', '}', ']':
		return true
	}
	return false
}

func scanSecretAndSQLRefs(s string, projIdx map[string]string, c *refCollector) {
	if strings.Contains(s, "/secrets/") {
		for _, m := range secretRefRe.FindAllString(s, -1) {
			c.addSec(CanonicalizeAIP122(m, projIdx))
		}
	}
	if strings.Contains(s, "/cloudsql/") {
		for _, m := range cloudSQLPathRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixSQLProjects + mapProject(m[1], projIdx) + segInstances + m[3])
		}
	}
	if strings.ContainsRune(s, ':') {
		for _, loc := range bareCloudSQLRe.FindAllStringSubmatchIndex(s, -1) {
			end := loc[1]
			if end < len(s) && !isBareCloudSQLTrailingDelim(s[end]) {
				continue
			}
			proj := s[loc[2]:loc[3]]
			inst := s[loc[6]:loc[7]]
			c.addEnv(prefixSQLProjects + mapProject(proj, projIdx) + segInstances + inst)
		}
	}
}

func scanRegistryAndCLIFlagRefs(s string, projIdx map[string]string, c *refCollector) {
	if strings.Contains(s, ".pkg.dev/") {
		for _, m := range artifactRegistryRe.FindAllStringSubmatch(s, -1) {
			loc := strings.ToLower(m[1])
			proj := mapProject(m[2], projIdx)
			c.addEnv("//artifactregistry.googleapis.com/projects/" + proj + segLocations + loc + segRepositories + m[3])
		}
	}
	if strings.Contains(s, "gcr.io/") {
		for _, m := range gcrImageRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixGCR + mapProject(m[2], projIdx))
		}
	}
	if strings.Contains(s, "--project") {
		for _, m := range flagProjectRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(flagProjectPrefix + mapProject(m[1], projIdx))
		}
	}
	if strings.Contains(s, "--cluster") {
		for _, m := range flagClusterRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(flagClusterPrefix + m[1])
		}
	}
	if strings.Contains(s, "gcloud") {
		for _, m := range gcloudRunDeployRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixRunDeploy + m[1])
		}
	}
}

func scanURIAndEndpointRefs(s string, projIdx map[string]string, c *refCollector) {
	scanGoogleAPIsRefs(s, projIdx, c)
	if strings.Contains(s, "gs://") {
		for _, m := range gcsBucketRe.FindAllStringSubmatch(s, -1) {
			c.addEnv("gs://" + m[1])
		}
	}
	if strings.Contains(s, ".run.app") {
		for _, m := range runAppURLRe.FindAllStringSubmatch(s, -1) {
			c.addEnv(prefixHTTPS + strings.ToLower(m[1]))
		}
	}
	scanCloudFuncRefs(s, c)
	if strings.Contains(s, prefixProjects) {
		for _, m := range relResourceRe.FindAllString(s, -1) {
			c.addCanonical(CanonicalizeAIP122(m, projIdx))
		}
	}
}

func scanGoogleAPIsRefs(s string, projIdx map[string]string, c *refCollector) {
	if !strings.Contains(s, "googleapis.com/") {
		return
	}
	for _, idx := range aip122URIRe.FindAllStringIndex(s, -1) {
		if idx[0] > 0 && s[idx[0]-1] == ':' {
			continue
		}
		c.addCanonical(CanonicalizeAIP122(s[idx[0]:idx[1]], projIdx))
	}
	for _, m := range googleapisURLRe.FindAllString(s, -1) {
		c.addCanonical(CanonicalizeAIP122(SanitizeURL(m), projIdx))
	}
}

func scanCloudFuncRefs(s string, c *refCollector) {
	if !strings.Contains(s, ".cloudfunctions.net") {
		return
	}
	for _, m := range cloudFuncURLRe.FindAllStringSubmatch(s, -1) {
		ref := prefixHTTPS + strings.ToLower(m[1])
		if m[2] != "" {
			ref += "/" + m[2]
		}
		c.addEnv(ref)
	}
}

func scanNetworkAndDatasetRefs(s string, projIdx map[string]string, c *refCollector) {
	scanConnURLPrivateIPs(s, c)
	if strings.ContainsRune(s, '.') {
		for _, m := range ipv4Re.FindAllString(s, -1) {
			c.addEnv(parsePrivateIPv4(m))
		}
	}
	if strings.ContainsAny(s, ".:") {
		if m := projDatasetRe.FindStringSubmatch(s); len(m) == 3 && !excludedDatasetSuffixes[strings.ToLower(m[2])] {
			c.addEnv(mapProject(m[1], projIdx) + "." + m[2])
		}
	}
}

func scanConnURLPrivateIPs(s string, c *refCollector) {
	if !strings.Contains(s, "://") {
		return
	}
	for _, m := range connURLRe.FindAllString(s, -1) {
		if u, err := url.Parse(SanitizeURL(m)); err == nil {
			c.addEnv(parsePrivateIPv4(u.Hostname()))
		}
	}
}

// extractContainerAndInitRefs scans BOTH containers[] and initContainers[] (command, args, env)
// plus volumes[] on any K8s pod spec or Cloud Run template BEFORE raw payloads are discarded.
func extractContainerAndInitRefs(parent *structpb.Struct, projID string, projIdx map[string]string, allowBareSecrets bool, envRefs, secretRefs, cloudSQL, configMaps *[]string) {
	if parent == nil {
		return
	}
	for _, field := range []string{"containers", "initContainers"} {
		for _, cVal := range getListField(parent, field) {
			if c := cVal.GetStructValue(); c != nil {
				extractSingleContainerRefs(c, projID, projIdx, allowBareSecrets, envRefs, secretRefs, configMaps)
			}
		}
	}
	extractPodVolumeRefs(parent, projID, projIdx, allowBareSecrets, secretRefs, cloudSQL, configMaps)
}

func extractSingleContainerRefs(c *structpb.Struct, projID string, projIdx map[string]string, allowBareSecrets bool, envRefs, secretRefs, configMaps *[]string) {
	for _, cmd := range getStringListField(c, "command") {
		addExtractedRefs(cmd, projIdx, envRefs, secretRefs)
	}
	for _, arg := range getStringListField(c, "args") {
		addExtractedRefs(arg, projIdx, envRefs, secretRefs)
	}
	for _, efVal := range getListField(c, "envFrom") {
		if ef := efVal.GetStructValue(); ef != nil {
			if cm := getStructField(ef, "configMapRef"); cm != nil && configMaps != nil {
				appendUnique(configMaps, getStringField(cm, "name"))
			}
		}
	}
	for _, eVal := range getListField(c, "env") {
		if e := eVal.GetStructValue(); e != nil {
			extractContainerEnvEntry(e, projID, projIdx, allowBareSecrets, envRefs, secretRefs, configMaps)
		}
	}
}

func extractContainerEnvEntry(e *structpb.Struct, projID string, projIdx map[string]string, allowBareSecrets bool, envRefs, secretRefs, configMaps *[]string) {
	if val := getStringField(e, "value"); val != "" {
		addExtractedRefs(val, projIdx, envRefs, secretRefs)
	}
	if vs := getStructField(e, "valueSource"); vs != nil {
		if sec := getStringField(getStructField(vs, "secretKeyRef"), "secret"); sec != "" {
			appendUnique(secretRefs, normalizeSecretRef(sec, projID, projIdx))
		}
	}
	vf := getStructField(e, "valueFrom")
	if vf == nil {
		return
	}
	if sec := getStringField(getStructField(vf, "secretKeyRef"), "name"); sec != "" {
		// Cloud Run v1 secretKeyRef references Secret Manager; K8s secretKeyRef is local unless fully qualified.
		if allowBareSecrets || strings.Contains(sec, "/") {
			appendUnique(secretRefs, normalizeSecretRef(sec, projID, projIdx))
		}
	}
	if cmr := getStructField(vf, "configMapKeyRef"); cmr != nil && configMaps != nil {
		appendUnique(configMaps, getStringField(cmr, "name"))
	}
}

func extractPodVolumeRefs(parent *structpb.Struct, projID string, projIdx map[string]string, allowBareSecrets bool, secretRefs, cloudSQL, configMaps *[]string) {
	for _, vVal := range getListField(parent, "volumes") {
		if v := vVal.GetStructValue(); v != nil {
			extractSingleVolumeRefs(v, projID, projIdx, allowBareSecrets, secretRefs, cloudSQL, configMaps)
		}
	}
}

func extractSingleVolumeRefs(v *structpb.Struct, projID string, projIdx map[string]string, allowBareSecrets bool, secretRefs, cloudSQL, configMaps *[]string) {
	if cm := getStructField(v, "configMap"); cm != nil && configMaps != nil {
		appendUnique(configMaps, getStringField(cm, "name"))
	}
	if secRef := extractVolumeSecretRef(getStructField(v, "secret"), projID, projIdx, allowBareSecrets); secRef != "" {
		appendUnique(secretRefs, secRef)
	}
	for _, inst := range getStringListField(getStructField(v, "cloudSqlInstance"), "instances") {
		appendUnique(cloudSQL, cloudSQLConnNameToURI(inst, projIdx))
	}
}

func extractVolumeSecretRef(sec *structpb.Struct, projID string, projIdx map[string]string, allowBareSecret bool) string {
	if sec == nil {
		return ""
	}
	name := getStringField(sec, "secret")
	if name == "" {
		name = getStringField(sec, "secretName")
	}
	if name == "" || (!allowBareSecret && !strings.Contains(name, "/")) {
		return ""
	}
	return normalizeSecretRef(name, projID, projIdx)
}

// extractCloudBuildPayloadRefs scans Cloud Build steps[] (name, entrypoint, args, script),
// images[], and artifacts.objects.location via ExtractSanitizedRefs before raw payloads are discarded.
func extractCloudBuildPayloadRefs(build *structpb.Struct, projIdx map[string]string) (refs, secretRefs []string) {
	if build == nil {
		return nil, nil
	}
	for _, sVal := range getListField(build, "steps") {
		if step := sVal.GetStructValue(); step != nil {
			extractCloudBuildStepRefs(step, projIdx, &refs, &secretRefs)
		}
	}
	for _, img := range getStringListField(build, "images") {
		addExtractedRefs(img, projIdx, &refs, &secretRefs)
	}
	if objs := getStructField(getStructField(build, "artifacts"), "objects"); objs != nil {
		addExtractedRefs(getStringField(objs, "location"), projIdx, &refs, &secretRefs)
	}
	slices.Sort(refs)
	slices.Sort(secretRefs)
	return refs, secretRefs
}

func extractCloudBuildStepRefs(step *structpb.Struct, projIdx map[string]string, refs, secretRefs *[]string) {
	var stepRefs []string
	addExtractedRefs(getStringField(step, "name"), projIdx, &stepRefs, secretRefs)
	addExtractedRefs(getStringField(step, "entrypoint"), projIdx, &stepRefs, secretRefs)
	addExtractedRefs(getStringField(step, "script"), projIdx, &stepRefs, secretRefs)
	args := getStringListField(step, "args")
	for _, a := range args {
		addExtractedRefs(a, projIdx, &stepRefs, secretRefs)
	}
	// Join args so multi-token invocations like ["run", "deploy", "my-svc", "--project", "target-p"] match.
	if len(args) > 1 {
		joined := strings.Join(args, " ")
		if prefix := cloudBuildStepCommandPrefix(step); prefix != "" {
			joined = prefix + " " + joined
		}
		addExtractedRefs(joined, projIdx, &stepRefs, secretRefs)
	}
	scopeStepClusterRefs(stepRefs)
	for _, r := range stepRefs {
		appendUnique(refs, r)
	}
}

// scopeStepClusterRefs rewrites --cluster=<name> to --cluster=<p1,p2>/<name> when the same step names
// --project targets, so the bare cluster name is resolved only within those projects.
func scopeStepClusterRefs(stepRefs []string) {
	projects := extractCloudBuildTargetProjects(stepRefs)
	if len(projects) == 0 {
		return
	}
	scope := strings.Join(projects, ",")
	for i, r := range stepRefs {
		if name, ok := strings.CutPrefix(r, flagClusterPrefix); ok {
			stepRefs[i] = flagClusterPrefix + scope + "/" + name
		}
	}
}

func cloudBuildStepCommandPrefix(step *structpb.Struct) string {
	if ep := getStringField(step, "entrypoint"); ep != "" {
		return ep
	}
	if name := getStringField(step, "name"); strings.Contains(name, "gcloud") || strings.Contains(name, "cloud-sdk") {
		return "gcloud"
	}
	return ""
}

func addExtractedRefs(raw string, projIdx map[string]string, envRefs, secretRefs *[]string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	eR, sR := ExtractSanitizedRefs(raw, projIdx)
	for _, r := range eR {
		appendUnique(envRefs, r)
	}
	for _, r := range sR {
		appendUnique(secretRefs, r)
	}
}

func extractEnvMapRefs(envMap *structpb.Struct, projIdx map[string]string, envRefs, secretRefs *[]string) {
	if envMap == nil {
		return
	}
	fields := envMap.GetFields()
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		addExtractedRefs(fields[k].GetStringValue(), projIdx, envRefs, secretRefs)
	}
}
