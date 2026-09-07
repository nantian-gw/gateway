package admin

import (
	"sync"
	"time"

	"github.com/nantian-gw/gateway/internal/constants"
	"github.com/nantian-gw/gateway/internal/ir"
	"github.com/nantian-gw/gateway/internal/observability"
)

type snapshotDetailIndexCache struct {
	mu      sync.RWMutex
	current *snapshotDetailIndex
	metrics *observability.Metrics
}

type snapshotDetailIndex struct {
	snapshot        *ir.Snapshot
	listenerList    []ir.Listener
	routeList       routeListResponse
	visibleBackends []ir.BackendCluster
	listeners       map[string]ir.Listener
	backends        map[detailBackendKey]ir.BackendCluster
	routes          map[detailRouteKey]any
}

type detailBackendKey struct {
	namespace string
	name      string
}

type detailRouteKey struct {
	kind      string
	namespace string
	name      string
}

func newSnapshotDetailIndexCache(metrics *observability.Metrics) *snapshotDetailIndexCache {
	return &snapshotDetailIndexCache{metrics: metrics}
}

func (c *snapshotDetailIndexCache) get(snapshot *ir.Snapshot) *snapshotDetailIndex {
	if snapshot == nil {
		return nil
	}

	c.mu.RLock()
	current := c.current
	c.mu.RUnlock()
	if current != nil && current.snapshot == snapshot {
		return current
	}

	startedAt := time.Now()
	built := buildSnapshotDetailIndex(snapshot)
	c.observeBuildDuration(time.Since(startedAt))

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil && c.current.snapshot == snapshot {
		return c.current
	}
	c.current = built
	return built
}

func (c *snapshotDetailIndexCache) observeBuildDuration(duration time.Duration) {
	if c == nil || c.metrics == nil || c.metrics.AdminDetailIndexBuildDurationSeconds == nil {
		return
	}
	c.metrics.AdminDetailIndexBuildDurationSeconds.Observe(duration.Seconds())
}

func buildSnapshotDetailIndex(snapshot *ir.Snapshot) *snapshotDetailIndex {
	if snapshot == nil {
		return nil
	}

	visible := visibleBackends(snapshot, false)
	listeners := displayListeners(snapshot.Listeners)
	routes := buildSnapshotRouteLists(snapshot)
	index := &snapshotDetailIndex{
		snapshot:        snapshot,
		listenerList:    listeners,
		routeList:       routes,
		visibleBackends: append([]ir.BackendCluster(nil), visible...),
		listeners:       make(map[string]ir.Listener, len(listeners)),
		backends:        make(map[detailBackendKey]ir.BackendCluster, len(visible)),
		routes:          make(map[detailRouteKey]any, len(snapshot.HTTPRoutes)+len(snapshot.GRPCRoutes)+len(snapshot.StreamRoutes)),
	}

	for _, listener := range index.listenerList {
		if listener.Name == "" {
			continue
		}
		index.listeners[listener.Name] = listener
	}

	for _, backend := range index.visibleBackends {
		if backend.Namespace == "" || backend.Name == "" {
			continue
		}
		index.backends[detailBackendKey{
			namespace: backend.Namespace,
			name:      backend.Name,
		}] = backend
	}

	for _, route := range snapshot.HTTPRoutes {
		if route.Namespace == "" || route.Name == "" {
			continue
		}
		index.routes[detailRouteKey{
			kind:      constants.ProtocolHTTP,
			namespace: route.Namespace,
			name:      route.Name,
		}] = route
	}

	for _, route := range snapshot.GRPCRoutes {
		if route.Namespace == "" || route.Name == "" {
			continue
		}
		index.routes[detailRouteKey{
			kind:      constants.ProtocolGRPC,
			namespace: route.Namespace,
			name:      route.Name,
		}] = route
	}

	for _, route := range snapshot.StreamRoutes {
		if route.Namespace == "" || route.Name == "" {
			continue
		}
		kind := canonicalRouteKind(route.Kind)
		if kind == "" {
			continue
		}
		index.routes[detailRouteKey{
			kind:      kind,
			namespace: route.Namespace,
			name:      route.Name,
		}] = route
	}

	return index
}

func (i *snapshotDetailIndex) listenersList() []ir.Listener {
	if i == nil {
		return nil
	}
	return i.listenerList
}

func (i *snapshotDetailIndex) routeLists() routeListResponse {
	if i == nil {
		return newRouteListResponse()
	}
	return i.routeList
}

func (i *snapshotDetailIndex) visibleBackendList() []ir.BackendCluster {
	if i == nil {
		return nil
	}
	return i.visibleBackends
}

func (i *snapshotDetailIndex) listener(name string) (ir.Listener, bool) {
	if i == nil {
		return ir.Listener{}, false
	}

	item, ok := i.listeners[name]
	return item, ok
}

func (i *snapshotDetailIndex) backend(namespace, name string) (ir.BackendCluster, bool) {
	if i == nil {
		return ir.BackendCluster{}, false
	}

	item, ok := i.backends[detailBackendKey{
		namespace: namespace,
		name:      name,
	}]
	return item, ok
}

func (i *snapshotDetailIndex) route(kind, namespace, name string) (any, bool, error) {
	if i == nil {
		return nil, false, nil
	}

	canonicalKind, err := parseRequiredRouteKind(kind)
	if err != nil {
		return nil, false, err
	}

	item, ok := i.routes[detailRouteKey{
		kind:      canonicalKind,
		namespace: namespace,
		name:      name,
	}]
	return item, ok, nil
}

func (s *Server) snapshotDetailIndex(snapshot *ir.Snapshot) *snapshotDetailIndex {
	if s == nil {
		return nil
	}
	return s.detailIndex.get(snapshot)
}
