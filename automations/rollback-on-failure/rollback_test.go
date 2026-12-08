package rollbackonfailure

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	logresults "github.com/massdriver-cloud/massdriver-automations/automations/log-results"
	"github.com/massdriver-cloud/massdriver-automations/internal/widgetschema"
	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
	"github.com/massdriver-cloud/massdriver-automations/pkg/automation/automationtest"
	"github.com/massdriver-cloud/massdriver-automations/pkg/massdriver"
	"github.com/massdriver-cloud/massdriver-automations/pkg/slack/slacktest"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

type call struct {
	Op        string
	Variables map[string]any
}

// fakeAPI serves the deployment history of api-prod-database. Its fields are the pages the queries return.
type fakeAPI struct {
	mu            sync.Mutex
	calls         []call
	inProgress    []any
	lastCompleted []any
	proposed      []any
	// resolvedVersion is the instance's current bundle version. Default: 1.2.3, the version of good-dep.
	resolvedVersion string
	changedDeps     []string
	approveFails    string
	planFails       string
	// proposal is the rollback deployment that RollbackPlan returns. Default: rollback-dep, proposed by the
	// automation's service account.
	proposal map[string]any
	// planLogs are the logs of the plan. Empty serves no logs.
	planLogs string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &req)

	op := strings.Fields(req.Query)[1]
	op = op[:strings.Index(op, "(")]
	f.mu.Lock()
	f.calls = append(f.calls, call{Op: op, Variables: req.Variables})
	f.mu.Unlock()

	page := func(items []any) map[string]any {
		if items == nil {
			items = []any{}
		}
		return map[string]any{"items": items}
	}
	ok := func(id string) map[string]any {
		return map[string]any{"successful": true, "messages": []any{}, "result": map[string]any{"id": id}}
	}
	refused := func(field, message string) map[string]any {
		return map[string]any{"successful": false, "messages": []any{map[string]any{"field": field, "message": message}}, "result": nil}
	}
	version := f.resolvedVersion
	if version == "" {
		version = "1.2.3"
	}
	deps := f.changedDeps
	if deps == nil {
		deps = []string{}
	}
	instance := map[string]any{"resolvedVersion": version, "changedDependencies": deps}

	var data any
	switch op {
	case "InstanceDeployments":
		data = map[string]any{"inProgress": page(f.inProgress), "lastCompleted": page(f.lastCompleted), "proposed": page(f.proposed), "instance": instance}
	case "RollbackDeployment":
		data = map[string]any{"rollbackDeployment": ok("rollback-dep")}
	case "PlanDeployment":
		if f.planFails != "" {
			data = map[string]any{"planDeployment": refused("params", f.planFails)}
		} else {
			data = map[string]any{"planDeployment": ok("plan-dep")}
		}
	case "RollbackPlan":
		proposal := f.proposal
		if proposal == nil {
			proposal = map[string]any{"id": "rollback-dep", "status": "PROPOSED", "version": "1.2.3", "deployedBy": "automations",
				"message": "Rollback to deployment good-dep (v1.2.3)\nBump the instance size", "createdAt": "2026-11-25T12:01:00Z"}
		}
		data = map[string]any{"proposal": proposal, "instance": instance, "failed": page([]any{
			map[string]any{"id": "later-failure", "createdAt": "2026-11-25T13:00:00Z"},
			map[string]any{"id": "failed-dep", "createdAt": "2026-11-25T12:00:00Z"},
		})}
	case "DeploymentLogs":
		logs := []any{}
		if f.planLogs != "" {
			logs = []any{map[string]any{"message": f.planLogs}}
		}
		data = map[string]any{"deployment": map[string]any{"logs": logs}}
	case "ApproveDeployment":
		if f.approveFails != "" {
			data = map[string]any{"approveDeployment": refused("separationOfDuty", f.approveFails)}
		} else {
			data = map[string]any{"approveDeployment": ok(req.Variables["id"].(string))}
		}
	case "SetStashEntry":
		data = map[string]any{"alphaSetStashEntry": map[string]any{"successful": true, "messages": []any{}, "result": map[string]any{"key": req.Variables["key"]}}}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func failedEvent(id, action string, entity map[string]any, attrs map[string]any) []byte {
	return deploymentEvent(id, "deployment.failed", action, entity, attrs)
}

func deploymentEvent(id, typ, action string, entity map[string]any, attrs map[string]any) []byte {
	base := map[string]any{"id": "failed-dep", "message": "Bump the instance size", "version": "1.3.0", "created_at": "2026-11-25T12:00:00.000000Z"}
	for k, v := range entity {
		base[k] = v
	}
	attributes := map[string]any{
		"md-project":     "api",
		"md-environment": "prod",
		"md-component":   "database",
		"md-instance":    "api-prod-database",
		"autorollback":   "auto",
	}
	for k, v := range attrs {
		attributes[k] = v
	}
	b, _ := json.Marshal(map[string]any{
		"id":      id,
		"type":    typ,
		"subject": "mri:acme:api:prod:deployment:failed-dep",
		"time":    time.Now().UTC().Format(time.RFC3339),
		"data": map[string]any{
			"entity":     base,
			"attributes": attributes,
			"metadata":   map[string]any{"deployment_action": action},
		},
	})
	return b
}

// planEvent is the end of the guard's plan of rollback-dep.
func planEvent(id, typ string, entity map[string]any, attrs map[string]any) []byte {
	base := map[string]any{
		"id": "plan-dep", "version": "1.2.3", "deployed_by_name": "automations", "deployed_by_service_account_id": "sa-1",
		"message": "Planning deployment rollback-dep\nRollback to deployment good-dep (v1.2.3)\nBump the instance size",
	}
	for k, v := range entity {
		base[k] = v
	}
	return deploymentEvent(id, typ, "PLAN", base, attrs)
}

func completed(id, version, createdAt string) map[string]any {
	return map[string]any{"id": id, "version": version, "createdAt": createdAt}
}

var good = []any{completed("good-dep", "1.2.3", "2026-11-24T09:00:00Z")}

func testConfig() Config {
	cfg := DefaultConfig()
	cfg.Slack.Channel = "#deploys"
	cfg.Massdriver.AppURL = "https://app.example.com/"
	return cfg
}

func setup(t *testing.T, api *fakeAPI) (http.Handler, *slacktest.Server) {
	t.Helper()
	return setupConfig(t, api, testConfig())
}

func setupConfig(t *testing.T, api *fakeAPI, cfg Config) (http.Handler, *slacktest.Server) {
	t.Helper()
	apiSrv := httptest.NewServer(api)
	t.Cleanup(apiSrv.Close)
	sl := slacktest.NewServer(t)
	r := New(&massdriver.Client{Endpoint: apiSrv.URL, OrganizationID: "acme", APIKey: "md_test"}, sl.Bot(), cfg)
	return automation.Handler(r, secret), sl
}

func post(t *testing.T, h http.Handler, body []byte) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, automation.HookPath, strings.NewReader(string(body)))
	var ev struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(body, &ev)
	automation.SignRequest(req, secret, ev.ID, body, time.Now())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func mustPost(t *testing.T, h http.Handler, body []byte) {
	t.Helper()
	if code := post(t, h, body); code != http.StatusNoContent {
		t.Fatalf("status = %d", code)
	}
}

