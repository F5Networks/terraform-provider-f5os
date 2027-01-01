package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	f5ossdk "gitswarm.f5net.com/terraform-providers/f5osclient"
)

const portGroupsURI = "/restconf/data/f5-portgroup:portgroups"

type mockPortGroup struct {
	mode string
	ddm  int64
}

// portGroupsMock is an in-memory F5OS portgroups endpoint. Like a real
// appliance it rejects a request whose resulting configuration leaves an
// adjacent pair of port groups in different modes, validating the whole
// request at once, and it counts one reboot per request that changes a mode.
type portGroupsMock struct {
	groups map[string]*mockPortGroup
	// adjacent lists the port group pairs that must share a mode.
	adjacent [][2]string

	batches     [][]string // names written by each PATCH on the container
	singles     []string   // names written by PATCH on a single port group
	reboots     int
	ddmDeletes  []string
	failMethods map[string]bool
	// breakReadsAfterWrite makes every GET fail once a write has succeeded.
	breakReadsAfterWrite bool
	ignoreDDMWrites      bool
}

func newPortGroupsMock() *portGroupsMock {
	return &portGroupsMock{
		groups: map[string]*mockPortGroup{
			"1":  {mode: "MODE_100GB", ddm: 30},
			"2":  {mode: "MODE_100GB", ddm: 30},
			"3":  {mode: "MODE_25GB", ddm: 30},
			"10": {mode: "MODE_100GB", ddm: 30},
			"11": {mode: "MODE_100GB", ddm: 30},
		},
		adjacent:    [][2]string{{"1", "2"}, {"10", "11"}},
		failMethods: map[string]bool{},
	}
}

type portGroupWrite struct {
	Name   string `json:"portgroup_name"`
	Config struct {
		Name string `json:"name"`
		Mode string `json:"mode"`
		DDM  *struct {
			PollFrequency *int64 `json:"f5-ddm:ddm-poll-frequency"`
		} `json:"f5-ddm:ddm"`
	} `json:"config"`
}

