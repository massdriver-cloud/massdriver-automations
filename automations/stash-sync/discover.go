package stashsync

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/itchyny/gojq"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
)

// discoverEvery is how often the resources of each discover entry are listed again, so a new instance gets its
// widgets without a change to the config.
const discoverEvery = 5 * time.Minute

// defaultInstanceQuery is the instance that produced the resource.
const defaultInstanceQuery = ".instance.id"

// Discover applies a preset to every resource of a resource type. The preset's instance and its `with` settings
// come from jq queries on each resource, so the config names no instance, ARN, or cloud ID.
type Discover struct {
	ResourceType string            `yaml:"resource_type"`
	Preset       string            `yaml:"preset"`
	Instance     string            `yaml:"instance"`
	With         map[string]string `yaml:"with"`
	Queries      map[string]string `yaml:"queries"`

	instance *gojq.Code
	queries  map[string]*gojq.Code
	// templates are the preset's rules for a placeholder resource, so the sources they need can be set up at start.
	templates []Rule
}

// Resources lists the resources of a resource type.
type Resources interface {
	ResourcesOfType(ctx context.Context, resourceType string) ([]massdriver.Resource, error)
}

func (d *Discover) validate(c *Config) error {
	if d.ResourceType == "" {
		return errors.New("resource_type is required")
	}
	if _, ok := presets[d.Preset]; !ok {
		return fmt.Errorf("preset must be one of %s", strings.Join(PresetNames(), ", "))
	}
	if d.Instance == "" {
		d.Instance = defaultInstanceQuery
	}
	var err error
	if d.instance, err = compileQuery(d.Instance); err != nil {
		return fmt.Errorf("instance: %w", err)
	}
	with := map[string]string{}
	for k, v := range d.With {
		with[k] = v
	}
	d.queries = map[string]*gojq.Code{}
	for k, src := range d.Queries {
		if _, ok := d.With[k]; ok {
			return fmt.Errorf("queries.%s is also in with", k)
		}
		if d.queries[k], err = compileQuery(src); err != nil {
			return fmt.Errorf("queries.%s: %w", k, err)
		}
		// Every preset setting takes a positive number or a name, so 1 stands in for any result.
		with[k] = "1"
	}
	rules, err := Preset{Preset: d.Preset, Instance: "placeholder", With: with}.rules()
	if err != nil {
		return err
	}
	for _, r := range rules {
		if err := r.validate(c); err != nil {
			return err
		}
	}
	d.templates = rules
	return nil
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

// queryInput is a resource as the jq queries see it.
func queryInput(r massdriver.Resource) map[string]any {
	in := map[string]any{"id": r.ID, "name": r.Name, "field": r.Field, "payload": orEmpty(r.Payload),
		"attributes": orEmpty(r.Attributes), "instance": nil}
	if r.Instance != nil {
		in["instance"] = map[string]any{"id": r.Instance.ID}
	}
	return in
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// preset is the preset for one resource.
func (d *Discover) preset(ctx context.Context, r massdriver.Resource) (Preset, error) {
	in := queryInput(r)
	instance, err := runQuery(ctx, d.instance, in)
	if err != nil {
		return Preset{}, fmt.Errorf("instance: %w", err)
	}
	with := map[string]string{}
	for k, v := range d.With {
		with[k] = v
	}
	keys := make([]string, 0, len(d.queries))
	for k := range d.queries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if with[k], err = runQuery(ctx, d.queries[k], in); err != nil {
			return Preset{}, fmt.Errorf("queries.%s: %w", k, err)
		}
	}
	return Preset{Preset: d.Preset, Instance: instance, With: with}, nil
}

// discover lists the resources of every discover entry and returns the static groups with a preset's rules added
// for each resource. A resource whose queries or rules fail is logged and skipped. A list that fails returns an
// error, so the caller keeps the groups it has.
func discover(ctx context.Context, cfg *Config, api Resources) ([]*group, error) {
	log := automation.Logger(ctx)
	gr := cfg.static.clone()
	listed := map[string][]massdriver.Resource{}
	for i := range cfg.Discover {
		d := &cfg.Discover[i]
		resources, ok := listed[d.ResourceType]
		if !ok {
			var err error
			if resources, err = api.ResourcesOfType(ctx, d.ResourceType); err != nil {
				return nil, fmt.Errorf("list %s resources: %w", d.ResourceType, err)
			}
			listed[d.ResourceType] = resources
		}
		added := 0
		for _, r := range resources {
			attrs := []any{"resource_type", d.ResourceType, "resource", r.ID, "preset", d.Preset}
			p, err := d.preset(ctx, r)
			if errors.Is(err, errNoValue) {
				log.Debug("resource skipped", append(attrs, "reason", err.Error())...)
				continue
			}
			if err != nil {
				log.Warn("resource skipped", append(attrs, "reason", err.Error())...)
				continue
			}
			rules, err := p.rules()
			if err == nil {
				trial := gr.clone()
				for _, rule := range rules {
					if err = trial.add(cfg, rule, fmt.Sprintf("discover[%d] %s", i, r.ID)); err != nil {
						break
					}
				}
				if err == nil {
					gr = trial
				}
			}
			if err != nil {
				log.Warn("resource skipped", append(attrs, "instance", p.Instance, "reason", err.Error())...)
				continue
			}
			added++
		}
		log.Debug("resources discovered", "resource_type", d.ResourceType, "preset", d.Preset,
			"resources", len(resources), "added", added)
	}
	return gr.groups, nil
}
