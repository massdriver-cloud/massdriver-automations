// Package rollbackonfailure recovers an opted-in instance when a PROVISION fails: it posts a link to roll back,
// proposes the rollback, or proposes and approves it after a plan shows that nothing is deleted or replaced.
package rollbackonfailure

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	logresults "github.com/massdriver-cloud/massdriver-automations/automations/log-results"
	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
	"github.com/massdriver-cloud/massdriver-automations/pkg/slack"
)

const automationName = "rollback-on-failure"

// Massdriver starts the message of every rollback deployment and every planDeployment with these.
const (
	rollbackMessagePrefix = "Rollback to deployment "
	planMessagePrefix     = "Planning deployment "
)

// The recovery policies, the values of the instance's attribute.
const (
	PolicyManual  = "manual"
	PolicyPropose = "propose"
	PolicyAuto    = "auto"
)

// Policies are the attribute values that opt an instance in.
var Policies = []string{PolicyManual, PolicyPropose, PolicyAuto}

// Outcomes of a failed deployment, as the result records them.
const (
	outcomeManual   = "manual"
	outcomeProposed = "proposed"
	outcomeApproved = "approved"
)

var (
	//go:embed queries/instance_deployments.graphql
	instanceDeploymentsQuery string
	//go:embed queries/rollback_plan.graphql
	rollbackPlanQuery string
	//go:embed queries/rollback_deployment.graphql
	rollbackDeploymentMutation string
	//go:embed queries/plan_deployment.graphql
	planDeploymentMutation string
	//go:embed queries/approve_deployment.graphql
	approveDeploymentMutation string
)

const (
	// threadRetention is how long a notice waits for the outcome of its rollback. A rollback that waits for
	// approval can wait days.
	threadRetention = 7 * 24 * time.Hour
	// Massdriver waits 10 seconds for a response. The plan's logs must arrive before that, with room for the
	// approval and the writes.
	logsTimeout = 6 * time.Second
	// A plan's logs that are still missing this long after it finished will not arrive.
	logsGiveUpAfter = 15 * time.Minute
	// maxPlanLogBytes keeps a runaway plan from filling memory. A cut log may miss the summary, so it is not read.
	maxPlanLogBytes = 32 << 20
	// The step widget shows at most 280 characters of a message.
	maxStepMessage = 280
)

// Definition registers the automation.
var Definition = automation.Definition{
	Name:        automationName,
	Description: "Links, proposes, or approves a rollback to an opted-in instance's last completed deployment when a deployment fails.",
	Events:      []string{"deployment.failed", "deployment.completed", "deployment.aborted"},
	New: func(ctx context.Context, section automation.Config) (automation.Automation, error) {
		cfg := DefaultConfig()
		if err := section.Decode(&cfg); err != nil {
			return nil, err
		}
		api, err := massdriver.FromEnv()
		if err != nil {
			return nil, err
		}
		sl := slack.FromEnv()
		sl.WarnIgnoredChannels(automation.Logger(ctx), cfg.Slack.Channel)
		return New(api, sl, cfg), nil
	},
}

// Config is the config file of rollback-on-failure.
type Config struct {
	Attribute  Attribute                `yaml:"attribute"`
	Guard      Guard                    `yaml:"guard"`
	Slack      slack.Config             `yaml:"slack"`
	Massdriver massdriver.AppConfig     `yaml:"massdriver"`
	Results    massdriver.ResultsConfig `yaml:"results"`
}

// Attribute is the custom attribute whose value is an instance's recovery policy.
type Attribute struct {
	Key string `yaml:"key"`
}

// Guard is the destructive-change guard of the auto policy.
type Guard struct {
	// AllowReplace approves a rollback whose plan deletes or replaces resources.
	AllowReplace bool `yaml:"allow_replace"`
	// AllowReplaceAttribute is an attribute key. An instance whose value for it is "true" allows deletes and
	// replacements, as AllowReplace does for every instance.
	AllowReplaceAttribute string `yaml:"allow_replace_attribute"`
	// ReplaceableTypes are resource types whose replacement loses nothing, so replacing one does not block
	// approval. An ECS task definition is an immutable revision, and the old revision stays registered.
	ReplaceableTypes []string `yaml:"replaceable_types"`
}

