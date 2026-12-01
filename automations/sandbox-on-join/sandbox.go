// Package sandboxonjoin forks a template environment for each person who joins a configured group, and tears the
// sandbox down when the person leaves.
package sandboxonjoin

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
)

const (
	pageLimit         = 100
	maxIdentifierLen  = 20
	maxDescriptionLen = 255
	maxSuffix         = 99
)

var (
	//go:embed queries/account_groups.graphql
	accountGroupsQuery string
	//go:embed queries/members_by_email.graphql
	membersByEmailQuery string
	//go:embed queries/sandboxes.graphql
	sandboxesQuery string
	//go:embed queries/environment_ids.graphql
	environmentIDsQuery string
	//go:embed queries/environment.graphql
	environmentQuery string
	//go:embed queries/fork_environment.graphql
	forkEnvironmentMutation string
	//go:embed queries/deploy_environment.graphql
	deployEnvironmentMutation string
	//go:embed queries/decommission_environment.graphql
	decommissionEnvironmentMutation string
	//go:embed queries/delete_environment.graphql
	deleteEnvironmentMutation string
)

// Definition registers the automation.
var Definition = automation.Definition{
	Name:        "sandbox-on-join",
	Description: "Forks a sandbox environment for each person who joins a group, and removes it when they leave.",
	Events:      []string{"group_membership.added", "group_membership.removed", "deployment.completed"},
	New: func(_ context.Context, section automation.Config) (automation.Automation, error) {
		var cfg Config
		if err := section.Decode(&cfg); err != nil {
			return nil, err
		}
		api, err := massdriver.FromEnv()
		if err != nil {
			return nil, err
		}
		return New(api, cfg.Sandboxes), nil
	},
}

// Rule gives the members of Group, a group name or ID, a fork of the template environment Project-Environment.
type Rule struct {
	Group                   string `yaml:"group"`
	Project                 string `yaml:"project"`
	Environment             string `yaml:"environment"`
	Deploy                  bool   `yaml:"deploy"`
	DeleteAfterDecommission bool   `yaml:"deleteAfterDecommission"`
	CopySecrets             bool   `yaml:"copySecrets"`
	CopyEnvironmentDefaults bool   `yaml:"copyEnvironmentDefaults"`
	CopyRemoteReferences    bool   `yaml:"copyRemoteReferences"`
}

func (r Rule) template() string { return r.Project + "-" + r.Environment }

// Config is the config file of sandbox-on-join.
type Config struct {
	Sandboxes []Rule `yaml:"sandboxes"`
}

// Validate requires at least one rule, each with a group and a template environment.
func (c *Config) Validate() error {
	if len(c.Sandboxes) == 0 {
		return errors.New("sandboxes: at least one rule is required")
	}
	for i, r := range c.Sandboxes {
		if r.Group == "" || r.Project == "" || r.Environment == "" {
			return fmt.Errorf("sandboxes[%d]: group, project, and environment are required", i)
		}
	}
	return nil
}

// ParseConfig decodes and checks a config document and returns its rules.
func ParseConfig(raw []byte) ([]Rule, error) {
	var c Config
	if err := automation.DecodeConfig(raw, &c); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c.Sandboxes, nil
}

// Sandboxes holds the API client and the rules.
type Sandboxes struct {
	api   *massdriver.Client
	rules []Rule
	run   func(func())
}

// New returns the automation.
func New(api *massdriver.Client, rules []Rule) *Sandboxes {
	return &Sandboxes{api: api, rules: rules, run: func(f func()) { go f() }}
}

type membership struct {
	AccountID    string `json:"account_id"`
	AccountEmail string `json:"account_email"`
	AccountName  string `json:"account_name"`
	GroupID      string `json:"group_id"`
	GroupName    string `json:"group_name"`
}

// Handle starts the work for a membership change or for a completed decommission in a sandbox.
func (s *Sandboxes) Handle(ctx context.Context, ev automation.Event) error {
	var work func(context.Context)

	switch ev.Type {
	case "group_membership.added", "group_membership.removed":
		var m membership
		if err := ev.DecodeEntity(&m); err != nil {
			return err
		}
		// A service account's membership has no account_id.
		if m.AccountID == "" || len(s.rulesForGroup(m)) == 0 {
			return nil
		}
		if ev.Type == "group_membership.added" {
			work = func(ctx context.Context) { s.createSandboxes(ctx, m) }
		} else {
			work = func(ctx context.Context) { s.removeSandboxes(ctx, m) }
		}
	case "deployment.completed":
		project, environment := ev.Attribute("md-project"), ev.Attribute("md-environment")
		if ev.Metadata("deployment_action") != "DECOMMISSION" || ev.Attribute("sandbox") != "true" ||
			project == "" || environment == "" {
			return nil
		}
		work = func(ctx context.Context) { s.deleteIfTornDown(ctx, project+"-"+environment) }
	default:
		return nil
	}

	// A fork followed by a deploy can take longer than the 10 seconds Massdriver waits for a response.
	bg := context.WithoutCancel(ctx)
	s.run(func() {
		ctx, cancel := context.WithTimeout(bg, 2*time.Minute)
		defer cancel()
		work(ctx)
	})
	return nil
}

