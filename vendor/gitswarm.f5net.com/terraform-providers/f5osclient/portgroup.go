package f5os

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// PortGroupConfig mirrors the vendor client's struct for portgroup payloads.
type PortGroupConfig struct {
	Name string              `json:"name"`
	Mode string              `json:"mode"`
	DDM  *PortGroupDDMConfig `json:"f5-ddm:ddm,omitempty"`
}

type PortGroupDDMConfig struct {
	PollFrequency *int64 `json:"f5-ddm:ddm-poll-frequency,omitempty"`
}

type portGroupEntry struct {
	PortGroupName string          `json:"portgroup_name"`
	Config        PortGroupConfig `json:"config"`
}

func (entry *portGroupEntry) UnmarshalJSON(data []byte) error {
	type plainEntry portGroupEntry
	var parsed plainEntry
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	cfg := &parsed.Config
	if cfg.DDM == nil || cfg.DDM.PollFrequency == nil {
		var item map[string]interface{}
		if err := json.Unmarshal(data, &item); err != nil {
			return err
		}
		sources := []map[string]interface{}{}
		if config, ok := item["config"].(map[string]interface{}); ok {
			sources = append(sources, config)
		}
		sources = append(sources, item)

		for _, source := range sources {
			for _, ddmKey := range []string{"f5-ddm:ddm", "ddm"} {
				ddm, ok := source[ddmKey].(map[string]interface{})
				if !ok {
					continue
				}
				targets := []map[string]interface{}{ddm}
				if nested, ok := ddm["config"].(map[string]interface{}); ok {
					targets = append(targets, nested)
				}
				for _, target := range targets {
					for _, key := range []string{"f5-ddm:ddm-poll-frequency", "ddm-poll-frequency", "poll-frequency"} {
						if value, ok := target[key].(float64); ok {
							frequency := int64(value)
							cfg.DDM = &PortGroupDDMConfig{PollFrequency: &frequency}
							*entry = portGroupEntry(parsed)
							return nil
						}
					}
				}
			}
		}
	}
	*entry = portGroupEntry(parsed)
	return nil
}

type portGroupResponse struct {
	PortGroup  []portGroupEntry `json:"f5-portgroup:portgroup"`
	PortGroups struct {
		PortGroup []portGroupEntry `json:"portgroup"`
	} `json:"f5-portgroup:portgroups"`
}

const uriPortGroups = "/f5-portgroup:portgroups"

func portGroupURI(name string) string {
	return fmt.Sprintf("%s/portgroup=%s", uriPortGroups, url.PathEscape(name))
}

// GetPortGroup retrieves a hardware-defined rSeries port group.
func (client *F5os) GetPortGroup(name string) (*PortGroupConfig, error) {
	resp, err := client.GetRequest(portGroupURI(name))
	if err != nil {
		return nil, fmt.Errorf("GET port group %q failed: %w", name, err)
	}

	var parsed portGroupResponse
	if err := json.Unmarshal(resp, &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON for port group %q: %w", name, err)
	}

	var cfg *PortGroupConfig
	if len(parsed.PortGroup) > 0 {
		cfg = &parsed.PortGroup[0].Config
	} else if len(parsed.PortGroups.PortGroup) > 0 {
		cfg = &parsed.PortGroups.PortGroup[0].Config
	}

	if cfg == nil {
		return nil, fmt.Errorf("port group %q was not returned by the device", name)
	}

	return cfg, nil
}

func (client *F5os) SetPortGroupConfig(name string, config *PortGroupConfig) error {
	payload := struct {
		Config PortGroupConfig `json:"f5-portgroup:config"`
	}{Config: *config}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal port group %q payload: %w", name, err)
	}
	if _, err := client.PatchRequest(portGroupURI(name)+"/config", body); err != nil {
		return fmt.Errorf("PATCH port group %q failed: %w", name, err)
	}
	tflog.Info(context.Background(), fmt.Sprintf("PortGroup updated: name=%s", name))
	return nil
}

// ClearPortGroupDDM clears the DDM poll frequency for a port group, resetting it to device default
func (client *F5os) ClearPortGroupDDM(name string) error {
	if err := client.DeleteRequest(portGroupURI(name) + "/config/f5-ddm:ddm-poll-frequency"); err != nil {
		return fmt.Errorf("DELETE port group %q DDM poll frequency failed: %w", name, err)
	}
	tflog.Info(context.Background(), fmt.Sprintf("PortGroup DDM cleared: name=%s", name))
	return nil
}

// GetPortGroups returns every port group on the device keyed by name. An
// empty map is returned (without an error) when the device has no port
// groups, for example a virtual edition.
func (client *F5os) GetPortGroups() (map[string]PortGroupConfig, error) {
	resp, err := client.GetRequest(uriPortGroups)
	if err != nil {
		return nil, fmt.Errorf("GET port groups failed: %w", err)
	}
	result := map[string]PortGroupConfig{}
	if len(resp) == 0 {
		return result, nil
	}

	var parsed portGroupResponse
	if err := json.Unmarshal(resp, &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON for port groups: %w", err)
	}
	// A 404 is reported by the client as a success with an error body.
	for _, pg := range parsed.PortGroups.PortGroup {
		cfg := pg.Config
		if cfg.Name == "" {
			cfg.Name = pg.PortGroupName
		}
		result[pg.PortGroupName] = cfg
	}
	return result, nil
}

// SetPortGroupsConfig writes several port groups in a single request. The
// device validates the whole set together, which is required when adjacent
// ports must share a mode (changing them one request at a time is rejected),
// and applies it as one change, so a mode change reboots the device once.
func (client *F5os) SetPortGroupsConfig(configs []PortGroupConfig) error {
	if len(configs) == 0 {
		return nil
	}
	type entry struct {
		Name   string          `json:"portgroup_name"`
		Config PortGroupConfig `json:"config"`
	}
	entries := make([]entry, 0, len(configs))
	for _, cfg := range configs {
		entries = append(entries, entry{Name: cfg.Name, Config: cfg})
	}
	body, err := json.Marshal(map[string]interface{}{
		"f5-portgroup:portgroups": map[string]interface{}{"portgroup": entries},
	})
	if err != nil {
		return fmt.Errorf("marshal port groups payload: %w", err)
	}
	if _, err := client.PatchRequest(uriPortGroups, body); err != nil {
		return fmt.Errorf("PATCH port groups failed: %w", err)
	}
	tflog.Info(context.Background(), fmt.Sprintf("PortGroups updated: count=%d", len(configs)))
	return nil
}