// DefaultConfig reads the policy from the attribute autorollback, and lets ECS task definitions be replaced.
func DefaultConfig() Config {
	return Config{
		Attribute: Attribute{Key: "autorollback"},
		Guard:     Guard{ReplaceableTypes: []string{"aws_ecs_task_definition"}},
	}
}

// Validate requires the policy attribute.
func (c *Config) Validate() error {
	if c.Attribute.Key == "" {
		return errors.New("attribute.key must not be empty")
	}
	if c.Guard.AllowReplaceAttribute == c.Attribute.Key {
		return errors.New("guard.allow_replace_attribute must differ from attribute.key")
	}
	return nil
}

// Rollback holds the API client, the configuration, and the Slack notice of each rollback in progress.
type Rollback struct {
	api     *massdriver.Client
	results massdriver.Results
	slack   *slack.Client
	cfg     Config
	now     func() time.Time

	mu sync.Mutex
	// threads holds the notice of each rollback deployment, so the guard's decision and the rollback's outcome are
	// replies to that notice. A notice without a thread, such as a webhook post, is kept too, so the outcome of
	// its rollback is still posted.
	threads map[string]thread
}

type thread struct {
	channel, ts string
	created     time.Time
}

// New returns the automation.
func New(api *massdriver.Client, sl *slack.Client, cfg Config) *Rollback {
	return &Rollback{
		api: api, results: massdriver.NewResults(api, cfg.Results), slack: sl, cfg: cfg, now: time.Now,
		threads: map[string]thread{},
	}
}

// eventDeployment is the deployment of an event.
type eventDeployment struct {
	ID                string    `json:"id"`
	Message           string    `json:"message"`
	Version           string    `json:"version"`
	RollbackOfID      string    `json:"rollback_of_deployment_id"`
	DeployedByName    string    `json:"deployed_by_name"`
	DeployedByService string    `json:"deployed_by_service_account_id"`
	CreatedAt         time.Time `json:"created_at"`
}

type deployment struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Version    string    `json:"version"`
	Message    string    `json:"message"`
	DeployedBy string    `json:"deployedBy"`
	CreatedAt  time.Time `json:"createdAt"`
}

type page struct {
	Items []deployment `json:"items"`
}

// instanceState decides whether planDeployment can preview a rollback.
type instanceState struct {
	ResolvedVersion     string   `json:"resolvedVersion"`
	ChangedDependencies []string `json:"changedDependencies"`
}

// Handle acts on a failed PROVISION, on the guard's plan of a rollback, and on a rollback that finished. The API
// calls take well under the 10 seconds Massdriver waits, so the work runs before the response, and a transport
// error makes Massdriver retry the event.
func (r *Rollback) Handle(ctx context.Context, ev automation.Event) error {
	instance := ev.Attribute("md-instance")
	policy := ev.Attribute(r.cfg.Attribute.Key)
	if instance == "" || !slices.Contains(Policies, policy) {
		return nil
	}
	var dep eventDeployment
	if err := ev.DecodeEntity(&dep); err != nil {
		return err
	}
	log := automation.Logger(ctx).With("instance", instance, "deployment_id", dep.ID, "policy", policy)

	switch action := ev.Metadata("deployment_action"); {
	case action == "PLAN":
		if policy == PolicyAuto && strings.HasPrefix(dep.Message, planMessagePrefix) {
			return r.handlePlan(ctx, log, ev, dep)
		}
	case action != "PROVISION":
	case ev.Type == "deployment.completed":
		if th, ok := r.takeThread(dep.ID); ok {
			log.Info("rollback completed")
			r.notify(ctx, log, th, fmt.Sprintf("Rollback %s completed.", r.link(ev, dep.ID, dep.ID)))
		}
	case ev.Type == "deployment.failed":
		return r.handleFailure(ctx, log, ev, policy, dep)
	}
	return nil
}

// recovery is what the automation did about one failed deployment.
type recovery struct {
	policy  string
	outcome string
	// reason says why auto left the rollback as a proposal, or why the approval was refused.
	reason                                  string
	failedID, targetID, version, rollbackID string
	planID                                  string
	changes                                 *massdriver.Changes
}

