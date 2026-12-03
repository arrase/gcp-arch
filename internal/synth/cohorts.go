package synth

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/manifest"
)

type cohortGroup struct {
	title   string
	members []extract.FactResource
}

func buildHomogeneousCohorts(
	candidates []extract.FactResource,
	edges []extract.FactEdge,
	candContainerID map[string]string,
	resByURI map[string]extract.FactResource,
	resolveRep func(string) string,
) ([]cohortGroup, []extract.FactResource) {
	inSig, outSig := buildCohortEdgeSignatures(edges, resByURI, resolveRep)

	triggerCountByProj := make(map[string]int)
	for _, r := range candidates {
		if r.AssetType == assetCloudBuildTrigger {
			triggerCountByProj[r.ProjectID]++
		}
	}

	groups, passthrough := groupCohortCandidates(candidates, candContainerID, inSig, outSig)

	var cohorts []cohortGroup
	for _, k := range slices.Sorted(maps.Keys(groups)) {
		members := groups[k]
		slices.SortFunc(members, func(a, b extract.FactResource) int {
			return cmp.Compare(a.URI, b.URI)
		})
		first := members[0]
		minCohort := 3
		switch first.AssetType {
		case assetCloudBuildTrigger:
			if triggerCountByProj[first.ProjectID] >= 3 {
				minCohort = 2
			}
		case assetBigQueryDataset:
			minCohort = 4
		}
		if len(members) < minCohort {
			passthrough = append(passthrough, members...)
			continue
		}
		title := buildCohortTitle(first, members, outSig[first.URI], resByURI)
		cohorts = append(cohorts, cohortGroup{title: title, members: members})
	}

	slices.SortFunc(passthrough, func(a, b extract.FactResource) int {
		return cmp.Or(cmp.Compare(a.URI, b.URI), cmp.Compare(a.AssetType, b.AssetType))
	})
	return cohorts, passthrough
}

type cohortNameKey struct {
	name string
	val  string
}

func buildCohortMemberNames(resources []extract.FactResource) []string {
	nameCount := make(map[string]int, len(resources))
	nameLocCount := make(map[cohortNameKey]int, len(resources))
	tailCount := make(map[cohortNameKey]int, len(resources))
	headCount := make(map[cohortNameKey]int, len(resources))
	for _, r := range resources {
		name := cmp.Or(strings.TrimSpace(r.DisplayName), extract.ShortResourceName(r.URI))
		nameCount[name]++
		if r.Location != "" {
			nameLocCount[cohortNameKey{name, r.Location}]++
		}
		if tail, head, truncated := memberSuffixFragments(extract.ShortResourceName(r.URI)); truncated {
			tailCount[cohortNameKey{name, tail}]++
			headCount[cohortNameKey{name, head}]++
		}
	}
	used := make(map[string]bool, len(resources))
	out := make([]string, 0, len(resources))
	for _, r := range resources {
		name := cmp.Or(strings.TrimSpace(r.DisplayName), extract.ShortResourceName(r.URI))
		label := name
		if nameCount[name] > 1 {
			label = disambiguateCohortMember(name, r, nameLocCount[cohortNameKey{name, r.Location}], tailCount, headCount)
		}
		label = uniqueCohortLabel(label, used)
		used[label] = true
		out = append(out, label)
	}
	slices.Sort(out)
	return out
}

func uniqueCohortLabel(label string, used map[string]bool) string {
	if !used[label] {
		return label
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s #%d", label, n)
		if !used[cand] {
			return cand
		}
	}
}

func memberSuffixFragments(suffix string) (tail, head string, truncated bool) {
	if utf8.RuneCountInString(suffix) <= 16 {
		return suffix, suffix, false
	}
	runes := []rune(suffix)
	return string(runes[len(runes)-8:]), string(runes[:8]), true
}

func disambiguateCohortMember(
	name string,
	r extract.FactResource,
	sameLocCount int,
	tailCount, headCount map[cohortNameKey]int,
) string {
	if r.Location != "" && sameLocCount == 1 {
		return fmt.Sprintf("%s (%s)", name, r.Location)
	}
	suffix := extract.ShortResourceName(r.URI)
	if tail, head, truncated := memberSuffixFragments(suffix); truncated {
		switch {
		case tailCount[cohortNameKey{name, tail}] == 1:
			suffix = tail
		case headCount[cohortNameKey{name, head}] == 1:
			suffix = head
		default:
			runes := []rune(suffix)
			suffix = string(runes[:4]) + ".." + string(runes[len(runes)-4:])
		}
	}
	if r.Location != "" && suffix != "" && !strings.EqualFold(suffix, name) {
		return fmt.Sprintf("%s (%s/%s)", name, r.Location, suffix)
	}
	if suffix != "" && !strings.EqualFold(suffix, name) {
		return fmt.Sprintf("%s (%s)", name, suffix)
	}
	return name
}

