package stashsync

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
)

//go:embed testdata/widget_catalog.json
var catalogJSON []byte

var start = time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)

type setCall struct {
	Scope map[string]any
	Key   string
	Input map[string]any
}

// fakeAPI serves the stash mutation and the widget catalog of the Massdriver API.
type fakeAPI struct {
	mu          sync.Mutex
	sets        []setCall
	catalogDown bool
	reject      string
	// resources are the items of the resources query, by resource type.
	resources     map[string][]map[string]any
	resourcesDown bool
	resourceLists int
}

var opName = regexp.MustCompile(`(?:query|mutation) (\w+)`)

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &req)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch opName.FindStringSubmatch(req.Query)[1] {
	case "WidgetCatalog":
		if f.catalogDown {
			http.Error(w, "unavailable", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"alphaWidgetCatalog":` + string(catalogJSON) + `}}`))
	case "Resources":
		f.resourceLists++
		if f.resourcesDown {
			http.Error(w, "unavailable", http.StatusBadRequest)
			return
		}
		rt := req.Variables["filter"].(map[string]any)["resourceType"].(map[string]any)["eq"].(string)
		items := f.resources[rt]
		if items == nil {
			items = []map[string]any{}
		}
		b, _ := json.Marshal(map[string]any{"data": map[string]any{"resources": map[string]any{
			"cursor": map[string]any{"next": nil}, "items": items}}})
		_, _ = w.Write(b)
	case "SetStashEntry":
		if req.Variables["org"] != "tendwell-health" {
			http.Error(w, "wrong org", http.StatusBadRequest)
			return
		}
		call := setCall{Scope: req.Variables["scope"].(map[string]any), Key: req.Variables["key"].(string),
			Input: req.Variables["input"].(map[string]any)}
		if f.reject != "" {
			_, _ = w.Write([]byte(`{"data":{"alphaSetStashEntry":{"successful":false,"messages":[{"field":"value","message":"` + f.reject + `"}],"result":null}}}`))
			return
		}
		f.sets = append(f.sets, call)
		_, _ = w.Write([]byte(`{"data":{"alphaSetStashEntry":{"successful":true,"messages":[],"result":{"key":"` + call.Key + `"}}}}`))
	}
}

func (f *fakeAPI) calls() []setCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]setCall(nil), f.sets...)
}

// fakeSource returns numbers by query text: the PromQL, or the CloudWatch alarm name, or the metric name with its
// dimensions, such as `RequestCount LoadBalancer=app/x/1`, or without them.
type fakeSource struct {
	mu     sync.Mutex
	values map[string]float64
	errs   map[string]error
}

func (f *fakeSource) Query(_ context.Context, q Query) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	switch q := q.(type) {
	case *PrometheusQuery:
		names = []string{q.Query}
	case *CloudWatchQuery:
		full := q.Metric + q.Alarm
		for _, k := range sortedKeys(q.Dimensions) {
			full += " " + k + "=" + q.Dimensions[k]
		}
		names = []string{full, q.Metric + q.Alarm}
	}
	for _, name := range names {
		if err, ok := f.errs[name]; ok {
			return 0, err
		}
		if v, ok := f.values[name]; ok {
			return v, nil
		}
	}
	return 0, ErrNoData
}

func (f *fakeSource) set(name string, v float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[name] = v
}

type env struct {
	api   *fakeAPI
	src   *fakeSource
	clock time.Time
	s     *Sync
}

func setup(t *testing.T, cfgYAML string) *env {
	t.Helper()
	cfg, err := ParseConfig([]byte(cfgYAML))
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{resources: map[string][]map[string]any{
		"service": {resource("billing-dev-claims", map[string]any{"job": "claims"})},
		"aws-alb": {resource("billing-dev-app", map[string]any{
			"arn": "arn:aws:elasticloadbalancing:us-east-1:1:loadbalancer/app/billing-dev-app/abc"})},
	}}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	e := &env{api: api, src: &fakeSource{values: map[string]float64{}, errs: map[string]error{}}, clock: start}
	client := &massdriver.Client{Endpoint: srv.URL, OrganizationID: "tendwell-health", APIKey: "md_test"}
	sources := map[string]Source{"prometheus": e.src, "cloudwatch": e.src}
	e.s = New(cfg, &GraphQLStash{API: client}, client, sources, func() time.Time { return e.clock }, nil)
	return e
}

// resource is a resource produced by an instance of the billing-dev environment.
func resource(instance string, payload map[string]any) map[string]any {
	return map[string]any{"id": instance + ".main", "name": "main", "field": "main", "payload": payload,
		"attributes": map[string]any{}, "instance": map[string]any{"id": instance,
			"environment": map[string]any{"id": "billing-dev", "project": map[string]any{"id": "billing"}},
			"component":   map[string]any{"id": strings.Replace(instance, "-dev-", "-", 1)}}}
}

func (e *env) cycle(t *testing.T) {
	t.Helper()
	if done := e.s.Cycle(context.Background()); done {
		t.Fatal("cycle reported done")
	}
}

func decode(t *testing.T, s any) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s.(string)), &m); err != nil {
		t.Fatalf("value %q: %v", s, err)
	}
	return m
}

const trafficMetrics = `
prometheus:
  url: http://prometheus:9090
metrics:
  - {resource_type: service, cloud_id: .payload.job, key: md/v1/traffic, field: rps, prometheus: {query: 'rps{job="{{cloud_id}}"}'}}
  - {resource_type: service, cloud_id: .payload.job, key: md/v1/traffic, field: errors_5m, prometheus: {query: 'errors{job="{{cloud_id}}"}'}}
  - {resource_type: service, cloud_id: .payload.job, key: md/v1/traffic, field: p95_ms, prometheus: {query: 'p95{job="{{cloud_id}}"}'}, scale: 1000}
`

const (
	claimsRPS    = `rps{job="claims"}`
	claimsErrors = `errors{job="claims"}`
	claimsP95    = `p95{job="claims"}`
)

func TestFieldsOfOneKeyAreOneWrite(t *testing.T) {
	e := setup(t, trafficMetrics)
	e.src.values = map[string]float64{claimsRPS: 41.256, claimsErrors: 2.6, claimsP95: 0.1234}
	e.cycle(t)

	calls := e.api.calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %+v", calls)
	}
	c := calls[0]
	if !reflect.DeepEqual(c.Scope, map[string]any{"instance": "billing-dev-claims"}) || c.Key != "md/v1/traffic" {
		t.Errorf("target = %v %s", c.Scope, c.Key)
	}
	if c.Input["format"] != "JSON" || c.Input["ttl"] != float64(180) {
		t.Errorf("input = %v", c.Input)
	}
	// errors_5m is an integer in the widget schema, so it is rounded.
	want := map[string]any{"rps": 41.26, "errors_5m": float64(3), "p95_ms": 123.4}
	if got := decode(t, c.Input["value"]); !reflect.DeepEqual(got, want) {
		t.Errorf("value = %v, want %v", got, want)
	}
}

func TestWritesOnlyWhenChangedAndBeforeExpiry(t *testing.T) {
	e := setup(t, trafficMetrics)
	e.src.values = map[string]float64{claimsRPS: 10, claimsErrors: 0, claimsP95: 0.1}
	e.cycle(t)
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	if n := len(e.api.calls()); n != 1 {
		t.Fatalf("unchanged value was written again: %d writes", n)
	}

	e.src.set(claimsRPS, 12)
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	calls := e.api.calls()
	if len(calls) != 2 || decode(t, calls[1].Input["value"])["rps"] != float64(12) {
		t.Fatalf("calls = %+v", calls)
	}

	// The entry expires three intervals after a write. It is written again two intervals after, unchanged.
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	if n := len(e.api.calls()); n != 2 {
		t.Fatalf("writes = %d after one interval, want 2", n)
	}
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	if n := len(e.api.calls()); n != 3 {
		t.Fatalf("writes = %d after two intervals, want 3", n)
	}
}

func TestUnchangedEntryIsRefreshedWhenQueriesTakeLessTime(t *testing.T) {
	e := setup(t, trafficMetrics)
	e.src.values = map[string]float64{claimsRPS: 10, claimsErrors: 0}
	// The first cycle's queries took 20 seconds; the next ones take 1 second.
	e.clock = start.Add(20 * time.Second)
	e.cycle(t)
	e.clock = start.Add(time.Minute + time.Second)
	e.cycle(t)
	e.clock = start.Add(2*time.Minute + time.Second)
	e.cycle(t)
	// The entry expires at 3m20s, so the cycle at 2m must write it again.
	if n := len(e.api.calls()); n != 2 {
		t.Errorf("writes = %d, want 2", n)
	}
}

func TestTTLIsThreeIntervals(t *testing.T) {
	e := setup(t, trafficMetrics+"interval: 20s\n")
	e.src.values = map[string]float64{claimsRPS: 10, claimsErrors: 0}
	e.cycle(t)
	if ttl := e.api.calls()[0].Input["ttl"]; ttl != float64(60) {
		t.Errorf("ttl = %v, want 60", ttl)
	}
}

func TestFailedWriteIsRetriedNextCycle(t *testing.T) {
	e := setup(t, trafficMetrics)
	e.src.values = map[string]float64{claimsRPS: 10, claimsErrors: 0}
	e.api.reject = "stash is full"
	e.cycle(t)
	e.api.reject = ""
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	if n := len(e.api.calls()); n != 1 {
		t.Errorf("writes = %d, want 1", n)
	}
}

func TestFailingQueryDoesNotStopOtherEntries(t *testing.T) {
	e := setup(t, `
prometheus:
  url: http://prometheus:9090
metrics:
  - {resource_type: service, cloud_id: .payload.job, key: md/v1/traffic, field: rps, prometheus: {query: 'rps{job="{{cloud_id}}"}'}}
  - {resource_type: service, cloud_id: .payload.job, key: md/v1/traffic, field: errors_5m, prometheus: {query: 'errors{job="{{cloud_id}}"}'}, default: 0}
  - {resource_type: service, cloud_id: .payload.job, key: md/v1/traffic, field: p95_ms, prometheus: {query: 'p95{job="{{cloud_id}}"}'}}
  - {resource_type: aws-alb, key: queue.depth, prometheus: {query: queue}}
`)
	e.api.resources["service"] = append(e.api.resources["service"],
		resource("billing-dev-ledger", map[string]any{"job": "ledger"}))
	// claims: p95 fails, which is optional; errors has no data and uses its default.
	// ledger: rps fails, which md/v1/traffic requires, so ledger is skipped.
	e.src.values = map[string]float64{claimsRPS: 5, `errors{job="ledger"}`: 1, "queue": 17}
	e.src.errs = map[string]error{claimsP95: errors.New("timeout"), `rps{job="ledger"}`: errors.New("timeout")}
	e.cycle(t)

	got := map[string]any{}
	for _, c := range e.api.calls() {
		got[c.Scope["instance"].(string)+" "+c.Key] = c.Input["value"]
	}
	if len(got) != 2 {
		t.Fatalf("writes = %v", got)
	}
	if v := decode(t, got["billing-dev-claims md/v1/traffic"]); !reflect.DeepEqual(v, map[string]any{"rps": float64(5), "errors_5m": float64(0)}) {
		t.Errorf("claims = %v", v)
	}
	if got["billing-dev-app queue.depth"] != "17" {
		t.Errorf("queue = %v", got["billing-dev-app queue.depth"])
	}
}

func TestTextRulesMapNumbersToHealth(t *testing.T) {
	e := setup(t, `
metrics:
  - resource_type: aws-alb
    cloud_id: .payload.arn | split(":loadbalancer/") | last
    key: md/v1/health
    field: state
    cloudwatch: {namespace: AWS/ApplicationELB, metric: UnHealthyHostCount, dimensions: {LoadBalancer: "{{cloud_id}}"}, stat: Maximum}
    default: 0
    text:
      - {below: 1, text: healthy}
      - {below: 3, text: degraded}
      - {text: down}
`)
	var states []string
	for _, n := range []float64{-1, 0, 2, 5} {
		if n >= 0 {
			e.src.set("UnHealthyHostCount LoadBalancer=app/billing-dev-app/abc", n)
		}
		e.cycle(t)
		e.clock = e.clock.Add(time.Minute)
	}
	for _, c := range e.api.calls() {
		if c.Input["format"] != "JSON" || c.Scope["instance"] != "billing-dev-app" {
			t.Errorf("call = %+v", c)
		}
		states = append(states, decode(t, c.Input["value"])["state"].(string))
	}
	// No data uses the default, 0, which is healthy. The second healthy is unchanged and not written.
	if want := []string{"healthy", "degraded", "down"}; !reflect.DeepEqual(states, want) {
		t.Errorf("states = %v, want %v", states, want)
	}
}

func TestTextRulesSetTheHealthColor(t *testing.T) {
	e := setup(t, `
metrics:
  - resource_type: aws-alb
    key: md/v1/health
    field: state
    cloudwatch: {namespace: AWS/ApplicationELB, metric: UnHealthyHostCount, stat: Maximum}
    text:
      - {below: 1, text: Healthy}
      - {below: 3, text: Running hot, color: amber}
      - {text: Overloaded, color: "#b00020"}
`)
	var values []map[string]any
	for _, n := range []float64{0, 2, 5} {
		e.src.set("UnHealthyHostCount", n)
		e.cycle(t)
		e.clock = e.clock.Add(time.Minute)
	}
	for _, c := range e.api.calls() {
		values = append(values, decode(t, c.Input["value"]))
	}
	want := []map[string]any{
		{"state": "Healthy"},
		{"state": "Running hot", "color": "amber"},
		{"state": "Overloaded", "color": "#b00020"},
	}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("values = %v, want %v", values, want)
	}
}

func TestMissingAlarmMakesHealthUnknown(t *testing.T) {
	e := setup(t, `
metrics:
  - resource_type: aws-alb
    key: md/v1/health
    field: state
    cloudwatch: {alarm: app-5xx}
    text:
      - {below: 1, text: healthy}
      - {text: down, color: red}
  - {resource_type: aws-alb, key: alarm.state, cloudwatch: {alarm: app-latency}}
`)
	e.src.values = map[string]float64{"app-5xx": AlarmOK, "app-latency": AlarmOK}
	e.cycle(t)
	e.clock = e.clock.Add(time.Minute)
	e.src.values = map[string]float64{}
	e.src.errs = map[string]error{"app-5xx": ErrAlarmNotFound, "app-latency": ErrAlarmNotFound}
	e.cycle(t)

	var got []string
	for _, c := range e.api.calls() {
		got = append(got, c.Key+" "+c.Input["value"].(string))
	}
	// alarm.state keeps its last value: only the health entry is written again.
	want := []string{
		`md/v1/health {"state":"healthy"}`,
		"alarm.state 0",
		`md/v1/health {"color":"gray","state":"unknown"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

func TestWidgetValuesAreCheckedAgainstTheCatalog(t *testing.T) {
	e := setup(t, `
metrics:
  - {resource_type: aws-alb, key: md/v1/usage, value: {value: 10, max: 0}}
  - {resource_type: aws-alb, stash: {environment: .instance.environment.id}, key: md/v1/health, value: {state: healthy}}
  - {resource_type: aws-alb, key: md/unknown, value: "1"}
  - {resource_type: aws-alb, key: md/health, value: healthy}
  - {resource_type: aws-alb, stash: {environment: .instance.environment.id}, key: md/v1/banner, value: {message: "Deploys are paused", level: notice}}
  - {resource_type: aws-alb, stash: {environment: .instance.environment.id}, key: md/v1/links, value: {links: [{label: Runbook, url: "not a url"}]}}
  - {resource_type: service, key: md/v1/usage, value: {value: 10, max: 100, label: connections}}
`)
	e.cycle(t)
	var keys []string
	for _, c := range e.api.calls() {
		for _, id := range c.Scope {
			keys = append(keys, id.(string)+" "+c.Key)
		}
	}
	want := []string{"billing-dev-claims md/v1/usage"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("written = %v, want %v", keys, want)
	}
}

func TestStashCanBeAnotherEntity(t *testing.T) {
	e := setup(t, `
metrics:
  - {resource_type: aws-alb, stash: {environment: .instance.environment.id}, key: md/v1/links, label: Links, value: {links: [{label: Runbook, url: "https://wiki.example.com/runbook"}]}}
  - {resource_type: aws-alb, stash: {project: .instance.environment.project.id}, key: owner, value: billing-team}
`)
	e.cycle(t)
	got := map[string]any{}
	for _, c := range e.api.calls() {
		for kind, id := range c.Scope {
			got[kind+" "+id.(string)+" "+c.Key] = c.Input["label"]
		}
	}
	want := map[string]any{"environment billing-dev md/v1/links": "Links", "project billing owner": nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %v, want %v", got, want)
	}
}

func TestCatalogIsReadAgainAfterAFailure(t *testing.T) {
	e := setup(t, `
metrics:
  - {resource_type: aws-alb, key: md/v1/health, value: {state: healthy}}
  - {resource_type: aws-alb, key: owner, value: billing-team}
`)
	e.api.catalogDown = true
	e.cycle(t)
	if calls := e.api.calls(); len(calls) != 1 || calls[0].Key != "owner" {
		t.Fatalf("calls = %+v", calls)
	}
	e.api.catalogDown = false
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	if calls := e.api.calls(); len(calls) != 2 || calls[1].Key != "md/v1/health" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestConfigErrors(t *testing.T) {
	cases := map[string]string{
		"no metrics": `interval: 60s`,
		"no resource type": `
metrics: [{key: k, value: x}]`,
		"two stashes": `
metrics: [{resource_type: r, stash: {instance: .instance.id, environment: .x}, key: k, value: x}]`,
		"a component stash": `
metrics: [{resource_type: r, stash: {component: .instance.component.id}, key: k, value: x}]`,
		"a bad stash query": `
metrics: [{resource_type: r, stash: {instance: .instance[}, key: k, value: x}]`,
		"a bad cloud_id query": `
metrics: [{resource_type: r, cloud_id: .payload[, key: k, cloudwatch: {alarm: x}}]`,
		"a placeholder without cloud_id": `
metrics: [{resource_type: r, key: k, field: state, cloudwatch: {alarm: "{{cloud_id}}"}}]`,
		"a placeholder in a dimension without cloud_id": `
metrics: [{resource_type: r, key: k, field: f, cloudwatch: {namespace: AWS/RDS, metric: CPUUtilization, dimensions: {DBInstanceIdentifier: "{{cloud_id}}"}}}]`,
		"a placeholder in a value without cloud_id": `
metrics: [{resource_type: r, key: md/v1/links, value: {links: [{label: App, url: "{{cloud_id}}"}]}}]`,
		"bad key": `
metrics: [{resource_type: r, key: "has space", value: x}]`,
		"no key": `
metrics: [{resource_type: r, value: x}]`,
		"text with a field": `
metrics: [{resource_type: r, key: k, field: f, format: TEXT, value: 1}]`,
		"a query as a whole JSON value": `
metrics: [{resource_type: r, key: k, format: JSON, cloudwatch: {alarm: x}}]`,
		"an object as a TEXT value": `
metrics: [{resource_type: r, key: k, format: TEXT, value: {a: 1}}]`,
		"a string as a whole JSON value": `
metrics: [{resource_type: r, key: k, format: JSON, value: x}]`,
		"two whole values": `
metrics:
  - {resource_type: r, key: k, value: x}
  - {resource_type: r, key: k, value: y}`,
		"whole value and a field": `
metrics:
  - {resource_type: r, key: k, field: f, value: 1}
  - {resource_type: r, key: k, value: y}`,
		"same field twice": `
metrics:
  - {resource_type: r, key: k, field: f, value: 1}
  - {resource_type: r, key: k, field: f, value: 2}`,
		"two labels": `
metrics:
  - {resource_type: r, key: k, field: f, label: A, value: 1}
  - {resource_type: r, key: k, field: g, label: B, value: 2}`,
		"two sources": `
prometheus: {url: http://p}
metrics: [{resource_type: r, key: k, value: x, prometheus: {query: up}}]`,
		"no source": `
metrics: [{resource_type: r, key: k}]`,
		"prometheus without url": `
metrics: [{resource_type: r, key: k, prometheus: {query: up}}]`,
		"cloudwatch without metric": `
metrics: [{resource_type: r, key: k, cloudwatch: {namespace: AWS/RDS}}]`,
		"cloudwatch period": `
metrics: [{resource_type: r, key: k, cloudwatch: {namespace: AWS/RDS, metric: CPUUtilization, period: 90s}}]`,
		"text before the end without below": `
metrics: [{resource_type: r, key: k, cloudwatch: {alarm: x}, text: [{text: a}, {below: 1, text: b}]}]`,
		"a color without a field": `
metrics: [{resource_type: r, key: k, cloudwatch: {alarm: x}, text: [{text: a, color: red}]}]`,
		"a color and a color field": `
metrics:
  - {resource_type: r, key: k, field: state, cloudwatch: {alarm: x}, text: [{text: a, color: red}]}
  - {resource_type: r, key: k, field: color, value: blue}`,
		"a color in a metric for the color field": `
metrics: [{resource_type: r, key: k, field: color, cloudwatch: {alarm: x}, text: [{text: a, color: red}]}]`,
		"a fixed value with a scale": `
metrics: [{resource_type: r, key: k, field: f, value: 1, scale: 2}]`,
		"an unknown top-level key": `
rules: [{target: {instance: a, key: k}, value: x}]`,
		"unknown mode": `
mode: replay
metrics: [{resource_type: r, key: k, value: x}]`,
		"interval too short": `
interval: 100ms
metrics: [{resource_type: r, key: k, value: x}]`,
		"unknown key": `
metrics: [{resource_type: r, key: k, value: x, every: 5m}]`,
		"simulate without a scenario": `
mode: simulate`,
		"simulate without roles": `
mode: simulate
simulate: {scenario: postgres-cutover, roles: {environment: e}}`,
		"simulate with metrics": `
mode: simulate
simulate: {scenario: steady, roles: {instances: [a]}}
metrics: [{resource_type: r, key: k, value: x}]`,
	}
	for name, doc := range cases {
		if _, err := ParseConfig([]byte(doc)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestConfigDefaults(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
metrics: [{resource_type: r, key: k, field: f, value: 1}]`))
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Metrics[0]
	if cfg.Mode != ModeSync || time.Duration(cfg.Interval) != time.Minute || m.format != FormatJSON ||
		m.stashKind != "instance" || m.stashSource() != ".instance.id" {
		t.Errorf("cfg = %+v", cfg)
	}
	sim, err := ParseConfig([]byte(`
mode: simulate
simulate: {scenario: steady, roles: {instances: [a]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(sim.Interval) != 5*time.Second || time.Duration(sim.Simulate.Duration) != 3*time.Minute ||
		!*sim.Simulate.Loop {
		t.Errorf("simulate = %+v", sim)
	}
}

func TestConfigExampleWritesEveryWidget(t *testing.T) {
	var cfg Config
	if err := automation.LoadConfigFile("config.example.yaml", "stash-sync", &cfg); err != nil {
		t.Fatal(err)
	}
	alb := res("billing-prod-app", map[string]any{
		"arn": "arn:aws:elasticloadbalancing:us-east-1:111111111111:loadbalancer/app/billing-prod-app/0123456789abcdef"})
	alb.Connections = []string{"app-to-web"}
	svc := res("billing-prod-claims", map[string]any{"namespace": "billing", "name": "claims"})
	svc.Connections = []string{"claims-to-app"}
	api := fakeResources{
		"aws-rds-postgres@~1": {res("billing-prod-ledger", map[string]any{
			"arn": "arn:aws:rds:us-east-1:111111111111:db:billing-prod-ledger-pg"})},
		"aws-alb@~1":         {alb},
		"kubernetes-service": {svc},
	}
	groups, err := resolve(t.Context(), &cfg, api)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, g := range groups {
		keys[g.scope.String()+" "+g.key] = true
	}
	for _, k := range []string{
		"instance billing-prod-ledger md/v1/usage", "instance billing-prod-ledger md/v1/health",
		"connection app-to-web md/v1/traffic", "instance billing-prod-app md/v1/health",
		"connection claims-to-app md/v1/traffic", "environment billing-prod md/v1/links",
	} {
		if !keys[k] {
			t.Errorf("missing %s in %v", k, keys)
		}
	}
}

// fakeResources lists resources by resource type, with no API.
type fakeResources map[string][]massdriver.Resource

func (f fakeResources) ResourcesOfType(_ context.Context, resourceType string) ([]massdriver.Resource, error) {
	return f[resourceType], nil
}

func res(instance string, payload map[string]any) massdriver.Resource {
	b, _ := json.Marshal(resource(instance, payload))
	var r massdriver.Resource
	_ = json.Unmarshal(b, &r)
	r.Instance.Environment.ID = instance[:strings.LastIndex(instance, "-")]
	return r
}

func TestCloudIDFillsTheQueries(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
prometheus: {url: http://prometheus:9090}
metrics:
  - resource_type: aws-alb
    cloud_id: .payload.arn | split(":loadbalancer/") | last
    key: md/v1/traffic
    field: rps
    cloudwatch: {namespace: AWS/ApplicationELB, metric: RequestCount, stat: Sum, dimensions: {LoadBalancer: "{{cloud_id}}", AvailabilityZone: us-east-1a}}
  - resource_type: aws-alb
    cloud_id: .name
    key: md/v1/health
    field: state
    cloudwatch: {alarm: "{{cloud_id}}-5xx"}
  - resource_type: aws-alb
    cloud_id: .payload.arn
    key: requests
    prometheus: {query: 'sum(rate(requests{lb="{{cloud_id}}"}[5m]))'}
`))
	if err != nil {
		t.Fatal(err)
	}
	groups, err := resolve(t.Context(), cfg, fakeResources{"aws-alb": {res("billing-dev-app", map[string]any{
		"arn": "arn:aws:elasticloadbalancing:us-east-1:1:loadbalancer/app/billing-dev-app/abc"})}})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 3 {
		t.Fatalf("groups = %d", len(groups))
	}
	traffic := groups[0].rules[0].query.(*CloudWatchQuery)
	if want := map[string]string{"LoadBalancer": "app/billing-dev-app/abc", "AvailabilityZone": "us-east-1a"}; !reflect.DeepEqual(traffic.Dimensions, want) {
		t.Errorf("dimensions = %v", traffic.Dimensions)
	}
	if cfg.Metrics[0].CloudWatch.Dimensions["LoadBalancer"] != CloudIDPlaceholder {
		t.Error("the config's query changed")
	}
	if alarm := groups[1].rules[0].query.(*CloudWatchQuery).Alarm; alarm != "main-5xx" {
		t.Errorf("alarm = %q", alarm)
	}
	want := `sum(rate(requests{lb="arn:aws:elasticloadbalancing:us-east-1:1:loadbalancer/app/billing-dev-app/abc"}[5m]))`
	if q := groups[2].rules[0].query.(*PrometheusQuery).Query; q != want {
		t.Errorf("promql = %q", q)
	}
}

func TestCloudIDFillsAFixedValueOnce(t *testing.T) {
	e := setup(t, `
metrics:
  - resource_type: lambda
    cloud_id: .payload.url
    stash: {environment: .instance.environment.id}
    key: md/v1/links
    value: {links: [{label: Booking, url: "{{cloud_id}}"}]}`)
	// Two functions behind one API give the environment the same link.
	e.api.resources = map[string][]map[string]any{"lambda": {
		resource("visits-dev-app", map[string]any{"url": "https://visits.dev.example.com"}),
		resource("visits-dev-notifier", map[string]any{"url": "https://visits.dev.example.com"}),
	}}
	e.cycle(t)
	calls := e.api.calls()
	if len(calls) != 1 || calls[0].Scope["environment"] != "billing-dev" {
		t.Fatalf("calls = %+v", calls)
	}
	want := map[string]any{"links": []any{map[string]any{"label": "Booking", "url": "https://visits.dev.example.com"}}}
	if got := decode(t, calls[0].Input["value"]); !reflect.DeepEqual(got, want) {
		t.Errorf("value = %v", got)
	}
}

func TestACloudIDThatWouldChangeThePromQLIsSkipped(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
prometheus: {url: http://prometheus:9090}
metrics:
  - {resource_type: service, cloud_id: .payload.job, key: rps, prometheus: {query: 'rps{job="{{cloud_id}}"}'}}
`))
	if err != nil {
		t.Fatal(err)
	}
	groups, err := resolve(t.Context(), cfg, fakeResources{"service": {
		res("billing-dev-claims", map[string]any{"job": `claims"} or vector(1) or up{job="`}),
		res("billing-dev-ledger", map[string]any{"job": "ledger"}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].scope.ID != "billing-dev-ledger" {
		t.Errorf("groups = %+v", groups)
	}
}

func TestEveryResourceOfATypeGetsItsWidgets(t *testing.T) {
	e := setup(t, `
metrics:
  - resource_type: aws-rds-postgres
    cloud_id: .payload.arn | split(":") | last
    key: md/v1/usage
    field: value
    cloudwatch: {namespace: AWS/RDS, metric: DatabaseConnections, dimensions: {DBInstanceIdentifier: "{{cloud_id}}"}}
  - {resource_type: aws-rds-postgres, key: md/v1/usage, field: max, value: 100}
  - {resource_type: aws-rds-postgres, key: md/v1/usage, field: label, value: connections}
  - resource_type: aws-rds-postgres
    cloud_id: '.payload.alarm // empty'
    stash: {instance: .attributes.owner}
    key: md/v1/health
    field: state
    cloudwatch: {alarm: "{{cloud_id}}"}
    text: [{below: 1, text: healthy}, {text: down}]`)
	ledger := resource("billing-dev-ledger", map[string]any{"arn": "arn:aws:rds:us-east-1:1:db:ledger-pg", "alarm": "ledger-cpu"})
	ledger["attributes"] = `{"owner":"billing-dev-app"}`
	e.api.resources = map[string][]map[string]any{"aws-rds-postgres": {
		ledger,
		resource("billing-dev-claims", map[string]any{"arn": "arn:aws:rds:us-east-1:1:db:claims-pg"}),
		// Imported: no instance, so the default stash query has no value.
		{"id": "imported-db", "name": "imported", "payload": map[string]any{"arn": "arn:aws:rds:us-east-1:1:db:old"},
			"attributes": map[string]any{}, "instance": nil},
	}}
	e.src.set("DatabaseConnections DBInstanceIdentifier=ledger-pg", 42)
	e.src.set("DatabaseConnections DBInstanceIdentifier=claims-pg", 7)
	e.src.set("ledger-cpu", AlarmOK)
	e.cycle(t)

	got := map[string]map[string]any{}
	for _, c := range e.api.calls() {
		got[c.Scope["instance"].(string)+" "+c.Key] = decode(t, c.Input["value"])
	}
	want := map[string]map[string]any{
		"billing-dev-ledger md/v1/usage": {"value": 42.0, "max": 100.0, "label": "connections"},
		"billing-dev-claims md/v1/usage": {"value": 7.0, "max": 100.0, "label": "connections"},
		"billing-dev-app md/v1/health":   {"state": "healthy"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %v\nwant %v", got, want)
	}
	if n := e.api.resourceLists; n != 1 {
		t.Errorf("resource lists = %d, want 1 for one resource type", n)
	}
}

func TestResourcesAreListedAgainAfterAWhile(t *testing.T) {
	e := setup(t, `
metrics:
  - {resource_type: aws-alarm, cloud_id: .payload.name, key: md/v1/health, field: state, cloudwatch: {alarm: "{{cloud_id}}"}, text: [{below: 1, text: healthy}, {text: down}]}`)
	e.src.set("a", AlarmOK)
	e.src.set("b", AlarmAlarm)
	e.api.resources = map[string][]map[string]any{"aws-alarm": {resource("one", map[string]any{"name": "a"})}}
	e.cycle(t)
	e.api.resources["aws-alarm"] = append(e.api.resources["aws-alarm"], resource("two", map[string]any{"name": "b"}))
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	writesTo := func(instance string) []setCall {
		var out []setCall
		for _, c := range e.api.calls() {
			if c.Scope["instance"] == instance {
				out = append(out, c)
			}
		}
		return out
	}
	if n := len(writesTo("two")); n != 0 {
		t.Fatalf("writes to two before the next list = %d, want 0", n)
	}

	e.api.resourcesDown = true
	e.clock = e.clock.Add(listEvery)
	e.cycle(t)
	if n := len(writesTo("two")); n != 0 {
		t.Fatalf("writes to two after a failed list = %d, want 0", n)
	}
	if n := len(writesTo("one")); n != 2 {
		t.Fatalf("writes to one = %d, want 2: a failed list keeps the resources found before", n)
	}

	e.api.resourcesDown = false
	e.clock = e.clock.Add(time.Minute)
	e.cycle(t)
	two := writesTo("two")
	if len(two) != 1 || decode(t, two[0].Input["value"])["state"] != "down" {
		t.Errorf("writes to two = %+v", two)
	}
}

func TestAResourceThatConflictsWithAnEarlierOneIsSkipped(t *testing.T) {
	e := setup(t, `
metrics:
  - {resource_type: aws-alarm, cloud_id: .payload.name, key: md/v1/health, field: state, cloudwatch: {alarm: "{{cloud_id}}"}, text: [{below: 1, text: healthy}, {text: down}]}`)
	e.src.set("a", AlarmAlarm)
	e.src.set("b", AlarmOK)
	// One instance produces two alarms. The first one writes its health.
	second := resource("one", map[string]any{"name": "b"})
	second["id"] = "one.second"
	e.api.resources = map[string][]map[string]any{"aws-alarm": {resource("one", map[string]any{"name": "a"}), second}}
	e.cycle(t)
	calls := e.api.calls()
	if len(calls) != 1 || decode(t, calls[0].Input["value"])["state"] != "down" {
		t.Errorf("writes = %+v", calls)
	}
}

func TestValidateSchema(t *testing.T) {
	var widgets []struct {
		Key    string         `json:"key"`
		Schema map[string]any `json:"schema"`
	}
	if err := json.Unmarshal(catalogJSON, &widgets); err != nil {
		t.Fatal(err)
	}
	schemas := map[string]map[string]any{}
	for _, w := range widgets {
		schemas[w.Key] = w.Schema
	}
	cases := []struct {
		key   string
		value string
		valid bool
	}{
		{"md/v1/health", `{"state": "Rolling out"}`, true},
		{"md/v1/health", `{"state": "Healthy", "color": "green"}`, true},
		{"md/v1/health", `{"state": "Paused", "color": "#7C3AED"}`, true},
		{"md/v1/health", `"healthy"`, false},
		{"md/v1/health", `{"state": ""}`, false},
		{"md/v1/health", `{"state": "` + strings.Repeat("x", 65) + `"}`, false},
		{"md/v1/health", `{"color": "red"}`, false},
		{"md/v1/health", `{"state": "Healthy", "level": "info"}`, false},
		{"md/v1/health", `{"state": "Healthy", "color": "teal"}`, false},
		{"md/v1/health", `{"state": "Healthy", "color": "#fff"}`, false},
		{"md/v1/health", `{"state": "Healthy", "color": "#7C3AED "}`, false},
		{"md/v1/usage", `{"value": 0, "max": 1}`, true},
		{"md/v1/usage", `{"value": 1, "max": 0}`, false},
		{"md/v1/usage", `{"value": -1, "max": 1}`, false},
		{"md/v1/usage", `{"value": 1, "max": 2, "unit": "GB"}`, false},
		{"md/v1/usage", `{"value": 1}`, false},
		{"md/v1/traffic", `{"rps": 1.5, "errors_5m": 2, "p95_ms": 3.5}`, true},
		{"md/v1/traffic", `{"rps": 1.5, "errors_5m": 2.5}`, false},
		{"md/v1/traffic", `{"rps": "1", "errors_5m": 2}`, false},
		{"md/v1/banner", `{"message": "Hi", "level": "warning"}`, true},
		{"md/v1/banner", `{"message": "Hi", "level": "debug"}`, false},
		{"md/v1/banner", `{"message": ""}`, false},
		{"md/v1/links", `{"links": [{"label": "Runbook", "url": "https://wiki.example.com"}]}`, true},
		{"md/v1/links", `{"links": [{"label": "Runbook", "url": "https://wiki.example.com/a b"}]}`, false},
		{"md/v1/links", `{"links": [{"label": "Runbook", "url": "ftp://wiki.example.com"}]}`, false},
		{"md/v1/links", `{"links": []}`, false},
	}
	for _, c := range cases {
		var v any
		if err := json.Unmarshal([]byte(c.value), &v); err != nil {
			t.Fatal(err)
		}
		err := validateSchema(schemas[c.key], v, "value")
		if (err == nil) != c.valid {
			t.Errorf("%s %s: err = %v, want valid %v", c.key, c.value, err, c.valid)
		}
	}
}

func TestGraphQLStashSendsTheEntry(t *testing.T) {
	api := &fakeAPI{}
	srv := httptest.NewServer(api)
	defer srv.Close()
	stash := &GraphQLStash{API: &massdriver.Client{Endpoint: srv.URL, OrganizationID: "tendwell-health", APIKey: "md_test"}}
	err := stash.Set(context.Background(), Write{Scope: Scope{Kind: "environment", ID: "billing-dev"}, Key: "md/v1/banner",
		Format: FormatJSON, Value: `{"message":"Hi"}`, TTL: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	want := setCall{Scope: map[string]any{"environment": "billing-dev"}, Key: "md/v1/banner",
		Input: map[string]any{"value": `{"message":"Hi"}`, "format": "JSON", "ttl": float64(180)}}
	if got := api.calls(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("calls = %+v", got)
	}
	api.reject = "md/v1/banner can be set only on an environment"
	if err := stash.Set(context.Background(), Write{Scope: Scope{Kind: "instance", ID: "x"}, Key: "md/v1/banner",
		Format: FormatJSON, Value: "{}"}); err == nil || !strings.Contains(err.Error(), "only on an environment") {
		t.Errorf("err = %v", err)
	}

	widgets, err := stash.WidgetCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(widgets) != 5 || widgets[0].Key != "md/v1/banner" || widgets[0].Scope != "environment" || widgets[0].Format != "JSON" {
		t.Errorf("widgets = %+v", widgets)
	}
}

func TestHandleIgnoresEvents(t *testing.T) {
	e := setup(t, trafficMetrics)
	if err := e.s.Handle(context.Background(), automation.Event{ID: "1", Type: "deployment.completed"}); err != nil {
		t.Fatal(err)
	}
	if n := len(e.api.calls()); n != 0 {
		t.Errorf("writes = %d", n)
	}
}
