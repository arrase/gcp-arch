package synth

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/arrase/gcp-arch/internal/extract"
	"github.com/arrase/gcp-arch/internal/icons"
	"github.com/arrase/gcp-arch/internal/manifest"
)

const lostEvidenceRationalePrefix = "Not verifiable from facts.json: "

var (
	autoOverviewSubtitleRe = regexp.MustCompile(`^[0-9]+ components? · [0-9]+ flows? · [0-9]+ governance items?$`)
	autoDetailSubtitleRe   = regexp.MustCompile(`^[0-9]+ components? · [0-9]+ flows?$`)
	autoDetailFocusRe      = regexp.MustCompile(`^End-to-end .+ (?:\([0-9]+ components?, [0-9]+ flows?\)|across [0-9]+ components? and [0-9]+ (?:functional )?flows?)$`)
)

// Reconcile synchronizes an existing architecture manifest against facts.
// When all active resource URIs and functional/transversal edges match existing, Reconcile takes a
// zero-LLM fast path (< 5ms, allowing client == nil) that refreshes edge provenance in place.
// When topology or edge deltas exist, Reconcile runs Synthesize and preserves curated human edits
// (matching component and view Title, Subtitle, FocusSummary, Notes, and valid governance lists) from existing.
func Reconcile(
	ctx context.Context,
	facts *extract.FactsFile,
	existing *manifest.Manifest,
	client ModelClient,
	reg *icons.Registry,
) (*manifest.Manifest, error) {
	if err := validateReconcileInputs(facts, existing, reg); err != nil {
		return nil, err
	}

	if fast, ok := tryZeroDeltaFastPath(facts, existing, reg); ok {
		return fast, nil
	}

	if client == nil {
		return nil, fmt.Errorf("reconcile detected architecture deltas; vertex AI model client is required")
	}

	res, err := Synthesize(ctx, facts, client, reg)
	if err != nil {
		return nil, err
	}
	preserveCuratedEdits(res.Manifest, existing, facts)

	rep, err := manifest.ValidateWithFactsAndConservation(res.Manifest, facts, reg)
	if err != nil {
		return nil, err
	}
	if rep.Status != "PASS" {
		return nil, &manifest.ValidationError{Issues: rep.Issues()}
	}
	return res.Manifest, nil
}

func validateReconcileInputs(facts *extract.FactsFile, existing *manifest.Manifest, reg *icons.Registry) error {
	if err := validateFactsAndRegistry(facts, reg); err != nil {
		return err
	}
	if existing == nil {
		return fmt.Errorf("existing manifest must not be nil")
	}
	return nil
}

func tryZeroDeltaFastPath(
	facts *extract.FactsFile,
	existing *manifest.Manifest,
	reg *icons.Registry,
) (*manifest.Manifest, bool) {
	if !resourcesMatch(existing, facts) {
		return nil, false
	}

	cur := manifest.CloneManifest(existing)
	evIdx := manifest.NewEvidenceIndexForManifest(cur, facts.Edges)
	refreshEdgeProvenance(cur, evIdx)

	if cur.IsLayeredFlow() {
		rep, valErr := manifest.ValidateWithFactsAndConservation(cur, facts, reg)
		if rep.Status != "PASS" || valErr != nil {
			return nil, false
		}
		return cur, true
	}

	if hasUnsettledProjectedPair(cur, evIdx) {
		return nil, false
	}
	if err := manifest.ValidateWithFacts(cur, facts, reg); err != nil {
		return nil, false
	}
	return cur, true
}

func resourcesMatch(m *manifest.Manifest, facts *extract.FactsFile) bool {
	factURIs := make(map[string]bool, len(facts.Resources))
	for _, r := range facts.Resources {
		factURIs[r.URI] = true
	}
	existingURIs := make(map[string]bool)
	manifest.ForEachAccountedURI(m, func(uri string) {
		existingURIs[uri] = true
	})
	if len(factURIs) != len(existingURIs) {
		return false
	}
	for uri := range factURIs {
		if !existingURIs[uri] {
			return false
		}
	}
	return true
}

func hasUnsettledProjectedPair(m *manifest.Manifest, idx *manifest.EvidenceIndex) bool {
	settled := make(map[[2]string]bool, len(m.RejectedEdges)+len(m.AcknowledgedEdges))
	for _, re := range m.RejectedEdges {
		settled[[2]string{re.From, re.To}] = true
	}
	for _, ae := range m.AcknowledgedEdges {
		settled[[2]string{ae.From, ae.To}] = true
	}
	for _, v := range m.Views {
		if v.ID == manifest.SystemIndexViewID && v.Archetype != manifest.ArchetypeLayeredFlow {
			continue
		}
		for _, e := range v.Edges {
			settled[[2]string{e.From, e.To}] = true
		}
	}
	for pair := range idx.ProjectedPairs() {
		if !settled[pair] {
			return true
		}
	}
	return false
}