func buildCohortEdgeSignatures(
	edges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	resolveRep func(string) string,
) (map[string][]string, map[string][]string) {
	inSig := make(map[string][]string)
	outSig := make(map[string][]string)
	for _, e := range edges {
		if e.Heuristic {
			continue
		}
		fromRep := resolveRep(e.FromURI)
		toRep := resolveRep(e.ToURI)
		if fromRep == toRep {
			// Ignore intra-fold plumbing edges (e.g., 1:1 folded k8s.io/Service -> Deployment).
			continue
		}
		fromRes := resByURI[fromRep]
		toRes := resByURI[toRep]
		if toRes.IsExternal || !manifest.IsTransversalAssetType(toRes.AssetType) {
			outSig[fromRep] = append(outSig[fromRep], string(e.Kind)+":"+toRep)
		}
		fromTransCat, isTransFrom := "", false
		if !fromRes.IsExternal {
			fromTransCat, isTransFrom = manifest.TransversalAssetCategory(fromRes.AssetType)
		}
		if !isTransFrom || (toRes.AssetType == assetBigQueryDataset && fromTransCat == manifest.TransversalCategoryIAMSA) {
			inSig[toRep] = append(inSig[toRep], string(e.Kind)+":"+fromRep)
		}
	}
	return inSig, outSig
}

func groupCohortCandidates(
	candidates []extract.FactResource,
	candContainerID map[string]string,
	inSig, outSig map[string][]string,
) (map[string][]extract.FactResource, []extract.FactResource) {
	groups := make(map[string][]extract.FactResource)
	var passthrough []extract.FactResource
	for _, r := range candidates {
		if !isCohortEligibleResource(r) {
			passthrough = append(passthrough, r)
			continue
		}
		sig := cohortSignature(r, candContainerID[r.URI], inSig[r.URI], outSig[r.URI])
		groups[sig] = append(groups[sig], r)
	}
	return groups, passthrough
}

func isCohortEligibleResource(r extract.FactResource) bool {
	if r.IsExternal {
		return false
	}
	switch r.AssetType {
	case assetCloudBuildTrigger,
		assetK8sDeployment,
		"run.googleapis.com/Service",
		"run.googleapis.com/Job",
		"run.googleapis.com/WorkerPool",
		"cloudfunctions.googleapis.com/CloudFunction",
		"batch.k8s.io/CronJob",
		"geminidataanalytics.googleapis.com/DataAgent",
		assetBigQueryDataset,
		"dataform.googleapis.com/Repository":
		return true
	default:
		return false
	}
}

func cohortSignature(r extract.FactResource, containerID string, inEdges, outEdges []string) string {
	ins := slices.Clone(inEdges)
	outs := slices.Clone(outEdges)
	slices.Sort(ins)
	slices.Sort(outs)
	ins = slices.Compact(ins)
	outs = slices.Compact(outs)
	return fmt.Sprintf("%s|%s|%s|in=%s|out=%s",
		r.ProjectID, r.AssetType, containerID,
		strings.Join(ins, ","), strings.Join(outs, ","))
}

func buildCohortTitle(first extract.FactResource, members []extract.FactResource, outSigs []string, resByURI map[string]extract.FactResource) string {
	if first.AssetType == assetCloudBuildTrigger {
		prefix := "Build"
		lowerName := strings.ToLower(first.DisplayName)
		if strings.Contains(lowerName, "deploy") {
			prefix = "App Deploy"
		} else if strings.Contains(lowerName, "terraform") {
			prefix = "Terraform"
		}
		if prefix != "Build" {
			if targetProj := singleExternalTargetProject(first.ProjectID, outSigs, resByURI); targetProj != "" {
				return fmt.Sprintf("%s %s Triggers (%dx)", targetProj, prefix, len(members))
			}
		}
		return fmt.Sprintf("CI %s Triggers (%dx)", prefix, len(members))
	}
	if common := commonPrefixName(members); common != "" {
		return fmt.Sprintf("%s (%dx %s)", common, len(members), extract.ShortResourceName(first.AssetType))
	}
	return fmt.Sprintf("%s (%dx)", extract.ShortResourceName(first.AssetType), len(members))
}

func singleExternalTargetProject(srcProj string, outSigs []string, resByURI map[string]extract.FactResource) string {
	var target string
	for _, sig := range outSigs {
		_, uri, ok := strings.Cut(sig, ":")
		if !ok {
			continue
		}
		r, exists := resByURI[uri]
		if !exists || r.ProjectID == "" || r.ProjectID == srcProj || strings.EqualFold(r.ProjectID, "external") {
			continue
		}
		if target == "" {
			target = r.ProjectID
		} else if target != r.ProjectID {
			return ""
		}
	}
	return target
}

func commonPrefixName(members []extract.FactResource) string {
	if len(members) < 2 {
		return ""
	}
	best := ""
	for _, sep := range []string{"-", "_"} {
		if cand := commonDelimitedPrefix(members, sep); len(cand) > len(best) {
			best = cand
		}
	}
	return best
}

func commonDelimitedPrefix(members []extract.FactResource, sep string) string {
	parts := strings.Split(members[0].DisplayName, sep)
	if len(parts) < 2 {
		return ""
	}
	for n := len(parts); n >= 1; n-- {
		prefix := strings.Join(parts[:n], sep)
		if len(prefix) < 4 {
			break
		}
		if allMatchDelimitedPrefix(members[1:], prefix, sep) {
			return prefix
		}
	}
	return ""
}

func allMatchDelimitedPrefix(members []extract.FactResource, prefix, sep string) bool {
	prefixWithSep := prefix + sep
	for _, m := range members {
		if m.DisplayName != prefix && !strings.HasPrefix(m.DisplayName, prefixWithSep) {
			return false
		}
	}
	return true
}