// write validates and applies a set of port group writes as one transaction.
func (m *portGroupsMock) write(w http.ResponseWriter, writes []portGroupWrite, single bool) {
	next := map[string]mockPortGroup{}
	for name, g := range m.groups {
		next[name] = *g
	}
	modeChanged := false
	for _, wr := range writes {
		cur, ok := next[wr.Name]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"invalid-value","error-message":"unknown port group %s"}]}}`, wr.Name)
			return
		}
		if wr.Config.Mode != "" && wr.Config.Mode != cur.mode {
			cur.mode = wr.Config.Mode
			modeChanged = true
		}
		if !m.ignoreDDMWrites && wr.Config.DDM != nil && wr.Config.DDM.PollFrequency != nil {
			cur.ddm = *wr.Config.DDM.PollFrequency
		}
		next[wr.Name] = cur
	}

	var violations []string
	for _, pair := range m.adjacent {
		if next[pair[0]].mode != next[pair[1]].mode {
			violations = append(violations, pair[0], pair[1])
		}
	}
	if len(violations) > 0 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"invalid-value","error-path":"/portgroups/portgroup","error-message":"Homogeneous portgroup mode is required for adjacent QSFP ports. The following portgroups: %s do not follow the constraint."}]}}`,
			strings.Join(violations, " "))
		return
	}

	names := make([]string, 0, len(writes))
	for _, wr := range writes {
		names = append(names, wr.Name)
	}
	if single {
		m.singles = append(m.singles, names...)
	} else {
		m.batches = append(m.batches, names)
	}
	for name, g := range next {
		g := g
		m.groups[name] = &g
	}
	if modeChanged {
		m.reboots++
	}
	if m.breakReadsAfterWrite {
		m.failMethods["GET"] = true
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *portGroupsMock) register() {
	mux.HandleFunc(portGroupsURI, func(w http.ResponseWriter, r *http.Request) {
		if m.failMethods[r.Method] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if len(m.groups) == 0 {
				w.WriteHeader(http.StatusNotFound)
				_, _ = fmt.Fprint(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"invalid-value","error-message":"uri keypath not found"}]}}`)
				return
			}
			names := make([]string, 0, len(m.groups))
			for name := range m.groups {
				names = append(names, name)
			}
			sort.Strings(names)
			entries := make([]string, 0, len(names))
			for _, name := range names {
				g := m.groups[name]
				entries = append(entries, fmt.Sprintf(`{"portgroup_name":%q,"config":{"name":%q,"mode":%q,"f5-ddm:ddm":{"ddm-poll-frequency":%d}}}`, name, name, g.mode, g.ddm))
			}
			w.Header().Set("Content-Type", "application/yang-data+json")
			_, _ = fmt.Fprintf(w, `{"f5-portgroup:portgroups":{"portgroup":[%s]}}`, strings.Join(entries, ","))
		case http.MethodPatch:
			var payload struct {
				PortGroups struct {
					PortGroup []portGroupWrite `json:"portgroup"`
				} `json:"f5-portgroup:portgroups"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.PortGroups.PortGroup) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			m.write(w, payload.PortGroups.PortGroup, false)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc(portGroupsURI+"/", func(w http.ResponseWriter, r *http.Request) {
		if m.failMethods[r.Method] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, portGroupsURI+"/portgroup=")
		name := strings.SplitN(rest, "/", 2)[0]
		switch {
		case r.Method == http.MethodPatch && strings.HasSuffix(rest, "/config"):
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Config struct {
					Mode string `json:"mode"`
				} `json:"f5-portgroup:config"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			wr := portGroupWrite{Name: name}
			wr.Config.Mode = payload.Config.Mode
			m.write(w, []portGroupWrite{wr}, true)
		case r.Method == http.MethodDelete && strings.HasSuffix(rest, "ddm-poll-frequency"):
			m.ddmDeletes = append(m.ddmDeletes, name)
			if g, ok := m.groups[name]; ok {
				g.ddm = 30
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func setupPortGroupsUnit(t *testing.T) *portGroupsMock {
	t.Helper()
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newPortGroupsMock()
	m.register()
	return m
}

func portGroupsConfig(entries string) string {
	return fmt.Sprintf(`
resource "f5os_portgroups" "test" {
  portgroups = {
%s
  }
}
`, entries)
}

func pgEntry(name, mode string) string {
	return fmt.Sprintf("    %q = { mode = %q }\n", name, mode)
}

func pgEntryDDM(name, mode string, ddm int) string {
	return fmt.Sprintf("    %q = { mode = %q, ddm_poll_frequency = %d }\n", name, mode, ddm)
}

func checkMock(f func() error) tfresource.TestCheckFunc {
	return func(*terraform.State) error { return f() }
}

// TestUnitPortGroupsBatchedWritesSatisfyAdjacency reproduces the reported
// failure at the client level: changing one port group of an adjacent pair is
// rejected by the device, while changing both in one request is accepted and
// reboots the device once.
func TestUnitPortGroupsBatchedWritesSatisfyAdjacency(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}

	err = client.SetPortGroupConfig("1", &f5ossdk.PortGroupConfig{Name: "1", Mode: "MODE_4x25GB"})
	if err == nil || !strings.Contains(err.Error(), "Homogeneous portgroup mode is required") {
		t.Fatalf("one port group of an adjacent pair must be rejected, got %v", err)
	}
	if m.groups["1"].mode != "MODE_100GB" || m.reboots != 0 {
		t.Fatalf("a rejected request must change nothing (mode=%s reboots=%d)", m.groups["1"].mode, m.reboots)
	}

	err = client.SetPortGroupsConfig([]f5ossdk.PortGroupConfig{
		{Name: "1", Mode: "MODE_4x25GB"},
		{Name: "2", Mode: "MODE_4x25GB"},
	})
	if err != nil {
		t.Fatalf("batched change of both ports must be accepted: %v", err)
	}
	if m.groups["1"].mode != "MODE_4x25GB" || m.groups["2"].mode != "MODE_4x25GB" {
		t.Errorf("modes after batch: 1=%s 2=%s", m.groups["1"].mode, m.groups["2"].mode)
	}
	if len(m.batches) != 1 || m.reboots != 1 {
		t.Errorf("batches=%v reboots=%d, want one batch and one reboot", m.batches, m.reboots)
	}

	if err := client.SetPortGroupsConfig(nil); err != nil || len(m.batches) != 1 {
		t.Errorf("an empty batch must send nothing (err=%v batches=%v)", err, m.batches)
	}
}

// TestUnitPortGroupsLifecycle runs the resource through create, a change to
// both adjacent pairs at once, a DDM-only change, a no-op apply, import, and
// destroy, checking the (mock) device each time.
func TestUnitPortGroupsLifecycle(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	modes := func(want map[string]string) tfresource.TestCheckFunc {
		return checkMock(func() error {
			for name, mode := range want {
				if got := m.groups[name].mode; got != mode {
					return fmt.Errorf("device port group %s mode = %s, want %s", name, got, mode)
				}
			}
			return nil
		})
	}
	counts := func(batches, reboots int) tfresource.TestCheckFunc {
		return checkMock(func() error {
			if len(m.batches) != batches || m.reboots != reboots {
				return fmt.Errorf("batches=%d reboots=%d, want %d and %d (%v)", len(m.batches), m.reboots, batches, reboots, m.batches)
			}
			if len(m.singles) != 0 {
				return fmt.Errorf("per-port writes were used: %v", m.singles)
			}
			return nil
		})
	}

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: checkMock(func() error {
			// Destroy resets DDM only; modes persist in hardware.
			sort.Strings(m.ddmDeletes)
			if got := strings.Join(m.ddmDeletes, ","); got != "1,10,11,2" {
				return fmt.Errorf("DDM cleared for %q, want 1,10,11,2", got)
			}
			if m.groups["1"].mode != "MODE_100GB" || m.groups["10"].mode != "MODE_4x25GB" || m.reboots != 2 {
				return fmt.Errorf("destroy must not change modes or reboot (1=%s 10=%s reboots=%d)", m.groups["1"].mode, m.groups["10"].mode, m.reboots)
			}
			return nil
		}),
		Steps: []tfresource.TestStep{
			{
				// The reported scenario: an adjacent pair changed together.
				Config: portGroupsConfig(pgEntry("1", "MODE_4x25GB") + pgEntry("2", "MODE_4x25GB")),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "id", "portgroups"),
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups.%", "2"),
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups.1.mode", "MODE_4x25GB"),
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups.2.mode", "MODE_4x25GB"),
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups.1.ddm_poll_frequency", "30"),
					modes(map[string]string{"1": "MODE_4x25GB", "2": "MODE_4x25GB", "10": "MODE_100GB"}),
					counts(1, 1),
				),
			},
			{
				// Both pairs in one apply: one more request and one more reboot.
				Config: portGroupsConfig(
					pgEntry("1", "MODE_100GB") + pgEntry("2", "MODE_100GB") +
						pgEntry("10", "MODE_4x25GB") + pgEntry("11", "MODE_4x25GB")),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups.%", "4"),
					modes(map[string]string{"1": "MODE_100GB", "2": "MODE_100GB", "10": "MODE_4x25GB", "11": "MODE_4x25GB"}),
					counts(2, 2),
				),
			},
			{
				// DDM only: written, but no reboot.
				Config: portGroupsConfig(
					pgEntryDDM("1", "MODE_100GB", 45) + pgEntry("2", "MODE_100GB") +
						pgEntry("10", "MODE_4x25GB") + pgEntry("11", "MODE_4x25GB")),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups.1.ddm_poll_frequency", "45"),
					checkMock(func() error {
						if m.groups["1"].ddm != 45 {
							return fmt.Errorf("device ddm = %d, want 45", m.groups["1"].ddm)
						}
						return nil
					}),
					counts(3, 2),
				),
			},
			{
				// Nothing changed: nothing is written and nothing reboots.
				Config: portGroupsConfig(
					pgEntryDDM("1", "MODE_100GB", 45) + pgEntry("2", "MODE_100GB") +
						pgEntry("10", "MODE_4x25GB") + pgEntry("11", "MODE_4x25GB")),
				Check: counts(3, 2),
			},
			{
				// Import takes every port group on the device.
				ResourceName:  "f5os_portgroups.test",
				ImportState:   true,
				ImportStateId: "portgroups",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported state, got %d", len(states))
					}
					attrs := states[0].Attributes
					if attrs["portgroups.%"] != "5" || attrs["portgroups.3.mode"] != "MODE_25GB" || attrs["portgroups.10.mode"] != "MODE_4x25GB" {
						return fmt.Errorf("unexpected imported attributes: %v", attrs)
					}
					return nil
				},
			},
		},
	})
}

// TestUnitPortGroupsRejectedChangeExplainsAdjacency verifies that changing only
// one port group of an adjacent pair fails with guidance, and that the device
// is left untouched.
func TestUnitPortGroupsRejectedChangeExplainsAdjacency(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: portGroupsConfig(pgEntry("1", "MODE_4x25GB")),
				ExpectError: regexp.MustCompile(
					`(?s)Homogeneous\s+portgroup\s+mode\s+is\s+required.*Adjacent\s+port\s+groups\s+must\s+use\s+the\s+same\s+mode`),
			},
		},
	})
	if m.groups["1"].mode != "MODE_100GB" || m.reboots != 0 {
		t.Errorf("a rejected change must not alter the device (mode=%s reboots=%d)", m.groups["1"].mode, m.reboots)
	}
}

// TestUnitPortGroupsDriftIsCorrected verifies that a mode changed on the device
// shows up as drift and a single batch restores it.
func TestUnitPortGroupsDriftIsCorrected(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	cfg := portGroupsConfig(pgEntry("3", "MODE_25GB") + pgEntry("1", "MODE_100GB") + pgEntry("2", "MODE_100GB"))
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: cfg},
			{
				PreConfig:          func() { m.groups["3"].mode = "MODE_10GB" },
				Config:             cfg,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: cfg,
				Check: checkMock(func() error {
					if got := m.groups["3"].mode; got != "MODE_25GB" {
						return fmt.Errorf("port group 3 mode = %s, want it restored to MODE_25GB", got)
					}
					return nil
				}),
			},
		},
	})
}

// TestUnitPortGroupsInvalidInput verifies configuration errors are caught
// before anything is sent to the device.
func TestUnitPortGroupsInvalidInput(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      portGroupsConfig(""),
				ExpectError: regexp.MustCompile(`No port groups configured`),
			},
			{
				Config:      portGroupsConfig(pgEntry("1", "MODE_BOGUS")),
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value Match.*MODE_100GB`),
			},
			{
				Config:      portGroupsConfig(pgEntry("", "MODE_100GB")),
				ExpectError: regexp.MustCompile(`Invalid port group name`),
			},
			{
				Config:      portGroupsConfig(pgEntryDDM("1", "MODE_100GB", -1)),
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value`),
			},
			{
				Config:      portGroupsConfig(pgEntry("99", "MODE_100GB")),
				ExpectError: regexp.MustCompile(`(?s)Unknown\s+port\s+group.*99.*Available\s+port\s+groups:\s+1,\s+10,\s+11,\s+2,\s+3`),
			},
		},
	})
	if len(m.batches)+len(m.singles) != 0 || m.reboots != 0 {
		t.Errorf("invalid input must not write to the device (batches=%v singles=%v)", m.batches, m.singles)
	}
}

// TestUnitPortGroupsDeviceWithoutPortGroups verifies the clear error for a
// device that has no hardware port groups.
func TestUnitPortGroupsDeviceWithoutPortGroups(t *testing.T) {
	m := setupPortGroupsUnit(t)
	m.groups = map[string]*mockPortGroup{}
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      portGroupsConfig(pgEntry("1", "MODE_100GB")),
				ExpectError: regexp.MustCompile(`No port groups on this device`),
			},
		},
	})
}

// TestUnitPortGroupsAPIErrors verifies a failing device call is reported at
// every stage rather than swallowed.
func TestUnitPortGroupsAPIErrors(t *testing.T) {
	cfg := portGroupsConfig(pgEntry("3", "MODE_25GB"))
	changed := portGroupsConfig(pgEntry("3", "MODE_10GB"))
	set := func(m *portGroupsMock, method string, on bool) func() {
		return func() { m.failMethods[method] = on }
	}
	cases := []struct {
		name  string
		steps func(m *portGroupsMock) []tfresource.TestStep
	}{
		{
			name: "read before create fails",
			steps: func(m *portGroupsMock) []tfresource.TestStep {
				m.failMethods["GET"] = true
				return []tfresource.TestStep{{Config: cfg, ExpectError: regexp.MustCompile(`Unable to read port groups`)}}
			},
		},
		{
			name: "write fails",
			steps: func(m *portGroupsMock) []tfresource.TestStep {
				m.failMethods["PATCH"] = true
				return []tfresource.TestStep{{Config: changed, ExpectError: regexp.MustCompile(`Unable to configure port groups`)}}
			},
		},
		{
			name: "update write fails",
			steps: func(m *portGroupsMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: cfg},
					{PreConfig: set(m, "PATCH", true), Config: changed, ExpectError: regexp.MustCompile(`Unable to configure port groups`)},
					{PreConfig: set(m, "PATCH", false), Config: cfg},
				}
			},
		},
		{
			name: "refresh read fails",
			steps: func(m *portGroupsMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: cfg},
					{PreConfig: set(m, "GET", true), Config: cfg, PlanOnly: true, ExpectError: regexp.MustCompile(`Unable to read port groups`)},
					{PreConfig: set(m, "GET", false), Config: cfg},
				}
			},
		},
		{
			name: "DDM clear failure on destroy is only a warning",
			steps: func(m *portGroupsMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: cfg},
					{PreConfig: set(m, "DELETE", true), Config: cfg, Destroy: true},
				}
			},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			m := setupPortGroupsUnit(t)
			defer teardown()
			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    tc.steps(m),
			})
		})
	}
}

// TestUnitPortGroupsReadBackFailsAfterWrite covers a successful write followed
// by a failing read of the result.
func TestUnitPortGroupsReadBackFailsAfterWrite(t *testing.T) {
	m := setupPortGroupsUnit(t)
	m.breakReadsAfterWrite = true
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      portGroupsConfig(pgEntry("3", "MODE_10GB")),
				ExpectError: regexp.MustCompile(`Unable to read port groups after applying`),
			},
		},
	})
}

// TestUnitPortGroupsRejectsVelosController verifies the platform guard.
func TestUnitPortGroupsRejectsVelosController(t *testing.T) {
	r := &PortGroupsResource{client: &f5ossdk.F5os{PlatformType: "Velos Controller"}}
	plan := PortGroupsResourceModel{}
	value, diags := types.MapValueFrom(context.Background(), portGroupEntryType, map[string]portGroupEntryModel{
		"1": {Mode: types.StringValue("MODE_100GB"), DDMPollFrequency: types.Int64Null()},
	})
	if diags.HasError() {
		t.Fatalf("failed to build plan: %v", diags)
	}
	plan.PortGroups = value

	var got diag.Diagnostics
	r.apply(context.Background(), &plan, &got)
	if !got.HasError() || !strings.Contains(got.Errors()[0].Detail(), "only on rSeries") {
		t.Errorf("expected the rSeries-only error, got %v", got)
	}
}

// TestUnitGetPortGroupsParsing covers the response shapes the client accepts.
func TestUnitGetPortGroupsParsing(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}
	got, err := client.GetPortGroups()
	if err != nil || len(got) != 5 {
		t.Fatalf("GetPortGroups = %d groups, %v", len(got), err)
	}
	if g := got["3"]; g.Mode != "MODE_25GB" || g.DDM == nil || g.DDM.PollFrequency == nil || *g.DDM.PollFrequency != 30 {
		t.Errorf("port group 3 = %+v", g)
	}

	m.groups = map[string]*mockPortGroup{}
	if got, err := client.GetPortGroups(); err != nil || len(got) != 0 {
		t.Errorf("a device without port groups must give an empty map, got %v, %v", got, err)
	}

	m.failMethods["GET"] = true
	if _, err := client.GetPortGroups(); err == nil || !strings.Contains(err.Error(), "GET port groups failed") {
		t.Errorf("GET failure = %v", err)
	}
}

func TestUnitPortGroupResponseParsing(t *testing.T) {
	testAccPreUnitCheck(t)
	defer teardown()
	setupMockPlatformVersion(mux, "2.0.0")

	var singleResponse, collectionResponse string
	mux.HandleFunc(portGroupsURI+"/portgroup=1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, singleResponse)
	})
	mux.HandleFunc(portGroupsURI, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, collectionResponse)
	})

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}
	tests := []struct {
		name    string
		entry   string
		wantDDM int64
		hasDDM  bool
	}{
		{
			name:    "prefixed container and leaf",
			entry:   `"config":{"name":"1","mode":"MODE_100GB","f5-ddm:ddm":{"f5-ddm:ddm-poll-frequency":31}}`,
			wantDDM: 31, hasDDM: true,
		},
		{
			name:    "prefixed container and unprefixed leaf",
			entry:   `"config":{"name":"1","mode":"MODE_100GB","f5-ddm:ddm":{"ddm-poll-frequency":32}}`,
			wantDDM: 32, hasDDM: true,
		},
		{
			name:    "unprefixed container and prefixed leaf",
			entry:   `"config":{"name":"1","mode":"MODE_100GB","ddm":{"f5-ddm:ddm-poll-frequency":33}}`,
			wantDDM: 33, hasDDM: true,
		},
		{
			name:    "unprefixed container and leaf",
			entry:   `"config":{"name":"1","mode":"MODE_100GB","ddm":{"ddm-poll-frequency":34}}`,
			wantDDM: 34, hasDDM: true,
		},
		{
			name:    "nested DDM config",
			entry:   `"config":{"name":"1","mode":"MODE_100GB","ddm":{"config":{"poll-frequency":35}}}`,
			wantDDM: 35, hasDDM: true,
		},
		{
			name:    "DDM outside config",
			entry:   `"config":{"name":"1","mode":"MODE_100GB"},"f5-ddm:ddm":{"ddm-poll-frequency":36}`,
			wantDDM: 36, hasDDM: true,
		},
		{
			name:  "no DDM or config name",
			entry: `"config":{"mode":"MODE_100GB"}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entry := `{"portgroup_name":"1",` + tc.entry + `}`
			singleResponse = `{"f5-portgroup:portgroup":[` + entry + `]}`
			collectionResponse = `{"f5-portgroup:portgroups":{"portgroup":[` + entry + `,{"portgroup_name":"2","config":{"name":"2","mode":"MODE_25GB","ddm":{"ddm-poll-frequency":77}}}]}}`

			single, err := client.GetPortGroup("1")
			if err != nil {
				t.Fatalf("GetPortGroup failed: %v", err)
			}
			collection, err := client.GetPortGroups()
			if err != nil {
				t.Fatalf("GetPortGroups failed: %v", err)
			}
			for label, cfg := range map[string]f5ossdk.PortGroupConfig{"single": *single, "collection": collection["1"]} {
				if cfg.Mode != "MODE_100GB" {
					t.Errorf("%s mode = %q, want MODE_100GB", label, cfg.Mode)
				}
				hasDDM := cfg.DDM != nil && cfg.DDM.PollFrequency != nil
				if hasDDM != tc.hasDDM || hasDDM && *cfg.DDM.PollFrequency != tc.wantDDM {
					t.Errorf("%s DDM = %+v, want present=%t value=%d", label, cfg.DDM, tc.hasDDM, tc.wantDDM)
				}
			}
			if len(collection) != 2 || collection["1"].Name != "1" ||
				collection["2"].DDM == nil || collection["2"].DDM.PollFrequency == nil || *collection["2"].DDM.PollFrequency != 77 {
				t.Errorf("unexpected collection: %+v", collection)
			}

			singleResponse = collectionResponse
			if cfg, err := client.GetPortGroup("1"); err != nil || cfg.Mode != "MODE_100GB" {
				t.Errorf("GetPortGroup collection response = %+v, %v", cfg, err)
			}
		})
	}

	singleResponse = `{"f5-portgroup:portgroup":[{"portgroup_name":"1","config":{"mode":42}}]}`
	collectionResponse = `{"f5-portgroup:portgroups":{"portgroup":[{"portgroup_name":"1","config":{"mode":42}}]}}`
	if _, err := client.GetPortGroup("1"); err == nil {
		t.Error("GetPortGroup accepted an invalid mode")
	}
	if _, err := client.GetPortGroups(); err == nil {
		t.Error("GetPortGroups accepted an invalid mode")
	}
}