func (s *Sandboxes) rulesForGroup(m membership) []Rule {
	var out []Rule
	for _, r := range s.rules {
		if r.Group == m.GroupName || r.Group == m.GroupID {
			out = append(out, r)
		}
	}
	return out
}

// Leaving one of two groups that share a template keeps the sandbox.
func (s *Sandboxes) templatesForGroups(groups map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, r := range s.rules {
		if groups[r.Group] {
			out[r.template()] = true
		}
	}
	return out
}

func (s *Sandboxes) createSandboxes(ctx context.Context, m membership) {
	log := automation.Logger(ctx).With("account_id", m.AccountID, "group", m.GroupName)

	// Events arrive in any order. A late "added" after a "removed" must not fork.
	groups, err := s.accountGroups(ctx, m.AccountID)
	if err != nil {
		log.Error("group lookup failed", "err", err)
		return
	}
	if !groups[m.GroupID] && !groups[m.GroupName] {
		log.Debug("sandbox create skipped", "reason", "not_in_group")
		return
	}

	existing, err := s.sandboxes(ctx, m.AccountEmail)
	if err != nil {
		log.Error("sandbox lookup failed", "err", err)
		return
	}

	for _, rule := range s.rulesForGroup(m) {
		l := log.With("template", rule.template())
		if hasSandboxFrom(existing, rule.template()) {
			l.Debug("sandbox create skipped", "reason", "sandbox_exists")
			continue
		}

		id, err := s.freeIdentifier(ctx, rule.Project, baseIdentifier(m.AccountEmail))
		if err != nil {
			l.Error("identifier lookup failed", "err", err)
			continue
		}
		envID, err := s.fork(ctx, rule, id, m)
		if err != nil {
			l.Error("environment fork failed", "err", err)
			continue
		}
		existing = append(existing, sandbox{ID: envID, Parent: &ref{ID: rule.template()}})
		l.Info("environment forked", "environment", envID)

		if rule.Deploy {
			if err := s.mutate(ctx, deployEnvironmentMutation, "deployEnvironment", envID); err != nil {
				l.Error("environment deploy failed", "environment", envID, "err", err)
				continue
			}
			l.Info("environment deploy started", "environment", envID)
		}
	}
}

func (s *Sandboxes) removeSandboxes(ctx context.Context, m membership) {
	log := automation.Logger(ctx).With("account_id", m.AccountID, "group", m.GroupName)

	groups, err := s.accountGroups(ctx, m.AccountID)
	if err != nil {
		log.Error("group lookup failed", "err", err)
		return
	}
	kept := s.templatesForGroups(groups)

	existing, err := s.sandboxes(ctx, m.AccountEmail)
	if err != nil {
		log.Error("sandbox lookup failed", "err", err)
		return
	}

	for _, rule := range s.rulesForGroup(m) {
		if kept[rule.template()] {
			log.Debug("sandbox remove skipped", "reason", "kept_by_other_group", "template", rule.template())
			continue
		}
		for _, sb := range existing {
			if sb.Parent == nil || sb.Parent.ID != rule.template() {
				continue
			}
			l := log.With("environment", sb.ID)
			switch {
			case sb.active():
				if err := s.mutate(ctx, decommissionEnvironmentMutation, "decommissionEnvironment", sb.ID); err != nil {
					l.Error("environment decommission failed", "err", err)
					continue
				}
				l.Info("environment decommission started")
			case rule.DeleteAfterDecommission:
				// Nothing is deployed, so no deployment.completed event will arrive to start the delete.
				if err := s.mutate(ctx, deleteEnvironmentMutation, "deleteEnvironment", sb.ID); err != nil {
					l.Error("environment delete failed", "err", err)
					continue
				}
				l.Info("environment deleted")
			}
		}
	}
}

