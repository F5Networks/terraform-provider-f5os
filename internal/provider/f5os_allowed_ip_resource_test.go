package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	f5os "gitswarm.f5net.com/terraform-providers/f5osclient"
)

const allowedIPsURI = "/restconf/data/openconfig-system:system/f5-allowed-ips:allowed-ips"

// allowedIPWireConfig and allowedIPWire mirror the RESTCONF JSON the device
// exchanges for an allow-list entry.
type allowedIPWireConfig struct {
	Address      string `json:"address"`
	PrefixLength *int   `json:"prefix-length,omitempty"`
	Port         *int   `json:"port,omitempty"`
}

type allowedIPWire struct {
	Name   string `json:"name"`
	Config struct {
		IPv4 *allowedIPWireConfig `json:"ipv4,omitempty"`
		IPv6 *allowedIPWireConfig `json:"ipv6,omitempty"`
	} `json:"config"`
}

// mockAllowedIPEntry is one entry as stored on the mock device. The prefix is
// always concrete because the device applies its default when none is sent.
type mockAllowedIPEntry struct {
	family  string // "ipv4" or "ipv6"
	address string
	prefix  int
	port    *int
}

func (e *mockAllowedIPEntry) wire(name string) allowedIPWire {
	prefix := e.prefix
	cfg := &allowedIPWireConfig{Address: e.address, PrefixLength: &prefix, Port: e.port}
	w := allowedIPWire{Name: name}
	if e.family == "ipv4" {
		w.Config.IPv4 = cfg
	} else {
		w.Config.IPv6 = cfg
	}
	return w
}

// decodeAllowedIPBody parses a single-entry allowed-ip body and applies the
// device's prefix default for the address family.
func decodeAllowedIPBody(r *http.Request) (string, *mockAllowedIPEntry, bool) {
	var payload map[string][]allowedIPWire
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		return "", nil, false
	}
	list := payload[allowedIPListKey]
	if len(list) != 1 {
		return "", nil, false
	}
	w := list[0]
	entry := &mockAllowedIPEntry{}
	var cfg *allowedIPWireConfig
	switch {
	case w.Config.IPv4 != nil:
		entry.family, entry.prefix = "ipv4", 32
		cfg = w.Config.IPv4
	case w.Config.IPv6 != nil:
		entry.family, entry.prefix = "ipv6", 128
		cfg = w.Config.IPv6
	default:
		return "", nil, false
	}
	entry.address = cfg.Address
	if cfg.PrefixLength != nil {
		entry.prefix = *cfg.PrefixLength
	}
	entry.port = cfg.Port
	return w.Name, entry, true
}

const allowedIPListKey = "f5-allowed-ips:allowed-ip"

// allowedIPMock is an in-memory F5OS allow-list endpoint that follows the
// behavior observed on a real device: a duplicate name is a 409, a missing
// entry is a 404 on GET, PUT replaces the entry, and DELETE removes it.
type allowedIPMock struct {
	entries map[string]*mockAllowedIPEntry
	// fail makes every request with that HTTP method return 500.
	fail map[string]bool
	// ignoreCreate accepts a POST without storing the entry.
	ignoreCreate bool
	// failGetAfterCreate makes every GET fail once an entry has been created.
	failGetAfterCreate bool
	// rawGet, when set, is returned verbatim for every GET of an entry.
	rawGet string
}

func newAllowedIPMock() *allowedIPMock {
	return &allowedIPMock{entries: map[string]*mockAllowedIPEntry{}, fail: map[string]bool{}}
}