func (r *Rollback) handleFailure(ctx context.Context, log *slog.Logger, ev automation.Event, policy string, failed eventDeployment) error {
	instance := ev.Attribute("md-instance")
	if failed.RollbackOfID != "" || strings.HasPrefix(failed.Message, rollbackMessagePrefix) {
		log.Warn("rollback skipped", "reason", "failed_deployment_is_rollback")
		th, _ := r.takeThread(failed.ID)
		r.notify(ctx, log, th, fmt.Sprintf("Rollback %s of %s failed. No further rollback. The instance needs attention.",
			r.link(ev, failed.ID, failed.ID), r.link(ev, "", instance)))
		return nil
	}

	var deps struct {
		InProgress    page          `json:"inProgress"`
		LastCompleted page          `json:"lastCompleted"`
		Proposed      page          `json:"proposed"`
		Instance      instanceState `json:"instance"`
	}
	if err := r.api.Do(ctx, instanceDeploymentsQuery, map[string]any{"org": r.api.OrganizationID, "instance": instance}, &deps); err != nil {
		return err
	}

	if len(deps.InProgress.Items) > 0 {
		busy := deps.InProgress.Items[0]
		log.Debug("rollback skipped", "reason", "deployment_in_progress", "busy_deployment_id", busy.ID, "status", busy.Status)
		return nil
	}
	if len(deps.LastCompleted.Items) == 0 {
		log.Debug("rollback skipped", "reason", "no_completed_provision")
		return nil
	}
	target := deps.LastCompleted.Items[0]
	if !failed.CreatedAt.IsZero() && target.CreatedAt.After(failed.CreatedAt) {
		log.Debug("rollback skipped", "reason", "later_provision_completed", "target_deployment_id", target.ID)
		return nil
	}
	log = log.With("target_deployment_id", target.ID)
	rec := recovery{policy: policy, failedID: failed.ID, targetID: target.ID, version: target.Version}
	failure := fmt.Sprintf("Deployment %s of %s failed.", r.link(ev, failed.ID, failed.ID), r.link(ev, "", instance))

	if policy == PolicyManual {
		rec.outcome = outcomeManual
		log.Info("rollback linked")
		r.record(ctx, rec)
		r.notify(ctx, log, thread{}, fmt.Sprintf("%s To roll back, open deployment %s (v%s) in the History tab and roll back to it.",
			failure, r.link(ev, target.ID, target.ID), target.Version))
		return nil
	}

	// A retry after a failed call finds the proposal it already made, so it does not propose a second one.
	for _, p := range deps.Proposed.Items {
		if strings.HasPrefix(p.Message, rollbackMessagePrefix+target.ID+" ") {
			rec.rollbackID = p.ID
			break
		}
	}
	if rec.rollbackID == "" {
		id, err := r.mutate(ctx, rollbackDeploymentMutation, "rollbackDeployment", target.ID)
		if err != nil {
			return err
		}
		rec.rollbackID = id
	}
	log = log.With("rollback_deployment_id", rec.rollbackID)
	rollback := fmt.Sprintf("Rollback %s to deployment %s (v%s)", r.link(ev, rec.rollbackID, rec.rollbackID),
		r.link(ev, target.ID, target.ID), target.Version)

	if policy == PolicyPropose {
		rec.outcome = outcomeProposed
		log.Info("rollback proposed")
		r.record(ctx, rec)
		r.notifyRollback(ctx, log, rec.rollbackID, fmt.Sprintf("%s %s waits for approval.", failure, rollback))
		return nil
	}

	if reason := unplannable(deps.Instance, target); reason != "" {
		rec.outcome, rec.reason = outcomeProposed, reason
		log.Warn("rollback guard downgraded to propose", "reason", "unplannable")
		r.record(ctx, rec)
		r.notifyRollback(ctx, log, rec.rollbackID, fmt.Sprintf("%s %s waits for approval: %s.", failure, rollback, reason))
		return nil
	}

	planID, err := r.mutate(ctx, planDeploymentMutation, "planDeployment", rec.rollbackID)
	if err != nil {
		var rejected *payloadError
		if !errors.As(err, &rejected) {
			return err
		}
		rec.outcome, rec.reason = outcomeProposed, "the plan could not start: "+err.Error()
		log.Warn("rollback guard downgraded to propose", "reason", "plan_not_started", "err", err)
		r.record(ctx, rec)
		r.notifyRollback(ctx, log, rec.rollbackID, fmt.Sprintf("%s %s waits for approval: %s.", failure, rollback, rec.reason))
		return nil
	}
	log.Info("rollback plan started", "plan_deployment_id", planID)
	r.notifyRollback(ctx, log, rec.rollbackID, fmt.Sprintf("%s %s is planned first, in %s. If the plan deletes or replaces nothing, the rollback is approved.",
		failure, rollback, r.link(ev, planID, planID)))
	return nil
}