// Each instance's decommission sends its own deployment.completed event. The last one finds nothing active.
func (s *Sandboxes) deleteIfTornDown(ctx context.Context, envID string) {
	log := automation.Logger(ctx).With("environment", envID)

	var out struct {
		Environment struct {
			Attributes map[string]any `json:"attributes"`
			Parent     *ref           `json:"parent"`
			Instances  []struct {
				Status string `json:"status"`
			} `json:"instances"`
			Deletable struct {
				Result      bool `json:"result"`
				Constraints []struct {
					Type    string `json:"type"`
					ID      string `json:"id"`
					Message string `json:"message"`
				} `json:"constraints"`
			} `json:"deletable"`
		} `json:"environment"`
	}
	if err := s.api.Do(ctx, environmentQuery, map[string]any{"org": s.api.OrganizationID, "id": envID}, &out); err != nil {
		log.Error("environment lookup failed", "err", err)
		return
	}
	e := out.Environment
	owner, _ := e.Attributes["owner"].(string)
	if e.Parent == nil || owner == "" || e.Attributes["sandbox"] != "true" {
		return
	}

	deleteOn := false
	for _, r := range s.rules {
		if r.template() == e.Parent.ID && r.DeleteAfterDecommission {
			deleteOn = true
		}
	}
	if !deleteOn {
		return
	}
	for _, inst := range e.Instances {
		if isActive(inst.Status) {
			return
		}
	}

	// The owner can decommission their own sandbox. Delete it only when no group gives them the template.
	groups := map[string]bool{}
	accountID, err := s.accountIDByEmail(ctx, owner)
	if err != nil {
		log.Error("owner lookup failed", "err", err)
		return
	}
	if accountID != "" {
		if groups, err = s.accountGroups(ctx, accountID); err != nil {
			log.Error("group lookup failed", "err", err)
			return
		}
	}
	if s.templatesForGroups(groups)[e.Parent.ID] {
		log.Debug("sandbox delete skipped", "reason", "owner_in_group", "account_id", accountID)
		return
	}

	if !e.Deletable.Result {
		b, _ := json.Marshal(e.Deletable.Constraints)
		log.Warn("sandbox delete skipped", "reason", "not_deletable", "constraints", string(b))
		return
	}
	if err := s.mutate(ctx, deleteEnvironmentMutation, "deleteEnvironment", envID); err != nil {
		log.Error("environment delete failed", "err", err)
		return
	}
	log.Info("environment deleted", "account_id", accountID)
}

type ref struct {
	ID string `json:"id"`
}

type sandbox struct {
	ID        string `json:"id"`
	Parent    *ref   `json:"parent"`
	Instances []struct {
		Status string `json:"status"`
	} `json:"instances"`
}

// FAILED counts as active: a failed provision or decommission can leave cloud resources behind.
func isActive(status string) bool { return status == "PROVISIONED" || status == "FAILED" }

func (sb sandbox) active() bool {
	for _, inst := range sb.Instances {
		if isActive(inst.Status) {
			return true
		}
	}
	return false
}

func hasSandboxFrom(sandboxes []sandbox, template string) bool {
	for _, sb := range sandboxes {
		if sb.Parent != nil && sb.Parent.ID == template {
			return true
		}
	}
	return false
}

type cursor struct {
	Next *string `json:"next"`
}

func (s *Sandboxes) sandboxes(ctx context.Context, owner string) ([]sandbox, error) {
	var all []sandbox
	var next *string
	for {
		var out struct {
			Environments struct {
				Cursor cursor    `json:"cursor"`
				Items  []sandbox `json:"items"`
			} `json:"environments"`
		}
		err := s.api.Do(ctx, sandboxesQuery, map[string]any{
			"org": s.api.OrganizationID, "owner": owner, "cursor": map[string]any{"limit": pageLimit, "next": next},
		}, &out)
		if err != nil {
			return nil, err
		}
		all = append(all, out.Environments.Items...)
		if next = out.Environments.Cursor.Next; next == nil {
			return all, nil
		}
	}
}

