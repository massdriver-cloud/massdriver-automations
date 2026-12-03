package logresults

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
)

// PlanChangesRule is the rule of config.example.yaml that reads what an OpenTofu or Terraform plan changes.
const PlanChangesRule = "opentofu-changes"

// The example config is the one definition of the rule, so the guard of rollback-on-failure reads a plan exactly as
// the changes widget shows it.
//
//go:embed config.example.yaml
var exampleConfigYAML []byte

var planChangesConfig = sync.OnceValues(func() (*Config, error) {
	var doc struct {
		LogResults Config `yaml:"log-results"`
	}
	if err := yaml.Unmarshal(exampleConfigYAML, &doc); err != nil {
		return nil, err
	}
	for _, r := range doc.LogResults.Rules {
		if r.Name == PlanChangesRule {
			r.Match = nil
			cfg := &Config{Rules: []*Rule{r}}
			return cfg, cfg.Validate()
		}
	}
	return nil, fmt.Errorf("config.example.yaml has no %s rule", PlanChangesRule)
})

// ReadPlanChanges reads what a plan changes from its logs. It returns false when the logs have no OpenTofu or
// Terraform plan summary, such as the logs of a Helm bundle.
func ReadPlanChanges(ctx context.Context, logs io.Reader) (massdriver.Changes, bool, error) {
	cfg, err := planChangesConfig()
	if err != nil {
		return massdriver.Changes{}, false, err
	}
	entries, _, err := cfg.Parse(ctx, logs, Deployment{Action: "PLAN"})
	if err != nil || len(entries) == 0 {
		return massdriver.Changes{}, false, err
	}
	var c massdriver.Changes
	if err := json.Unmarshal([]byte(entries[0].Value), &c); err != nil {
		return massdriver.Changes{}, false, err
	}
	return c, true, nil
}