func (m *allowedIPMock) register() {
	notFound := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"invalid-value","error-message":"uri keypath not found"}]}}`)
	}

	mux.HandleFunc(allowedIPsURI, func(w http.ResponseWriter, r *http.Request) {
		if m.fail[r.Method] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name, entry, ok := decodeAllowedIPBody(r)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, exists := m.entries[name]; exists {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if !m.ignoreCreate {
			m.entries[name] = entry
		}
		if m.failGetAfterCreate {
			m.fail[http.MethodGet] = true
		}
		w.WriteHeader(http.StatusCreated)
	})

	mux.HandleFunc(allowedIPsURI+"/", func(w http.ResponseWriter, r *http.Request) {
		if m.fail[r.Method] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, allowedIPsURI+"/allowed-ip=")
		entry, exists := m.entries[name]
		switch r.Method {
		case http.MethodGet:
			if m.rawGet != "" {
				_, _ = fmt.Fprint(w, m.rawGet)
				return
			}
			if !exists {
				notFound(w)
				return
			}
			w.Header().Set("Content-Type", "application/yang-data+json")
			_ = json.NewEncoder(w).Encode(map[string][]allowedIPWire{allowedIPListKey: {entry.wire(name)}})
		case http.MethodPut:
			if !exists {
				notFound(w)
				return
			}
			_, replacement, ok := decodeAllowedIPBody(r)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			m.entries[name] = replacement
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			if !exists {
				notFound(w)
				return
			}
			delete(m.entries, name)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func setupAllowedIPUnit(t *testing.T) *allowedIPMock {
	t.Helper()
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newAllowedIPMock()
	m.register()
	return m
}

// allowedIPRemovedHCL is a configuration with no f5os_allowed_ip resource. It
// is not empty because a test step requires a configuration.
const allowedIPRemovedHCL = "# no f5os_allowed_ip resources\n"

// allowedIPHCL renders an f5os_allowed_ip resource. attrs holds optional
// attribute lines, each indented and newline-terminated.
func allowedIPHCL(name, address, attrs string) string {
	return fmt.Sprintf(`