func TestUnitRestorePortGroupsDDM(t *testing.T) {
	m := setupPortGroupsUnit(t)
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}
	m.groups["1"].ddm = 45
	m.groups["3"].ddm = 60
	m.groups["10"].ddm = 90
	before, err := client.GetPortGroups()
	if err != nil {
		t.Fatalf("failed to snapshot port groups: %v", err)
	}

	// Simulate destroy after import, including groups outside the original config.
	for _, group := range m.groups {
		group.ddm = 30
	}
	m.groups["3"].mode = "MODE_10GB"
	if err := restorePortGroupsDDM(client, before); err != nil {
		t.Fatalf("failed to restore DDM: %v", err)
	}
	for name, want := range map[string]int64{"1": 45, "2": 30, "3": 60, "10": 90, "11": 30} {
		if got := m.groups[name].ddm; got != want {
			t.Errorf("port group %s DDM = %d, want %d", name, got, want)
		}
	}
	if m.groups["3"].mode != "MODE_10GB" || m.reboots != 0 {
		t.Errorf("cleanup changed a mode or rebooted: mode=%s reboots=%d", m.groups["3"].mode, m.reboots)
	}
	if len(m.batches) != 1 || strings.Join(m.batches[0], ",") != "1,10,3" {
		t.Errorf("cleanup batches = %v, want only changed groups 1,10,3", m.batches)
	}
}