func ops(api *fakeAPI) string {
	var out []string
	for _, c := range api.calls {
		out = append(out, c.Op)
	}
	return strings.Join(out, ",")
}

func logFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "log-results", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// written is one stash entry the automation wrote.
type written struct {
	scope, id, key string
	value          map[string]any
}

// writes returns the stash entries in order, and checks each against the widget catalog.
func writes(t *testing.T, api *fakeAPI) []written {
	t.Helper()
	var out []written
	for _, c := range api.calls {
		if c.Op != "SetStashEntry" {
			continue
		}
		scope := c.Variables["scope"].(map[string]any)
		input := c.Variables["input"].(map[string]any)
		var w written
		for k, v := range scope {
			w.scope, w.id = k, v.(string)
		}
		w.key = c.Variables["key"].(string)
		if input["immutable"] != true || input["format"] != "JSON" {
			t.Errorf("%s: input = %v", w.key, input)
		}
		if err := widgetschema.Check(w.scope, w.key, "json", input["value"].(string)); err != nil {
			t.Errorf("%v\n%s", err, input["value"])
		}
		_ = json.Unmarshal([]byte(input["value"].(string)), &w.value)
		out = append(out, w)
	}
	return out
}

// record returns the step/rollback entry on the failed deployment.
func record(t *testing.T, api *fakeAPI) map[string]any {
	t.Helper()
	for _, w := range writes(t, api) {
		if w.id == "failed-dep" && w.key == "md/v1/step/rollback" {
			return w.value
		}
	}
	t.Fatalf("no record on failed-dep in %s", ops(api))
	return nil
}

const (
	appURL       = "https://app.example.com/orgs/acme/projects/api/environments/prod/instances/database"
	failedLink   = "<" + appURL + "?deployment=failed-dep&tab=history|failed-dep>"
	instanceLink = "<" + appURL + "|api-prod-database>"
	rollbackLink = "<" + appURL + "?deployment=rollback-dep&tab=history|rollback-dep>"
	goodLink     = "<" + appURL + "?deployment=good-dep&tab=history|good-dep>"
	planLink     = "<" + appURL + "?deployment=plan-dep&tab=history|plan-dep>"
)

