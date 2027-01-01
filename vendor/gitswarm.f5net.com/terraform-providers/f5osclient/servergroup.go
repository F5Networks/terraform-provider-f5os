package f5os

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Server group types as the F5OS identityref values written to the
// server-group config "type" leaf.
const (
	ServerGroupTypeLDAP    = "f5-openconfig-aaa-ldap:LDAP"
	ServerGroupTypeRADIUS  = "openconfig-aaa:RADIUS"
	ServerGroupTypeTACACS  = "openconfig-aaa:TACACS"
	serverGroupsCollection = "openconfig-system:server-group"
)

// ServerGroup describes an AAA server group on the device.
type ServerGroup struct {
	Name string
	// Type is the identityref value stored on the device (for example
	// "f5-openconfig-aaa-ldap:LDAP"), or "" when the group has no type.
	Type string
	// ServerCount is the number of servers currently in the group.
	ServerCount int
}

func serverGroupPayload(name, groupType string) ([]byte, error) {
	config := map[string]interface{}{"name": name}
	if groupType != "" {
		config["type"] = groupType
	}
	body, err := json.Marshal(map[string]interface{}{
		serverGroupsCollection: []map[string]interface{}{
			{"name": name, "config": config},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal server group payload: %w", err)
	}
	return body, nil
}

// GetServerGroup reads a server group. It returns nil with no error when the
// group does not exist.
func (client *F5os) GetServerGroup(name string) (*ServerGroup, error) {
	resp, err := client.GetRequest(fmt.Sprintf(UriAAAServerGroup, url.PathEscape(name)))
	if err != nil {
		return nil, fmt.Errorf("GET server group %q failed: %w", name, err)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(resp, &top); err != nil {
		return nil, fmt.Errorf("invalid JSON for server group %q: %w", name, err)
	}
	// The client reports a 404 as a success whose body is a RESTCONF error.
	if _, isError := top["ietf-restconf:errors"]; isError {
		return nil, nil
	}
	rawGroups, ok := top[serverGroupsCollection]
	if !ok {
		return nil, nil
	}

	var groups []struct {
		Name   string `json:"name"`
		Config struct {
			Type string `json:"type"`
		} `json:"config"`
		Servers struct {
			Server []json.RawMessage `json:"server"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(rawGroups, &groups); err != nil {
		return nil, fmt.Errorf("invalid server group %q in response: %w", name, err)
	}
	if len(groups) == 0 {
		return nil, nil
	}
	g := groups[0]
	return &ServerGroup{
		Name:        g.Name,
		Type:        g.Config.Type,
		ServerCount: len(g.Servers.Server),
	}, nil
}

// CreateServerGroup creates a server group. An empty groupType creates a group
// without a type.
func (client *F5os) CreateServerGroup(name, groupType string) error {
	body, err := serverGroupPayload(name, groupType)
	if err != nil {
		return err
	}
	if _, err := client.PostRequest(UriAAAServerGroups, body); err != nil {
		return fmt.Errorf("POST server group %q failed: %w", name, err)
	}
	return nil
}

// SetServerGroupType changes the type of an existing server group.
func (client *F5os) SetServerGroupType(name, groupType string) error {
	body, err := serverGroupPayload(name, groupType)
	if err != nil {
		return err
	}
	if _, err := client.PatchRequest(fmt.Sprintf(UriAAAServerGroup, url.PathEscape(name)), body); err != nil {
		return fmt.Errorf("PATCH server group %q failed: %w", name, err)
	}
	return nil
}

// DeleteServerGroup deletes a server group. The device removes any servers in
// the group with it, so callers should check ServerCount first.
func (client *F5os) DeleteServerGroup(name string) error {
	if err := client.DeleteRequest(fmt.Sprintf(UriAAAServerGroup, url.PathEscape(name))); err != nil {
		return fmt.Errorf("DELETE server group %q failed: %w", name, err)
	}
	return nil
}

// ServerGroupTypeName converts a stored identityref ("openconfig-aaa:RADIUS")
// to its bare name ("RADIUS").
func ServerGroupTypeName(identity string) string {
	if idx := strings.LastIndex(identity, ":"); idx >= 0 {
		return identity[idx+1:]
	}
	return identity
}