// unplannable says why planDeployment cannot preview a rollback to target. It plans the rollback's params with the
// instance's current bundle version and dependencies, while the rollback restores the target's.
func unplannable(inst instanceState, target deployment) string {
	if inst.ResolvedVersion != target.Version {
		return fmt.Sprintf("the rollback restores bundle v%s, and Massdriver plans with the instance's current v%s, so the plan cannot check it",
			target.Version, inst.ResolvedVersion)
	}
	if len(inst.ChangedDependencies) > 0 {
		return fmt.Sprintf("the dependencies %s changed since deployment %s, and Massdriver plans with the current ones, so the plan cannot check the rollback",
			strings.Join(inst.ChangedDependencies, ", "), target.ID)
	}
	return ""
}

// handlePlan decides the auto policy when the plan of a rollback finishes: it approves the rollback when the plan
// deletes and replaces nothing, and leaves it proposed otherwise.
func (r *Rollback) handlePlan(ctx context.Context, log *slog.Logger, ev automation.Event, plan eventDeployment) error {
	if ev.Type != "deployment.completed" && ev.Type != "deployment.failed" && ev.Type != "deployment.aborted" {
		return nil
	}
	lines := strings.SplitN(plan.Message, "\n", 3)
	if len(lines) < 2 || !strings.HasPrefix(lines[1], rollbackMessagePrefix) {
		return nil
	}
	rollbackID := strings.TrimPrefix(lines[0], planMessagePrefix)
	// A person who plans a rollback proposal is previewing it. Only the automation's own plan decides.
	if plan.DeployedByService == "" {
		log.Debug("plan skipped", "reason", "planned_by_a_person")
		return nil
	}
	instance := ev.Attribute("md-instance")
	log = log.With("rollback_deployment_id", rollbackID)

	var st struct {
		Proposal *deployment   `json:"proposal"`
		Failed   page          `json:"failed"`
		Instance instanceState `json:"instance"`
	}
	err := r.api.Do(ctx, rollbackPlanQuery, map[string]any{"org": r.api.OrganizationID, "proposal": rollbackID, "instance": instance}, &st)
	if err != nil {
		return err
	}
	proposal := st.Proposal
	if proposal == nil || proposal.DeployedBy != plan.DeployedByName {
		log.Debug("plan skipped", "reason", "not_the_automations_rollback")
		return nil
	}
	if proposal.Status != "PROPOSED" {
		log.Info("rollback guard skipped", "reason", "rollback_not_proposed", "status", proposal.Status)
		r.reply(ctx, log, rollbackID, fmt.Sprintf("Plan %s finished, and rollback %s is %s now, so the guard did nothing.",
			r.link(ev, plan.ID, plan.ID), r.link(ev, rollbackID, rollbackID), strings.ToLower(proposal.Status)))
		return nil
	}
	target := deployment{ID: rollbackTarget(proposal.Message), Version: proposal.Version}
	rec := recovery{
		policy: PolicyAuto, outcome: outcomeProposed, targetID: target.ID, version: target.Version,
		rollbackID: rollbackID, planID: plan.ID,
	}
	for _, f := range st.Failed.Items {
		if !f.CreatedAt.After(proposal.CreatedAt) {
			rec.failedID = f.ID
			break
		}
	}

	planLink := r.link(ev, plan.ID, plan.ID)
	switch {
	case ev.Type != "deployment.completed":
		rec.reason = fmt.Sprintf("plan %s %s", planLink, strings.TrimPrefix(ev.Type, "deployment."))
	case plan.Version != proposal.Version:
		rec.reason = unplannable(instanceState{ResolvedVersion: plan.Version}, target)
	default:
		rec.reason = unplannable(st.Instance, target)
	}
	if rec.reason == "" {
		changes, reason, err := r.readPlan(ctx, ev, plan.ID, planLink)
		if err != nil {
			return err
		}
		rec.changes, rec.reason = changes, reason
	}
	if rec.reason == "" && destructive(*rec.changes, r.cfg.Guard.ReplaceableTypes) && !r.allowReplace(ev) {
		rec.reason = fmt.Sprintf("plan %s %s", planLink, describeDestructive(*rec.changes, r.cfg.Guard.ReplaceableTypes))
	}

	if rec.reason != "" {
		log.Warn("rollback guard downgraded to propose", "plan_deployment_id", plan.ID)
		r.record(ctx, rec)
		r.reply(ctx, log, rollbackID, fmt.Sprintf("Rollback %s waits for approval: %s.", r.link(ev, rollbackID, rollbackID), rec.reason))
		return nil
	}

	summary := fmt.Sprintf("Plan %s: %s.", planLink, counts(*rec.changes))
	if _, err := r.mutate(ctx, approveDeploymentMutation, "approveDeployment", rollbackID); err != nil {
		var rejected *payloadError
		if !errors.As(err, &rejected) {
			return err
		}
		// Separation of duty stops the service account from approving its own proposal. A person approves it.
		log.Warn("rollback approval refused", "err", err)
		rec.reason = err.Error()
		r.record(ctx, rec)
		r.reply(ctx, log, rollbackID, fmt.Sprintf("%s Rollback %s waits for approval: %s",
			summary, r.link(ev, rollbackID, rollbackID), err))
		return nil
	}
	rec.outcome = outcomeApproved
	log.Info("rollback started", "plan_deployment_id", plan.ID)
	r.record(ctx, rec)
	r.reply(ctx, log, rollbackID, fmt.Sprintf("%s Rollback %s is approved.", summary, r.link(ev, rollbackID, rollbackID)))
	return nil
}