func TestManualPostsALinkAndDoesNothingElse(t *testing.T) {
	api := &fakeAPI{lastCompleted: good}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "manual"}))

	if got := ops(api); got != "InstanceDeployments,SetStashEntry" {
		t.Fatalf("calls = %s", got)
	}
	if v := api.calls[0].Variables; v["org"] != "acme" || v["instance"] != "api-prod-database" {
		t.Errorf("InstanceDeployments variables = %v", v)
	}
	rec := record(t, api)
	if rec["status"] != "skipped" || rec["message"] != "Policy: manual. Outcome: manual. No rollback proposed. Deployment good-dep (v1.2.3) is the last completed one." {
		t.Errorf("record = %v", rec)
	}
	want := "Deployment " + failedLink + " of " + instanceLink + " failed. To roll back, open deployment " + goodLink +
		" (v1.2.3) in the History tab and roll back to it."
	if len(slack.Texts()) != 1 || slack.Texts()[0] != want {
		t.Errorf("slack = %q", slack.Texts())
	}
}

func TestProposeLeavesTheRollbackForAPerson(t *testing.T) {
	api := &fakeAPI{lastCompleted: good}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "propose"}))

	if got := ops(api); got != "InstanceDeployments,RollbackDeployment,SetStashEntry,SetStashEntry" {
		t.Fatalf("calls = %s", got)
	}
	if v := api.calls[1].Variables; v["org"] != "acme" || v["id"] != "good-dep" {
		t.Errorf("RollbackDeployment variables = %v", v)
	}
	ws := writes(t, api)
	if ws[0].id != "failed-dep" || ws[0].value["message"] != "Policy: propose. Outcome: proposed. Rollback rollback-dep to deployment good-dep (v1.2.3)." {
		t.Errorf("record = %+v", ws[0])
	}
	if ws[1].id != "rollback-dep" || ws[1].key != "md/v1/step/rollback" ||
		ws[1].value["message"] != "Rolls back failed deployment failed-dep to deployment good-dep (v1.2.3). Waits for approval." {
		t.Errorf("rollback step = %+v", ws[1])
	}
	want := "Deployment " + failedLink + " of " + instanceLink + " failed. Rollback " + rollbackLink + " to deployment " + goodLink +
		" (v1.2.3) waits for approval."
	if len(slack.Texts()) != 1 || slack.Texts()[0] != want {
		t.Errorf("slack = %q", slack.Texts())
	}
}

func TestAutoApprovesWhenThePlanDeletesAndReplacesNothing(t *testing.T) {
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-apply.log")}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, nil))
	if got := ops(api); got != "InstanceDeployments,RollbackDeployment,PlanDeployment" {
		t.Fatalf("calls = %s", got)
	}
	if v := api.calls[2].Variables; v["id"] != "rollback-dep" {
		t.Errorf("PlanDeployment variables = %v", v)
	}

	mustPost(t, h, planEvent("evt-2", "deployment.completed", nil, nil))
	if got := ops(api); got != "InstanceDeployments,RollbackDeployment,PlanDeployment,RollbackPlan,DeploymentLogs,ApproveDeployment,SetStashEntry,SetStashEntry,SetStashEntry" {
		t.Fatalf("calls = %s", got)
	}
	if v := api.calls[3].Variables; v["proposal"] != "rollback-dep" || v["instance"] != "api-prod-database" {
		t.Errorf("RollbackPlan variables = %v", v)
	}
	if v := api.calls[5].Variables; v["id"] != "rollback-dep" {
		t.Errorf("ApproveDeployment variables = %v", v)
	}
	ws := writes(t, api)
	if ws[0].value["status"] != "succeeded" || ws[0].value["message"] != "Policy: auto. Outcome: approved by rollback-on-failure. "+
		"Rollback rollback-dep to deployment good-dep (v1.2.3). Plan plan-dep: 2 to add, 1 to change, 0 to destroy." {
		t.Errorf("record = %v", ws[0].value)
	}
	if ws[1].id != "failed-dep" || ws[1].key != "md/v1/changes/rollback" || ws[1].value["add"] != 2.0 || ws[1].value["resources"] != nil {
		t.Errorf("plan summary = %+v", ws[1])
	}
	if ws[2].id != "rollback-dep" || ws[2].value["message"] != "Rolls back failed deployment failed-dep to deployment good-dep (v1.2.3)" {
		t.Errorf("rollback step = %+v", ws[2])
	}

	calls := slack.Calls()
	if len(calls) != 2 {
		t.Fatalf("slack = %+v", calls)
	}
	if want := "Deployment " + failedLink + " of " + instanceLink + " failed. Rollback " + rollbackLink + " to deployment " + goodLink +
		" (v1.2.3) is planned first, in " + planLink + ". If the plan deletes or replaces nothing, the rollback is approved."; calls[0].Text != want {
		t.Errorf("notice = %q", calls[0].Text)
	}
	if calls[1].ThreadTS != calls[0].TS || calls[1].Text != "Plan "+planLink+": 2 to add, 1 to change, 0 to destroy. Rollback "+rollbackLink+" is approved." {
		t.Errorf("reply = %+v", calls[1])
	}
}

