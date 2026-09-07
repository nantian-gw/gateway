package admin

import (
	"net/url"
	"strings"

	"github.com/nantian-gw/gateway/internal/constants"
	"github.com/nantian-gw/gateway/internal/ir"
)

type routeListResponse struct {
	HTTP   []ir.HTTPRoute   `json:"http"`
	GRPC   []ir.GRPCRoute   `json:"grpc"`
	Stream []ir.StreamRoute `json:"stream"`
}

func newRouteListResponse() routeListResponse {
	return routeListResponse{
		HTTP:   make([]ir.HTTPRoute, 0),
		GRPC:   make([]ir.GRPCRoute, 0),
		Stream: make([]ir.StreamRoute, 0),
	}
}

func buildSnapshotRouteLists(snapshot *ir.Snapshot) routeListResponse {
	routes := newRouteListResponse()
	if snapshot == nil {
		return routes
	}

	routes.HTTP = append(routes.HTTP, snapshot.HTTPRoutes...)
	routes.GRPC = append(routes.GRPC, snapshot.GRPCRoutes...)
	routes.Stream = append(routes.Stream, snapshot.StreamRoutes...)
	sortDefaultRouteLists(routes)
	return routes
}

func sortDefaultRouteLists(routes routeListResponse) {
	sortHTTPRoutes(routes.HTTP, routeSortByNamespace, sortOrderAscending)
	sortGRPCRoutes(routes.GRPC, routeSortByNamespace, sortOrderAscending)
	sortStreamRoutes(routes.Stream, routeSortByNamespace, sortOrderAscending)
}

