package stashsync

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/itchyny/gojq"
	"gopkg.in/yaml.v3"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

// Modes.
const (
	ModeSync     = "sync"
	ModeSimulate = "simulate"
)

// Formats of a stash entry.
const (
	FormatText = "TEXT"
	FormatJSON = "JSON"
)

const (
	defaultSyncInterval     = time.Minute
	defaultSimulateInterval = 5 * time.Second
)

// CloudIDPlaceholder is replaced with a resource's cloud ID in CloudWatch dimension values and alarm names, and in
// PromQL.
const CloudIDPlaceholder = "{{cloud_id}}"

// defaultStashQuery is the instance that produced the resource.
const defaultStashQuery = ".instance.id"

// Config is the config file of stash-sync.
type Config struct {
	Mode       string           `yaml:"mode"`
	Interval   Duration         `yaml:"interval"`
	CloudWatch CloudWatchConfig `yaml:"cloudwatch"`
	Prometheus PrometheusConfig `yaml:"prometheus"`
	Metrics    []Metric         `yaml:"metrics"`
	Simulate   SimulateConfig   `yaml:"simulate"`
}

// CloudWatchConfig is the `cloudwatch` section.
type CloudWatchConfig struct {
	Region string `yaml:"region"`
}

// PrometheusConfig is the `prometheus` section.
type PrometheusConfig struct {
	URL         string   `yaml:"url"`
	TokenEnv    string   `yaml:"token_env"`
	Username    string   `yaml:"username"`
	PasswordEnv string   `yaml:"password_env"`
	Timeout     Duration `yaml:"timeout"`
}

// Metric fills a stash entry, or one field of a JSON entry, for every resource of a resource type: from a
// CloudWatch or Prometheus query that can hold the resource's cloud ID, or from a fixed value.
type Metric struct {
	ResourceType string           `yaml:"resource_type"`
	CloudID      string           `yaml:"cloud_id"`
	Stash        StashTarget      `yaml:"stash"`
	Key          string           `yaml:"key"`
	Field        string           `yaml:"field"`
	Format       string           `yaml:"format"`
	Label        string           `yaml:"label"`
	CloudWatch   *CloudWatchQuery `yaml:"cloudwatch"`
	Prometheus   *PrometheusQuery `yaml:"prometheus"`
	Value        any              `yaml:"value"`
	Scale        *float64         `yaml:"scale"`
	Default      *float64         `yaml:"default"`
	Text         []TextRule       `yaml:"text"`

	cloudID    *gojq.Code
	stashKind  string
	stashQuery *gojq.Code
	format     string
}

// StashTarget is a jq query on a resource for the entity whose stash a metric writes. At most one key is set. A query
// that returns several IDs, such as `.connections[]`, writes the same entry to each.
type StashTarget struct {
	Project     string `yaml:"project"`
	Environment string `yaml:"environment"`
	Instance    string `yaml:"instance"`
	Deployment  string `yaml:"deployment"`
	Connection  string `yaml:"connection"`
}

// TextRule turns a number into text for a TEXT entry or a field. The first rule whose `below` is more than the number
// applies. A rule without `below` applies to every number. A color also writes the `color` field of the entry, so a
// health dot can change color with the number.
type TextRule struct {
	Below *float64 `yaml:"below"`
	Text  string   `yaml:"text"`
	Color string   `yaml:"color"`
}

// Scope is the entity that owns a stash.
type Scope struct {
	Kind string // project, environment, instance, deployment, or connection
	ID   string
}

func (s Scope) String() string { return s.Kind + " " + s.ID }

// Duration is a Go duration, such as 60s or 5m.
type Duration time.Duration