func (s *Sandboxes) accountGroups(ctx context.Context, accountID string) (map[string]bool, error) {
	groups := map[string]bool{}
	var next *string
	for {
		var out struct {
			Groups struct {
				Cursor cursor `json:"cursor"`
				Items  []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"items"`
			} `json:"groups"`
		}
		err := s.api.Do(ctx, accountGroupsQuery, map[string]any{
			"org": s.api.OrganizationID, "accountId": accountID, "cursor": map[string]any{"limit": pageLimit, "next": next},
		}, &out)
		if err != nil {
			return nil, err
		}
		// A rule names its group by name or by ID.
		for _, g := range out.Groups.Items {
			groups[g.Name] = true
			groups[g.ID] = true
		}
		if next = out.Groups.Cursor.Next; next == nil {
			return groups, nil
		}
	}
}

// Returns "" when the email is not a member of the organization.
func (s *Sandboxes) accountIDByEmail(ctx context.Context, email string) (string, error) {
	var next *string
	for {
		var out struct {
			Organization struct {
				Members struct {
					Cursor cursor `json:"cursor"`
					Items  []struct {
						ID    string `json:"id"`
						Email string `json:"email"`
					} `json:"items"`
				} `json:"members"`
			} `json:"organization"`
		}
		err := s.api.Do(ctx, membersByEmailQuery, map[string]any{
			"org": s.api.OrganizationID, "search": email, "cursor": map[string]any{"limit": pageLimit, "next": next},
		}, &out)
		if err != nil {
			return "", err
		}
		for _, m := range out.Organization.Members.Items {
			if strings.EqualFold(m.Email, email) {
				return m.ID, nil
			}
		}
		if next = out.Organization.Members.Cursor.Next; next == nil {
			return "", nil
		}
	}
}

// Environment identifiers are 1-20 characters of a-z and 0-9.
func baseIdentifier(email string) string {
	local, _, _ := strings.Cut(strings.ToLower(email), "@")
	var b strings.Builder
	for _, c := range local {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		}
	}
	id := b.String()
	if id == "" {
		id = "sandbox"
	}
	if len(id) > maxIdentifierLen {
		id = id[:maxIdentifierLen]
	}
	return id
}

func candidate(base string, n int) string {
	if n == 1 {
		return base
	}
	suffix := strconv.Itoa(n)
	if len(base)+len(suffix) > maxIdentifierLen {
		base = base[:maxIdentifierLen-len(suffix)]
	}
	return base + suffix
}

// Two people can share an email local part, and the project can already hold an environment with that identifier.
// forkEnvironment returns an existing fork of the same parent instead of failing, so a taken identifier must be
// skipped before the fork.
func (s *Sandboxes) freeIdentifier(ctx context.Context, project, base string) (string, error) {
	ids := make([]string, 0, maxSuffix)
	for n := 1; n <= maxSuffix; n++ {
		ids = append(ids, project+"-"+candidate(base, n))
	}
	var out struct {
		Environments struct {
			Items []ref `json:"items"`
		} `json:"environments"`
	}
	if err := s.api.Do(ctx, environmentIDsQuery, map[string]any{"org": s.api.OrganizationID, "ids": ids}, &out); err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, e := range out.Environments.Items {
		taken[e.ID] = true
	}
	for n := 1; n <= maxSuffix; n++ {
		if c := candidate(base, n); !taken[project+"-"+c] {
			return c, nil
		}
	}
	return "", fmt.Errorf("every identifier from %s to %s is taken", candidate(base, 1), candidate(base, maxSuffix))
}

func (s *Sandboxes) fork(ctx context.Context, rule Rule, id string, m membership) (string, error) {
	name := m.AccountName
	if name == "" {
		name = m.AccountEmail
	}
	attrs, err := massdriver.JSONString(map[string]string{"owner": m.AccountEmail, "sandbox": "true"})
	if err != nil {
		return "", err
	}
	desc := fmt.Sprintf("Sandbox of %s for %s", rule.template(), m.AccountEmail)
	if len(desc) > maxDescriptionLen {
		desc = desc[:maxDescriptionLen]
	}

	var out struct {
		ForkEnvironment massdriver.Payload[ref] `json:"forkEnvironment"`
	}
	err = s.api.Do(ctx, forkEnvironmentMutation, map[string]any{
		"org":      s.api.OrganizationID,
		"parentId": rule.template(),
		"input": map[string]any{
			"id":                      id,
			"name":                    fmt.Sprintf("%s (%s)", name, id),
			"description":             desc,
			"attributes":              attrs,
			"copySecrets":             rule.CopySecrets,
			"copyEnvironmentDefaults": rule.CopyEnvironmentDefaults,
			"copyRemoteReferences":    rule.CopyRemoteReferences,
		},
	}, &out)
	if err != nil {
		return "", err
	}
	if err := out.ForkEnvironment.Err(); err != nil {
		return "", fmt.Errorf("forkEnvironment: %w", err)
	}
	return out.ForkEnvironment.Result.ID, nil
}

func (s *Sandboxes) mutate(ctx context.Context, mutation, field, envID string) error {
	var out map[string]massdriver.Payload[ref]
	if err := s.api.Do(ctx, mutation, map[string]any{"org": s.api.OrganizationID, "id": envID}, &out); err != nil {
		return err
	}
	if err := out[field].Err(); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}