// readPlan reads what the plan changes. A reason means the logs cannot be read, so the guard cannot approve. An
// error means the logs may still arrive, and Massdriver sends the event again.
func (r *Rollback) readPlan(ctx context.Context, ev automation.Event, planID, planLink string) (*massdriver.Changes, string, error) {
	fctx, cancel := context.WithTimeout(ctx, logsTimeout)
	defer cancel()
	var logs strings.Builder
	n, truncated, err := r.api.DeploymentLogs(fctx, planID, &logs, maxPlanLogBytes)
	if err == nil && n == 0 {
		err = errors.New("the plan has no logs yet")
	}
	if err != nil {
		if !ev.Time.IsZero() && r.now().Sub(ev.Time) <= logsGiveUpAfter {
			return nil, "", fmt.Errorf("plan logs: %w", err)
		}
		return nil, fmt.Sprintf("the logs of plan %s could not be read: %v", planLink, err), nil
	}
	if truncated {
		return nil, fmt.Sprintf("the logs of plan %s are longer than %d MiB", planLink, maxPlanLogBytes>>20), nil
	}
	changes, ok, err := logresults.ReadPlanChanges(ctx, strings.NewReader(logs.String()))
	if err != nil {
		return nil, fmt.Sprintf("the logs of plan %s could not be read: %v", planLink, err), nil
	}
	if !ok {
		return nil, fmt.Sprintf("plan %s has no OpenTofu or Terraform plan summary to check", planLink), nil
	}
	return &changes, "", nil
}

// rollbackTarget returns the deployment that a rollback message restores.
func rollbackTarget(message string) string {
	rest := strings.TrimPrefix(message, rollbackMessagePrefix)
	if i := strings.IndexAny(rest, " \n"); i >= 0 {
		return rest[:i]
	}
	return rest
}

func (r *Rollback) allowReplace(ev automation.Event) bool {
	key := r.cfg.Guard.AllowReplaceAttribute
	return r.cfg.Guard.AllowReplace || (key != "" && ev.Attribute(key) == "true")
}

func isDestructive(action string) bool { return action == "delete" || action == "replace" }

// exempt reports whether a resource's change loses nothing: a replacement of a replaceable type.
func exempt(res massdriver.ChangedResource, replaceable []string) bool {
	return res.Action == "replace" && slices.Contains(replaceable, resourceType(res.Address))
}

// destructive reports whether a plan deletes or replaces anything other than a replaceable type. OpenTofu counts a
// replacement as one to add and one to destroy, so the destroy count covers deletes and replacements even when a
// resource line was not read, such as past the 50 that the resource list keeps. Each destroy must belong to a listed
// replacement of a replaceable type, or the plan is destructive.
func destructive(c massdriver.Changes, replaceable []string) bool {
	exempted := 0
	for _, res := range c.Resources {
		switch {
		case exempt(res, replaceable):
			exempted++
		case isDestructive(res.Action):
			return true
		}
	}
	return c.Replace != exempted || c.Destroy != exempted
}

