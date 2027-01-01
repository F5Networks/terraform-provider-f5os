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

	"github.com/hashicorp/terraform-plugin-framework/resource"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	f5os "gitswarm.f5net.com/terraform-providers/f5osclient"
)

const serverGroupsURI = "/restconf/data/openconfig-system:system/aaa/server-groups"

type mockServerGroup struct {
	groupType string // identityref as stored on the device, "" for none
	servers   int
}

// serverGroupMock is an in-memory F5OS server-groups endpoint that follows the
// behavior observed on a real device: POST of an existing name is a 409, a
// missing group is a 404, PATCH changes the type, DELETE removes the group.
type serverGroupMock struct {
	groups   map[string]*mockServerGroup
	requests []string
	// fail makes every request with that HTTP method return 500.
	fail map[string]bool
	// ignoreCreate accepts a POST without storing the group.
	ignoreCreate bool
	// body, when set, is returned verbatim for every GET of a group.
	body string
	// getCount counts GETs of a single group since the last reset. After GET
	// number vanishAtGet the group is removed (once it has been answered), and
	// every GET from number failAtGet on answers 500 (a single failure would be
	// absorbed by the client's retries). Zero disables each.
	getCount, vanishAtGet, failAtGet int
}

// onGets arms the GET-count triggers from the next GET on.
func (m *serverGroupMock) onGets(vanishAtGet, failAtGet int) func() {
	return func() {
		m.getCount, m.vanishAtGet, m.failAtGet = 0, vanishAtGet, failAtGet
	}
}

func newServerGroupMock() *serverGroupMock {
	return &serverGroupMock{groups: map[string]*mockServerGroup{}, fail: map[string]bool{}}
}

