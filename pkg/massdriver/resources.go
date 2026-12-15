package massdriver

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
)

var (
	//go:embed queries/resources.graphql
	resourcesQuery string
	//go:embed queries/instance_connections.graphql
	instanceConnectionsQuery string
)

// maxResourcePages bounds one list, so a filter that matches far more than expected does not page forever.
const maxResourcePages = 50

// ErrTooManyResources is a list that has more than maxResourcePages pages of 100.
var ErrTooManyResources = errors.New("more than 5000 resources match")

// Resource is a resource as the V2 API returns it. Fields marked `$md.sensitive` in its type are masked.
type Resource struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Field      string         `json:"field"`
	Payload    map[string]any `json:"payload"`
	Attributes map[string]any `json:"attributes"`
	// Instance is the instance that produced the resource. It is nil for an imported resource, and for one from a
	// project the service account cannot view.
	Instance *ResourceInstance `json:"instance"`
	// Connections are the IDs of the connections that consume the resource: the lines that leave its instance from
	// this resource, in every project the service account can view.
	Connections []string `json:"-"`
}

// connectionsPage is the first page of a connections field.
type connectionsPage struct {
	Items []struct {
		ID string `json:"id"`
	} `json:"items"`
}

func (p *connectionsPage) ids() []string {
	if p == nil {
		return nil
	}
	ids := make([]string, 0, len(p.Items))
	for _, it := range p.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

// ResourceInstance is the instance that produced a resource, with the identifiers of its environment, project, and
// component.
type ResourceInstance struct {
	ID          string `json:"id"`
	Environment *struct {
		ID      string `json:"id"`
		Project *struct {
			ID string `json:"id"`
		} `json:"project"`
	} `json:"environment"`
	Component *struct {
		ID string `json:"id"`
	} `json:"component"`
}

// ResourcesOfType lists every resource of a resource type, such as `aws-rds-postgres`, or `aws-rds-postgres@~1`
// for every 1.x version.
func (c *Client) ResourcesOfType(ctx context.Context, resourceType string) ([]Resource, error) {
	var out []Resource
	var next *string
	for range maxResourcePages {
		var data struct {
			Resources struct {
				Cursor struct {
					Next *string `json:"next"`
				} `json:"cursor"`
				Items []struct {
					Resource
					Payload     json.RawMessage  `json:"payload"`
					Attributes  json.RawMessage  `json:"attributes"`
					Connections *connectionsPage `json:"connections"`
				} `json:"items"`
			} `json:"resources"`
		}
		err := c.Do(ctx, resourcesQuery, map[string]any{
			"org":    c.OrganizationID,
			"filter": map[string]any{"resourceType": map[string]any{"eq": resourceType}},
			"cursor": map[string]any{"limit": 100, "next": next},
		}, &data)
		if err != nil {
			return nil, err
		}
		for _, it := range data.Resources.Items {
			r := it.Resource
			r.Connections = it.Connections.ids()
			if r.Payload, err = decodeMap(it.Payload); err != nil {
				return nil, err
			}
			if r.Attributes, err = decodeMap(it.Attributes); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		if next = data.Resources.Cursor.Next; next == nil {
			return out, nil
		}
	}
	return nil, ErrTooManyResources
}

// ConnectionsFrom returns the IDs of the connections that leave an instance: every line from a resource it produced.
func (c *Client) ConnectionsFrom(ctx context.Context, instanceID string) ([]string, error) {
	var data struct {
		Instance *struct {
			Resources []struct {
				Resource struct {
					Connections *connectionsPage `json:"connections"`
				} `json:"resource"`
			} `json:"resources"`
		} `json:"instance"`
	}
	if err := c.Do(ctx, instanceConnectionsQuery, map[string]any{"org": c.OrganizationID, "id": instanceID}, &data); err != nil {
		return nil, err
	}
	if data.Instance == nil {
		return nil, nil
	}
	var ids []string
	for _, r := range data.Instance.Resources {
		ids = append(ids, r.Resource.Connections.ids()...)
	}
	return ids, nil
}

// decodeMap reads a Map field, which arrives as an object, as a JSON-encoded string, or as null.
func decodeMap(raw json.RawMessage) (map[string]any, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		raw = json.RawMessage(s)
	}
	var m map[string]any
	if len(raw) == 0 {
		return nil, nil
	}
	err := json.Unmarshal(raw, &m)
	return m, err
}