// UnmarshalYAML reads a duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil || v < 0 {
		return fmt.Errorf("line %d: a duration must look like 60s or 5m", n.Line)
	}
	*d = Duration(v)
	return nil
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,255}$`)

// ParseConfig decodes and checks a config document.
func ParseConfig(b []byte) (*Config, error) {
	var c Config
	if err := automation.DecodeConfig(b, &c); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks the config, fills its defaults, and compiles the jq queries of the metrics.
func (c *Config) Validate() error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if c.Mode == "" {
		c.Mode = ModeSync
	}
	switch c.Mode {
	case ModeSync:
		if c.Interval == 0 {
			c.Interval = Duration(defaultSyncInterval)
		}
	case ModeSimulate:
		if c.Interval == 0 {
			c.Interval = Duration(defaultSimulateInterval)
		}
	default:
		fail("mode must be sync or simulate")
	}
	if c.Interval != 0 && time.Duration(c.Interval) < time.Second {
		fail("interval must be at least 1s")
	}
	if c.Prometheus.Timeout == 0 {
		c.Prometheus.Timeout = Duration(10 * time.Second)
	}

	if c.Mode == ModeSimulate {
		if err := c.Simulate.validate(); err != nil {
			errs = append(errs, err)
		}
		if len(c.Metrics) > 0 {
			fail("metrics are for mode sync; mode simulate writes only its scenario")
		}
		return errors.Join(errs...)
	}
	if len(c.Metrics) == 0 && len(errs) == 0 {
		fail("add at least one metric")
	}

	// Metrics with the same resource type and stash query write to the same stash for every resource, so a
	// conflict between them is certain. Other conflicts depend on the resources, which are skipped then.
	together := map[string]*grouping{}
	for i := range c.Metrics {
		m := &c.Metrics[i]
		at := fmt.Sprintf("metrics[%d]", i)
		if err := m.validate(c); err != nil {
			fail("%s: %v", at, err)
			continue
		}
		id := m.ResourceType + "\x00" + m.stashKind + "\x00" + m.stashSource()
		if together[id] == nil {
			together[id] = newGrouping()
		}
		if err := together[id].add(rule{scope: Scope{Kind: m.stashKind}, metric: m}, at); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *Metric) validate(c *Config) error {
	if m.ResourceType == "" {
		return errors.New("resource_type is required")
	}
	var err error
	if m.stashKind, m.stashQuery, err = m.Stash.compile(); err != nil {
		return err
	}
	if m.CloudID != "" {
		if m.cloudID, err = compileQuery(m.CloudID); err != nil {
			return fmt.Errorf("cloud_id: %w", err)
		}
	}
	if !keyPattern.MatchString(m.Key) {
		return errors.New("key must be 1 to 255 letters, digits, and the characters _ . / -")
	}

	n := 0
	if m.CloudWatch != nil {
		n++
		if err := m.CloudWatch.validate(); err != nil {
			return fmt.Errorf("cloudwatch: %w", err)
		}
	}
	if m.Prometheus != nil {
		n++
		if strings.TrimSpace(m.Prometheus.Query) == "" {
			return errors.New("prometheus.query is required")
		}
		if c.Prometheus.URL == "" {
			return errors.New("a prometheus metric needs prometheus.url")
		}
	}
	if m.Value != nil {
		n++
		if m.Scale != nil || m.Default != nil || len(m.Text) > 0 {
			return errors.New("a fixed value takes no scale, default, or text")
		}
	}
	if n != 1 {
		return errors.New("set exactly one of cloudwatch, prometheus, or value")
	}
	if m.usesCloudID() && m.cloudID == nil {
		return fmt.Errorf("the metric uses %s, so cloud_id is required", CloudIDPlaceholder)
	}
	for i, t := range m.Text {
		if t.Text == "" {
			return fmt.Errorf("text[%d].text is required", i)
		}
		if t.Below == nil && i != len(m.Text)-1 {
			return fmt.Errorf("text[%d]: only the last text rule can leave out below", i)
		}
	}
	if m.hasColor() && (m.Field == "" || m.Field == colorField) {
		return errors.New("a text color needs a field other than color, such as state")
	}

	format := strings.ToUpper(m.Format)
	if format == "" {
		format = m.defaultFormat()
	}
	switch {
	case format != FormatText && format != FormatJSON:
		return errors.New("format must be TEXT or JSON")
	case format == FormatText && m.Field != "":
		return errors.New("field needs format JSON")
	case format == FormatText && m.defaultFormat() == FormatJSON:
		return errors.New("an object value needs format JSON")
	case format == FormatJSON && m.Field == "" && m.defaultFormat() != FormatJSON:
		return errors.New("a JSON entry without a field needs a fixed object value")
	}
	m.format = format
	return nil
}

// compile returns the kind of stash and its compiled query. With no key set, the stash is the instance that
// produced the resource.
func (s StashTarget) compile() (string, *gojq.Code, error) {
	var kind, src string
	n := 0
	for _, k := range []struct{ kind, src string }{
		{"project", s.Project}, {"environment", s.Environment}, {"instance", s.Instance}, {"deployment", s.Deployment},
		{"connection", s.Connection},
	} {
		if k.src != "" {
			kind, src = k.kind, k.src
			n++
		}
	}
	switch n {
	case 0:
		kind, src = "instance", defaultStashQuery
	case 1:
	default:
		return "", nil, errors.New("stash takes one of project, environment, instance, deployment, or connection")
	}
	code, err := compileQuery(src)
	if err != nil {
		return "", nil, fmt.Errorf("stash.%s: %w", kind, err)
	}
	return kind, code, nil
}

// stashSource is the text of the stash query.
func (m *Metric) stashSource() string {
	for _, s := range []string{m.Stash.Project, m.Stash.Environment, m.Stash.Instance, m.Stash.Deployment, m.Stash.Connection} {
		if s != "" {
			return s
		}
	}
	return defaultStashQuery
}

// colorField is the field that a text color writes.
const colorField = "color"

// hasColor is true when a text rule sets a color.
func (m *Metric) hasColor() bool {
	for _, t := range m.Text {
		if t.Color != "" {
			return true
		}
	}
	return false
}

// defaultFormat is JSON for a field or a fixed object, and TEXT otherwise.
func (m *Metric) defaultFormat() string {
	if m.Field != "" {
		return FormatJSON
	}
	if _, ok := m.Value.(map[string]any); ok {
		return FormatJSON
	}
	return FormatText
}