resource "f5os_allowed_ip" "test" {
  name    = %q
  address = %q
%s}
`, name, address, attrs)
}

func allowedIPDeviceCheck(m *allowedIPMock, name string, want *mockAllowedIPEntry) tfresource.TestCheckFunc {
	return func(*terraform.State) error {
		got, ok := m.entries[name]
		if !ok {
			return fmt.Errorf("allowed IP %q missing on device", name)
		}
		if want == nil {
			return nil
		}
		if got.family != want.family || got.address != want.address || got.prefix != want.prefix {
			return fmt.Errorf("device entry = %+v, want %+v", *got, *want)
		}
		if (got.port == nil) != (want.port == nil) || (got.port != nil && *got.port != *want.port) {
			return fmt.Errorf("device port = %v, want %v", got.port, want.port)
		}
		return nil
	}
}

func intPtr(v int) *int { return &v }

// TestUnitAllowedIPLifecycle creates an IPv4 entry, updates its port and prefix,
// switches it to IPv6, imports it, and destroys it, checking the mock device at
// every step.
func TestUnitAllowedIPLifecycle(t *testing.T) {
	m := setupAllowedIPUnit(t)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if _, still := m.entries["corp-web"]; still {
				return fmt.Errorf("allowed IP still on device after destroy")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: allowedIPHCL("corp-web", "192.0.2.10", "  prefix_length = 24\n  port = 22\n"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "id", "corp-web"),
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "address", "192.0.2.10"),
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "prefix_length", "24"),
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "port", "22"),
					allowedIPDeviceCheck(m, "corp-web", &mockAllowedIPEntry{family: "ipv4", address: "192.0.2.10", prefix: 24, port: intPtr(22)}),
				),
			},
			{
				// prefix_length omitted: the device default (32) is applied and
				// read back into state.
				Config: allowedIPHCL("corp-web", "192.0.2.10", "  port = 443\n"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "prefix_length", "32"),
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "port", "443"),
					allowedIPDeviceCheck(m, "corp-web", &mockAllowedIPEntry{family: "ipv4", address: "192.0.2.10", prefix: 32, port: intPtr(443)}),
				),
			},
			{
				// Switching to IPv6 replaces the whole entry: no IPv4 config
				// remains, and the IPv6 default prefix (128) applies.
				Config: allowedIPHCL("corp-web", "2001:db8::10", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "address", "2001:db8::10"),
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "prefix_length", "128"),
					tfresource.TestCheckNoResourceAttr("f5os_allowed_ip.test", "port"),
					allowedIPDeviceCheck(m, "corp-web", &mockAllowedIPEntry{family: "ipv6", address: "2001:db8::10", prefix: 128}),
				),
			},
			{
				ResourceName:      "f5os_allowed_ip.test",
				ImportState:       true,
				ImportStateId:     "corp-web",
				ImportStateVerify: true,
			},
		},
	})
}

// TestUnitAllowedIPRemovedOutOfBand verifies that an entry deleted on the device
// is planned for re-creation.
func TestUnitAllowedIPRemovedOutOfBand(t *testing.T) {
	m := setupAllowedIPUnit(t)
	defer teardown()

	config := allowedIPHCL("corp-web", "192.0.2.10", "  port = 22\n")
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: config},
			{
				Config:             config,
				PreConfig:          func() { delete(m.entries, "corp-web") },
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config,
				Check:  allowedIPDeviceCheck(m, "corp-web", &mockAllowedIPEntry{family: "ipv4", address: "192.0.2.10", prefix: 32, port: intPtr(22)}),
			},
		},
	})
}

// TestUnitAllowedIPCreateRejectsExisting verifies that an entry already on the
// device is never adopted silently.
func TestUnitAllowedIPCreateRejectsExisting(t *testing.T) {
	m := setupAllowedIPUnit(t)
	m.entries["corp-web"] = &mockAllowedIPEntry{family: "ipv4", address: "198.51.100.1", prefix: 32}
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      allowedIPHCL("corp-web", "192.0.2.10", ""),
				ExpectError: regexp.MustCompile(`already exists`),
			},
		},
	})
	if got := m.entries["corp-web"].address; got != "198.51.100.1" {
		t.Errorf("pre-existing entry was modified: address = %q", got)
	}
}

// TestUnitAllowedIPValidation checks that invalid configurations are rejected
// at plan time, before any device request.
func TestUnitAllowedIPValidation(t *testing.T) {
	m := setupAllowedIPUnit(t)
	defer teardown()

	invalid := []struct {
		label   string
		config  string
		pattern string
	}{
		{"address with prefix", allowedIPHCL("corp-web", "192.0.2.0/24", ""), `not an IPv4 or IPv6 address`},
		{"address not an IP", allowedIPHCL("corp-web", "not-an-ip", ""), `not an IPv4 or IPv6 address`},
		{"invalid address with prefix", allowedIPHCL("corp-web", "not-an-ip", "  prefix_length = 24\n"), `not an IPv4 or IPv6 address`},
		{"address with zone", allowedIPHCL("corp-web", "fe80::1%eth0", ""), `must not include a zone`},
		{"IPv4-mapped IPv6 address", allowedIPHCL("corp-web", "::ffff:192.0.2.1", ""), `IPv4-mapped`},
		{"name with invalid character", allowedIPHCL("corp web", "192.0.2.10", ""), `only letters, digits`},
		{"name with no letter or digit", allowedIPHCL("-", "192.0.2.10", ""), `only letters, digits`},
		{"name too long", allowedIPHCL(strings.Repeat("a", 33), "192.0.2.10", ""), `between 1 and 32`},
		{"IPv4 prefix above 32", allowedIPHCL("corp-web", "192.0.2.10", "  prefix_length = 33\n"), `between 0 and 32 for IPv4`},
		{"IPv6 prefix above 128", allowedIPHCL("corp-web", "2001:db8::10", "  prefix_length = 129\n"), `between 0 and 128`},
		{"port zero", allowedIPHCL("corp-web", "192.0.2.10", "  port = 0\n"), `between 1 and 65535`},
		{"port above 65535", allowedIPHCL("corp-web", "192.0.2.10", "  port = 70000\n"), `between 1 and 65535`},
	}

	steps := make([]tfresource.TestStep, 0, len(invalid))
	for _, tc := range invalid {
		steps = append(steps, tfresource.TestStep{
			Config:      tc.config,
			ExpectError: regexp.MustCompile(tc.pattern),
		})
	}
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
	if len(m.entries) != 0 {
		t.Errorf("invalid configurations reached the device: %d entries", len(m.entries))
	}
}

// TestUnitAllowedIPAPIErrors verifies that device failures surface as errors and
// do not leave the resource in a state that reports success.
func TestUnitAllowedIPAPIErrors(t *testing.T) {
	cases := []struct {
		name  string
		setup func(m *allowedIPMock)
		steps func(m *allowedIPMock) []tfresource.TestStep
	}{
		{
			name:  "create POST fails",
			setup: func(m *allowedIPMock) { m.fail[http.MethodPost] = true },
			steps: func(*allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{{
					Config:      allowedIPHCL("corp-web", "192.0.2.10", ""),
					ExpectError: regexp.MustCompile(`Error creating allowed IP`),
				}}
			},
		},
		{
			name:  "create existence check fails",
			setup: func(m *allowedIPMock) { m.fail[http.MethodGet] = true },
			steps: func(*allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{{
					Config:      allowedIPHCL("corp-web", "192.0.2.10", ""),
					ExpectError: regexp.MustCompile(`Error checking for existing allowed IP`),
				}}
			},
		},
		{
			name:  "read back after create fails",
			setup: func(m *allowedIPMock) { m.failGetAfterCreate = true },
			steps: func(*allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{{
					Config:      allowedIPHCL("corp-web", "192.0.2.10", ""),
					ExpectError: regexp.MustCompile(`Error reading back allowed IP`),
				}}
			},
		},
		{
			name:  "entry not stored after create",
			setup: func(m *allowedIPMock) { m.ignoreCreate = true },
			steps: func(*allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{{
					Config:      allowedIPHCL("corp-web", "192.0.2.10", ""),
					ExpectError: regexp.MustCompile(`not found after apply`),
				}}
			},
		},
		{
			name: "refresh read fails",
			steps: func(m *allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: allowedIPHCL("corp-web", "192.0.2.10", "")},
					{
						Config:      allowedIPHCL("corp-web", "192.0.2.10", ""),
						PreConfig:   func() { m.fail[http.MethodGet] = true },
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(`Error reading allowed IP`),
					},
					{
						Config:    allowedIPHCL("corp-web", "192.0.2.10", ""),
						PreConfig: func() { m.fail[http.MethodGet] = false },
					},
				}
			},
		},
		{
			name: "update PUT fails",
			steps: func(m *allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: allowedIPHCL("corp-web", "192.0.2.10", "  port = 22\n")},
					{
						Config:      allowedIPHCL("corp-web", "192.0.2.10", "  port = 443\n"),
						PreConfig:   func() { m.fail[http.MethodPut] = true },
						ExpectError: regexp.MustCompile(`Error updating allowed IP`),
					},
				}
			},
		},
		{
			name: "delete DELETE fails",
			steps: func(m *allowedIPMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: allowedIPHCL("corp-web", "192.0.2.10", "")},
					{
						Config:      allowedIPRemovedHCL,
						PreConfig:   func() { m.fail[http.MethodDelete] = true },
						ExpectError: regexp.MustCompile(`Error deleting allowed IP`),
					},
					{
						Config:    allowedIPRemovedHCL,
						PreConfig: func() { m.fail[http.MethodDelete] = false },
					},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := setupAllowedIPUnit(t)
			defer teardown()
			if tc.setup != nil {
				tc.setup(m)
			}
			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    tc.steps(m),
			})
		})
	}
}

// TestUnitAllowedIPClientEdgeCases exercises the client directly for responses
// the resource does not produce itself.
func TestUnitAllowedIPClientEdgeCases(t *testing.T) {
	m := setupAllowedIPUnit(t)
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}

	if err := client.CreateAllowedIP(f5os.AllowedIP{Name: "bad", Address: "192.0.2.0/24"}); err == nil {
		t.Error("CreateAllowedIP accepted an address with a prefix")
	}
	if err := client.UpdateAllowedIP(f5os.AllowedIP{Name: "bad", Address: "fe80::1%eth0"}); err == nil {
		t.Error("UpdateAllowedIP accepted an address with a zone")
	}
	if len(m.entries) != 0 {
		t.Errorf("invalid addresses reached the device: %d entries", len(m.entries))
	}

	if err := client.CreateAllowedIP(f5os.AllowedIP{Name: "v6", Address: "2001:db8::10"}); err != nil {
		t.Fatalf("CreateAllowedIP(IPv6) failed: %v", err)
	}
	if e := m.entries["v6"]; e == nil || e.family != "ipv6" || e.prefix != 128 {
		t.Errorf("IPv6 entry written as %+v", e)
	}
	if err := client.UpdateAllowedIP(f5os.AllowedIP{Name: "v6", Address: "192.0.2.10"}); err != nil {
		t.Fatalf("UpdateAllowedIP failed: %v", err)
	}
	if e := m.entries["v6"]; e == nil || e.family != "ipv4" {
		t.Errorf("entry after family change = %+v", e)
	}

	missing, err := client.GetAllowedIP("nope")
	if err != nil || missing != nil {
		t.Errorf("GetAllowedIP(nope) = %v, %v; want nil, nil", missing, err)
	}
	if err := client.DeleteAllowedIP("nope"); err != nil {
		t.Errorf("DeleteAllowedIP of a missing entry failed: %v", err)
	}

	// Responses that are not a usable allow-list entry.
	bodies := []struct {
		label   string
		body    string
		wantNil bool
		wantErr bool
		prefix  int
		port    *int
	}{
		{label: "empty list", body: `{"f5-allowed-ips:allowed-ip":[]}`, wantNil: true},
		{label: "no list key", body: `{"other":{}}`, wantNil: true},
		{label: "restconf error", body: `{"ietf-restconf:errors":{}}`, wantNil: true},
		{label: "invalid JSON", body: `not json`, wantErr: true},
		{label: "list is not an array", body: `{"f5-allowed-ips:allowed-ip":"x"}`, wantErr: true},
		{label: "entry without ipv4 or ipv6", body: `{"f5-allowed-ips:allowed-ip":[{"name":"x","config":{}}]}`, wantErr: true},
		{label: "IPv6 without prefix uses 128", body: `{"f5-allowed-ips:allowed-ip":[{"name":"x","config":{"ipv6":{"address":"2001:db8::1","port":8888}}}]}`, prefix: 128, port: intPtr(8888)},
		{label: "IPv4 without prefix uses 32", body: `{"f5-allowed-ips:allowed-ip":[{"name":"x","config":{"ipv4":{"address":"192.0.2.1"}}}]}`, prefix: 32},
	}
	for _, tc := range bodies {
		m.rawGet = tc.body
		got, err := client.GetAllowedIP("x")
		m.rawGet = ""
		switch {
		case tc.wantErr:
			if err == nil {
				t.Errorf("%s: GetAllowedIP returned no error", tc.label)
			}
		case err != nil:
			t.Errorf("%s: GetAllowedIP error: %v", tc.label, err)
		case tc.wantNil:
			if got != nil {
				t.Errorf("%s: GetAllowedIP = %+v, want nil", tc.label, got)
			}
		default:
			if got == nil || *got.PrefixLength != tc.prefix || (got.Port == nil) != (tc.port == nil) {
				t.Errorf("%s: GetAllowedIP = %+v, want prefix %d port %v", tc.label, got, tc.prefix, tc.port)
			}
		}
	}

	m.fail[http.MethodGet] = true
	if _, err := client.GetAllowedIP("v6"); err == nil {
		t.Error("GetAllowedIP succeeded on a failing device")
	}
	m.fail[http.MethodGet] = false
}

// TestUnitAllowedIPValidatorsAndConfigure covers the validator and provider
// data paths that the acceptance flow above does not reach.
func TestUnitAllowedIPValidatorsAndConfigure(t *testing.T) {
	ctx := context.Background()
	v := allowedIPAddressValidator{}
	if v.Description(ctx) == "" || v.MarkdownDescription(ctx) == "" {
		t.Error("address validator has an empty description")
	}

	for _, value := range []types.String{types.StringNull(), types.StringUnknown()} {
		resp := &validator.StringResponse{}
		v.ValidateString(ctx, validator.StringRequest{Path: path.Root("address"), ConfigValue: value}, resp)
		if resp.Diagnostics.HasError() {
			t.Errorf("null or unknown address reported an error: %v", resp.Diagnostics)
		}
	}

	r := &AllowedIPResource{}
	r.Configure(ctx, resource.ConfigureRequest{}, &resource.ConfigureResponse{})
	if r.client != nil {
		t.Error("Configure without provider data set a client")
	}
	wrong := &resource.ConfigureResponse{}
	r.Configure(ctx, resource.ConfigureRequest{ProviderData: "not a client"}, wrong)
	if !wrong.Diagnostics.HasError() {
		t.Error("Configure with the wrong provider data type did not report an error")
	}
}

// TestUnitAllowedIPPrefixDefaultPlanModifier verifies that an unset
// prefix_length is planned as the device default for the planned address family,
// and that a configured value is left alone.
func TestUnitAllowedIPPrefixDefaultPlanModifier(t *testing.T) {
	ctx := context.Background()
	r := &AllowedIPResource{}
	var sresp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sresp)
	sch := sresp.Schema
	objectType := sch.Type().TerraformType(ctx)

	planFor := func(address types.String) tfsdk.Plan {
		plan := tfsdk.Plan{Schema: sch, Raw: tftypes.NewValue(objectType, nil)}
		model := AllowedIPResourceModel{
			ID: types.StringUnknown(), Name: types.StringValue("n"), Address: address,
			PrefixLength: types.Int64Unknown(), Port: types.Int64Null(),
		}
		if d := plan.Set(ctx, &model); d.HasError() {
			t.Fatalf("building plan: %v", d)
		}
		return plan
	}

	cases := []struct {
		name    string
		address types.String
		config  types.Int64
		want    types.Int64
	}{
		{"ipv4 default", types.StringValue("192.0.2.10"), types.Int64Null(), types.Int64Value(32)},
		{"ipv6 default", types.StringValue("2001:db8::10"), types.Int64Null(), types.Int64Value(128)},
		{"configured value kept", types.StringValue("192.0.2.10"), types.Int64Value(24), types.Int64Unknown()},
		{"unknown address stays unknown", types.StringUnknown(), types.Int64Null(), types.Int64Unknown()},
		{"invalid address stays unknown", types.StringValue("bogus"), types.Int64Null(), types.Int64Unknown()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := allowedIPPrefixDefault{}
			if m.Description(ctx) == "" || m.MarkdownDescription(ctx) == "" {
				t.Error("plan modifier has an empty description")
			}
			req := planmodifier.Int64Request{
				Path:        path.Root("prefix_length"),
				ConfigValue: tc.config,
				Plan:        planFor(tc.address),
				PlanValue:   types.Int64Unknown(),
			}
			resp := &planmodifier.Int64Response{PlanValue: req.PlanValue}
			m.PlanModifyInt64(ctx, req, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
			if !resp.PlanValue.Equal(tc.want) {
				t.Errorf("plan value = %s, want %s", resp.PlanValue, tc.want)
			}
		})
	}

	// An undecodable plan reports an error.
	m := allowedIPPrefixDefault{}
	resp := &planmodifier.Int64Response{PlanValue: types.Int64Unknown()}
	m.PlanModifyInt64(ctx, planmodifier.Int64Request{
		ConfigValue: types.Int64Null(),
		Plan: tfsdk.Plan{Schema: sch, Raw: tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{
			"id": tftypes.String, "name": tftypes.String, "address": tftypes.Number,
			"prefix_length": tftypes.Number, "port": tftypes.Number,
		}}, map[string]tftypes.Value{
			"id": tftypes.NewValue(tftypes.String, nil), "name": tftypes.NewValue(tftypes.String, nil),
			"address": tftypes.NewValue(tftypes.Number, 1), "prefix_length": tftypes.NewValue(tftypes.Number, nil),
			"port": tftypes.NewValue(tftypes.Number, nil),
		})},
	}, resp)
	if !resp.Diagnostics.HasError() {
		t.Error("an undecodable plan reported no error")
	}
}

// TestUnitAllowedIPFrameworkDecodeErrors calls each method directly with a plan
// or state whose raw value is not an object, so the framework cannot decode it.
// Each method must report the error and stop before writing to the device. The
// Update case also makes the re-read fail after a successful PUT.
func TestUnitAllowedIPFrameworkDecodeErrors(t *testing.T) {
	ctx := context.Background()
	m := setupAllowedIPUnit(t)
	defer teardown()
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("cannot create client against mock: %v", err)
	}
	r := &AllowedIPResource{client: client}
	var sresp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sresp)
	sch := sresp.Schema
	objectType := sch.Type().TerraformType(ctx)

	bad := tftypes.NewValue(tftypes.String, "not an object")
	badPlan := tfsdk.Plan{Schema: sch, Raw: bad}
	badState := tfsdk.State{Schema: sch, Raw: bad}

	// The config is an object whose address is a number, so reading it as a
	// string fails.
	mistyped := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"id": tftypes.String, "name": tftypes.String, "address": tftypes.Number,
		"prefix_length": tftypes.String, "port": tftypes.String,
	}}, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, nil), "name": tftypes.NewValue(tftypes.String, nil),
		"address": tftypes.NewValue(tftypes.Number, 1), "prefix_length": tftypes.NewValue(tftypes.String, nil),
		"port": tftypes.NewValue(tftypes.String, nil),
	})
	vresp := &resource.ValidateConfigResponse{}
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: sch, Raw: mistyped}}, vresp)
	if !vresp.Diagnostics.HasError() {
		t.Error("ValidateConfig with an undecodable config reported no error")
	}

	cresp := &resource.CreateResponse{State: tfsdk.State{Schema: sch, Raw: tftypes.NewValue(objectType, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: badPlan}, cresp)
	if !cresp.Diagnostics.HasError() {
		t.Error("Create with an undecodable plan reported no error")
	}
	if len(m.entries) != 0 {
		t.Errorf("Create with an undecodable plan wrote %d entries to the device", len(m.entries))
	}

	rresp := &resource.ReadResponse{State: badState}
	r.Read(ctx, resource.ReadRequest{State: badState}, rresp)
	if !rresp.Diagnostics.HasError() {
		t.Error("Read with an undecodable state reported no error")
	}

	uresp := &resource.UpdateResponse{State: tfsdk.State{Schema: sch, Raw: tftypes.NewValue(objectType, nil)}}
	r.Update(ctx, resource.UpdateRequest{Plan: badPlan}, uresp)
	if !uresp.Diagnostics.HasError() {
		t.Error("Update with an undecodable plan reported no error")
	}

	dresp := &resource.DeleteResponse{}
	r.Delete(ctx, resource.DeleteRequest{State: badState}, dresp)
	if !dresp.Diagnostics.HasError() {
		t.Error("Delete with an undecodable state reported no error")
	}

	// A valid plan and state, with the device re-read failing after the PUT.
	model := AllowedIPResourceModel{
		ID:           types.StringValue("corp-re-read"),
		Name:         types.StringValue("corp-re-read"),
		Address:      types.StringValue("192.0.2.10"),
		PrefixLength: types.Int64Value(24),
		Port:         types.Int64Null(),
	}
	plan := tfsdk.Plan{Schema: sch, Raw: tftypes.NewValue(objectType, nil)}
	if d := plan.Set(ctx, &model); d.HasError() {
		t.Fatalf("building plan: %v", d)
	}
	state := tfsdk.State{Schema: sch, Raw: tftypes.NewValue(objectType, nil)}
	if d := state.Set(ctx, &model); d.HasError() {
		t.Fatalf("building state: %v", d)
	}
	m.fail[http.MethodGet] = true
	reread := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, reread)
	if !reread.Diagnostics.HasError() {
		t.Error("Update whose re-read fails reported no error")
	}
}

// allowedIPAccName returns an entry name unique to this acceptance run. The
// device caps names at 32 characters, so the result stays well under that.
func allowedIPAccName(suffix string) string {
	return fmt.Sprintf("tf-acc-%d-%s", time.Now().UnixNano()%1000000, suffix)
}

// testAccCheckAllowedIPOnDevice reads the entry directly from the device, not
// from Terraform state, so a Read that skips the device cannot pass. A nil
// prefix or port means the attribute is not checked for presence.
func testAccCheckAllowedIPOnDevice(client *f5os.F5os, name, address string, prefix, port *int) tfresource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := client.GetAllowedIP(name)
		if err != nil {
			return fmt.Errorf("reading allowed IP %q from device: %w", name, err)
		}
		if got == nil {
			return fmt.Errorf("allowed IP %q not on device", name)
		}
		if got.Address != address {
			return fmt.Errorf("device address = %q, want %q", got.Address, address)
		}
		if prefix != nil && (got.PrefixLength == nil || *got.PrefixLength != *prefix) {
			return fmt.Errorf("device prefix = %v, want %d", got.PrefixLength, *prefix)
		}
		if (port == nil) != (got.Port == nil) || (port != nil && *got.Port != *port) {
			return fmt.Errorf("device port = %v, want %v", got.Port, port)
		}
		return nil
	}
}

// testAccCheckAllowedIPGone verifies the entry was removed from the device
// after destroy.
func testAccCheckAllowedIPGone(client *f5os.F5os, name string) func(*terraform.State) error {
	return func(*terraform.State) error {
		got, err := client.GetAllowedIP(name)
		if err != nil {
			return fmt.Errorf("reading allowed IP %q after destroy: %w", name, err)
		}
		if got != nil {
			return fmt.Errorf("allowed IP %q still on device after destroy", name)
		}
		return nil
	}
}

// TestAccAllowedIPLifecycle exercises create, update of port and prefix, a
// family switch from IPv4 to IPv6, import, and destroy against a real device.
//
// Safety: only the uniquely named entry created here is touched. It uses
// TEST-NET documentation addresses. The entry is removed in t.Cleanup even if
// a step fails part-way.
//
// Before running this, confirm the workstation's own address is already in the
// allow list. An entry can restrict access, so a test run that cuts off the
// workstation would leave no other way back in.
func TestAccAllowedIPLifecycle(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	name := allowedIPAccName("life")
	t.Cleanup(func() {
		c, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := c.DeleteAllowedIP(name); err != nil {
			t.Logf("WARNING: cleanup failed to delete allowed IP %q: %v", name, err)
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAllowedIPGone(client, name),
		Steps: []tfresource.TestStep{
			{
				Config: allowedIPHCL(name, "192.0.2.10", "  prefix_length = 24\n  port = 22\n"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "address", "192.0.2.10"),
					testAccCheckAllowedIPOnDevice(client, name, "192.0.2.10", intPtr(24), intPtr(22)),
				),
			},
			{
				Config: allowedIPHCL(name, "192.0.2.10", "  prefix_length = 25\n  port = 443\n"),
				Check:  testAccCheckAllowedIPOnDevice(client, name, "192.0.2.10", intPtr(25), intPtr(443)),
			},
			{
				Config: allowedIPHCL(name, "2001:db8::10", "  prefix_length = 64\n  port = 443\n"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_allowed_ip.test", "address", "2001:db8::10"),
					testAccCheckAllowedIPOnDevice(client, name, "2001:db8::10", intPtr(64), intPtr(443)),
				),
			},
			{
				ResourceName:      "f5os_allowed_ip.test",
				ImportState:       true,
				ImportStateId:     name,
				ImportStateVerify: true,
				Config:            allowedIPHCL(name, "2001:db8::10", "  prefix_length = 64\n  port = 443\n"),
			},
		},
	})
}

// TestAccAllowedIPAdoptExisting verifies that creating an entry that is already
// on the device is refused, and that importing it manages the existing entry.
func TestAccAllowedIPAdoptExisting(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	name := allowedIPAccName("adopt")
	if err := client.CreateAllowedIP(f5os.AllowedIP{Name: name, Address: "192.0.2.20", PrefixLength: intPtr(32)}); err != nil {
		t.Fatalf("failed to pre-create allowed IP %q: %v", name, err)
	}
	t.Cleanup(func() {
		c, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := c.DeleteAllowedIP(name); err != nil {
			t.Logf("WARNING: cleanup failed to delete allowed IP %q: %v", name, err)
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      allowedIPHCL(name, "192.0.2.20", "  prefix_length = 32\n"),
				ExpectError: regexp.MustCompile(`Allowed IP already exists`),
			},
			{
				ResourceName:  "f5os_allowed_ip.test",
				ImportState:   true,
				ImportStateId: name,
				Config:        allowedIPHCL(name, "192.0.2.20", "  prefix_length = 32\n"),
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 || states[0].Attributes["name"] != name || states[0].Attributes["address"] != "192.0.2.20" {
						return fmt.Errorf("unexpected imported state: %v", states)
					}
					return nil
				},
			},
		},
	})
}