// resourceType returns the type of a resource address, such as aws_ecs_task_definition in
// module.app["web"].aws_ecs_task_definition.main[0]. It returns "" for an address it cannot read.
func resourceType(address string) string {
	var segments []string
	var depth int
	var quoted, escaped bool
	start := 0
	for i, ch := range address {
		switch {
		case escaped:
			escaped = false
		case quoted && ch == '\\':
			escaped = true
		case ch == '"':
			quoted = !quoted
		case quoted:
		case ch == '[':
			depth++
		case ch == ']':
			depth--
		case ch == '.' && depth == 0:
			segments = append(segments, address[start:i])
			start = i + 1
		}
	}
	segments = append(segments, address[start:])
	for i := range segments {
		if j := strings.IndexByte(segments[i], '['); j >= 0 {
			segments[i] = segments[i][:j]
		}
	}
	i := 0
	for i+1 < len(segments) && segments[i] == "module" {
		i += 2
	}
	if i < len(segments) && segments[i] == "data" {
		i++
	}
	if i+1 >= len(segments) {
		return ""
	}
	return segments[i]
}

func destructiveResources(c massdriver.Changes) []massdriver.ChangedResource {
	var out []massdriver.ChangedResource
	for _, res := range c.Resources {
		if isDestructive(res.Action) {
			out = append(out, res)
		}
	}
	return out
}

func describeDestructive(c massdriver.Changes, replaceable []string) string {
	all := destructiveResources(c)
	res := slices.DeleteFunc(slices.Clone(all), func(res massdriver.ChangedResource) bool { return exempt(res, replaceable) })
	if len(res) == 0 {
		if n := len(all); n > 0 {
			return fmt.Sprintf("destroys %d resources, and only %d are replacements of replaceable types", c.Destroy, n)
		}
		return fmt.Sprintf("destroys %d resources", c.Destroy)
	}
	parts := make([]string, len(res))
	for i, x := range res {
		parts[i] = fmt.Sprintf("%s (%s)", x.Address, x.Action)
	}
	return fmt.Sprintf("deletes or replaces %d resources: %s", len(res), strings.Join(parts, ", "))
}

func counts(c massdriver.Changes) string {
	return fmt.Sprintf("%d to add, %d to change, %d to destroy", c.Add, c.Change, c.Destroy)
}

// record writes what the automation did on the failed deployment, and why the rollback deployment exists on that
// deployment. Each is written once: a deployment's results are immutable.
func (r *Rollback) record(ctx context.Context, rec recovery) {
	finished := massdriver.Timestamp(r.now())
	step := massdriver.Step{
		Tool: automationName, Action: "apply", Status: "succeeded", FinishedAt: finished,
		Message: truncate(recordMessage(rec), maxStepMessage),
	}
	if rec.outcome == outcomeManual {
		step.Status = "skipped"
	}
	r.results.Write(ctx, "deployment", rec.failedID, "step/rollback", "Rollback", step)
	if rec.changes != nil {
		summary := *rec.changes
		summary.Resources = destructiveResources(summary)
		r.results.Write(ctx, "deployment", rec.failedID, "changes/rollback", "Rollback plan", summary)
	}

	if rec.rollbackID != "" {
		msg := fmt.Sprintf("Rolls back failed deployment %s to deployment %s (v%s)", rec.failedID, rec.targetID, rec.version)
		if rec.outcome == outcomeProposed {
			msg += ". Waits for approval."
		}
		r.results.Write(ctx, "deployment", rec.rollbackID, "step/rollback", "Rollback", massdriver.Step{
			Tool: automationName, Action: "apply", Status: "succeeded", FinishedAt: finished, Message: truncate(msg, maxStepMessage),
		})
	}
}