func TestUnitRestorePortGroupsDDMFailures(t *testing.T) {
	tests := []struct {
		name    string
		setUp   func(*portGroupsMock, map[string]f5ossdk.PortGroupConfig)
		wantErr string
	}{
		{
			name: "missing snapshot DDM",
			setUp: func(_ *portGroupsMock, before map[string]f5ossdk.PortGroupConfig) {
				cfg := before["3"]
				cfg.DDM = nil
				before["3"] = cfg
			},
			wantErr: `port group "3" has no recorded DDM poll frequency`,
		},
		{
			name: "missing group",
			setUp: func(m *portGroupsMock, _ map[string]f5ossdk.PortGroupConfig) {
				delete(m.groups, "3")
			},
			wantErr: `port group "3" is missing`,
		},
		{
			name: "read failure",
			setUp: func(m *portGroupsMock, _ map[string]f5ossdk.PortGroupConfig) {
				m.failMethods["GET"] = true
			},
			wantErr: "read port groups",
		},
		{
			name: "write failure",
			setUp: func(m *portGroupsMock, _ map[string]f5ossdk.PortGroupConfig) {
				m.groups["3"].ddm = 60
				m.failMethods["PATCH"] = true
			},
			wantErr: "restore DDM",
		},
		{
			name: "verification read failure",
			setUp: func(m *portGroupsMock, _ map[string]f5ossdk.PortGroupConfig) {
				m.groups["3"].ddm = 60
				m.breakReadsAfterWrite = true
			},
			wantErr: "verify DDM",
		},
		{
			name: "device ignores DDM write",
			setUp: func(m *portGroupsMock, _ map[string]f5ossdk.PortGroupConfig) {
				m.groups["3"].ddm = 60
				m.ignoreDDMWrites = true
			},
			wantErr: `port group "3" DDM poll frequency was not restored to 30`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := setupPortGroupsUnit(t)
			defer teardown()
			client, err := newTestClientFromEnv()
			if err != nil {
				t.Fatalf("failed to create client: %v", err)
			}
			before, err := client.GetPortGroups()
			if err != nil {
				t.Fatalf("failed to snapshot port groups: %v", err)
			}
			tc.setUp(m, before)
			if err := restorePortGroupsDDM(client, before); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("restore error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func restorePortGroupsDDM(client *f5ossdk.F5os, before map[string]f5ossdk.PortGroupConfig) error {
	after, err := client.GetPortGroups()
	if err != nil {
		return fmt.Errorf("read port groups for cleanup: %w", err)
	}

	names := make([]string, 0, len(before))
	for name := range before {
		names = append(names, name)
	}
	sort.Strings(names)

	var restore []f5ossdk.PortGroupConfig
	var problems []error
	var verifiable []string
	for _, name := range names {
		orig := before[name]
		if orig.DDM == nil || orig.DDM.PollFrequency == nil {
			problems = append(problems, fmt.Errorf("port group %q has no recorded DDM poll frequency", name))
			continue
		}
		cur, ok := after[name]
		if !ok {
			problems = append(problems, fmt.Errorf("port group %q is missing during cleanup", name))
			continue
		}
		verifiable = append(verifiable, name)
		if cur.DDM != nil && cur.DDM.PollFrequency != nil && *cur.DDM.PollFrequency == *orig.DDM.PollFrequency {
			continue
		}
		if cur.Mode == "" {
			problems = append(problems, fmt.Errorf("port group %q has no current mode for DDM restoration", name))
			continue
		}
		restore = append(restore, f5ossdk.PortGroupConfig{Name: name, Mode: cur.Mode, DDM: orig.DDM})
	}
	if len(restore) > 0 {
		if err := client.SetPortGroupsConfig(restore); err != nil {
			return errors.Join(append(problems, fmt.Errorf("restore DDM poll frequencies: %w", err))...)
		}
		after, err = client.GetPortGroups()
		if err != nil {
			return errors.Join(append(problems, fmt.Errorf("verify DDM poll frequencies: %w", err))...)
		}
		for _, name := range verifiable {
			orig := before[name]
			cur, ok := after[name]
			if !ok || cur.DDM == nil || cur.DDM.PollFrequency == nil || *cur.DDM.PollFrequency != *orig.DDM.PollFrequency {
				problems = append(problems, fmt.Errorf("port group %q DDM poll frequency was not restored to %d", name, *orig.DDM.PollFrequency))
			}
		}
	}
	return errors.Join(problems...)
}

// ---------------------------------------------------------------------------
// Acceptance tests (real device)
// ---------------------------------------------------------------------------

// TestAccPortGroupsMatchingDevice exercises f5os_portgroups against a real
// appliance WITHOUT changing any port group mode: it is configured with the
// modes the device already has, so create does not write or reboot. It verifies
// read, import, state against the device, and destroy, which resets DDM.
//
// Safety: import can put every port group in state, so every DDM poll frequency
// is recorded and restored in t.Cleanup. Changing a mode (which reboots the
// appliance) is deliberately not done here.
func TestAccPortGroupsMatchingDevice(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	before, err := client.GetPortGroups()
	if err != nil {
		t.Skipf("Cannot read port groups: %v", err)
	}
	if len(before) == 0 {
		t.Skip("Skipping: the device has no port groups")
	}
	for name, cfg := range before {
		if cfg.DDM == nil || cfg.DDM.PollFrequency == nil {
			t.Skipf("Skipping: port group %q has no DDM poll frequency to restore safely", name)
		}
	}

	names := make([]string, 0, len(before))
	for name := range before {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > 2 {
		names = names[:2]
	}

	t.Cleanup(func() {
		c, err := newTestClientFromEnv()
		if err != nil {
			t.Errorf("Cleanup failed to create client: %v", err)
			return
		}
		if err := restorePortGroupsDDM(c, before); err != nil {
			t.Errorf("Cleanup failed to restore DDM poll frequencies: %v", err)
		}
	})

	var entries strings.Builder
	for _, name := range names {
		entries.WriteString(pgEntry(name, before[name].Mode))
	}

	modesUnchanged := func(*terraform.State) error {
		after, err := client.GetPortGroups()
		if err != nil {
			return err
		}
		for name, orig := range before {
			if after[name].Mode != orig.Mode {
				return fmt.Errorf("port group %s mode changed from %s to %s", name, orig.Mode, after[name].Mode)
			}
		}
		return nil
	}

	checks := []tfresource.TestCheckFunc{modesUnchanged}
	for _, name := range names {
		checks = append(checks, tfresource.TestCheckResourceAttr("f5os_portgroups.test", "portgroups."+name+".mode", before[name].Mode))
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             modesUnchanged,
		Steps: []tfresource.TestStep{
			{
				Config: portGroupsConfig(entries.String()),
				Check:  tfresource.ComposeAggregateTestCheckFunc(checks...),
			},
			{
				ResourceName:  "f5os_portgroups.test",
				ImportState:   true,
				ImportStateId: "portgroups",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported state, got %d", len(states))
					}
					attrs := states[0].Attributes
					if attrs["portgroups.%"] != fmt.Sprint(len(before)) {
						return fmt.Errorf("imported %s port groups, device has %d", attrs["portgroups.%"], len(before))
					}
					for name, orig := range before {
						if attrs["portgroups."+name+".mode"] != orig.Mode {
							return fmt.Errorf("imported port group %s mode = %q, device has %q", name, attrs["portgroups."+name+".mode"], orig.Mode)
						}
					}
					return nil
				},
			},
		},
	})
}
