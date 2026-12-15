package stashsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/itchyny/gojq"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
)

// listEvery is how often the resources of each resource type are listed again, so a new instance gets its
// widgets without a change to the config.
const listEvery = 5 * time.Minute

// Resources lists the resources of a resource type.
type Resources interface {
	ResourcesOfType(ctx context.Context, resourceType string) ([]massdriver.Resource, error)
}

// rule is a metric for one resource: the stash it writes, and its query with the resource's cloud ID.
type rule struct {
	scope  Scope
	metric *Metric
	// query is nil for a fixed value.
	query Query
	// value is the fixed value, with the cloud ID in its strings.
	value any
}

// group is every rule that writes one stash entry.
type group struct {
	scope  Scope
	key    string
	format string
	label  string
	rules  []rule
	// whole is true when one rule writes the whole value, and false when each rule writes a field.
	whole bool
}

func (g *group) id() string { return g.scope.Kind + "/" + g.scope.ID + "/" + g.key }

// grouping is rules grouped by stash entry, in the order of their first rule.
type grouping struct {
	byID   map[string]*group
	groups []*group
}

func newGrouping() *grouping { return &grouping{byID: map[string]*group{}} }

// add adds a rule to the group of its stash entry, unless it conflicts with a rule there. at names the metric in
// errors.
func (gr *grouping) add(r rule, at string) error {
	m := r.metric
	g := &group{scope: r.scope, key: m.Key}
	existing, ok := gr.byID[g.id()]
	if ok {
		g = existing
		// Two resources can give a metric the same query or value for one stash, such as two functions behind
		// one API that both link to it. The second adds nothing.
		for _, other := range g.rules {
			if other.metric == m && reflect.DeepEqual(other.query, r.query) && reflect.DeepEqual(other.value, r.value) {
				return nil
			}
		}
	} else {
		g.format = m.format
		g.whole = m.Field == ""
	}
	switch {
	case g.format != m.format:
		return fmt.Errorf("%s: every metric for one key must have the same format", at)
	case g.whole || m.Field == "":
		if len(g.rules) > 0 {
			return fmt.Errorf("%s: a metric without a field writes the whole value, so it must be the only metric "+
				"for its key", at)
		}
	}
	var errs []error
	for _, other := range g.rules {
		o := other.metric
		if o.Field == m.Field {
			errs = append(errs, fmt.Errorf("%s: field %s is set by another metric for the same key", at, m.Field))
		}
		if (m.hasColor() && o.Field == colorField) || (o.hasColor() && m.Field == colorField) {
			errs = append(errs, fmt.Errorf("%s: text colors and a metric for the color field cannot both set the "+
				"color", at))
		}
	}
	if m.Label != "" && g.label != "" && g.label != m.Label {
		errs = append(errs, fmt.Errorf("%s: label differs from another metric for the same key", at))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if m.Label != "" {
		g.label = m.Label
	}
	if !ok {
		gr.byID[g.id()] = g
		gr.groups = append(gr.groups, g)
	}
	g.rules = append(g.rules, r)
	return nil
}

// usesCloudID is true when the metric's query holds the cloud ID placeholder.
func (m *Metric) usesCloudID() bool {
	switch {
	case m.CloudWatch != nil:
		if strings.Contains(m.CloudWatch.Alarm, CloudIDPlaceholder) {
			return true
		}
		for _, v := range m.CloudWatch.Dimensions {
			if strings.Contains(v, CloudIDPlaceholder) {
				return true
			}
		}
	case m.Prometheus != nil:
		return strings.Contains(m.Prometheus.Query, CloudIDPlaceholder)
	case m.Value != nil:
		return hasPlaceholder(m.Value)
	}
	return false
}

func hasPlaceholder(v any) bool {
	switch v := v.(type) {
	case string:
		return strings.Contains(v, CloudIDPlaceholder)
	case map[string]any:
		for _, x := range v {
			if hasPlaceholder(x) {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if hasPlaceholder(x) {
				return true
			}
		}
	}
	return false
}

// fill returns a copy of a fixed value with the cloud ID in place of the placeholder in each string.
func fill(v any, cloudID string) any {
	switch v := v.(type) {
	case string:
		return strings.ReplaceAll(v, CloudIDPlaceholder, cloudID)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = fill(x, cloudID)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = fill(x, cloudID)
		}
		return out
	}
	return v
}

// query returns the metric's query with the cloud ID in place of the placeholder, or nil for a fixed value.
func (m *Metric) query(cloudID string) (Query, error) {
	switch {
	case m.CloudWatch != nil:
		q := *m.CloudWatch
		q.Alarm = strings.ReplaceAll(q.Alarm, CloudIDPlaceholder, cloudID)
		if len(q.Dimensions) > 0 {
			q.Dimensions = make(map[string]string, len(m.CloudWatch.Dimensions))
			for k, v := range m.CloudWatch.Dimensions {
				q.Dimensions[k] = strings.ReplaceAll(v, CloudIDPlaceholder, cloudID)
			}
		}
		return &q, nil
	case m.Prometheus != nil:
		// A quote or a backslash would end the label value that the cloud ID is placed in, and change the query.
		if m.usesCloudID() && strings.ContainsAny(cloudID, "\"'`\\\n") {
			return nil, errors.New("cloud_id: the cloud ID has a quote, backslash, or line break, which PromQL " +
				"cannot hold")
		}
		return &PrometheusQuery{Query: strings.ReplaceAll(m.Prometheus.Query, CloudIDPlaceholder, cloudID)}, nil
	}
	return nil, nil
}

// rulesFor runs the metric's jq queries on a resource: one rule for each stash the stash query returns.
func (m *Metric) rulesFor(ctx context.Context, r massdriver.Resource) ([]rule, error) {
	in, err := queryInput(r)
	if err != nil {
		return nil, err
	}
	ids, err := runQueryAll(ctx, m.stashQuery, in)
	if err != nil {
		return nil, fmt.Errorf("stash: %w", err)
	}
	var cloudID string
	if m.cloudID != nil {
		if cloudID, err = runQuery(ctx, m.cloudID, in); err != nil {
			return nil, fmt.Errorf("cloud_id: %w", err)
		}
	}
	q, err := m.query(cloudID)
	if err != nil {
		return nil, err
	}
	rules := make([]rule, 0, len(ids))
	for _, id := range ids {
		rules = append(rules, rule{scope: Scope{Kind: m.stashKind, ID: id}, metric: m, query: q, value: fill(m.Value, cloudID)})
	}
	return rules, nil
}

func compileQuery(src string) (*gojq.Code, error) {
	q, err := gojq.Parse(src)
	if err != nil {
		return nil, err
	}
	// The default environment loader reads os.Environ, which holds the API key and the signing secret.
	return gojq.Compile(q, gojq.WithEnvironLoader(func() []string { return nil }))
}

// errNoValue is a query that returns nothing, null, or an empty string for a resource.
var errNoValue = errors.New("no value")

// runQuery returns the first result of a query as text.
func runQuery(ctx context.Context, code *gojq.Code, input any) (string, error) {
	v, ok := code.RunWithContext(ctx, input).Next()
	if !ok {
		return "", errNoValue
	}
	return queryText(v)
}

// runQueryAll returns every result of a query as text. Empty results are left out; none at all is errNoValue.
func runQueryAll(ctx context.Context, code *gojq.Code, input any) ([]string, error) {
	var out []string
	iter := code.RunWithContext(ctx, input)
	for {
		v, ok := iter.Next()
		if !ok {
			break
		}
		s, err := queryText(v)
		if errors.Is(err, errNoValue) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errNoValue
	}
	return out, nil
}

func queryText(v any) (string, error) {
	switch v := v.(type) {
	case error:
		return "", v
	case nil:
		return "", errNoValue
	case string:
		if v == "" {
			return "", errNoValue
		}
		return v, nil
	case int:
		return strconv.Itoa(v), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	}
	return "", fmt.Errorf("the result is a %T, not a string or a number", v)
}

// queryInput is a resource as the jq queries see it:
// {id, name, field, payload, attributes, instance: {id, environment: {id, project: {id}}, component: {id}}, connections: [id]}.
func queryInput(r massdriver.Resource) (map[string]any, error) {
	var instance any
	if r.Instance != nil {
		b, err := json.Marshal(r.Instance)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &instance); err != nil {
			return nil, err
		}
	}
	connections := make([]any, 0, len(r.Connections))
	for _, id := range r.Connections {
		connections = append(connections, id)
	}
	return map[string]any{"id": r.ID, "name": r.Name, "field": r.Field, "payload": orEmpty(r.Payload),
		"attributes": orEmpty(r.Attributes), "instance": instance, "connections": connections}, nil
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// resolve lists the resources of every metric's resource type and groups a rule for each resource by stash entry.
// A resource whose queries fail, or whose rule conflicts with an earlier one, is logged and skipped. A list that
// fails returns an error, so the caller keeps the groups it has.
func resolve(ctx context.Context, cfg *Config, api Resources) ([]*group, error) {
	log := automation.Logger(ctx)
	gr := newGrouping()
	listed := map[string][]massdriver.Resource{}
	for i := range cfg.Metrics {
		m := &cfg.Metrics[i]
		resources, ok := listed[m.ResourceType]
		if !ok {
			var err error
			if resources, err = api.ResourcesOfType(ctx, m.ResourceType); err != nil {
				return nil, fmt.Errorf("list %s resources: %w", m.ResourceType, err)
			}
			listed[m.ResourceType] = resources
		}
		at := fmt.Sprintf("metrics[%d]", i)
		added := 0
		for _, res := range resources {
			rules, err := m.rulesFor(ctx, res)
			for _, r := range rules {
				if err = gr.add(r, at); err != nil {
					break
				}
			}
			attrs := []any{"metric", at, "resource_type", m.ResourceType, "resource", res.ID, "key", m.Key}
			switch {
			case errors.Is(err, errNoValue):
				log.Debug("resource skipped", append(attrs, "reason", err.Error())...)
				continue
			case err != nil:
				log.Warn("resource skipped", append(attrs, "reason", err.Error())...)
				continue
			}
			added++
		}
		log.Debug("resources listed", "metric", at, "resource_type", m.ResourceType, "resources", len(resources),
			"added", added)
	}
	return gr.groups, nil
}

func ptr[T any](v T) *T { return &v }