func TestAutoLeavesADestructiveRollbackProposed(t *testing.T) {
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-plan-replace.log")}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, nil))
	mustPost(t, h, planEvent("evt-2", "deployment.completed", nil, nil))

	if got := ops(api); strings.Contains(got, "ApproveDeployment") {
		t.Fatalf("calls = %s", got)
	}
	ws := writes(t, api)
	if want := "Policy: auto. Outcome: proposed. Rollback rollback-dep to deployment good-dep (v1.2.3). " +
		"Plan plan-dep: 1 to add, 1 to change, 2 to destroy. Waits for approval: plan plan-dep deletes or replaces 2 resources: " +
		"aws_cloudwatch_metric_alarm.cpu (delete), aws_db_instance.main (replace)."; ws[0].value["message"] != want {
		t.Errorf("record = %q", ws[0].value["message"])
	}
	resources, _ := json.Marshal(ws[1].value["resources"])
	if ws[1].key != "md/v1/changes/rollback" || ws[1].value["destroy"] != 2.0 || ws[1].value["replace"] != 1.0 ||
		string(resources) != `[{"action":"delete","address":"aws_cloudwatch_metric_alarm.cpu"},{"action":"replace","address":"aws_db_instance.main"}]` {
		t.Errorf("plan summary = %+v", ws[1])
	}
	if !strings.HasSuffix(ws[2].value["message"].(string), "Waits for approval.") {
		t.Errorf("rollback step = %+v", ws[2])
	}
	if want := "Rollback " + rollbackLink + " waits for approval: plan " + planLink + " deletes or replaces 2 resources: " +
		"aws_cloudwatch_metric_alarm.cpu (delete), aws_db_instance.main (replace)."; slack.Texts()[1] != want {
		t.Errorf("reply = %q", slack.Texts()[1])
	}
}

func TestAutoApprovesTheReplacementOfAReplaceableType(t *testing.T) {
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-plan-ecs-task-definition.log")}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, nil))
	mustPost(t, h, planEvent("evt-2", "deployment.completed", nil, nil))

	if got := ops(api); !strings.Contains(got, "ApproveDeployment") {
		t.Fatalf("calls = %s", got)
	}
	if want := "Plan " + planLink + ": 1 to add, 8 to change, 1 to destroy. Rollback " + rollbackLink + " is approved."; slack.Texts()[1] != want {
		t.Errorf("reply = %q", slack.Texts()[1])
	}
}

func TestAutoLeavesAReplaceableReplacementProposedWithoutReplaceableTypes(t *testing.T) {
	cfg := testConfig()
	cfg.Guard.ReplaceableTypes = nil
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-plan-ecs-task-definition.log")}
	h, slack := setupConfig(t, api, cfg)

	mustPost(t, h, planEvent("evt-1", "deployment.completed", nil, nil))

	if got := ops(api); strings.Contains(got, "ApproveDeployment") {
		t.Fatalf("calls = %s", got)
	}
	if want := "Rollback " + rollbackLink + " waits for approval: plan " + planLink + " deletes or replaces 1 resources: " +
		"aws_ecs_task_definition.main (replace)."; slack.Texts()[0] != want {
		t.Errorf("reply = %q", slack.Texts()[0])
	}
}