func (m *serverGroupMock) register() {
	notFound := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"invalid-value","error-message":"uri keypath not found"}]}}`)
	}
	decodeGroup := func(r *http.Request) (name, groupType string, ok bool) {
		var payload struct {
			Groups []struct {
				Name   string `json:"name"`
				Config struct {
					Type string `json:"type"`
				} `json:"config"`
			} `json:"openconfig-system:server-group"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Groups) != 1 {
			return "", "", false
		}
		return payload.Groups[0].Name, payload.Groups[0].Config.Type, true
	}

	mux.HandleFunc(serverGroupsURI, func(w http.ResponseWriter, r *http.Request) {
		m.requests = append(m.requests, r.Method+" collection")
		if m.fail[r.Method] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name, groupType, ok := decodeGroup(r)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, exists := m.groups[name]; exists {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if !m.ignoreCreate {
			m.groups[name] = &mockServerGroup{groupType: groupType}
		}
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc(serverGroupsURI+"/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, serverGroupsURI+"/server-group=")
		m.requests = append(m.requests, r.Method+" "+name)
		if m.fail[r.Method] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		group, exists := m.groups[name]
		switch r.Method {
		case http.MethodGet:
			m.getCount++
			if m.failAtGet != 0 && m.getCount >= m.failAtGet {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if m.vanishAtGet != 0 && m.getCount == m.vanishAtGet {
				defer delete(m.groups, name)
			}
			if m.body != "" {
				_, _ = fmt.Fprint(w, m.body)
				return
			}
			if !exists {
				notFound(w)
				return
			}
			servers := make([]string, group.servers)
			for i := range servers {
				servers[i] = fmt.Sprintf(`{"address":"192.0.2.%d"}`, i+1)
			}
			cfg := fmt.Sprintf(`"name":%q`, name)
			if group.groupType != "" {
				cfg += fmt.Sprintf(`,"type":%q`, group.groupType)
			}
			serversJSON := ""
			if group.servers > 0 {
				serversJSON = fmt.Sprintf(`,"servers":{"server":[%s]}`, strings.Join(servers, ","))
			}
			w.Header().Set("Content-Type", "application/yang-data+json")
			_, _ = fmt.Fprintf(w, `{"openconfig-system:server-group":[{"name":%q,"config":{%s}%s}]}`, name, cfg, serversJSON)
		case http.MethodPatch:
			if !exists {
				notFound(w)
				return
			}
			if _, groupType, ok := decodeGroup(r); ok {
				group.groupType = groupType
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			delete(m.groups, name)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func serverGroupConfig(name, groupType string) string {
	return fmt.Sprintf(`
resource "f5os_server_group" "test" {
  name = %q
  type = %q
}
`, name, groupType)
}

func setupServerGroupUnit(t *testing.T) *serverGroupMock {
	t.Helper()
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newServerGroupMock()
	m.register()
	return m
}

// TestUnitServerGroupLifecycle creates a group, changes its type, imports it,
// and destroys it, checking the (mock) device at every step.
func TestUnitServerGroupLifecycle(t *testing.T) {
	m := setupServerGroupUnit(t)
	defer teardown()

	deviceType := func(want string) tfresource.TestCheckFunc {
		return func(*terraform.State) error {
			g, ok := m.groups["ldap-group"]
			if !ok {
				return fmt.Errorf("group missing on device")
			}
			if g.groupType != want {
				return fmt.Errorf("device type = %q, want %q", g.groupType, want)
			}
			return nil
		}
	}

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if _, still := m.groups["ldap-group"]; still {
				return fmt.Errorf("group still on device after destroy")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: serverGroupConfig("ldap-group", "LDAP"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_server_group.test", "id", "ldap-group"),
					tfresource.TestCheckResourceAttr("f5os_server_group.test", "type", "LDAP"),
					deviceType(f5os.ServerGroupTypeLDAP),
				),
			},
			{
				Config: serverGroupConfig("ldap-group", "RADIUS"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_server_group.test", "type", "RADIUS"),
					deviceType(f5os.ServerGroupTypeRADIUS),
				),
			},
			{
				Config: serverGroupConfig("ldap-group", "TACACS"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_server_group.test", "type", "TACACS"),
					deviceType(f5os.ServerGroupTypeTACACS),
				),
			},
			{
				ResourceName:      "f5os_server_group.test",
				ImportState:       true,
				ImportStateId:     "ldap-group",
				ImportStateVerify: true,
			},
		},
	})
}

// TestUnitServerGroupCreateRejectsExisting verifies that a group already on the
// device is never adopted silently.
func TestUnitServerGroupCreateRejectsExisting(t *testing.T) {
	m := setupServerGroupUnit(t)
	m.groups["taken"] = &mockServerGroup{groupType: f5os.ServerGroupTypeLDAP, servers: 1}
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      serverGroupConfig("taken", "LDAP"),
				ExpectError: regexp.MustCompile(`already on the device`),
			},
		},
	})
	for _, req := range m.requests {
		if strings.HasPrefix(req, "POST") || strings.HasPrefix(req, "PATCH") || strings.HasPrefix(req, "DELETE") {
			t.Errorf("existing group must not be written, got request %q", req)
		}
	}
}