func refreshEdgeProvenance(m *manifest.Manifest, idx *manifest.EvidenceIndex) {
	for vi := range m.Views {
		if m.Views[vi].ID == manifest.SystemIndexViewID && m.Views[vi].Archetype != manifest.ArchetypeLayeredFlow {
			continue
		}
		for ei := range m.Views[vi].Edges {
			m.Views[vi].Edges[ei] = refreshedEdge(m.Views[vi].Edges[ei], idx)
		}
	}
}

func refreshedEdge(e manifest.Edge, idx *manifest.EvidenceIndex) manifest.Edge {
	if e.Provenance == manifest.ProvenanceVerified {
		if _, msg := idx.WalkIssue(e); msg == "" {
			return e
		}
		if kept := filterValidParallelDirectEvidence(e, idx); len(kept) > 0 {
			e.EvidenceEdgeIDs = kept
			e.InferenceRationale = ""
			return e
		}
	} else if !strings.HasPrefix(e.InferenceRationale, lostEvidenceRationalePrefix) {
		return e
	}

	verified := e
	verified.Provenance = manifest.ProvenanceVerified
	verified.EvidenceEdgeIDs = idx.ShortestWalkForFlow(e.From, e.To, e.FlowKind)
	verified.InferenceRationale = ""
	_, msg := idx.WalkIssue(verified)
	if msg == "" {
		return verified
	}
	if e.Provenance == manifest.ProvenanceInferred {
		return e
	}
	e.Provenance = manifest.ProvenanceInferred
	e.EvidenceEdgeIDs = nil
	e.InferenceRationale = lostEvidenceRationalePrefix + msg
	return e
}