func TestDestructive(t *testing.T) {
	ecs, ok, err := logresults.ReadPlanChanges(t.Context(), strings.NewReader(logFixture(t, "opentofu-plan-ecs-task-definition.log")))
	if err != nil || !ok {
		t.Fatalf("ReadPlanChanges = %v, %v", ok, err)
	}
	withTargetGroup := ecs
	withTargetGroup.Add, withTargetGroup.Destroy, withTargetGroup.Replace = 2, 2, 2
	withTargetGroup.Resources = append([]massdriver.ChangedResource{{Address: "aws_lb_target_group.main[0]", Action: "replace"}},
		ecs.Resources...)

	var cut []massdriver.ChangedResource
	for i := range 50 {
		cut = append(cut, massdriver.ChangedResource{Address: fmt.Sprintf("module.svc[%d].aws_ecs_task_definition.main", i), Action: "replace"})
	}
	moreReplacements := massdriver.Changes{Add: 51, Destroy: 51, Replace: 51, Resources: cut}
	moreDeletes := massdriver.Changes{Add: 50, Destroy: 51, Replace: 50, Resources: cut}

	ecsTypes := []string{"aws_ecs_task_definition"}
	for _, tc := range []struct {
		name        string
		changes     massdriver.Changes
		replaceable []string
		want        bool
	}{
		{"replaceable replacement", ecs, ecsTypes, false},
		{"replaceable replacement without replaceable types", ecs, nil, true},
		{"replaceable replacement and a target group replacement", withTargetGroup, ecsTypes, true},
		{"cut list with more replacements", moreReplacements, ecsTypes, true},
		{"cut list with a delete", moreDeletes, ecsTypes, true},
		{"cut list that holds every destroy", massdriver.Changes{Add: 50, Destroy: 50, Replace: 50, Resources: cut}, ecsTypes, false},
		{"destroy without a resource line", massdriver.Changes{Destroy: 1}, ecsTypes, true},
		{"replacement without a destroy", massdriver.Changes{Replace: 1, Resources: ecs.Resources[:1]}, ecsTypes, true},
		{"delete of a replaceable type", massdriver.Changes{Destroy: 1, Resources: []massdriver.ChangedResource{
			{Address: "aws_ecs_task_definition.main", Action: "delete"}}}, ecsTypes, true},
		{"no changes", massdriver.Changes{}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := destructive(tc.changes, tc.replaceable); got != tc.want {
				t.Errorf("destructive = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResourceType(t *testing.T) {
	for address, want := range map[string]string{
		"aws_ecs_task_definition.main":                                     "aws_ecs_task_definition",
		"aws_lb_target_group.main[0]":                                      "aws_lb_target_group",
		`aws_iam_role_policy_attachment.task["a.b"]`:                       "aws_iam_role_policy_attachment",
		"module.app.aws_ecs_task_definition.main":                          "aws_ecs_task_definition",
		`module.app["web.v2"].module.task[0].aws_ecs_task_definition.main`: "aws_ecs_task_definition",
		`module.app["a]\".b"].aws_ecs_task_definition.main`:                "aws_ecs_task_definition",
		"data.aws_iam_policy_document.task":                                "aws_iam_policy_document",
		"module.app.data.aws_iam_policy_document.task":                     "aws_iam_policy_document",
		"aws_ecs_task_definition":                                          "",
		"module.app":                                                       "",
	} {
		if got := resourceType(address); got != want {
			t.Errorf("resourceType(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestAllowReplaceApprovesADestructiveRollback(t *testing.T) {
	byConfig := testConfig()
	byConfig.Guard.AllowReplace = true
	byAttribute := testConfig()
	byAttribute.Guard.AllowReplaceAttribute = "rollback_allow_replace"

	for _, tc := range []struct {
		name    string
		cfg     Config
		attrs   map[string]any
		approve bool
	}{
		{"config", byConfig, nil, true},
		{"attribute", byAttribute, map[string]any{"rollback_allow_replace": "true"}, true},
		{"attribute not set", byAttribute, nil, false},
		{"attribute false", byAttribute, map[string]any{"rollback_allow_replace": "false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-plan-replace.log")}
			h, _ := setupConfig(t, api, tc.cfg)
			mustPost(t, h, planEvent("evt-1", "deployment.completed", nil, tc.attrs))
			if got := strings.Contains(ops(api), "ApproveDeployment"); got != tc.approve {
				t.Fatalf("calls = %s", ops(api))
			}
		})
	}
}

func TestAutoLeavesTheRollbackProposedWhenThePlanFails(t *testing.T) {
	for _, typ := range []string{"deployment.failed", "deployment.aborted"} {
		t.Run(typ, func(t *testing.T) {
			api := &fakeAPI{lastCompleted: good}
			h, slack := setup(t, api)
			mustPost(t, h, planEvent("evt-1", typ, nil, nil))

			if got := ops(api); got != "RollbackPlan,SetStashEntry,SetStashEntry" {
				t.Fatalf("calls = %s", got)
			}
			outcome := strings.TrimPrefix(typ, "deployment.")
			if want := "Policy: auto. Outcome: proposed. Rollback rollback-dep to deployment good-dep (v1.2.3). Waits for approval: plan plan-dep " +
				outcome + "."; record(t, api)["message"] != want {
				t.Errorf("record = %q", record(t, api)["message"])
			}
			if want := "Rollback " + rollbackLink + " waits for approval: plan " + planLink + " " + outcome + "."; slack.Texts()[0] != want {
				t.Errorf("slack = %q", slack.Texts())
			}
		})
	}
}

func TestAutoDowngradesWhenThePlanCannotCheckTheRollback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		api    *fakeAPI
		reason string
	}{
		{
			name:   "bundle version changed",
			api:    &fakeAPI{lastCompleted: good, resolvedVersion: "1.3.0"},
			reason: "the rollback restores bundle v1.2.3, and Massdriver plans with the instance's current v1.3.0, so the plan cannot check it",
		},
		{
			name:   "dependencies changed",
			api:    &fakeAPI{lastCompleted: good, changedDeps: []string{"network"}},
			reason: "the dependencies network changed since deployment good-dep, and Massdriver plans with the current ones, so the plan cannot check the rollback",
		},
		{
			name:   "plan refused",
			api:    &fakeAPI{lastCompleted: good, planFails: "size is not allowed"},
			reason: "the plan could not start: planDeployment: params: size is not allowed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, slack := setup(t, tc.api)
			mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, nil))

			if got := ops(tc.api); strings.Contains(got, "ApproveDeployment") || !strings.HasSuffix(got, "SetStashEntry,SetStashEntry") {
				t.Fatalf("calls = %s", got)
			}
			if msg := record(t, tc.api)["message"].(string); !strings.HasSuffix(msg, "Waits for approval: "+tc.reason+".") {
				t.Errorf("record = %q", msg)
			}
			if len(slack.Texts()) != 1 || !strings.HasSuffix(slack.Texts()[0], " (v1.2.3) waits for approval: "+tc.reason+".") {
				t.Errorf("slack = %q", slack.Texts())
			}
		})
	}
}

