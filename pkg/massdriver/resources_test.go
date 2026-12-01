package massdriver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestResourcesOfTypeReadsEveryPage(t *testing.T) {
	var filters, nexts []any
	pages := []string{
		`{"data":{"resources":{"cursor":{"next":"p2"},"items":[
			{"id":"db.database","name":"db","field":"database","payload":"{\"arn\":\"arn:1\"}","attributes":{},"instance":{"id":"db","environment":{"id":"prod","project":{"id":"billing"}},"component":{"id":"billing-db"}}}]}}}`,
		`{"data":{"resources":{"cursor":{"next":null},"items":[
			{"id":"imported","name":"old","field":null,"payload":{"arn":"arn:2"},"attributes":null,"instance":null}]}}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		filters = append(filters, req.Variables["filter"])
		nexts = append(nexts, req.Variables["cursor"].(map[string]any)["next"])
		_, _ = w.Write([]byte(pages[len(nexts)-1]))
	}))
	defer srv.Close()
	c := &Client{Endpoint: srv.URL, OrganizationID: "acme", APIKey: "md_test"}

	got, err := c.ResourcesOfType(t.Context(), "aws-rds-postgres@~1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Payload["arn"] != "arn:1" || got[0].Instance.ID != "db" ||
		got[0].Instance.Environment.Project.ID != "billing" || got[0].Instance.Component.ID != "billing-db" ||
		got[1].Payload["arn"] != "arn:2" || got[1].Instance != nil || got[1].Attributes != nil {
		t.Errorf("resources = %+v", got)
	}
	want := map[string]any{"resourceType": map[string]any{"eq": "aws-rds-postgres@~1"}}
	if !reflect.DeepEqual(filters[0], want) || nexts[0] != nil || nexts[1] != "p2" {
		t.Errorf("filters = %v, nexts = %v", filters, nexts)
	}
}