// recordMessage starts with the policy and the outcome, so they read first in the widget.
func recordMessage(rec recovery) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Policy: %s. Outcome: %s", rec.policy, rec.outcome)
	if rec.outcome == outcomeApproved {
		b.WriteString(" by " + automationName)
	}
	b.WriteString(".")
	if rec.rollbackID == "" {
		fmt.Fprintf(&b, " No rollback proposed. Deployment %s (v%s) is the last completed one.", rec.targetID, rec.version)
	} else {
		fmt.Fprintf(&b, " Rollback %s to deployment %s (v%s).", rec.rollbackID, rec.targetID, rec.version)
	}
	if rec.changes != nil {
		fmt.Fprintf(&b, " Plan %s: %s.", rec.planID, counts(*rec.changes))
	}
	if rec.reason != "" {
		fmt.Fprintf(&b, " Waits for approval: %s.", rec.reason)
	}
	return b.String()
}

// truncate keeps the text of Slack links and cuts s to n characters.
func truncate(s string, n int) string {
	s = stripLinks(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// stripLinks keeps the text of each Slack link, <url|text>.
func stripLinks(s string) string {
	var b strings.Builder
	for {
		start := strings.Index(s, "<")
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], ">")
		if end < 0 {
			break
		}
		link := s[start+1 : start+end]
		if i := strings.LastIndex(link, "|"); i >= 0 {
			link = link[i+1:]
		}
		b.WriteString(s[:start] + link)
		s = s[start+end+1:]
	}
	return b.String() + s
}

type payloadError struct{ err error }

func (e *payloadError) Error() string { return e.err.Error() }

func (r *Rollback) mutate(ctx context.Context, mutation, field, id string) (string, error) {
	var out map[string]massdriver.Payload[struct {
		ID string `json:"id"`
	}]
	if err := r.api.Do(ctx, mutation, map[string]any{"org": r.api.OrganizationID, "id": id}, &out); err != nil {
		return "", err
	}
	payload := out[field]
	if err := payload.Err(); err != nil {
		return "", &payloadError{fmt.Errorf("%s: %w", field, err)}
	}
	return payload.Result.ID, nil
}

// link is a Slack link to the instance, or to one deployment in its history when deploymentID is set.
func (r *Rollback) link(ev automation.Event, deploymentID, text string) string {
	parts := strings.Split(ev.Subject, ":")
	if len(parts) < 2 || parts[0] != "mri" {
		return text
	}
	u := fmt.Sprintf("%s/orgs/%s/projects/%s/environments/%s/instances/%s",
		r.cfg.Massdriver.URL(),
		url.PathEscape(parts[1]),
		url.PathEscape(ev.Attribute("md-project")),
		url.PathEscape(ev.Attribute("md-environment")),
		url.PathEscape(ev.Attribute("md-component")),
	)
	if deploymentID != "" {
		u += "?" + url.Values{"tab": {"history"}, "deployment": {deploymentID}}.Encode()
	}
	return "<" + u + "|" + text + ">"
}

// notifyRollback posts the notice of a rollback and keeps where it landed, so later news is a reply.
func (r *Rollback) notifyRollback(ctx context.Context, log *slog.Logger, rollbackID, text string) {
	posted := r.notify(ctx, log, thread{}, text)
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for id, th := range r.threads {
		if now.Sub(th.created) > threadRetention {
			delete(r.threads, id)
		}
	}
	r.threads[rollbackID] = thread{channel: posted.Channel, ts: posted.TS, created: now}
}

// reply posts in the thread of a rollback's notice, or starts one when the notice is gone, such as after a restart.
func (r *Rollback) reply(ctx context.Context, log *slog.Logger, rollbackID, text string) {
	r.mu.Lock()
	th, ok := r.threads[rollbackID]
	r.mu.Unlock()
	if ok {
		r.notify(ctx, log, th, text)
		return
	}
	r.notifyRollback(ctx, log, rollbackID, text)
}

func (r *Rollback) takeThread(rollbackID string) (thread, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	th, ok := r.threads[rollbackID]
	delete(r.threads, rollbackID)
	return th, ok
}

// notify posts text, as a reply when th is a thread. A failed notice must not make Massdriver retry the event: the
// rollback already happened.
func (r *Rollback) notify(ctx context.Context, log *slog.Logger, th thread, text string) slack.Posted {
	channel := th.channel
	if channel == "" {
		channel = r.cfg.Slack.Channel
	}
	if !r.slack.Sends(channel) {
		return slack.Posted{}
	}
	posted, err := r.slack.Post(ctx, slack.Message{Channel: channel, ThreadTS: th.ts, Text: text})
	if err != nil {
		log.Error("slack post failed", "err", err)
	}
	return posted
}