func TestAutoDowngradesWhenThePlanUsedAnotherVersion(t *testing.T) {
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-apply.log")}
	h, _ := setup(t, api)
	mustPost(t, h, planEvent("evt-1", "deployment.completed", map[string]any{"version": "1.3.0"}, nil))
	if got := ops(api); got != "RollbackPlan,SetStashEntry,SetStashEntry" {
		t.Fatalf("calls = %s", got)
	}
}

func TestAutoDowngradesWhenThePlanCannotBeRead(t *testing.T) {
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "helm-upgrade.log")}
	h, slack := setup(t, api)
	mustPost(t, h, planEvent("evt-1", "deployment.completed", nil, nil))
	if got := ops(api); got != "RollbackPlan,DeploymentLogs,SetStashEntry,SetStashEntry" {
		t.Fatalf("calls = %s", got)
	}
	if want := "Rollback " + rollbackLink + " waits for approval: plan " + planLink + " has no OpenTofu or Terraform plan summary to check."; slack.Texts()[0] != want {
		t.Errorf("slack = %q", slack.Texts())
	}
}

func TestMissingPlanLogsAreRetriedUntilTheyAreTooOld(t *testing.T) {
	api := &fakeAPI{lastCompleted: good}
	h, _ := setup(t, api)
	if code := post(t, h, planEvent("evt-1", "deployment.completed", nil, nil)); code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", code)
	}
	if got := ops(api); got != "RollbackPlan,DeploymentLogs" {
		t.Fatalf("calls = %s", got)
	}

	var ev map[string]any
	_ = json.Unmarshal(planEvent("evt-2", "deployment.completed", nil, nil), &ev)
	ev["time"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	old, _ := json.Marshal(ev)
	mustPost(t, h, old)
	if msg := record(t, api)["message"].(string); !strings.Contains(msg, "Waits for approval: the logs of plan plan-dep could not be read: the plan has no logs yet.") {
		t.Errorf("record = %q", msg)
	}
}

func TestAutoLeavesTheProposalWhenApprovalIsRefused(t *testing.T) {
	api := &fakeAPI{lastCompleted: good, planLogs: logFixture(t, "opentofu-apply.log"), approveFails: "is enabled on environment api-prod"}
	h, slack := setup(t, api)
	mustPost(t, h, planEvent("evt-1", "deployment.completed", nil, nil))

	if got := ops(api); got != "RollbackPlan,DeploymentLogs,ApproveDeployment,SetStashEntry,SetStashEntry,SetStashEntry" {
		t.Fatalf("calls = %s", got)
	}
	ws := writes(t, api)
	if !strings.HasPrefix(ws[0].value["message"].(string), "Policy: auto. Outcome: proposed.") ||
		!strings.HasSuffix(ws[0].value["message"].(string), "Waits for approval: approveDeployment: separationOfDuty: is enabled on environment api-prod.") {
		t.Errorf("record = %q", ws[0].value["message"])
	}
	if !strings.HasSuffix(ws[2].value["message"].(string), "Waits for approval.") {
		t.Errorf("rollback step = %v", ws[2].value)
	}
	if len(slack.Texts()) != 1 || !strings.HasSuffix(slack.Texts()[0], "waits for approval: approveDeployment: separationOfDuty: is enabled on environment api-prod") {
		t.Errorf("slack = %q", slack.Texts())
	}
}

func TestPlansTheGuardDidNotStartAreIgnored(t *testing.T) {
	for _, tc := range []struct {
		name      string
		api       *fakeAPI
		event     []byte
		wantCalls string
	}{
		{
			name:  "planned by a person",
			api:   &fakeAPI{},
			event: planEvent("evt-1", "deployment.completed", map[string]any{"deployed_by_service_account_id": nil, "deployed_by_name": "Ada"}, nil),
		},
		{
			name:  "a plan of something else",
			api:   &fakeAPI{},
			event: planEvent("evt-1", "deployment.completed", map[string]any{"message": "Planning deployment other-dep\nScale up"}, nil),
		},
		{
			name:  "policy is propose",
			api:   &fakeAPI{},
			event: planEvent("evt-1", "deployment.completed", nil, map[string]any{"autorollback": "propose"}),
		},
		{
			name:      "rollback proposed by someone else",
			api:       &fakeAPI{proposal: map[string]any{"id": "rollback-dep", "status": "PROPOSED", "version": "1.2.3", "deployedBy": "Ada", "message": "Rollback to deployment good-dep (v1.2.3)"}},
			event:     planEvent("evt-1", "deployment.completed", nil, nil),
			wantCalls: "RollbackPlan",
		},
		{
			name:      "rollback already approved",
			api:       &fakeAPI{proposal: map[string]any{"id": "rollback-dep", "status": "RUNNING", "version": "1.2.3", "deployedBy": "automations", "message": "Rollback to deployment good-dep (v1.2.3)"}},
			event:     planEvent("evt-1", "deployment.completed", nil, nil),
			wantCalls: "RollbackPlan",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := setup(t, tc.api)
			mustPost(t, h, tc.event)
			if got := ops(tc.api); got != tc.wantCalls {
				t.Errorf("calls = %q, want %q", got, tc.wantCalls)
			}
		})
	}
}