func filterListeners(listeners []ir.Listener, query url.Values, maxListItems int) ([]ir.Listener, pageMetadata, error) {
	sortField, err := parseListenerSortField(query.Get("sort"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	order, err := parseSortOrder(query.Get("order"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	pagination, err := parseListPagination(query)
	if err != nil {
		return nil, pageMetadata{}, err
	}

	name := strings.TrimSpace(query.Get("name"))
	hostname := strings.TrimSpace(query.Get("hostname"))
	attachedRoute := strings.TrimSpace(query.Get("attachedRoute"))
	protocol, err := parseProtocolFilter(query.Get("protocol"))
	if err != nil {
		return nil, pageMetadata{}, err
	}

	out := make([]ir.Listener, 0, len(listeners))
	for _, listener := range listeners {
		if name != "" && listener.Name != name {
			continue
		}
		if protocol != "" && canonicalProtocol(listener.Protocol) != protocol {
			continue
		}
		if hostname != "" && !stringSliceContains(listener.Hostnames, hostname) {
			continue
		}
		if attachedRoute != "" && !stringSliceContains(listener.AttachedRoutes, attachedRoute) {
			continue
		}
		out = append(out, listener)
	}

	sortListeners(out, sortField, order)
	paged, meta := paginateSliceWithMetadata(out, pagination, maxListItems)
	return paged, meta, nil
}

func filterRoutes(snapshot *ir.Snapshot, query url.Values, maxListItems int) (routeListResponse, pageMetadata, error) {
	return filterRouteLists(buildSnapshotRouteLists(snapshot), query, maxListItems)
}

func filterRouteLists(source routeListResponse, query url.Values, maxListItems int) (routeListResponse, pageMetadata, error) {
	response := newRouteListResponse()

	kind, err := parseRouteKindFilter(query.Get("kind"))
	if err != nil {
		return response, pageMetadata{}, err
	}
	sortField, err := parseRouteSortField(query.Get("sort"))
	if err != nil {
		return response, pageMetadata{}, err
	}
	order, err := parseSortOrder(query.Get("order"))
	if err != nil {
		return response, pageMetadata{}, err
	}
	pagination, err := parseRoutePagination(query, kind)
	if err != nil {
		return response, pageMetadata{}, err
	}

	namespace := strings.TrimSpace(query.Get("namespace"))
	name := strings.TrimSpace(query.Get("name"))
	hostname := strings.TrimSpace(query.Get("hostname"))
	hasFilters := namespace != "" || name != "" || hostname != ""
	usesCachedDefaultOrder := sortField == routeSortByNamespace && order == sortOrderAscending
	paginationRequested := query.Get("limit") != "" || query.Get("offset") != ""

	if !hasFilters && usesCachedDefaultOrder {
		return cachedRouteListResponse(source, kind, pagination, paginationRequested, maxListItems)
	}

	response = newRouteListResponseWithCapacity(source, kind)
	if kind == "" || kind == constants.ProtocolHTTP {
		for _, route := range source.HTTP {
			if !httpRouteMatches(route, namespace, name, hostname) {
				continue
			}
			response.HTTP = append(response.HTTP, route)
		}
	}
	if kind == "" || kind == constants.ProtocolGRPC {
		for _, route := range source.GRPC {
			if !grpcRouteMatches(route, namespace, name, hostname) {
				continue
			}
			response.GRPC = append(response.GRPC, route)
		}
	}
	if kind == "" || kind == constants.ProtocolTCP || kind == constants.ProtocolUDP || kind == constants.ProtocolTLS {
		for _, route := range source.Stream {
			if kind != "" && canonicalRouteKind(route.Kind) != kind {
				continue
			}
			if !streamRouteMatches(route, namespace, name, hostname) {
				continue
			}
			response.Stream = append(response.Stream, route)
		}
	}

	if !usesCachedDefaultOrder {
		sortHTTPRoutes(response.HTTP, sortField, order)
		sortGRPCRoutes(response.GRPC, sortField, order)
		sortStreamRoutes(response.Stream, sortField, order)
	}

	if kind != "" {
		switch kind {
		case constants.ProtocolHTTP:
			if paginationRequested {
				paged, meta := paginateSliceWithMetadata(response.HTTP, pagination, maxListItems)
				response.HTTP = paged
				return response, meta, nil
			}
		case constants.ProtocolGRPC:
			if paginationRequested {
				paged, meta := paginateSliceWithMetadata(response.GRPC, pagination, maxListItems)
				response.GRPC = paged
				return response, meta, nil
			}
		default:
			if paginationRequested {
				paged, meta := paginateSliceWithMetadata(response.Stream, pagination, maxListItems)
				response.Stream = paged
				return response, meta, nil
			}
		}
	}

	return response, pageMetadata{}, nil
}

func newRouteListResponseWithCapacity(source routeListResponse, kind string) routeListResponse {
	response := newRouteListResponse()
	if kind == "" || kind == constants.ProtocolHTTP {
		response.HTTP = make([]ir.HTTPRoute, 0, len(source.HTTP))
	}
	if kind == "" || kind == constants.ProtocolGRPC {
		response.GRPC = make([]ir.GRPCRoute, 0, len(source.GRPC))
	}
	if kind == "" || kind == constants.ProtocolTCP || kind == constants.ProtocolUDP || kind == constants.ProtocolTLS {
		response.Stream = make([]ir.StreamRoute, 0, len(source.Stream))
	}
	return response
}

func cachedRouteListResponse(
	source routeListResponse,
	kind string,
	pagination listPagination,
	paginationRequested bool,
	maxListItems int,
) (routeListResponse, pageMetadata, error) {
	response := newRouteListResponse()
	if kind == "" {
		response.HTTP = source.HTTP
		response.GRPC = source.GRPC
		response.Stream = source.Stream
		return response, pageMetadata{}, nil
	}

	switch kind {
	case constants.ProtocolHTTP:
		if paginationRequested {
			paged, meta := paginateSliceWithMetadata(source.HTTP, pagination, maxListItems)
			response.HTTP = paged
			return response, meta, nil
		}
		response.HTTP = source.HTTP
	case constants.ProtocolGRPC:
		if paginationRequested {
			paged, meta := paginateSliceWithMetadata(source.GRPC, pagination, maxListItems)
			response.GRPC = paged
			return response, meta, nil
		}
		response.GRPC = source.GRPC
	default:
		for _, route := range source.Stream {
			if canonicalRouteKind(route.Kind) == kind {
				response.Stream = append(response.Stream, route)
			}
		}
		if paginationRequested {
			paged, meta := paginateSliceWithMetadata(response.Stream, pagination, maxListItems)
			response.Stream = paged
			return response, meta, nil
		}
	}
	return response, pageMetadata{}, nil
}

func filterBackends(allBackends, visible []ir.BackendCluster, query url.Values, maxListItems int) ([]ir.BackendCluster, pageMetadata, error) {
	sortField, err := parseBackendSortField(query.Get("sort"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	order, err := parseSortOrder(query.Get("order"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	pagination, err := parseListPagination(query)
	if err != nil {
		return nil, pageMetadata{}, err
	}

	includeAll, err := parseIncludeAllBackends(query.Get("all"))
	if err != nil {
		return nil, pageMetadata{}, err
	}

	namespace := strings.TrimSpace(query.Get("namespace"))
	name := strings.TrimSpace(query.Get("name"))
	protocol, err := parseBackendProtocolFilter(query.Get("protocol"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	service := strings.TrimSpace(query.Get("service"))

	source := visible
	if includeAll {
		source = allBackends
	}

	out := make([]ir.BackendCluster, 0, len(source))
	for _, backend := range source {
		if namespace != "" && backend.Namespace != namespace {
			continue
		}
		if name != "" && backend.Name != name {
			continue
		}
		if protocol != "" && canonicalBackendProtocol(backend.Protocol) != protocol {
			continue
		}
		if service != "" && backend.Metadata["service"] != service {
			continue
		}
		out = append(out, backend)
	}

	sortBackends(out, sortField, order)
	paged, meta := paginateSliceWithMetadata(out, pagination, maxListItems)
	return paged, meta, nil
}

func filterNodes(nodes []ir.NodeStatus, query url.Values, maxListItems int) ([]ir.NodeStatus, pageMetadata, error) {
	sortField, err := parseNodeSortField(query.Get("sort"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	order, err := parseSortOrder(query.Get("order"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	pagination, err := parseListPagination(query)
	if err != nil {
		return nil, pageMetadata{}, err
	}

	nodeID := strings.TrimSpace(query.Get("nodeId"))
	cluster := strings.TrimSpace(query.Get("cluster"))
	connected, err := parseOptionalBool(query.Get("connected"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	ready, err := parseOptionalBool(query.Get("ready"))
	if err != nil {
		return nil, pageMetadata{}, err
	}
	version := strings.TrimSpace(query.Get("version"))

	out := make([]ir.NodeStatus, 0, len(nodes))
	for _, node := range nodes {
		if nodeID != "" && node.NodeID != nodeID {
			continue
		}
		if cluster != "" && node.Cluster != cluster {
			continue
		}
		if connected != nil && node.Connected != *connected {
			continue
		}
		if ready != nil && node.Ready != *ready {
			continue
		}
		if version != "" && node.LastAckVersion != version && node.LastSentVersion != version && node.LastNackVersion != version {
			continue
		}
		out = append(out, node)
	}

	sortNodes(out, sortField, order)
	paged, meta := paginateSliceWithMetadata(out, pagination, maxListItems)
	return paged, meta, nil
}

func findNode(nodes []ir.NodeStatus, nodeID string) (ir.NodeStatus, bool) {
	for _, node := range nodes {
		if node.NodeID == nodeID {
			return node, true
		}
	}

	return ir.NodeStatus{}, false
}

func httpRouteMatches(route ir.HTTPRoute, namespace, name, hostname string) bool {
	if namespace != "" && route.Namespace != namespace {
		return false
	}
	if name != "" && route.Name != name {
		return false
	}
	if hostname != "" && !stringSliceContains(route.Hostnames, hostname) {
		return false
	}
	return true
}

func grpcRouteMatches(route ir.GRPCRoute, namespace, name, hostname string) bool {
	if namespace != "" && route.Namespace != namespace {
		return false
	}
	if name != "" && route.Name != name {
		return false
	}
	if hostname != "" && !stringSliceContains(route.Hostnames, hostname) {
		return false
	}
	return true
}

func streamRouteMatches(route ir.StreamRoute, namespace, name, hostname string) bool {
	if namespace != "" && route.Namespace != namespace {
		return false
	}
	if name != "" && route.Name != name {
		return false
	}
	if hostname == "" {
		return true
	}

	for _, rule := range route.Rules {
		for _, match := range rule.Matches {
			if match.SNIHostname == hostname {
				return true
			}
		}
	}

	return false
}
