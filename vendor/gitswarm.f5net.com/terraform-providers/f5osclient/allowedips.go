package f5os

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
)

const (
	// UriAllowedIPs is the list of allow-list entries (System > Security >
	// Allowed IP Addresses). It is augmented into openconfig-system:system by
	// the f5-allowed-ips module.
	UriAllowedIPs = "/openconfig-system:system/f5-allowed-ips:allowed-ips"
	// UriAllowedIP is one allow-list entry, keyed by its name.
	UriAllowedIP = "/openconfig-system:system/f5-allowed-ips:allowed-ips/allowed-ip=%s"

	// allowedIPListKey is the module-qualified name RESTCONF uses for the
	// allowed-ip list in request and response bodies.
	allowedIPListKey = "f5-allowed-ips:allowed-ip"
)

// AllowedIP is one allow-list entry. The device stores each entry under a
// unique name with either an IPv4 or an IPv6 source address, a prefix length,
// and an optional port. The address family is taken from Address.
type AllowedIP struct {
	Name    string
	Address string
	// PrefixLength is nil when the device should apply its default (32 for
	// IPv4, 128 for IPv6). Reads always populate it.
	PrefixLength *int
	// Port is nil when the entry does not name a port.
	Port *int
}

type allowedIPConfig struct {
	Address      string `json:"address"`
	PrefixLength *int   `json:"prefix-length,omitempty"`
	Port         *int   `json:"port,omitempty"`
}

type allowedIPEntry struct {
	Name   string `json:"name"`
	Config struct {
		IPv4 *allowedIPConfig `json:"ipv4,omitempty"`
		IPv6 *allowedIPConfig `json:"ipv6,omitempty"`
	} `json:"config"`
}

// ValidateAllowedIPAddress accepts a single IPv4 or IPv6 host address. Prefixes
// (192.0.2.0/24), zones (fe80::1%eth0), and IPv4-mapped IPv6 forms
// (::ffff:192.0.2.1) are rejected: the prefix belongs in PrefixLength, and the
// other two cannot be stored as a plain source address on the device.
func ValidateAllowedIPAddress(address string) error {
	_, err := parseAllowedIPAddress(address)
	return err
}

// parseAllowedIPAddress parses an address and applies the rules of
// ValidateAllowedIPAddress.
func parseAllowedIPAddress(address string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(address)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%q is not an IPv4 or IPv6 address", address)
	}
	if addr.Zone() != "" || addr.Is4In6() {
		return netip.Addr{}, fmt.Errorf("%q must not include a zone or be an IPv4-mapped IPv6 address", address)
	}
	return addr, nil
}

// allowedIPFamily returns the configuration container ("ipv4" or "ipv6") that
// holds a valid address.
func allowedIPFamily(address string) (string, error) {
	addr, err := parseAllowedIPAddress(address)
	if err != nil {
		return "", err
	}
	if addr.Is4() {
		return "ipv4", nil
	}
	return "ipv6", nil
}

func allowedIPPayload(ip AllowedIP) ([]byte, error) {
	family, err := allowedIPFamily(ip.Address)
	if err != nil {
		return nil, err
	}
	cfg := &allowedIPConfig{Address: ip.Address, PrefixLength: ip.PrefixLength, Port: ip.Port}
	entry := allowedIPEntry{Name: ip.Name}
	if family == "ipv4" {
		entry.Config.IPv4 = cfg
	} else {
		entry.Config.IPv6 = cfg
	}
	body, err := json.Marshal(map[string][]allowedIPEntry{allowedIPListKey: {entry}})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal allowed IP payload: %w", err)
	}
	return body, nil
}

// GetAllowedIP reads an allow-list entry. It returns nil with no error when the
// entry does not exist.
func (client *F5os) GetAllowedIP(name string) (*AllowedIP, error) {
	resp, err := client.GetRequest(fmt.Sprintf(UriAllowedIP, url.PathEscape(name)))
	if err != nil {
		return nil, fmt.Errorf("GET allowed IP %q failed: %w", name, err)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(resp, &top); err != nil {
		return nil, fmt.Errorf("invalid JSON for allowed IP %q: %w", name, err)
	}
	// The client reports a 404 as a success whose body is a RESTCONF error.
	if _, isError := top["ietf-restconf:errors"]; isError {
		return nil, nil
	}
	raw, ok := top[allowedIPListKey]
	if !ok {
		return nil, nil
	}

	var entries []allowedIPEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("invalid allowed IP %q in response: %w", name, err)
	}
	if len(entries) == 0 {
		return nil, nil
	}

	entry := entries[0]
	cfg, defaultPrefix := entry.Config.IPv4, 32
	if cfg == nil {
		cfg, defaultPrefix = entry.Config.IPv6, 128
	}
	if cfg == nil {
		return nil, fmt.Errorf("allowed IP %q has neither an ipv4 nor an ipv6 config", name)
	}
	prefix := defaultPrefix
	if cfg.PrefixLength != nil {
		prefix = *cfg.PrefixLength
	}
	return &AllowedIP{
		Name:         entry.Name,
		Address:      cfg.Address,
		PrefixLength: &prefix,
		Port:         cfg.Port,
	}, nil
}

// CreateAllowedIP adds an allow-list entry. The device rejects a name that is
// already in use.
func (client *F5os) CreateAllowedIP(ip AllowedIP) error {
	body, err := allowedIPPayload(ip)
	if err != nil {
		return err
	}
	if _, err := client.PostRequest(UriAllowedIPs, body); err != nil {
		return fmt.Errorf("POST allowed IP %q failed: %w", ip.Name, err)
	}
	return nil
}

// UpdateAllowedIP replaces an existing allow-list entry. PUT is used rather than
// PATCH so that switching an entry between IPv4 and IPv6 removes the old
// family's configuration.
func (client *F5os) UpdateAllowedIP(ip AllowedIP) error {
	body, err := allowedIPPayload(ip)
	if err != nil {
		return err
	}
	if _, err := client.PutRequest(fmt.Sprintf(UriAllowedIP, url.PathEscape(ip.Name)), body); err != nil {
		return fmt.Errorf("PUT allowed IP %q failed: %w", ip.Name, err)
	}
	return nil
}

// DeleteAllowedIP deletes an allow-list entry. A missing entry is not an error.
func (client *F5os) DeleteAllowedIP(name string) error {
	if err := client.DeleteRequest(fmt.Sprintf(UriAllowedIP, url.PathEscape(name))); err != nil {
		return fmt.Errorf("DELETE allowed IP %q failed: %w", name, err)
	}
	return nil
}
