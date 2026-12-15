package stashsync

import (
	"context"
	"time"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

// trafficKey belongs in the stash of a connection: each line on the canvas shows its own traffic.
const trafficKey = "md/v1/traffic"

// Connections lists the connections that leave an instance.
type Connections interface {
	ConnectionsFrom(ctx context.Context, instanceID string) ([]string, error)
}

type connectionsAt struct {
	ids []string
	at  time.Time
}

// onConnections moves the simulator's traffic from each instance to every connection that leaves it. The scenarios
// name instances, so the lines out of an instance all show that instance's traffic. An instance whose connections
// can't be listed keeps the ones found before.
func (s *Sync) onConnections(ctx context.Context, entries []Entry) []Entry {
	api, ok := s.resources.(Connections)
	if !ok {
		return entries
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.Key != trafficKey || e.Scope.Kind != "instance" {
			out = append(out, e)
			continue
		}
		for _, id := range s.connectionsFrom(ctx, api, e.Scope.ID) {
			c := e
			c.Scope = Scope{Kind: "connection", ID: id}
			out = append(out, c)
		}
	}
	return out
}

func (s *Sync) connectionsFrom(ctx context.Context, api Connections, instance string) []string {
	cached, ok := s.connections[instance]
	if ok && s.now().Sub(cached.at) < listEvery {
		return cached.ids
	}
	lctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	ids, err := api.ConnectionsFrom(lctx, instance)
	if err != nil {
		automation.Logger(ctx).Warn("connection list failed", "instance", instance, "err", err)
		return cached.ids
	}
	s.connections[instance] = connectionsAt{ids: ids, at: s.now()}
	return ids
}