// TestUnitServerGroupGuardsRefuseWhenServersExist verifies that changing the
// type or deleting a group that still has servers is refused, because the
// device would convert or delete those servers.
func TestUnitServerGroupGuardsRefuseWhenServersExist(t *testing.T) {
	m := setupServerGroupUnit(t)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if _, still := m.groups["guarded"]; still {
				return fmt.Errorf("group still on device after final destroy")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{Config: serverGroupConfig("guarded", "LDAP")},
			{
				PreConfig: func() { m.groups["guarded"].servers = 2 },
				Config:    serverGroupConfig("guarded", "RADIUS"),
				ExpectError: regexp.MustCompile(
					`(?s)Cannot change the type of a server group that has servers.*has 2 server`),
			},
			{
				Config:      serverGroupConfig("guarded", "LDAP"),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Cannot delete a server group that has servers.*still has 2 server`),
			},
			{
				// Servers removed: the guarded operations work again.
				PreConfig: func() { m.groups["guarded"].servers = 0 },
				Config:    serverGroupConfig("guarded", "RADIUS"),
				Check: func(*terraform.State) error {
					if got := m.groups["guarded"].groupType; got != f5os.ServerGroupTypeRADIUS {
						return fmt.Errorf("device type = %q, want RADIUS", got)
					}
					return nil
				},
			},
		},
	})
}

// TestUnitServerGroupRemovedOutOfBand verifies that a group deleted on the
// device shows up as a planned re-create rather than an error.
func TestUnitServerGroupRemovedOutOfBand(t *testing.T) {
	m := setupServerGroupUnit(t)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: serverGroupConfig("vanishing", "LDAP")},
			{
				PreConfig:          func() { delete(m.groups, "vanishing") },
				Config:             serverGroupConfig("vanishing", "LDAP"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				// Apply recreates it.
				Config: serverGroupConfig("vanishing", "LDAP"),
				Check: func(*terraform.State) error {
					if _, ok := m.groups["vanishing"]; !ok {
						return fmt.Errorf("group was not recreated")
					}
					return nil
				},
			},
		},
	})
}

// TestUnitServerGroupTypeChangedOutOfBand verifies that a type changed on the
// device (including removed entirely) is reported as drift and corrected.
func TestUnitServerGroupTypeChangedOutOfBand(t *testing.T) {
	m := setupServerGroupUnit(t)
	defer teardown()

	for _, drifted := range []string{f5os.ServerGroupTypeRADIUS, ""} {
		drifted := drifted
		t.Run("drifted to "+drifted, func(t *testing.T) {
			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{
					{Config: serverGroupConfig("drifty", "LDAP")},
					{
						PreConfig:          func() { m.groups["drifty"].groupType = drifted },
						Config:             serverGroupConfig("drifty", "LDAP"),
						PlanOnly:           true,
						ExpectNonEmptyPlan: true,
					},
					{
						Config: serverGroupConfig("drifty", "LDAP"),
						Check: func(*terraform.State) error {
							if got := m.groups["drifty"].groupType; got != f5os.ServerGroupTypeLDAP {
								return fmt.Errorf("device type = %q, want LDAP restored", got)
							}
							return nil
						},
					},
				},
			})
		})
	}
}

// TestUnitServerGroupInvalidType verifies that an unsupported type is rejected
// at plan time, before anything is sent to the device.
func TestUnitServerGroupInvalidType(t *testing.T) {
	m := setupServerGroupUnit(t)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      serverGroupConfig("bad-type", "SAML"),
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value Match.*LDAP.*RADIUS.*TACACS`),
			},
			{
				Config:      serverGroupConfig("", "LDAP"),
				ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value Length`),
			},
		},
	})
	for _, req := range m.requests {
		if strings.HasPrefix(req, "POST") {
			t.Errorf("nothing may be created for invalid input, got %q", req)
		}
	}
}

// TestUnitServerGroupAPIErrors verifies that a failing device call is reported
// with a clear error at every stage instead of being swallowed.
func TestUnitServerGroupAPIErrors(t *testing.T) {
	setFail := func(m *serverGroupMock, method string, on bool) func() {
		return func() { m.fail[method] = on }
	}
	cases := []struct {
		name  string
		steps func(m *serverGroupMock) []tfresource.TestStep
	}{
		{
			name: "create pre-check read fails",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				m.fail["GET"] = true
				return []tfresource.TestStep{{
					Config:      serverGroupConfig("err-create", "LDAP"),
					ExpectError: regexp.MustCompile(`Error checking for existing server group`),
				}}
			},
		},
		{
			name: "create POST fails",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				m.fail["POST"] = true
				return []tfresource.TestStep{{
					Config:      serverGroupConfig("err-create", "LDAP"),
					ExpectError: regexp.MustCompile(`Error creating server group`),
				}}
			},
		},
		{
			name: "create not visible on read back",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				m.ignoreCreate = true
				return []tfresource.TestStep{{
					Config:      serverGroupConfig("err-create", "LDAP"),
					ExpectError: regexp.MustCompile(`not found after apply`),
				}}
			},
		},
		{
			name: "refresh read fails",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-read", "LDAP")},
					{
						PreConfig:   setFail(m, "GET", true),
						Config:      serverGroupConfig("err-read", "LDAP"),
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(`Error reading server group`),
					},
					{PreConfig: setFail(m, "GET", false), Config: serverGroupConfig("err-read", "LDAP")},
				}
			},
		},
		{
			name: "update PATCH fails",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-update", "LDAP")},
					{
						PreConfig:   setFail(m, "PATCH", true),
						Config:      serverGroupConfig("err-update", "RADIUS"),
						ExpectError: regexp.MustCompile(`Error updating server group`),
					},
					{PreConfig: setFail(m, "PATCH", false), Config: serverGroupConfig("err-update", "LDAP")},
				}
			},
		},
		{
			name: "group vanishes between refresh and update",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-race", "LDAP")},
					{
						PreConfig:   m.onGets(1, 0),
						Config:      serverGroupConfig("err-race", "RADIUS"),
						ExpectError: regexp.MustCompile(`Server group not found`),
					},
					{PreConfig: m.onGets(0, 0), Config: serverGroupConfig("err-race", "LDAP")},
				}
			},
		},
		{
			name: "read fails between refresh and update",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-race", "LDAP")},
					{
						PreConfig:   m.onGets(0, 2),
						Config:      serverGroupConfig("err-race", "RADIUS"),
						ExpectError: regexp.MustCompile(`Error reading server group`),
					},
					{PreConfig: m.onGets(0, 0), Config: serverGroupConfig("err-race", "LDAP")},
				}
			},
		},
		{
			name: "group vanishes between refresh and delete",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-race", "LDAP")},
					{
						PreConfig: m.onGets(1, 0),
						Config:    serverGroupConfig("err-race", "LDAP"),
						Destroy:   true,
					},
				}
			},
		},
		{
			name: "read fails between refresh and delete",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-race", "LDAP")},
					{
						PreConfig:   m.onGets(0, 2),
						Config:      serverGroupConfig("err-race", "LDAP"),
						Destroy:     true,
						ExpectError: regexp.MustCompile(`Error reading server group`),
					},
					{PreConfig: m.onGets(0, 0), Config: serverGroupConfig("err-race", "LDAP")},
				}
			},
		},
		{
			name: "read back fails after create",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				m.onGets(0, 2)()
				return []tfresource.TestStep{{
					Config:      serverGroupConfig("err-create", "LDAP"),
					ExpectError: regexp.MustCompile(`Error reading back server group`),
				}}
			},
		},
		{
			name: "delete fails",
			steps: func(m *serverGroupMock) []tfresource.TestStep {
				return []tfresource.TestStep{
					{Config: serverGroupConfig("err-delete", "LDAP")},
					{
						PreConfig:   setFail(m, "DELETE", true),
						Config:      serverGroupConfig("err-delete", "LDAP"),
						Destroy:     true,
						ExpectError: regexp.MustCompile(`Error deleting server group`),
					},
					{PreConfig: setFail(m, "DELETE", false), Config: serverGroupConfig("err-delete", "LDAP")},
				}
			},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			m := setupServerGroupUnit(t)
			defer teardown()
			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    tc.steps(m),
			})
		})
	}
}

// TestUnitServerGroupConfigure covers the provider-data handling.
func TestUnitServerGroupConfigure(t *testing.T) {
	r := &ServerGroupResource{}

	var ok resource.ConfigureResponse
	r.Configure(context.Background(), resource.ConfigureRequest{}, &ok)
	if ok.Diagnostics.HasError() || r.client != nil {
		t.Errorf("nil provider data must be a no-op, got %v", ok.Diagnostics)
	}

	var bad resource.ConfigureResponse
	r.Configure(context.Background(), resource.ConfigureRequest{ProviderData: "not a client"}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Errorf("wrong provider data type must be an error")
	}
}

// TestUnitGetServerGroupClient covers the client's response handling: a group
// with servers and no type, a missing group, and a malformed body.
func TestUnitGetServerGroupClient(t *testing.T) {
	m := setupServerGroupUnit(t)
	m.groups["typeless"] = &mockServerGroup{servers: 3}
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}

	got, err := client.GetServerGroup("typeless")
	if err != nil || got == nil {
		t.Fatalf("GetServerGroup(typeless) = %v, %v", got, err)
	}
	if got.Name != "typeless" || got.Type != "" || got.ServerCount != 3 {
		t.Errorf("GetServerGroup(typeless) = %+v", got)
	}

	missing, err := client.GetServerGroup("nope")
	if err != nil || missing != nil {
		t.Errorf("GetServerGroup(nope) = %v, %v; want nil, nil", missing, err)
	}

	if name := f5os.ServerGroupTypeName("openconfig-aaa:RADIUS"); name != "RADIUS" {
		t.Errorf("ServerGroupTypeName = %q", name)
	}
	if name := f5os.ServerGroupTypeName("PLAIN"); name != "PLAIN" {
		t.Errorf("ServerGroupTypeName(no prefix) = %q", name)
	}
}

// TestUnitServerGroupClientEdgeCases covers client behavior the resource does
// not reach: a group written without a type, a type change, and bodies that are
// not a valid server group response.
func TestUnitServerGroupClientEdgeCases(t *testing.T) {
	m := setupServerGroupUnit(t)
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}

	if err := client.CreateServerGroup("no-type", ""); err != nil {
		t.Fatalf("CreateServerGroup without a type failed: %v", err)
	}
	if g := m.groups["no-type"]; g == nil || g.groupType != "" {
		t.Errorf("group written without a type = %+v", g)
	}
	if err := client.SetServerGroupType("no-type", f5os.ServerGroupTypeTACACS); err != nil {
		t.Fatalf("SetServerGroupType failed: %v", err)
	}
	if got := m.groups["no-type"].groupType; got != f5os.ServerGroupTypeTACACS {
		t.Errorf("type after SetServerGroupType = %q", got)
	}
	if err := client.DeleteServerGroup("no-type"); err != nil {
		t.Fatalf("DeleteServerGroup failed: %v", err)
	}
	if _, still := m.groups["no-type"]; still {
		t.Errorf("group still present after DeleteServerGroup")
	}

	m.fail["POST"], m.fail["PATCH"], m.fail["DELETE"] = true, true, true
	if err := client.CreateServerGroup("x", "LDAP"); err == nil || !strings.Contains(err.Error(), `POST server group "x" failed`) {
		t.Errorf("CreateServerGroup error = %v", err)
	}
	if err := client.SetServerGroupType("x", "LDAP"); err == nil || !strings.Contains(err.Error(), `PATCH server group "x" failed`) {
		t.Errorf("SetServerGroupType error = %v", err)
	}
	if err := client.DeleteServerGroup("x"); err == nil || !strings.Contains(err.Error(), `DELETE server group "x" failed`) {
		t.Errorf("DeleteServerGroup error = %v", err)
	}

	bodies := map[string]struct {
		body    string
		wantErr bool
	}{
		"not json":                {`not json`, true},
		"group entries malformed": {`{"openconfig-system:server-group":"nope"}`, true},
		"empty group list":        {`{"openconfig-system:server-group":[]}`, false},
		"unrelated object":        {`{"something-else":{}}`, false},
	}
	for name, tc := range bodies {
		m.body = tc.body
		group, err := client.GetServerGroup("any")
		if (err != nil) != tc.wantErr || group != nil {
			t.Errorf("%s: GetServerGroup = %v, %v (wantErr=%v)", name, group, err, tc.wantErr)
		}
	}
}

// ---------------------------------------------------------------------------
// Acceptance tests (real device)
// ---------------------------------------------------------------------------

func testAccServerGroupName() string {
	return "tfacc-sg-" + strings.ToLower(fmt.Sprintf("%x", os.Getpid()))
}

// testAccCheckServerGroupOnDevice GETs the group straight from the device and
// verifies its type and server count.
func testAccCheckServerGroupOnDevice(name, wantType string, wantServers int) tfresource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create client: %w", err)
		}
		group, err := client.GetServerGroup(name)
		if err != nil {
			return err
		}
		if group == nil {
			return fmt.Errorf("server group %q not found on device", name)
		}
		if got := f5os.ServerGroupTypeName(group.Type); got != wantType {
			return fmt.Errorf("device type = %q, want %q", got, wantType)
		}
		if group.ServerCount != wantServers {
			return fmt.Errorf("device server count = %d, want %d", group.ServerCount, wantServers)
		}
		return nil
	}
}

func testAccCheckServerGroupGone(name string) tfresource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create client: %w", err)
		}
		group, err := client.GetServerGroup(name)
		if err != nil {
			return err
		}
		if group != nil {
			return fmt.Errorf("server group %q still on device after destroy", name)
		}
		return nil
	}
}

// TestAccServerGroupLifecycle exercises create, type change, the guards that
// protect servers, import, and destroy against a real device.
//
// Safety: only the uniquely named group created here is touched; existing
// server groups are never read for modification. The group is removed in
// t.Cleanup even if a step fails part-way.
func TestAccServerGroupLifecycle(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	name := testAccServerGroupName()
	t.Cleanup(func() {
		c, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := c.DeleteServerGroup(name); err != nil {
			t.Logf("WARNING: cleanup failed to delete server group %q: %v", name, err)
		}
	})

	const serverAddress = "192.0.2.250" // TEST-NET-1, never routable
	addServer := func() {
		if err := client.CreateLdapServer(name, serverAddress, nil, ""); err != nil {
			t.Fatalf("failed to add a server to group %q: %v", name, err)
		}
	}
	removeServer := func() {
		if err := client.DeleteLdapServer(name, serverAddress); err != nil {
			t.Fatalf("failed to remove the server from group %q: %v", name, err)
		}
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckServerGroupGone(name),
		Steps: []tfresource.TestStep{
			{
				Config: serverGroupConfig(name, "LDAP"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_server_group.test", "type", "LDAP"),
					testAccCheckServerGroupOnDevice(name, "LDAP", 0),
				),
			},
			{
				Config: serverGroupConfig(name, "RADIUS"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_server_group.test", "type", "RADIUS"),
					testAccCheckServerGroupOnDevice(name, "RADIUS", 0),
				),
			},
			{
				Config: serverGroupConfig(name, "TACACS"),
				Check:  testAccCheckServerGroupOnDevice(name, "TACACS", 0),
			},
			{
				Config: serverGroupConfig(name, "LDAP"),
				Check:  testAccCheckServerGroupOnDevice(name, "LDAP", 0),
			},
			{
				ResourceName:      "f5os_server_group.test",
				ImportState:       true,
				ImportStateId:     name,
				ImportStateVerify: true,
			},
			// A server in the group protects it from a type change.
			{
				PreConfig:   addServer,
				Config:      serverGroupConfig(name, "RADIUS"),
				ExpectError: regexp.MustCompile(`Cannot change the type of a server group that has servers`),
			},
			// ...and from being deleted along with its servers.
			{
				Config:      serverGroupConfig(name, "LDAP"),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Cannot delete a server group that has servers`),
			},
			// With the server gone, the type change works again. The final
			// automatic destroy then removes the group.
			{
				PreConfig: removeServer,
				Config:    serverGroupConfig(name, "RADIUS"),
				Check:     testAccCheckServerGroupOnDevice(name, "RADIUS", 0),
			},
		},
	})
}

// TestAccServerGroupAdoptExisting verifies that creating a group that is
// already on the device is refused, and that importing it works.
func TestAccServerGroupAdoptExisting(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	name := testAccServerGroupName() + "-pre"
	if err := client.CreateServerGroup(name, f5os.ServerGroupTypeLDAP); err != nil {
		t.Fatalf("failed to pre-create group: %v", err)
	}
	t.Cleanup(func() {
		c, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := c.DeleteServerGroup(name); err != nil {
			t.Logf("WARNING: cleanup failed to delete server group %q: %v", name, err)
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      serverGroupConfig(name, "LDAP"),
				ExpectError: regexp.MustCompile(`already on the device`),
			},
			{
				ResourceName:  "f5os_server_group.test",
				ImportState:   true,
				ImportStateId: name,
				Config:        serverGroupConfig(name, "LDAP"),
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 || states[0].Attributes["name"] != name || states[0].Attributes["type"] != "LDAP" {
						return fmt.Errorf("unexpected imported state: %v", states)
					}
					return nil
				},
			},
		},
	})
}