func filterValidParallelDirectEvidence(e manifest.Edge, idx *manifest.EvidenceIndex) []string {
	if len(e.EvidenceEdgeIDs) < 2 {
		return nil
	}
	kept := make([]string, 0, len(e.EvidenceEdgeIDs))
	for _, id := range e.EvidenceEdgeIDs {
		probe := e
		probe.FlowKind = manifest.FlowAdmin
		probe.EvidenceEdgeIDs = []string{id}
		if code, _ := idx.WalkIssue(probe); code == "" {
			kept = append(kept, id)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	cand := e
	cand.EvidenceEdgeIDs = kept
	if code, _ := idx.WalkIssue(cand); code == "" {
		return kept
	}
	return nil
}

func preserveCuratedEdits(dst, existing *manifest.Manifest, facts *extract.FactsFile) {
	preserveCuratedComponentEdits(dst.Components, existing.Components)
	preserveCuratedGovernanceLists(dst, existing, facts)
	preserveCuratedViewEdits(dst, existing)
}

func preserveCuratedComponentEdits(dst, existing []manifest.Component) {
	prevComp := make(map[string]manifest.Component, len(existing))
	for _, c := range existing {
		prevComp[c.ID] = c
	}
	for i := range dst {
		prev, ok := prevComp[dst[i].ID]
		if !ok {
			continue
		}
		preserveNonEmpty(&dst[i].Title, prev.Title)
		preserveNonEmpty(&dst[i].Subtitle, prev.Subtitle)
		preserveNonEmpty(&dst[i].Notes, prev.Notes)
	}
}

func preserveCuratedGovernanceLists(dst, existing *manifest.Manifest, facts *extract.FactsFile) {
	compIDs := make(map[string]bool, len(dst.Components))
	for _, c := range dst.Components {
		compIDs[c.ID] = true
	}
	preserveAcknowledgedEdges(dst, existing.AcknowledgedEdges, compIDs)
	preserveRejectedEdges(dst, existing.RejectedEdges, compIDs)
	preserveExcludedResources(dst, existing.ExcludedResources, facts)
}

func preserveAcknowledgedEdges(dst *manifest.Manifest, existing []manifest.ComponentPair, compIDs map[string]bool) {
	seen := make(map[[2]string]bool, len(existing))
	for _, ae := range existing {
		pair := [2]string{ae.From, ae.To}
		if compIDs[ae.From] && compIDs[ae.To] && !seen[pair] {
			seen[pair] = true
			dst.AcknowledgedEdges = append(dst.AcknowledgedEdges, ae)
		}
	}
}

func collectVerifiedFunctionalPairs(views []manifest.View) map[[2]string]bool {
	pairs := make(map[[2]string]bool)
	if len(views) == 0 {
		return pairs
	}
	for _, e := range views[0].Edges {
		if e.Provenance == manifest.ProvenanceVerified && e.FlowKind != manifest.FlowAdmin {
			pairs[[2]string{e.From, e.To}] = true
		}
	}
	return pairs
}

func preserveRejectedEdges(dst *manifest.Manifest, existing []manifest.RejectedEdge, compIDs map[string]bool) {
	if len(existing) == 0 {
		return
	}
	requiredFunctionalPairs := collectVerifiedFunctionalPairs(dst.Views)
	rejectedPairs := make(map[[2]string]bool, len(existing))
	for _, re := range existing {
		pair := [2]string{re.From, re.To}
		if !compIDs[re.From] || !compIDs[re.To] || strings.TrimSpace(re.Reason) == "" {
			continue
		}
		if (dst.IsLayeredFlow() && requiredFunctionalPairs[pair]) || rejectedPairs[pair] {
			continue
		}
		rejectedPairs[pair] = true
		dst.RejectedEdges = append(dst.RejectedEdges, re)
	}
	if len(rejectedPairs) > 0 {
		stripRejectedEdgesFromViews(dst, rejectedPairs)
	}
}

func preserveExcludedResources(dst *manifest.Manifest, existing []manifest.ExcludedResource, facts *extract.FactsFile) {
	if len(existing) == 0 || facts == nil {
		return
	}
	factURIs := make(map[string]bool, len(facts.Resources))
	for _, r := range facts.Resources {
		factURIs[r.URI] = true
	}
	accounted := make(map[string]bool)
	manifest.ForEachAccountedURI(dst, func(uri string) {
		accounted[uri] = true
	})
	for _, ex := range existing {
		if ex.URI != "" && factURIs[ex.URI] && !accounted[ex.URI] && strings.TrimSpace(ex.Reason) != "" {
			accounted[ex.URI] = true
			dst.ExcludedResources = append(dst.ExcludedResources, ex)
		}
	}
}

func stripRejectedEdgesFromViews(dst *manifest.Manifest, rejectedPairs map[[2]string]bool) {
	for vi := range dst.Views {
		v := &dst.Views[vi]
		prevCount := len(v.Edges)
		filtered := v.Edges[:0]
		for _, e := range v.Edges {
			if !rejectedPairs[[2]string{e.From, e.To}] {
				filtered = append(filtered, e)
			}
		}
		v.Edges = filtered
		if len(v.Edges) == prevCount {
			continue
		}
		if v.ID == manifest.SystemIndexViewID && autoOverviewSubtitleRe.MatchString(v.Subtitle) {
			v.Subtitle = overviewSubtitle(len(dst.Components), len(v.Edges), len(dst.TransversalItems))
		} else if v.ID != manifest.SystemIndexViewID && autoDetailSubtitleRe.MatchString(v.Subtitle) {
			v.Subtitle = detailViewAutoSubtitle(len(v.Placements), len(v.Edges))
		}
	}
}

func preserveCuratedViewEdits(dst, existing *manifest.Manifest) {
	prevView := make(map[string]manifest.View, len(existing.Views))
	for _, v := range existing.Views {
		prevView[v.ID] = v
	}
	prevAutoOverviewSub := ""
	prevAutoOverviewFocus := ""
	if v0, ok := prevView[manifest.SystemIndexViewID]; ok {
		prevAutoOverviewSub = overviewSubtitle(len(existing.Components), len(v0.Edges), len(existing.TransversalItems))
		prevAutoOverviewFocus = overviewAutoFocusSummary(len(existing.Components), len(v0.Edges))
	}

	for i := range dst.Views {
		v := &dst.Views[i]
		prev, ok := prevView[v.ID]
		if !ok {
			continue
		}
		preserveNonEmpty(&v.Title, prev.Title)
		if !isAutoViewSubtitle(v.ID, prev, prevAutoOverviewSub) {
			preserveNonEmpty(&v.Subtitle, prev.Subtitle)
		}
		if !isAutoViewFocusSummary(v.ID, prev.FocusSummary, prevAutoOverviewFocus) {
			preserveNonEmpty(&v.FocusSummary, prev.FocusSummary)
		}
		preserveNonEmpty(&v.Notes, prev.Notes)
	}
}

func isAutoViewSubtitle(viewID string, prev manifest.View, prevAutoOverviewSub string) bool {
	if viewID == manifest.SystemIndexViewID {
		return prev.Subtitle == prevAutoOverviewSub || autoOverviewSubtitleRe.MatchString(prev.Subtitle)
	}
	prevAutoDetail := detailViewAutoSubtitle(len(prev.Placements), len(prev.Edges))
	return prev.Subtitle == prevAutoDetail || autoDetailSubtitleRe.MatchString(prev.Subtitle)
}

func isAutoViewFocusSummary(viewID, focus, prevAutoOverviewFocus string) bool {
	if viewID == manifest.SystemIndexViewID && focus == prevAutoOverviewFocus {
		return true
	}
	return autoDetailFocusRe.MatchString(focus)
}

func preserveNonEmpty(dst *string, prev string) {
	if strings.TrimSpace(prev) != "" {
		*dst = prev
	}
}
