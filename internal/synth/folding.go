package synth

import (
	"cmp"
	"maps"
	"slices"

	"github.com/arrase/gcp-arch/internal/extract"
)

func makeFoldResolver(foldTargetURI map[string]string) func(string) string {
	return func(uri string) string {
		for range 4 {
			next, ok := foldTargetURI[uri]
			if !ok || next == uri {
				break
			}
			uri = next
		}
		return uri
	}
}

func groupFoldedChildren(
	foldTargetURI map[string]string,
	resolveRep func(string) string,
	resByURI map[string]extract.FactResource,
) map[string][]extract.FactResource {
	grouped := make(map[string][]extract.FactResource)
	for foldedURI := range foldTargetURI {
		rep := resolveRep(foldedURI)
		grouped[rep] = append(grouped[rep], resByURI[foldedURI])
	}
	for rep := range grouped {
		slices.SortFunc(grouped[rep], func(a, b extract.FactResource) int {
			return cmp.Compare(a.URI, b.URI)
		})
	}
	return grouped
}

func detectOneToOneFolds(
	sortedRes []extract.FactResource,
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
) (map[string]string, map[string][]extract.FactEdge) {
	foldTarget := make(map[string]string)
	foldedEdges := make(map[string][]extract.FactEdge)

	foldK8sServicesToDeployments(sortedEdges, resByURI, foldTarget, foldedEdges)
	foldK8sIngressToWorkloads(sortedEdges, resByURI, foldTarget, foldedEdges)
	foldBackendServicesToForwardingRules(sortedEdges, resByURI, foldTarget, foldedEdges)
	foldVpnGatewaysToTunnels(sortedRes, resByURI, foldTarget)
	foldPubSubSubscriptionsToTopics(sortedEdges, resByURI, foldTarget, foldedEdges)

	return foldTarget, foldedEdges
}

func foldK8sServicesToDeployments(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	svcToDeps := make(map[string][]extract.FactEdge)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeK8sServiceSelector {
			continue
		}
		fr, okF := resByURI[e.FromURI]
		to, okT := resByURI[e.ToURI]
		if okF && okT && fr.AssetType == "k8s.io/Service" && to.AssetType == assetK8sDeployment {
			svcToDeps[fr.URI] = append(svcToDeps[fr.URI], e)
		}
	}
	for _, svcURI := range slices.Sorted(maps.Keys(svcToDeps)) {
		es := svcToDeps[svcURI]
		if len(es) == 1 {
			depURI := es[0].ToURI
			foldTarget[svcURI] = depURI
			foldedEdges[depURI] = append(foldedEdges[depURI], es[0])
		}
	}
}

func foldK8sIngressToWorkloads(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	ingToBackends := make(map[string][]extract.FactEdge)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeK8sIngressBackend {
			continue
		}
		if fr, ok := resByURI[e.FromURI]; ok && fr.AssetType == "networking.k8s.io/Ingress" {
			ingToBackends[fr.URI] = append(ingToBackends[fr.URI], e)
		}
	}
	for _, ingURI := range slices.Sorted(maps.Keys(ingToBackends)) {
		es := ingToBackends[ingURI]
		if len(es) != 1 {
			continue
		}
		targetURI := es[0].ToURI
		if depURI, ok := foldTarget[targetURI]; ok {
			foldTarget[ingURI] = depURI
			foldedEdges[depURI] = append(foldedEdges[depURI], es[0])
		} else if toR, ok := resByURI[targetURI]; ok && toR.AssetType == assetK8sDeployment {
			foldTarget[ingURI] = targetURI
			foldedEdges[targetURI] = append(foldedEdges[targetURI], es[0])
		}
	}
}

func foldBackendServicesToForwardingRules(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	frOutBS := make(map[string][]extract.FactEdge)
	bsInFR := make(map[string][]extract.FactEdge)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeConfigRef {
			continue
		}
		fr := resByURI[e.FromURI]
		to := resByURI[e.ToURI]
		isFR := fr.AssetType == "compute.googleapis.com/GlobalForwardingRule" || fr.AssetType == "compute.googleapis.com/ForwardingRule"
		if isFR && to.AssetType == "compute.googleapis.com/BackendService" {
			frOutBS[fr.URI] = append(frOutBS[fr.URI], e)
			bsInFR[to.URI] = append(bsInFR[to.URI], e)
		}
	}
	for _, bsURI := range slices.Sorted(maps.Keys(bsInFR)) {
		inEs := bsInFR[bsURI]
		if len(inEs) == 1 && len(frOutBS[inEs[0].FromURI]) == 1 {
			frURI := inEs[0].FromURI
			foldTarget[bsURI] = frURI
			foldedEdges[frURI] = append(foldedEdges[frURI], inEs[0])
		}
	}
}

func foldVpnGatewaysToTunnels(
	sortedRes []extract.FactResource,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
) {
	tunnelsByGW := make(map[string][]extract.FactResource)
	for _, r := range sortedRes {
		if r.AssetType != "compute.googleapis.com/VpnTunnel" || r.ParentURI == "" {
			continue
		}
		if pr, ok := resByURI[r.ParentURI]; ok && (pr.AssetType == "compute.googleapis.com/VpnGateway" || pr.AssetType == "compute.googleapis.com/TargetVpnGateway") {
			tunnelsByGW[pr.URI] = append(tunnelsByGW[pr.URI], r)
		}
	}
	for _, gwURI := range slices.Sorted(maps.Keys(tunnelsByGW)) {
		tunnels := tunnelsByGW[gwURI]
		if len(tunnels) == 1 {
			foldTarget[gwURI] = tunnels[0].URI
		}
	}
}

func foldPubSubSubscriptionsToTopics(
	sortedEdges []extract.FactEdge,
	resByURI map[string]extract.FactResource,
	foldTarget map[string]string,
	foldedEdges map[string][]extract.FactEdge,
) {
	subToTopic := make(map[string][]extract.FactEdge)
	subsByTopic := make(map[string][]string)
	for _, e := range sortedEdges {
		if e.Kind != extract.EdgeConfigRef || e.Detail != "subscription" {
			continue
		}
		fr := resByURI[e.FromURI]
		to := resByURI[e.ToURI]
		if fr.AssetType != "pubsub.googleapis.com/Topic" || to.AssetType != "pubsub.googleapis.com/Subscription" {
			continue
		}
		subToTopic[to.URI] = append(subToTopic[to.URI], e)
		subsByTopic[fr.URI] = extract.AppendUnique(subsByTopic[fr.URI], to.URI)
	}
	for _, subURI := range slices.Sorted(maps.Keys(subToTopic)) {
		es := subToTopic[subURI]
		if len(es) == 1 && len(subsByTopic[es[0].FromURI]) == 1 {
			topicURI := es[0].FromURI
			foldTarget[subURI] = topicURI
			foldedEdges[topicURI] = append(foldedEdges[topicURI], es[0])
		}
	}
}