func TestReusesTheExistingProposalOnRetry(t *testing.T) {
	api := &fakeAPI{
		lastCompleted: good,
		proposed: []any{
			map[string]any{"id": "someone-elses", "message": "Scale up"},
			map[string]any{"id": "earlier-rollback", "message": "Rollback to deployment good-dep (v1.2.3)\nBump the instance size"},
		},
	}
	h, _ := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, nil))

	if got := ops(api); got != "InstanceDeployments,PlanDeployment" {
		t.Fatalf("calls = %s", got)
	}
	if v := api.calls[1].Variables; v["id"] != "earlier-rollback" {
		t.Errorf("PlanDeployment variables = %v", v)
	}
}

func TestSkips(t *testing.T) {
	cases := []struct {
		name      string
		api       *fakeAPI
		event     []byte
		wantCalls string
		wantSlack string
	}{
		{
			name:  "plan deployment failed",
			api:   &fakeAPI{lastCompleted: good},
			event: failedEvent("evt-1", "PLAN", nil, nil),
		},
		{
			name:  "attribute missing",
			api:   &fakeAPI{lastCompleted: good},
			event: failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": nil}),
		},
		{
			name:  "attribute is not a policy",
			api:   &fakeAPI{lastCompleted: good},
			event: failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "true"}),
		},
		{
			name:  "failed deployment is a rollback",
			api:   &fakeAPI{lastCompleted: good},
			event: failedEvent("evt-1", "PROVISION", map[string]any{"rollback_of_deployment_id": "good-dep"}, nil),
			wantSlack: "Rollback " + failedLink + " of " + instanceLink + " failed. " +
				"No further rollback. The instance needs attention.",
		},
		{
			name:  "failed deployment has a rollback message",
			api:   &fakeAPI{lastCompleted: good},
			event: failedEvent("evt-1", "PROVISION", map[string]any{"message": "Rollback to deployment good-dep (v1.2.3)"}, nil),
			wantSlack: "Rollback " + failedLink + " of " + instanceLink + " failed. " +
				"No further rollback. The instance needs attention.",
		},
		{
			name:      "deployment in progress",
			api:       &fakeAPI{lastCompleted: good, inProgress: []any{map[string]any{"id": "next-dep", "status": "RUNNING"}}},
			event:     failedEvent("evt-1", "PROVISION", nil, nil),
			wantCalls: "InstanceDeployments",
		},
		{
			name:      "no completed provision",
			api:       &fakeAPI{},
			event:     failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "manual"}),
			wantCalls: "InstanceDeployments",
		},
		{
			name:      "a later provision completed",
			api:       &fakeAPI{lastCompleted: []any{completed("newer-dep", "1.2.4", "2026-11-25T13:00:00Z")}},
			event:     failedEvent("evt-1", "PROVISION", nil, nil),
			wantCalls: "InstanceDeployments",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, slack := setup(t, tc.api)
			mustPost(t, h, tc.event)
			if got := ops(tc.api); got != tc.wantCalls {
				t.Errorf("calls = %q, want %q", got, tc.wantCalls)
			}
			wantSlack := []string(nil)
			if tc.wantSlack != "" {
				wantSlack = []string{tc.wantSlack}
			}
			if strings.Join(slack.Texts(), "|") != strings.Join(wantSlack, "|") || len(slack.Texts()) != len(wantSlack) {
				t.Errorf("slack = %q, want %q", slack.Texts(), wantSlack)
			}
		})
	}
}

func TestReturnsErrorWhenTheAPIIsDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	r := New(&massdriver.Client{Endpoint: srv.URL, OrganizationID: "acme", APIKey: "md_test"}, nil, DefaultConfig())

	if code := post(t, automation.Handler(r, secret), failedEvent("evt-1", "PROVISION", nil, nil)); code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", code)
	}
}

func TestRollbackOutcomeRepliesInTheNoticeThread(t *testing.T) {
	api := &fakeAPI{lastCompleted: good}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "propose"}))
	mustPost(t, h, deploymentEvent("evt-2", "deployment.completed", "PROVISION", map[string]any{"id": "someone-elses"}, nil))
	mustPost(t, h, deploymentEvent("evt-3", "deployment.completed", "PROVISION", map[string]any{"id": "rollback-dep", "message": "Rollback to deployment good-dep (v1.2.3)"}, nil))

	calls := slack.Calls()
	if len(calls) != 2 {
		t.Fatalf("slack = %+v", calls)
	}
	if calls[0].Channel != "#deploys" || calls[0].ThreadTS != "" {
		t.Errorf("notice = %+v", calls[0])
	}
	if calls[1].Channel != "CDEPLOYS" || calls[1].ThreadTS != calls[0].TS || calls[1].Text != "Rollback "+rollbackLink+" completed." {
		t.Errorf("reply = %+v", calls[1])
	}
}

