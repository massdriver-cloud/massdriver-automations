package stashsync

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestConnectionTargetWritesEveryLineOut(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
prometheus: {url: http://prometheus:9090}
metrics:
  - resource_type: service
    cloud_id: .payload.job
    stash: {connection: '.connections[]'}
    key: md/v1/traffic
    field: rps
    prometheus: {query: 'rps{job="{{cloud_id}}"}'}
`))
	if err != nil {
		t.Fatal(err)
	}
	api := res("billing-dev-claims", map[string]any{"job": "claims"})
	api.Connections = []string{"c-1", "c-2"}
	idle := res("billing-dev-ledger", map[string]any{"job": "ledger"})
	groups, err := resolve(t.Context(), cfg, fakeResources{"service": {api, idle}})
	if err != nil {
		t.Fatal(err)
	}
	var got []Scope
	for _, g := range groups {
		got = append(got, g.scope)
	}
	want := []Scope{{Kind: "connection", ID: "c-1"}, {Kind: "connection", ID: "c-2"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scopes = %v, want %v", got, want)
	}
}

type fakeConnections struct {
	fakeResources
	from  map[string][]string
	err   error
	calls int
}

func (f *fakeConnections) ConnectionsFrom(_ context.Context, instance string) ([]string, error) {
	f.calls++
	return f.from[instance], f.err
}

func TestSimulatedTrafficMovesToConnections(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	api := &fakeConnections{from: map[string][]string{"billing-dev-claims": {"c-1", "c-2"}}}
	s := &Sync{resources: api, now: func() time.Time { return now }, connections: map[string]connectionsAt{}}
	in := []Entry{
		instance("billing-dev-claims", trafficKey, map[string]any{"rps": 1.0}),
		instance("billing-dev-claims", "md/v1/health", map[string]any{"state": "healthy"}),
		instance("billing-dev-db", trafficKey, map[string]any{"rps": 2.0}),
	}
	got := s.onConnections(t.Context(), in)
	var ids []string
	for _, e := range got {
		ids = append(ids, e.id())
	}
	want := []string{"connection/c-1/md/v1/traffic", "connection/c-2/md/v1/traffic", "instance/billing-dev-claims/md/v1/health"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("entries = %v, want %v", ids, want)
	}

	api.err = errors.New("boom")
	s.onConnections(t.Context(), in)
	if api.calls != 2 {
		t.Errorf("calls = %d, want the list cached for listEvery", api.calls)
	}
	now = now.Add(listEvery)
	if got := s.connectionsFrom(t.Context(), api, "billing-dev-claims"); !reflect.DeepEqual(got, []string{"c-1", "c-2"}) {
		t.Errorf("after a failed list = %v, want the connections found before", got)
	}
}