func TestRollbackOutcomeIsPostedWithOnlyAWebhook(t *testing.T) {
	api := &fakeAPI{lastCompleted: good}
	apiSrv := httptest.NewServer(api)
	t.Cleanup(apiSrv.Close)
	sl := slacktest.NewServer(t)
	h := automation.Handler(New(&massdriver.Client{Endpoint: apiSrv.URL, OrganizationID: "acme", APIKey: "md_test"}, sl.Webhook(), testConfig()), secret)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "propose"}))
	mustPost(t, h, deploymentEvent("evt-2", "deployment.completed", "PROVISION", map[string]any{"id": "rollback-dep", "message": "Rollback to deployment good-dep (v1.2.3)"}, nil))

	texts := sl.Texts()
	if len(texts) != 2 || texts[1] != "Rollback "+rollbackLink+" completed." {
		t.Fatalf("slack = %q", texts)
	}
}

func TestFailedRollbackRepliesInTheNoticeThread(t *testing.T) {
	api := &fakeAPI{lastCompleted: good}
	h, slack := setup(t, api)

	mustPost(t, h, failedEvent("evt-1", "PROVISION", nil, map[string]any{"autorollback": "propose"}))
	mustPost(t, h, failedEvent("evt-2", "PROVISION", map[string]any{"id": "rollback-dep", "rollback_of_deployment_id": "good-dep"}, nil))

	calls := slack.Calls()
	if len(calls) != 2 || calls[1].ThreadTS != calls[0].TS ||
		!strings.HasPrefix(calls[1].Text, "Rollback "+rollbackLink+" of ") || !strings.HasSuffix(calls[1].Text, "The instance needs attention.") {
		t.Fatalf("slack = %+v", calls)
	}
}

func TestOtherCompletedDeploymentsPostNothing(t *testing.T) {
	api := &fakeAPI{}
	h, slack := setup(t, api)
	mustPost(t, h, deploymentEvent("evt-1", "deployment.completed", "PROVISION", nil, nil))
	if len(api.calls) != 0 || len(slack.Calls()) != 0 {
		t.Fatalf("api = %v, slack = %+v", api.calls, slack.Calls())
	}
}

func TestRecordMessagesFitTheStepWidget(t *testing.T) {
	long := recovery{policy: PolicyAuto, outcome: outcomeProposed, rollbackID: "r", targetID: "t", version: "1",
		reason: "plan <https://x|p> deletes " + strings.Repeat("aws_db_instance.main (replace), ", 20)}
	msg := truncate(recordMessage(long), maxStepMessage)
	if n := len([]rune(msg)); n != maxStepMessage || strings.Contains(msg, "https://") || !strings.Contains(msg, "plan p deletes") {
		t.Fatalf("message (%d) = %q", n, msg)
	}
}

func TestConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("MASSDRIVER_ORGANIZATION_ID", "acme")
	t.Setenv("MASSDRIVER_API_KEY", "md_test")
	load := func(body string) (*Rollback, error) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := Definition.New(t.Context(), automationtest.Config(t, "rollback-on-failure", path))
		if err != nil {
			return nil, err
		}
		return a.(*Rollback), nil
	}

	r, err := load("attribute: {key: recovery}\nguard: {allow_replace: true, allow_replace_attribute: recovery_replace}\n")
	if err != nil {
		t.Fatal(err)
	}
	if g := r.cfg.Guard; r.cfg.Attribute.Key != "recovery" || !g.AllowReplace || g.AllowReplaceAttribute != "recovery_replace" ||
		!slices.Equal(g.ReplaceableTypes, []string{"aws_ecs_task_definition"}) {
		t.Fatalf("config = %+v", r.cfg)
	}
	r, err = load("guard: {replaceable_types: []}\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.cfg.Guard.ReplaceableTypes) != 0 {
		t.Fatalf("replaceable_types = %q", r.cfg.Guard.ReplaceableTypes)
	}

	var ce *automation.ConfigError
	for body, want := range map[string]string{
		"attribute: {key: \"\"}\n":                         "attribute.key must not be empty",
		"guard: {allow_replace_attribute: autorollback}\n": "guard.allow_replace_attribute must differ from attribute.key",
	} {
		if _, err := load(body); !errors.As(err, &ce) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: err = %v", body, err)
		}
	}
	if _, err := load("attribute: {key: autorollback, value: \"true\"}\n"); err == nil {
		t.Error("attribute.value is accepted")
	}
}

func TestExampleConfigLoads(t *testing.T) {
	cfg := DefaultConfig()
	if err := automation.LoadConfigFile("config.example.yaml", "rollback-on-failure", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Attribute.Key != "autorollback" || cfg.Slack.Channel == "" || cfg.Guard.AllowReplace ||
		!slices.Equal(cfg.Guard.ReplaceableTypes, []string{"aws_ecs_task_definition"}) {
		t.Fatalf("config = %+v", cfg)
	}
}
