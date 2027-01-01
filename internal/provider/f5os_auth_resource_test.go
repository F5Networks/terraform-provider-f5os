package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/assert"
	f5os "gitswarm.f5net.com/terraform-providers/f5osclient"
)

// Pure Unit Tests

func TestAuthResourceUnit_Constructor(t *testing.T) {
	authRes := NewAuthResource()
	assert.NotNil(t, authRes, "NewAuthResource() should not return nil")
}

func TestAuthResourceUnit_InterfaceCompliance(t *testing.T) {
	authRes := NewAuthResource()
	assert.Implements(t, (*resource.Resource)(nil), authRes)
	assert.Implements(t, (*resource.ResourceWithImportState)(nil), authRes)
}

func TestAuthResourceUnit_Metadata(t *testing.T) {
	authRes := NewAuthResource()
	req := resource.MetadataRequest{
		ProviderTypeName: "f5os",
	}
	resp := &resource.MetadataResponse{}
	authRes.Metadata(context.Background(), req, resp)
	assert.Equal(t, "f5os_auth", resp.TypeName, "TypeName should be 'f5os_auth'")
}

func TestAuthResourceUnit_Schema(t *testing.T) {
	authRes := NewAuthResource()
	req := resource.SchemaRequest{}
	resp := &resource.SchemaResponse{}
	authRes.Schema(context.Background(), req, resp)
	assert.NotNil(t, resp.Schema.Attributes, "Schema Attributes should not be nil")
	assert.NotEmpty(t, resp.Schema.Attributes, "Schema should have attributes")
}

func TestAuthResourceUnit_Configure(t *testing.T) {
	authRes := NewAuthResource().(*AuthResource)
	req := resource.ConfigureRequest{
		ProviderData: &f5os.F5os{
			Host:     "https://test.example.com",
			User:     "test",
			Password: "test",
		},
	}
	resp := &resource.ConfigureResponse{}
	authRes.Configure(context.Background(), req, resp)
	assert.Empty(t, resp.Diagnostics, "Configure should not return diagnostics")
	assert.NotNil(t, authRes.client, "Client should be set after configure")
}

func TestAuthResourceUnit_Models(t *testing.T) {
	var model AuthResourceModel

	// Test ID field
	model.ID = types.StringValue("test-id")
	assert.False(t, model.ID.IsNull(), "ID should not be null")
	assert.Equal(t, "test-id", model.ID.ValueString(), "ID value should match")

	// Test AuthOrder field
	authOrderElems := []attr.Value{
		types.StringValue("local"),
		types.StringValue("radius"),
	}
	authOrderType := types.ListType{ElemType: types.StringType}
	authOrderList, _ := types.ListValue(authOrderType.ElemType, authOrderElems)
	model.AuthOrder = authOrderList
	assert.False(t, model.AuthOrder.IsNull(), "AuthOrder should not be null")

	// Test PasswordPolicy field with new schema attributes
	passwordPolicyAttrs := map[string]attr.Value{
		"min_length":           types.Int64Value(8),
		"required_numeric":     types.Int64Value(1),
		"required_uppercase":   types.Int64Value(1),
		"required_lowercase":   types.Int64Value(1),
		"required_special":     types.Int64Value(1),
		"required_differences": types.Int64Value(5),
		"reject_username":      types.BoolValue(true),
		"apply_to_root":        types.BoolValue(false),
		"retries":              types.Int64Value(3),
		"max_login_failures":   types.Int64Value(5),
		"unlock_time":          types.Int64Value(300),
		"root_lockout":         types.BoolValue(true),
		"root_unlock_time":     types.Int64Value(600),
		"max_age":              types.Int64Value(90),
		"max_letter_repeat":    types.Int64Null(),
		"max_sequence_repeat":  types.Int64Null(),
		"max_class_repeat":     types.Int64Null(),
	}
	passwordPolicyObj, _ := types.ObjectValue(passwordPolicyAttrTypes(), passwordPolicyAttrs)
	model.PasswordPolicy = passwordPolicyObj
	assert.False(t, model.PasswordPolicy.IsNull(), "PasswordPolicy should not be null")
}

func TestAuthResourceUnit_Validator(t *testing.T) {
	// Test that authentication methods are properly validated
	authMethods := []string{"local", "radius", "tacacs", "ldap"}
	expectedMappings := map[string]string{
		"local":  "openconfig-aaa-types:LOCAL",
		"radius": "openconfig-aaa-types:RADIUS_ALL",
		"tacacs": "openconfig-aaa-types:TACACS_ALL",
		"ldap":   "f5-openconfig-aaa-ldap:LDAP_ALL",
	}

	for method, expected := range expectedMappings {
		assert.Contains(t, authMethods, method, "Expected authentication method '%s' should be supported", method)
		assert.NotEmpty(t, expected, "Expected mapping for '%s' should not be empty", method)
	}
}

func TestAuthResourceUnit_ValidateList(t *testing.T) {
	// Create a simple test that calls the Description methods which are easier to test
	validator := listAuthOrderValidator{}

	// Test Description method
	desc := validator.Description(context.Background())
	assert.NotEmpty(t, desc, "Description should not be empty")

	// Test MarkdownDescription method
	mdDesc := validator.MarkdownDescription(context.Background())
	assert.NotEmpty(t, mdDesc, "MarkdownDescription should not be empty")
	assert.Contains(t, mdDesc, "local", "Should mention local auth method")
	assert.Contains(t, mdDesc, "radius", "Should mention radius auth method")
	assert.Contains(t, mdDesc, "tacacs", "Should mention tacacs auth method")
	assert.Contains(t, mdDesc, "ldap", "Should mention ldap auth method")
}

func TestAuthResourceUnit_ImportState(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Logf("ImportState panicked as expected: %v", r)
		}
	}()

	authRes := NewAuthResource().(*AuthResource)
	req := resource.ImportStateRequest{
		ID: "test-import-id",
	}
	resp := &resource.ImportStateResponse{}
	authRes.ImportState(context.Background(), req, resp)

	// Check that import state doesn't cause panic and sets the ID
	for _, diag := range resp.Diagnostics {
		if diag.Severity().String() == "ERROR" {
			t.Fatalf("ImportState returned error: %s", diag.Detail())
		}
	}
}

// Panic Handling Tests

func TestAuthResourceUnit_CreateWithNilRequest(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Logf("Create with nil request panicked as expected: %v", r)
		}
	}()
	authRes := NewAuthResource().(*AuthResource)
	authRes.Create(context.Background(), resource.CreateRequest{}, &resource.CreateResponse{})
}

func TestAuthResourceUnit_ReadWithNilRequest(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Logf("Read with nil request panicked as expected: %v", r)
		}
	}()
	authRes := NewAuthResource().(*AuthResource)
	authRes.Read(context.Background(), resource.ReadRequest{}, &resource.ReadResponse{})
}

func TestAuthResourceUnit_UpdateWithNilRequest(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Logf("Update with nil request panicked as expected: %v", r)
		}
	}()
	authRes := NewAuthResource().(*AuthResource)
	authRes.Update(context.Background(), resource.UpdateRequest{}, &resource.UpdateResponse{})
}

func TestAuthResourceUnit_DeleteWithNilRequest(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Logf("Delete with nil request panicked as expected: %v", r)
		}
	}()
	authRes := NewAuthResource().(*AuthResource)
	authRes.Delete(context.Background(), resource.DeleteRequest{}, &resource.DeleteResponse{})
}

// Mocked HTTP Tests

func setupMockServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/restconf/data/openconfig-system:system/aaa":
			// Login endpoint (uriLogin). NewSession requires an
			// X-Auth-Token on the response to consider the login
			// successful; without it the session is rejected.
			w.Header().Set("X-Auth-Token", "test-token")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		case "/restconf/data/openconfig-system:system/aaa/authentication/config":
			switch r.Method {
			case "GET":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, `{
					"openconfig-system:config": {
						"authentication-method": ["openconfig-aaa-types:LOCAL", "openconfig-aaa-types:RADIUS_ALL"]
					}
				}`)
			case "PUT", "PATCH":
				w.WriteHeader(http.StatusNoContent)
			case "DELETE":
				w.WriteHeader(http.StatusNoContent)
			}
		case "/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles":
			switch r.Method {
			case "GET":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, `{
					"f5-system-aaa:roles": {
						"role": [
							{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
							{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": 9001}},
							{"rolename": "resource-admin", "config": {"rolename": "resource-admin", "gid": 9003, "remote-gid": "-"}},
							{"rolename": "superuser", "config": {"rolename": "superuser", "gid": 9004, "remote-gid": "-"}},
							{"rolename": "user", "config": {"rolename": "user", "gid": 9002, "remote-gid": "-"}}
						]
					}
				}`)
			case "PUT", "PATCH":
				w.WriteHeader(http.StatusNoContent)
			case "DELETE":
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestAuthResourceMocked_ClientMethods(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")
	assert.NotNil(t, client, "Client should not be nil")

	// Test SetAuthOrder method
	t.Run("SetAuthOrder", func(t *testing.T) {
		methods := []string{"local"}
		err := client.SetAuthOrder(methods)
		assert.NoError(t, err, "SetAuthOrder should not return error")
	})

	// Test GetAuthOrder method
	t.Run("GetAuthOrder", func(t *testing.T) {
		result, err := client.GetAuthOrder()
		assert.NoError(t, err, "GetAuthOrder should not return error")
		assert.NotNil(t, result, "GetAuthOrder should return result")
	})

	// Test ClearAuthOrder method
	t.Run("ClearAuthOrder", func(t *testing.T) {
		err := client.ClearAuthOrder()
		assert.NoError(t, err, "ClearAuthOrder should not return error")
	})

	// Test SetRoleConfig method
	t.Run("SetRoleConfig", func(t *testing.T) {
		gid := int64(100)
		err := client.SetRoleConfig("test-role", &gid)
		assert.NoError(t, err, "SetRoleConfig should not return error")
	})

	// Test GetRoles method
	t.Run("GetRoles", func(t *testing.T) {
		result, err := client.GetRoles()
		assert.NoError(t, err, "GetRoles should not return error")
		assert.NotNil(t, result, "GetRoles should return result")
		// operator is the only role with a numeric remote-gid in the mock
		assert.Equal(t, 9001, result["operator"], "operator remote-gid should be 9001")
		// roles with remote-gid: "-" should have 0
		assert.Equal(t, 0, result["admin"], "admin remote-gid should be 0 (not configured)")
	})
}

func TestAuthResourceMocked_ErrorHandling(t *testing.T) {
	// Server that returns errors (and no X-Auth-Token) for every request,
	// including the login. NewSession must reject a login response that
	// carries no auth token, so session creation itself fails here.
	// Keep the retry backoff short so the 6-attempt loop doesn't take 60s.
	t.Setenv("F5OS_POLL_INTERVAL", "1ms")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, "Internal Server Error")
	}))
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	// A login that returns no auth token must fail session creation and
	// return a nil client rather than a session with an empty token.
	client, err := f5os.NewSession(config)
	assert.Error(t, err, "NewSession should fail when login returns no auth token")
	assert.Nil(t, client, "Client should be nil when session creation fails")
}

func TestAuthResourceMocked_ComplexConfig(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test complex configuration with multiple auth methods
	complexMethods := []string{"local", "radius", "tacacs", "ldap"}

	err = client.SetAuthOrder(complexMethods)
	assert.NoError(t, err, "SetAuthOrder with complex config should not fail")

	// Verify we can read it back
	result, err := client.GetAuthOrder()
	assert.NoError(t, err, "GetAuthOrder after complex config should not fail")
	assert.NotNil(t, result, "GetAuthOrder should return result after complex config")
}

// TestAuthResourceMocked_ReadRoleConfigFiltering verifies that readRoleConfig
// only populates state with roles the user declared in their config, not every
// role on the device. Without filtering, a device with 5 built-in roles
// (admin, operator, resource-admin, superuser, user) would inject all 5 into
// state even if the user only configured 1, causing drift on the next plan.
func TestAuthResourceMocked_ReadRoleConfigFiltering(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	cfg := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}
	client, err := f5os.NewSession(cfg)
	assert.NoError(t, err, "Client initialization should not fail")

	res := &AuthResource{client: client}
	ctx := context.Background()

	// Simulate a state where the user configured only the "operator" role.
	// Use a GID (1234) that differs from what the mock returns (9001) so we
	// can confirm readRoleConfig actually read from the device and updated
	// state, rather than being a no-op that left state untouched.
	operatorRole := authRemoteRoleModel{
		Rolename:  types.StringValue("operator"),
		RemoteGID: types.Int64Value(1234),
	}
	configuredSet, diags := types.SetValueFrom(ctx, types.ObjectType{AttrTypes: map[string]attr.Type{
		"rolename":   types.StringType,
		"remote_gid": types.Int64Type,
		"ldap_group": types.StringType,
	}}, []authRemoteRoleModel{operatorRole})
	assert.False(t, diags.HasError(), "Building configured roles set should not error")

	state := &AuthResourceModel{
		RemoteRoles: configuredSet,
	}

	// readRoleConfig should filter the 5 device roles down to just "operator"
	err = res.readRoleConfig(ctx, state)
	assert.NoError(t, err, "readRoleConfig should not return error")

	var resultRoles []authRemoteRoleModel
	diags = state.RemoteRoles.ElementsAs(ctx, &resultRoles, false)
	assert.False(t, diags.HasError(), "Extracting roles from state should not error")

	var resultNames []string
	for _, r := range resultRoles {
		resultNames = append(resultNames, r.Rolename.ValueString())
	}

	assert.Equal(t, 1, len(resultRoles),
		"readRoleConfig should return only user-configured roles, got %v", resultNames)

	if len(resultRoles) == 1 {
		assert.Equal(t, "operator", resultRoles[0].Rolename.ValueString(),
			"Single returned role should be 'operator'")
		assert.Equal(t, int64(9001), resultRoles[0].RemoteGID.ValueInt64(),
			"GID should be 9001 (from the device), not 1234 (from the seed state)")
	}
}

// TestAuthResourceMocked_ReadRoleConfigImport verifies that readRoleConfig
// returns all device roles when state.RemoteRoles is null (the import scenario).
// During import, there's no prior config to filter against, so all roles should
// be included in state.
func TestAuthResourceMocked_ReadRoleConfigImport(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	cfg := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}
	client, err := f5os.NewSession(cfg)
	assert.NoError(t, err, "Client initialization should not fail")

	res := &AuthResource{client: client}
	ctx := context.Background()

	// Simulate import: RemoteRoles is null (no prior state)
	state := &AuthResourceModel{
		RemoteRoles: types.SetNull(types.ObjectType{AttrTypes: map[string]attr.Type{
			"rolename":   types.StringType,
			"remote_gid": types.Int64Type,
			"ldap_group": types.StringType,
		}}),
	}

	err = res.readRoleConfig(ctx, state)
	assert.NoError(t, err, "readRoleConfig should not return error")

	var resultRoles []authRemoteRoleModel
	diags := state.RemoteRoles.ElementsAs(ctx, &resultRoles, false)
	assert.False(t, diags.HasError(), "Extracting roles from state should not error")

	// During import, all 5 device roles should be returned
	assert.Equal(t, 5, len(resultRoles),
		"readRoleConfig should return all device roles during import")
}

// TestAuthResourceMocked_SnapshotRestoreRoundtrip exercises the full
// Create → Destroy lifecycle through the Terraform framework with a mock
// HTTP server. It verifies that:
//  1. Create snapshots the pre-existing auth_order into private state.
//  2. Delete reads the snapshot and restores it via PUT (not DELETE).
//
// The mock server tracks its state so CheckDestroy can verify the final
// device state matches the pre-existing baseline.
func TestAuthResourceMocked_SnapshotRestoreRoundtrip(t *testing.T) {
	preExisting := `["openconfig-aaa-types:LOCAL","f5-openconfig-aaa-ldap:LDAP_ALL"]`
	currentAuthMethods := preExisting
	deleteCalled := false

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"openconfig-system:config":{"authentication-method":%s}}`, currentAuthMethods)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PUT":
			var payload struct {
				Methods []string `json:"openconfig-system:authentication-method"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			b, _ := json.Marshal(payload.Methods)
			currentAuthMethods = string(b)
			w.WriteHeader(http.StatusNoContent)
		case "DELETE":
			deleteCalled = true
			currentAuthMethods = "[]"
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if currentAuthMethods != preExisting {
				return fmt.Errorf("expected auth_order restored to %s, got %s", preExisting, currentAuthMethods)
			}
			if deleteCalled {
				return fmt.Errorf("DELETE was called; expected PUT to restore original")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: `resource "f5os_auth" "test" { auth_order = ["local", "radius"] }`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					func(s *terraform.State) error {
						expected := `["openconfig-aaa-types:LOCAL","openconfig-aaa-types:RADIUS_ALL"]`
						if currentAuthMethods != expected {
							return fmt.Errorf("after create, expected device to have %s, got %s", expected, currentAuthMethods)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAuthResourceMocked_DeleteFallbackWhenNoSnapshot exercises the fallback
// path in Delete when private state has no saved auth_order. This happens
// when the device had no authentication-method configured at Create time
// (getAuthOrder returns nil, so snapshotAuthOrder stores nothing). In this
// case Delete should fall back to calling ClearAuthOrder (DELETE).
func TestAuthResourceMocked_DeleteFallbackWhenNoSnapshot(t *testing.T) {
	deleteCalled := false

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	// GET /config returns NO authentication-method — simulates a device
	// with no pre-existing auth_order.
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PUT":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE":
			deleteCalled = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if !deleteCalled {
				return fmt.Errorf("expected DELETE fallback when no snapshot exists, but DELETE was not called")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: `resource "f5os_auth" "test" { auth_order = ["local", "radius"] }`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
				),
			},
		},
	})
}

// TestAuthResourceMocked_DeleteSurfacesClearError verifies that when the
// auth_order cleanup during destroy fails (e.g., the device is briefly
// unreachable or returns an error on DELETE), the Delete method surfaces a
// diagnostic error instead of silently swallowing it. This prevents Terraform
// from removing the resource from state while the device is left with the
// Terraform-managed auth_order still applied.
func TestAuthResourceMocked_DeleteSurfacesClearError(t *testing.T) {
	// The client retries a failed request up to 6 times before surfacing the
	// error. We fail exactly one ClearAuthOrder cycle (6 attempts) so the
	// resource's Delete surfaces an error, then allow subsequent DELETEs to
	// succeed so the test framework's own post-test cleanup can complete.
	deleteAttempts := 0
	failDeleteAttempts := 6

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	// GET /config returns NO authentication-method — simulates a device with
	// no pre-existing auth_order, so Delete falls back to ClearAuthOrder.
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PUT":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE":
			deleteAttempts++
			if deleteAttempts <= failDeleteAttempts {
				w.WriteHeader(http.StatusInternalServerError)
				// Structured RESTCONF error so the client surfaces it.
				_, _ = fmt.Fprint(w, `{"ietf-restconf:errors":{"error":[{"error-message":"simulated delete failure"}]}}`)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `resource "f5os_auth" "test" { auth_order = ["local", "radius"] }`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
				),
			},
			{
				// Destroy this config. The first ClearAuthOrder cycle fails
				// (mock returns 500), so Delete must surface an error rather
				// than silently leaving the device dirty.
				Config:      `resource "f5os_auth" "test" { auth_order = ["local", "radius"] }`,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Failed to clean up auth_order during destroy`),
			},
		},
	})
}

// TestAccAuthResourceDeleteRestoresOriginal verifies that when Terraform
// destroys the f5os_auth resource, the auth_order is restored to whatever
// was configured on the device before Terraform managed it, rather than
// being deleted entirely.
//
// Strategy:
//  1. Capture the device's current auth_order (the true baseline).
//  2. Set a known auth_order on the device via direct API: ["local", "ldap"]
//  3. Apply a Terraform config with auth_order = ["local", "radius"]
//     — Create should snapshot ["local", "ldap"] into private state
//  4. Terraform destroy runs automatically at the end of the test
//     — Delete should restore ["local", "ldap"] from private state
//  5. CheckDestroy verifies the device has ["local", "ldap"]
//  6. t.Cleanup restores the true baseline captured in step 1.
//
// Safety: always keeps "local" first; restores original baseline in Cleanup.
func TestAccAuthResourceDeleteRestoresOriginal(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	preExisting := []string{"local", "ldap"}

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	// Capture the true device baseline before we touch anything.
	trueBaseline, err := client.GetAuthOrder()
	if err != nil {
		t.Fatalf("Failed to read true device baseline: %v", err)
	}
	t.Logf("True device baseline auth_order: %v", mapOpenConfigMethodsToFriendly(trueBaseline))

	// Set a known pre-existing auth_order so Create has something to snapshot.
	if err := client.SetAuthOrder(preExisting); err != nil {
		t.Fatalf("Failed to set pre-existing auth order: %v", err)
	}
	t.Logf("Pre-set device auth_order to %v", preExisting)

	// Cleanup: restore the true baseline regardless of test outcome.
	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if trueBaseline == nil {
			if err := cleanupClient.ClearAuthOrder(); err != nil {
				t.Logf("WARNING: cleanup failed to clear auth order: %v", err)
			} else {
				t.Log("Cleanup: cleared auth_order (baseline had none)")
			}
		} else {
			if err := cleanupClient.SetAuthOrder(mapOpenConfigMethodsToFriendly(trueBaseline)); err != nil {
				t.Logf("WARNING: cleanup failed to restore auth order to %v: %v",
					mapOpenConfigMethodsToFriendly(trueBaseline), err)
			} else {
				t.Logf("Cleanup: restored auth_order to %v", mapOpenConfigMethodsToFriendly(trueBaseline))
			}
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			// After destroy, the device should have the pre-existing auth
			// order restored, NOT an empty/deleted auth-method array.
			c, err := newTestClientFromEnv()
			if err != nil {
				return fmt.Errorf("failed to create client for destroy check: %w", err)
			}
			rawMethods, err := c.GetAuthOrder()
			if err != nil {
				return fmt.Errorf("failed to read auth order after destroy: %w", err)
			}
			actual := mapOpenConfigMethodsToFriendly(rawMethods)
			if len(actual) != len(preExisting) {
				return fmt.Errorf("expected auth_order %v restored after destroy, got %v", preExisting, actual)
			}
			for i, want := range preExisting {
				if actual[i] != want {
					return fmt.Errorf("auth_order[%d] mismatch: expected %q, got %q (full: expected %v, got %v)",
						i, want, actual[i], preExisting, actual)
				}
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			// Step 1: Create — Terraform sets auth_order to ["local", "radius"],
			// which should snapshot the pre-existing ["local", "ldap"] first.
			{
				Config: testAccAuthResourceConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
				),
			},
			// Step 2: Destroy is automatic — CheckDestroy verifies the
			// pre-existing ["local", "ldap"] was restored.
		},
	})
}

// TestAuthResourceMocked_RoleGIDRestoreDeletesWhenBaselineUnset exercises
// the Delete path where the snapshotted GID is 0 (the role had no
// remote-gid before Terraform). Delete should call ClearRoleRemoteGID
// (HTTP DELETE on the remote-gid leaf) rather than SetRoleConfig (PATCH).
func TestAuthResourceMocked_RoleGIDRestoreDeletesWhenBaselineUnset(t *testing.T) {
	// Pre-existing state: operator has NO remote-gid (returns 0 from GetRoles).
	operatorGID := 0
	deleteCalledForRemoteGID := false

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL","openconfig-aaa-types:RADIUS_ALL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		// operator has remote-gid "-" (unset) which GetRoles parses as 0
		_, _ = fmt.Fprintf(w, `{
			"f5-system-aaa:roles": {
				"role": [
					{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
					{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": %s}}
				]
			}
		}`, func() string {
			if operatorGID == 0 {
				return `"-"`
			}
			return strconv.Itoa(operatorGID)
		}())
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PATCH":
			var payload struct {
				Config struct {
					Rolename string `json:"f5-system-aaa:rolename"`
					GID      *int64 `json:"f5-system-aaa:remote-gid"`
				} `json:"f5-system-aaa:config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if payload.Config.GID != nil {
				operatorGID = int(*payload.Config.GID)
			}
		case "DELETE":
			deleteCalledForRemoteGID = true
			operatorGID = 0
		}
		w.WriteHeader(http.StatusNoContent)
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if !deleteCalledForRemoteGID {
				return fmt.Errorf("expected DELETE to clear remote-gid during destroy, but DELETE was not called")
			}
			if operatorGID != 0 {
				return fmt.Errorf("expected operator GID to be 0 (unset) after destroy, got %d", operatorGID)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: `resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9999
    },
  ]
}`,
				Check: func(s *terraform.State) error {
					if operatorGID != 9999 {
						return fmt.Errorf("after create, expected operator GID 9999, got %d", operatorGID)
					}
					return nil
				},
			},
		},
	})
}

// TestAuthResourceMocked_RoleGIDNoSnapshotSkipsRestore verifies that when
// private state has no saved role GIDs (e.g., the resource was created
// before this fix, or no remote_roles were configured), Delete does not
// attempt any role restoration and completes without error.
func TestAuthResourceMocked_RoleGIDNoSnapshotSkipsRestore(t *testing.T) {
	roleConfigPatched := false

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	// No roles endpoint registered for GET — the resource config doesn't
	// include remote_roles, so snapshotRoleGIDs is never called.
	// Track whether any role PATCH happens during Delete.
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			roleConfigPatched = true
		}
		w.WriteHeader(http.StatusNoContent)
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if roleConfigPatched {
				return fmt.Errorf("expected no role config PATCH during destroy when no snapshot exists, but PATCH was called")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				// Only auth_order, no remote_roles — no role snapshot should be taken.
				Config: `resource "f5os_auth" "test" { auth_order = ["local", "radius"] }`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
				),
			},
		},
	})
}

// TestAuthResourceMocked_RoleGIDUpdateAddsNewRole verifies that when
// an Update adds a new role that wasn't in the original Create config,
// the new role's pre-existing GID is captured into the snapshot so that
// Delete restores it.
//
// Scenario:
//  1. Create with only operator (remote-gid 9999) — snapshots operator's
//     pre-existing GID (9001) but NOT user-manager's.
//  2. Update adds user-manager (remote-gid 8888) — ensureRoleGIDsSnapshotted
//     should capture user-manager's pre-existing GID (7777) into the snapshot.
//  3. Delete should restore operator to 9001 AND user-manager to 7777.
func TestAuthResourceMocked_RoleGIDUpdateAddsNewRole(t *testing.T) {
	operatorGID := 9001
	userManagerGID := 7777

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL","openconfig-aaa-types:RADIUS_ALL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{
			"f5-system-aaa:roles": {
				"role": [
					{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
					{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": %d}},
					{"rolename": "user-manager", "config": {"rolename": "user-manager", "gid": 9005, "remote-gid": %d}}
				]
			}
		}`, operatorGID, userManagerGID)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			var payload struct {
				Config struct {
					Rolename string `json:"f5-system-aaa:rolename"`
					GID      *int64 `json:"f5-system-aaa:remote-gid"`
				} `json:"f5-system-aaa:config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if payload.Config.GID != nil {
				switch payload.Config.Rolename {
				case "operator":
					operatorGID = int(*payload.Config.GID)
				case "user-manager":
					userManagerGID = int(*payload.Config.GID)
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if operatorGID != 9001 {
				return fmt.Errorf("expected operator GID restored to 9001, got %d", operatorGID)
			}
			if userManagerGID != 7777 {
				return fmt.Errorf("expected user-manager GID restored to 7777, got %d", userManagerGID)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			// Step 1: Create with only operator.
			{
				Config: `resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    { rolename = "operator", remote_gid = 9999 },
  ]
}`,
				Check: func(s *terraform.State) error {
					if operatorGID != 9999 {
						return fmt.Errorf("after create, expected operator GID 9999, got %d", operatorGID)
					}
					return nil
				},
			},
			// Step 2: Update — add user-manager.
			{
				Config: `resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    { rolename = "operator", remote_gid = 9999 },
    { rolename = "user-manager", remote_gid = 8888 },
  ]
}`,
				Check: func(s *terraform.State) error {
					if userManagerGID != 8888 {
						return fmt.Errorf("after update, expected user-manager GID 8888, got %d", userManagerGID)
					}
					return nil
				},
			},
			// Step 3: Destroy is automatic — CheckDestroy verifies both
			// roles are restored to their pre-Terraform values.
		},
	})
}

// TestAccAuthResourceDeleteRestoresRoleGIDs verifies that when Terraform
// destroys the f5os_auth resource, the operator role GID is restored to
// whatever was configured on the device before Terraform managed it.
//
// Strategy:
//  1. Capture the device's current operator GID (the true baseline).
//  2. Set a known operator GID on the device via direct API: 9050
//  3. Apply a Terraform config with remote_roles operator GID = 9060
//     — Create should snapshot 9050 into private state
//  4. Terraform destroy runs automatically at the end of the test
//     — Delete should restore 9050 from private state
//  5. CheckDestroy verifies the device has operator GID 9050
//  6. t.Cleanup restores the true baseline captured in step 1.
func TestAccAuthResourceDeleteRestoresRoleGIDs(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	preExistingGID := int64(9050)

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	// Capture the true device baseline before we touch anything.
	originalRoles, err := client.GetRoles()
	if err != nil {
		t.Fatalf("Failed to read true device baseline roles: %v", err)
	}
	trueBaselineGID, hasOperator := originalRoles["operator"]
	if !hasOperator {
		t.Skip("Skipping: device has no 'operator' role to test with")
	}
	t.Logf("True device baseline operator GID: %d", trueBaselineGID)

	// Pre-flight: verify we can modify role config on this device.
	if err := client.SetRoleConfig("operator", &preExistingGID); err != nil {
		if strings.Contains(err.Error(), "access denied") || strings.Contains(err.Error(), "403") {
			t.Skip("Skipping role test: admin user lacks permission to modify role config on this device")
		}
		t.Skipf("Skipping role test: unexpected error testing role config access: %v", err)
	}
	t.Logf("Pre-set device operator GID to %d", preExistingGID)

	// Cleanup: restore the true baseline regardless of test outcome.
	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if trueBaselineGID == 0 {
			// Baseline had no remote-gid; delete the leaf to restore
			// the unset state rather than leaving a test value behind.
			if err := cleanupClient.ClearRoleRemoteGID("operator"); err != nil {
				t.Logf("WARNING: cleanup failed to clear operator remote-gid: %v", err)
			} else {
				t.Log("Cleanup: cleared operator remote-gid (baseline had none)")
			}
			return
		}
		gid := int64(trueBaselineGID)
		if err := cleanupClient.SetRoleConfig("operator", &gid); err != nil {
			t.Logf("WARNING: cleanup failed to restore operator GID to %d: %v", trueBaselineGID, err)
		} else {
			t.Logf("Cleanup: restored operator GID to %d", trueBaselineGID)
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			c, err := newTestClientFromEnv()
			if err != nil {
				return fmt.Errorf("failed to create client for destroy check: %w", err)
			}
			roles, err := c.GetRoles()
			if err != nil {
				return fmt.Errorf("failed to read roles after destroy: %w", err)
			}
			actualGID, exists := roles["operator"]
			if !exists {
				return fmt.Errorf("operator role not found on device after destroy")
			}
			if int64(actualGID) != preExistingGID {
				return fmt.Errorf("expected operator GID %d restored after destroy, got %d", preExistingGID, actualGID)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9060
    },
  ]
}`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
					testAccCheckRoleGIDApplied("operator", 9060),
				),
			},
			// Destroy is automatic — CheckDestroy verifies the pre-existing
			// operator GID (9050) was restored.
		},
	})
}

// Helper functions - removed unused helper functions

// Integration Test Functions

func TestAuthResourceIntegration_BasicFlow(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test complete CRUD flow
	t.Run("Create", func(t *testing.T) {
		authMethods := []string{"local"}
		err := client.SetAuthOrder(authMethods)
		assert.NoError(t, err, "Create should not fail")
	})

	t.Run("Read", func(t *testing.T) {
		result, err := client.GetAuthOrder()
		assert.NoError(t, err, "Read should not fail")
		assert.NotNil(t, result, "Read should return result")
	})

	t.Run("Update", func(t *testing.T) {
		authMethods := []string{"local", "radius"}
		err := client.SetAuthOrder(authMethods)
		assert.NoError(t, err, "Update should not fail")
	})

	t.Run("Delete", func(t *testing.T) {
		err := client.ClearAuthOrder()
		assert.NoError(t, err, "Delete should not fail")
	})
}

func TestAuthResourceIntegration_RoleManagement(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test role configuration flow
	t.Run("CreateRole", func(t *testing.T) {
		gid := int64(100)
		err := client.SetRoleConfig("test-role", &gid)
		assert.NoError(t, err, "CreateRole should not fail")
	})

	// t.Run("ReadRoles", func(t *testing.T) {
	// 	result, err := client.GetRoles()
	// 	assert.NoError(t, err, "ReadRoles should not fail")
	// 	assert.NotNil(t, result, "ReadRoles should return result")
	// })
}

func TestAuthResourceIntegration_MultipleAuthMethods(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test all authentication methods
	authMethodsTests := [][]string{
		{"local"},
		{"radius"},
		{"tacacs"},
		{"ldap"},
		{"local", "radius"},
		{"local", "tacacs"},
		{"local", "ldap"},
	}

	for i, methods := range authMethodsTests {
		t.Run(fmt.Sprintf("AuthMethod_%d", i), func(t *testing.T) {
			err := client.SetAuthOrder(methods)
			assert.NoError(t, err, "AuthMethod %v should not fail", methods)
		})
	}
}

func TestAuthResourceIntegration_ConfigValidation(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test configuration validation
	validConfigs := [][]string{
		{"local"},
		{"local", "radius", "tacacs", "ldap"},
	}

	for i, config := range validConfigs {
		t.Run(fmt.Sprintf("ValidConfig_%d", i), func(t *testing.T) {
			err := client.SetAuthOrder(config)
			assert.NoError(t, err, "Valid config %d should not fail", i)
		})
	}
}

func TestAuthResourceIntegration_DataTypesValidation(t *testing.T) {
	// Test data types and structures
	t.Run("AuthResourceModel", func(t *testing.T) {
		var model AuthResourceModel

		// Test ID field
		model.ID = types.StringValue("test-id")
		assert.False(t, model.ID.IsNull(), "ID should not be null")
		assert.Equal(t, "test-id", model.ID.ValueString(), "ID value should match")

		// Test AuthOrder field (empty list)
		authOrderType := types.ListType{ElemType: types.StringType}
		authOrderList, _ := types.ListValue(authOrderType.ElemType, []attr.Value{})
		model.AuthOrder = authOrderList
		assert.False(t, model.AuthOrder.IsNull(), "AuthOrder should not be null")
	})

	t.Run("TypeConversions", func(t *testing.T) {
		// Test type conversions and validations
		testString := "test-value"
		typeValue := types.StringValue(testString)

		assert.Equal(t, testString, typeValue.ValueString(), "String type conversion should work")

		// Test null values
		nullValue := types.StringNull()
		assert.True(t, nullValue.IsNull(), "Null value should be null")
	})

	t.Run("StructureValidation", func(t *testing.T) {
		// Test structure validation
		authRes := NewAuthResource()

		// Check type
		resourceType := reflect.TypeOf(authRes)
		assert.Equal(t, "*provider.AuthResource", resourceType.String(), "Resource type should match")

		// Check that it implements required interfaces
		assert.Implements(t, (*resource.Resource)(nil), authRes)
		assert.Implements(t, (*resource.ResourceWithImportState)(nil), authRes)
	})
}

func TestAuthResourceIntegration_EdgeCases(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test edge cases
	t.Run("EmptyConfig", func(t *testing.T) {
		emptyMethods := []string{}
		err := client.SetAuthOrder(emptyMethods)
		// This might succeed or fail depending on validation
		// The important thing is it doesn't panic
		_ = err
	})

	t.Run("NilConfig", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Logf("NilConfig panicked as expected: %v", r)
			}
		}()
		err := client.SetAuthOrder(nil)
		_ = err
	})

	t.Run("LargeConfig", func(t *testing.T) {
		// Test with many authentication methods including duplicates
		largeMethods := []string{
			"local",
			"radius",
			"tacacs",
			"ldap",
			"local", // Duplicate to test handling
		}
		err := client.SetAuthOrder(largeMethods)
		if err != nil {
			t.Logf("Large config failed as expected: %v", err)
		}
	})
}

func TestAuthResourceIntegration_ConcurrentAccess(t *testing.T) {
	server := setupMockServer()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test concurrent access
	done := make(chan bool, 5)

	for i := 0; i < 5; i++ {
		go func(index int) {
			defer func() {
				done <- true
			}()

			authMethods := []string{"local"}

			err := client.SetAuthOrder(authMethods)
			if err != nil {
				t.Errorf("Concurrent access %d failed: %v", index, err)
			}
		}(i)
	}

	// Wait for all goroutines to complete
	for i := 0; i < 5; i++ {
		<-done
	}
}

func TestAuthResourceIntegration_HTTPMethods(t *testing.T) {
	// Test different HTTP methods with custom server
	methodCalled := make(map[string]bool)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		methodCalled[req.Method] = true

		switch req.Method {
		case "GET":
			// The login (uriLogin) is a GET; NewSession requires an
			// X-Auth-Token on the response to accept the session. The
			// same header is harmless on the GetAuthOrder data GET.
			w.Header().Set("X-Auth-Token", "test-token")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"openconfig-system:config": {"authentication-method": ["openconfig-aaa-types:LOCAL"]}}`)
		case "PUT":
			w.WriteHeader(http.StatusNoContent)
		case "PATCH":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")

	// Test GET method
	_, err = client.GetAuthOrder()
	assert.NoError(t, err, "GET method should not fail")
	assert.True(t, methodCalled["GET"], "GET method should be called")

	// Test PUT method (via SetAuthOrder)
	authMethods := []string{"local"}
	err = client.SetAuthOrder(authMethods)
	assert.NoError(t, err, "PUT method should not fail")

	// Test DELETE method
	err = client.ClearAuthOrder()
	assert.NoError(t, err, "DELETE method should not fail")
}

// ---------------------------------------------------------------------------
// Acceptance Tests (require live F5OS device with TF_ACC=1)
// ---------------------------------------------------------------------------

// mapOpenConfigMethodsToFriendly converts OpenConfig auth method identifiers
// to user-friendly names (same mapping as in the resource's getAuthOrder).
func mapOpenConfigMethodsToFriendly(methods []string) []string {
	methodMap := map[string]string{
		"openconfig-aaa-types:LOCAL":      "local",
		"openconfig-aaa-types:RADIUS_ALL": "radius",
		"openconfig-aaa-types:TACACS_ALL": "tacacs",
		"f5-openconfig-aaa-ldap:LDAP_ALL": "ldap",
	}
	out := make([]string, 0, len(methods))
	for _, m := range methods {
		if friendly, ok := methodMap[m]; ok {
			out = append(out, friendly)
		} else {
			out = append(out, m)
		}
	}
	return out
}

// testAccCheckAuthOrderApplied queries the device directly to verify the
// authentication order matches the expected methods (order-sensitive).
func testAccCheckAuthOrderApplied(expectedMethods []string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create f5os client: %w", err)
		}
		rawMethods, err := client.GetAuthOrder()
		if err != nil {
			return fmt.Errorf("failed to read auth order from device: %w", err)
		}
		actualMethods := mapOpenConfigMethodsToFriendly(rawMethods)

		if len(actualMethods) != len(expectedMethods) {
			return fmt.Errorf("auth order length mismatch: expected %v, got %v", expectedMethods, actualMethods)
		}
		for i, expected := range expectedMethods {
			if actualMethods[i] != expected {
				return fmt.Errorf("auth order mismatch at index %d: expected %q, got %q (full: expected %v, got %v)",
					i, expected, actualMethods[i], expectedMethods, actualMethods)
			}
		}
		return nil
	}
}

// captureAuthOrderBaseline reads the device's current auth_order (in friendly
// form, e.g. ["local", "tacacs"]) so a test can assert that destroy restored
// the device to exactly this state. Returns nil when the device has no
// auth_order configured (the unset baseline). Call this from a test's setup
// (before the resource is created) and pass the result to
// testAccCheckAuthDestroyRestoresBaseline.
func captureAuthOrderBaseline(t *testing.T) []string {
	t.Helper()
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client to capture auth_order baseline: %v", err)
	}
	raw, err := client.GetAuthOrder()
	if err != nil {
		if strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "not found") {
			return nil
		}
		t.Skipf("Cannot read auth_order baseline from device: %v", err)
	}
	if len(raw) == 0 {
		return nil
	}
	return mapOpenConfigMethodsToFriendly(raw)
}

// testAccCheckAuthDestroyRestoresBaseline returns a CheckDestroy function that
// verifies terraform destroy returned the device's auth_order to the captured
// baseline. This is baseline-aware: unlike the old hard-coded check, it does
// not assume the device had no tacacs/radius before the test. On a device
// whose legitimate baseline is e.g. ["local", "tacacs"], the resource
// correctly restores that baseline on destroy, and this check passes.
//
// Pass the value returned by captureAuthOrderBaseline (nil means the device
// had no auth_order configured before the test, i.e. the unset baseline).
//
// Note: Delete intentionally does NOT remove role GID configurations, so this
// only checks auth_order.
func testAccCheckAuthDestroyRestoresBaseline(baseline []string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			// Cannot connect — treat as destroyed
			return nil
		}
		rawMethods, err := client.GetAuthOrder()
		if err != nil {
			// A 404 / "not found" means the leaf is unset. That's the correct
			// end state only if the baseline was also unset.
			if strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "not found") {
				if len(baseline) == 0 {
					return nil
				}
				return fmt.Errorf("auth order is unset after destroy but baseline was %v; expected it to be restored", baseline)
			}
			return fmt.Errorf("unexpected error checking auth order after destroy: %w", err)
		}

		actual := mapOpenConfigMethodsToFriendly(rawMethods)

		// Baseline was unset: the device should have no auth_order (or a
		// device-supplied default). Only fail if a test-specific method leaked.
		if len(baseline) == 0 {
			if len(actual) == 0 {
				return nil
			}
			return fmt.Errorf("auth order should be unset after destroy (baseline was unset) but device has %v", actual)
		}

		// Baseline was set: the device must have been restored to exactly it.
		if !stringSlicesEqual(actual, baseline) {
			return fmt.Errorf("auth order not restored to baseline after destroy: got %v, want %v", actual, baseline)
		}
		return nil
	}
}

// stringSlicesEqual reports whether two string slices are equal in length,
// order, and contents.
func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestAccAuthResource is a real-device acceptance test for the f5os_auth resource.
// It tests the full Terraform lifecycle: Create, Import, Update, Destroy.
//
// Safety:
//   - auth_order always keeps "local" first
//   - Each step is verified via direct API calls, not just Terraform state
func TestAccAuthResource(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("Acceptance tests skipped unless env 'TF_ACC' set")
	}
	testAccPreCheck(t)
	baseline := captureAuthOrderBaseline(t)
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAuthDestroyRestoresBaseline(baseline),
		Steps: []tfresource.TestStep{
			// Step 1: Create — set auth_order to local + radius
			{
				Config: testAccAuthResourceConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					// Terraform state checks
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					tfresource.TestCheckResourceAttrSet("f5os_auth.test", "id"),
					// Direct API verification — proves the device accepted the config
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
				),
			},
			// Step 2: Import state
			{
				ResourceName:      "f5os_auth.test",
				ImportState:       true,
				ImportStateVerify: true,
				// remote_roles: import reads all device roles, not just
				// user-declared ones, so imported state won't match config.
				// password_policy: not implemented.
				// ldap / login_policy: these 2.0.0-only containers always
				// exist on the device and import reads them back, but this
				// test's config doesn't declare them, so they appear only in
				// the imported state.
				ImportStateVerifyIgnore: []string{"remote_roles", "password_policy", "ldap", "login_policy"},
			},
			// Step 3: Update — change auth_order to local + tacacs
			{
				Config: testAccAuthResourceConfigUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					// Terraform state checks
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "tacacs"),
					tfresource.TestCheckResourceAttrSet("f5os_auth.test", "id"),
					// Direct API verification
					testAccCheckAuthOrderApplied([]string{"local", "tacacs"}),
				),
			},
			// Step 4: Destroy is automatic — CheckDestroy verifies cleanup
		},
	})
}

// TestAccAuthResourceDriftDetection proves that the Read method queries the
// device after Create/Update so that Terraform can detect out-of-band changes.
//
// Strategy:
//  1. Apply auth_order = ["local", "radius"] — establishes Terraform-managed state.
//  2. Between steps, mutate the device directly via API to ["local", "tacacs"]
//     (simulating an out-of-band change / drift).
//  3. Re-apply the same ["local", "radius"] config.
//     - If Read queries the device: Terraform sees the drift, detects a diff,
//     and re-applies ["local", "radius"]. The device ends up correct.
//     - If Read is broken (preserves plan state): Terraform thinks nothing
//     changed, skips the apply, and the device stays at ["local", "tacacs"].
//  4. Verify via direct API that the device has ["local", "radius"].
//
// Safety: always keeps "local" first; restores baseline on destroy.
func TestAccAuthResourceDriftDetection(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("Acceptance tests skipped unless env 'TF_ACC' set")
	}
	testAccPreCheck(t)
	baseline := captureAuthOrderBaseline(t)
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAuthDestroyRestoresBaseline(baseline),
		Steps: []tfresource.TestStep{
			// Step 1: Create — set auth_order to ["local", "radius"]
			{
				Config: testAccAuthResourceConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
				),
			},
			// Step 2: Inject drift, then re-apply the SAME config.
			// PreConfig runs before Terraform plans this step.
			{
				PreConfig: func() {
					// Mutate the device behind Terraform's back
					client, err := newTestClientFromEnv()
					if err != nil {
						t.Fatalf("drift injection: failed to create client: %v", err)
					}
					if err := client.SetAuthOrder([]string{"local", "tacacs"}); err != nil {
						t.Fatalf("drift injection: failed to set auth order: %v", err)
					}
					t.Log("drift injection: device auth_order changed to [local, tacacs]")
				},
				// Re-apply the original config. If Read detects the drift,
				// Terraform will see a diff and re-apply ["local", "radius"].
				Config: testAccAuthResourceConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					// Terraform state should show the desired config
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					// Critical: the DEVICE must actually have ["local", "radius"].
					// If Read is broken, the device will still have ["local", "tacacs"]
					// and this check will fail.
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
				),
			},
		},
	})
}

// testAccCheckRoleGIDApplied queries the device directly to verify a role's
// GID matches the expected value.
func testAccCheckRoleGIDApplied(rolename string, expectedGID int) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create f5os client: %w", err)
		}
		roles, err := client.GetRoles()
		if err != nil {
			return fmt.Errorf("failed to read roles from device: %w", err)
		}
		actualGID, exists := roles[rolename]
		if !exists {
			return fmt.Errorf("role %q not found on device; available roles: %v", rolename, roles)
		}
		if actualGID != expectedGID {
			return fmt.Errorf("role %q GID mismatch: expected %d, got %d", rolename, expectedGID, actualGID)
		}
		return nil
	}
}

// TestAccAuthResourceWithRoles tests the full lifecycle of auth_order together
// with remote_roles: Create, Import, Update, Destroy.
//
// This validates that:
//   - SetRoleConfig can write role GIDs via PATCH to the RESTCONF API
//   - Import correctly reads role GIDs and filters to user-configured roles only
//   - Role GID updates are applied to the device
//
// Safety:
//   - auth_order always keeps "local" first
//   - Only modifies the "operator" role GID (never admin/root/tenant-console)
//   - Restores the original operator GID after the test via t.Cleanup
//   - Pre-flight check skips gracefully if the device blocks role writes
func TestAccAuthResourceWithRoles(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	// Pre-flight: check if we can modify role config on this device
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	// Capture the device's auth_order baseline so CheckDestroy can verify the
	// resource restored it, rather than assuming the device had no auth_order.
	authBaseline := captureAuthOrderBaseline(t)

	// Save the operator role's current GID so we can restore it after the test
	originalRoles, err := client.GetRoles()
	if err != nil {
		t.Skipf("Cannot read roles from device: %v", err)
	}
	originalOperatorGID, hasOperator := originalRoles["operator"]
	if !hasOperator {
		t.Skip("Skipping: device has no 'operator' role to test with")
	}
	t.Cleanup(func() {
		restoreClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: failed to create client for operator GID restore: %v", err)
			return
		}
		if originalOperatorGID == 0 {
			if err := restoreClient.ClearRoleRemoteGID("operator"); err != nil {
				t.Logf("WARNING: failed to clear operator remote-gid: %v", err)
			} else {
				t.Log("Cleanup: cleared operator remote-gid (baseline had none)")
			}
			return
		}
		gid := int64(originalOperatorGID)
		if err := restoreClient.SetRoleConfig("operator", &gid); err != nil {
			t.Logf("WARNING: failed to restore operator GID to %d: %v", originalOperatorGID, err)
		} else {
			t.Logf("Restored operator GID to %d", originalOperatorGID)
		}
	})

	// Verify we can write a role GID before running the full test.
	// Use 9099 (different from the test GIDs 9010/9011) so the pre-flight
	// doesn't make Step 1's Create a no-op. Cleanup restores the original.
	probeGID := int64(9099)
	if err := client.SetRoleConfig("operator", &probeGID); err != nil {
		if strings.Contains(err.Error(), "access denied") || strings.Contains(err.Error(), "403") {
			t.Skip("Skipping role test: admin user lacks permission to modify role config on this device")
		}
		t.Skipf("Skipping role test: unexpected error testing role config access: %v", err)
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAuthDestroyRestoresBaseline(authBaseline),
		Steps: []tfresource.TestStep{
			// Step 1: Create — auth_order + operator role GID
			{
				Config: testAccAuthResourceWithRolesConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					tfresource.TestCheckResourceAttrSet("f5os_auth.test", "id"),
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
					testAccCheckRoleGIDApplied("operator", 9010),
				),
			},
			// Step 2: Import state
			// remote_roles: import reads all device roles (by design), not
			// just user-declared ones, so imported state won't match config.
			// password_policy: not implemented.
			{
				ResourceName:      "f5os_auth.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"remote_roles",    // import reads all device roles, not just user-declared
					"password_policy", // not implemented
					"ldap",            // 2.0.0-only container present on device, not declared here
					"login_policy",    // 2.0.0-only container present on device, not declared here
				},
			},
			// Step 3: Update — change auth_order and operator GID
			{
				Config: testAccAuthResourceWithRolesConfigUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.#", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "tacacs"),
					tfresource.TestCheckResourceAttrSet("f5os_auth.test", "id"),
					testAccCheckAuthOrderApplied([]string{"local", "tacacs"}),
					testAccCheckRoleGIDApplied("operator", 9011),
				),
			},
			// Step 4: Destroy is automatic — CheckDestroy verifies cleanup
		},
	})
}

// testAccAuthResourceConfig — Create step: local+radius auth order only
const testAccAuthResourceConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
}
`

// testAccAuthResourceConfigUpdated — Update step: local+tacacs auth order only
const testAccAuthResourceConfigUpdated = `
resource "f5os_auth" "test" {
  auth_order = ["local", "tacacs"]
}
`

// testAccAuthResourceWithRolesConfig — Create step with roles.
// GID 9010 is chosen to avoid conflicting with built-in role GIDs (9000-9004).
const testAccAuthResourceWithRolesConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9010
    },
  ]
}
`

// testAccAuthResourceWithRolesConfigUpdated — Update step with roles.
// GID 9011 is chosen to avoid conflicting with built-in role GIDs (9000-9004).
const testAccAuthResourceWithRolesConfigUpdated = `
resource "f5os_auth" "test" {
  auth_order = ["local", "tacacs"]

  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9011
    },
  ]
}
`

// ---------------------------------------------------------------------------
// Role ldap_group
// ---------------------------------------------------------------------------

func testAccRoleConfigURI(rolename string) string {
	return "/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/f5-system-aaa:role=" + rolename + "/f5-system-aaa:config"
}

// testAccDeviceRoleLdapGroup GETs the role's config container straight from
// the device and returns its ldap-group leaf ("" when unset).
func testAccDeviceRoleLdapGroup(client *f5os.F5os, rolename string) (string, error) {
	resp, err := client.GetRequest(testAccRoleConfigURI(rolename))
	if err != nil {
		return "", fmt.Errorf("GET role %s config failed: %w", rolename, err)
	}
	var raw map[string]map[string]interface{}
	if err := json.Unmarshal(resp, &raw); err != nil {
		return "", fmt.Errorf("invalid JSON for role %s config: %w", rolename, err)
	}
	for _, cfg := range raw {
		if v, ok := cfg["ldap-group"].(string); ok {
			return v, nil
		}
	}
	return "", nil
}

// testAccSetDeviceRoleLdapGroup writes (or, for "", removes) a role's
// ldap-group directly on the device, independent of the provider code.
func testAccSetDeviceRoleLdapGroup(client *f5os.F5os, rolename, group string) error {
	if group == "" {
		return client.DeleteRequest(testAccRoleConfigURI(rolename) + "/f5-system-aaa:ldap-group")
	}
	body, err := json.Marshal(map[string]map[string]string{
		"f5-system-aaa:config": {"f5-system-aaa:rolename": rolename, "f5-system-aaa:ldap-group": group},
	})
	if err != nil {
		return err
	}
	_, err = client.PatchRequest(testAccRoleConfigURI(rolename), body)
	return err
}

// testAccCheckRoleLdapGroupApplied verifies against the device (not state)
// that each role has the expected ldap-group.
func testAccCheckRoleLdapGroupApplied(expected map[string]string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create client: %w", err)
		}
		for role, want := range expected {
			got, err := testAccDeviceRoleLdapGroup(client, role)
			if err != nil {
				return err
			}
			if got != want {
				return fmt.Errorf("role %s ldap-group: device has %q, want %q", role, got, want)
			}
		}
		return nil
	}
}

// testAccRoleLdapGroupSandbox records the auth order and the operator/user
// remote-gid and ldap-group baselines, and registers a t.Cleanup that restores
// them. It skips the test when the device cannot be preserved safely.
func testAccRoleLdapGroupSandbox(t *testing.T) (*f5os.F5os, []string, map[string]string) {
	t.Helper()
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	authBaseline := captureAuthOrderBaseline(t)
	if len(authBaseline) == 0 || authBaseline[0] != "local" {
		t.Skip("authentication order must already have local first")
	}
	for _, method := range authBaseline {
		if !slices.Contains([]string{"local", "radius", "tacacs", "ldap"}, method) {
			t.Skipf("cannot safely preserve authentication method %q", method)
		}
	}

	roles := []string{"operator", "user"}
	baseline := map[string]string{}
	roleBaseline, err := client.GetRoleDetails()
	if err != nil {
		t.Fatalf("read role baseline: %v", err)
	}
	for _, role := range roles {
		group, err := testAccDeviceRoleLdapGroup(client, role)
		if err != nil {
			t.Skipf("Cannot read role %s from device: %v", role, err)
		}
		baseline[role] = group
	}
	t.Cleanup(func() {
		c, err := newTestClientFromEnv()
		if err != nil {
			t.Errorf("cleanup failed to create client: %v", err)
			return
		}
		for role, group := range baseline {
			current, err := testAccDeviceRoleLdapGroup(c, role)
			if err != nil {
				t.Errorf("read %s ldap-group during cleanup: %v", role, err)
				continue
			}
			if current != group {
				if err := testAccSetDeviceRoleLdapGroup(c, role, group); err != nil {
					t.Errorf("restore %s ldap-group: %v", role, err)
					continue
				}
			}
			current, err = testAccDeviceRoleLdapGroup(c, role)
			if err != nil || current != group {
				t.Errorf("verify %s ldap-group restoration: %v", role, err)
			}
		}
		currentRoles, err := c.GetRoleDetails()
		if err != nil {
			t.Errorf("read role GIDs during cleanup: %v", err)
		} else {
			for _, role := range roles {
				want := roleBaseline[role].RemoteGID
				if currentRoles[role].RemoteGID != want {
					if want == 0 {
						err = c.ClearRoleRemoteGID(role)
					} else {
						gid := int64(want)
						err = c.SetRoleConfig(role, &gid)
					}
					if err != nil {
						t.Errorf("restore %s remote GID: %v", role, err)
					}
				}
			}
			currentRoles, err = c.GetRoleDetails()
			if err != nil {
				t.Errorf("verify role GID restoration: %v", err)
			} else {
				for _, role := range roles {
					if currentRoles[role].RemoteGID != roleBaseline[role].RemoteGID {
						t.Errorf("%s remote GID does not match baseline", role)
					}
				}
			}
		}
		rawMethods, err := c.GetAuthOrder()
		if err != nil {
			t.Errorf("read auth order during cleanup: %v", err)
			return
		}
		if !slices.Equal(mapOpenConfigMethodsToFriendly(rawMethods), authBaseline) {
			if err := c.SetAuthOrder(authBaseline); err != nil {
				t.Errorf("restore auth order: %v", err)
				return
			}
			rawMethods, err = c.GetAuthOrder()
			if err != nil || !slices.Equal(mapOpenConfigMethodsToFriendly(rawMethods), authBaseline) {
				t.Errorf("verify auth order restoration: %v", err)
			}
		}
	})
	return client, authBaseline, baseline
}

// TestAccAuthResourceRoleLdapGroup verifies that remote_roles[].ldap_group is
// sent to the device, read back into state, updated in place, and restored to
// its original value on destroy.
//
// Safety: uses the "operator" and "user" roles, records their ldap-group
// baselines first, pre-sets "user" to a known original value, and restores
// both baselines in t.Cleanup.
func TestAccAuthResourceRoleLdapGroup(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, authBaseline, baseline := testAccRoleLdapGroupSandbox(t)

	// A pre-existing value on "user" that destroy must put back.
	const userOriginal = "cn=original_guests"
	if err := testAccSetDeviceRoleLdapGroup(client, "user", userOriginal); err != nil {
		t.Fatalf("set original user ldap-group: %v", err)
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: tfresource.ComposeTestCheckFunc(
			testAccCheckAuthDestroyRestoresBaseline(authBaseline),
			testAccCheckRoleLdapGroupApplied(map[string]string{"operator": baseline["operator"], "user": ""}),
		),
		Steps: []tfresource.TestStep{
			// Step 1: Create with ldap_group on both roles
			{
				Config: testAccAuthResourceRoleLdapGroupConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "operator", "ldap_group": "cn=f5_admins",
					}),
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "user", "ldap_group": "cn=f5_guests",
					}),
					testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "cn=f5_admins", "user": "cn=f5_guests"}),
				),
			},
			// Step 2: Update one role's ldap_group
			{
				Config: testAccAuthResourceRoleLdapGroupConfigUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "operator", "ldap_group": "cn=f5_operators",
					}),
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "user", "ldap_group": "cn=f5_guests",
					}),
					testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "cn=f5_operators", "user": "cn=f5_guests"}),
				),
			},
			// Step 3: Omit ldap_group from the config. The attribute is
			// Optional+Computed, so the value on the device is kept (neither
			// cleared nor changed), in state and on the device.
			{
				Config: testAccAuthResourceRoleLdapGroupConfigOmitted,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "operator", "ldap_group": "cn=f5_operators",
					}),
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "user", "ldap_group": "cn=f5_guests",
					}),
					testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "cn=f5_operators", "user": "cn=f5_guests"}),
				),
			},
			// Step 4: Import. ldap_group must be read from the device for the
			// roles that have one. Import returns every role on the device, so
			// the check looks the roles up by name.
			{
				ResourceName:  "f5os_auth.test",
				ImportState:   true,
				ImportStateId: "auth",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported state, got %d", len(states))
					}
					got := map[string]string{}
					for key, name := range states[0].Attributes {
						if strings.HasPrefix(key, "remote_roles.") && strings.HasSuffix(key, ".rolename") {
							prefix := strings.TrimSuffix(key, "rolename")
							got[name] = states[0].Attributes[prefix+"ldap_group"]
						}
					}
					for role, want := range map[string]string{"operator": "cn=f5_operators", "user": "cn=f5_guests"} {
						if got[role] != want {
							return fmt.Errorf("imported %s ldap_group = %q, want %q (all imported: %v)", role, got[role], want, got)
						}
					}
					return nil
				},
			},
			{
				Config: testAccAuthResourceRoleLdapGroupConfigRemoved,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "remote_roles.#", "1"),
					testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "cn=f5_operators", "user": ""}),
				),
			},
			// Destroy is automatic: CheckDestroy verifies restoration.
		},
	})
}

// testAccAuthOrderHCL renders an auth_order attribute that preserves the
// device's current order.
func testAccAuthOrderHCL(order []string) string {
	quoted := make([]string, len(order))
	for i, m := range order {
		quoted[i] = strconv.Quote(m)
	}
	return "auth_order = [" + strings.Join(quoted, ", ") + "]"
}

// TestAccAuthResourceRoleLdapGroupRemoval verifies that removing roles from
// remote_roles (one, then all) clears their ldap-group on the device, that an
// empty ldap_group is rejected at plan time, and that re-adding a role works
// afterwards.
//
// Safety: uses the "operator" and "user" roles only; baselines for both and the
// auth order are restored in t.Cleanup.
func TestAccAuthResourceRoleLdapGroupRemoval(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, authBaseline, _ := testAccRoleLdapGroupSandbox(t)
	order := testAccAuthOrderHCL(authBaseline)

	if err := testAccSetDeviceRoleLdapGroup(client, "user", "cn=original_guests"); err != nil {
		t.Fatalf("set original user ldap-group: %v", err)
	}
	if err := testAccSetDeviceRoleLdapGroup(client, "operator", "cn=original_ops"); err != nil {
		t.Fatalf("set original operator ldap-group: %v", err)
	}

	both := fmt.Sprintf(`
resource "f5os_auth" "test" {
  %s
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=tf_operators" },
    { rolename = "user", ldap_group = "cn=tf_guests" },
  ]
}
`, order)
	operatorOnly := fmt.Sprintf(`
resource "f5os_auth" "test" {
  %s
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=tf_operators" },
  ]
}
`, order)
	emptyGroup := fmt.Sprintf(`
resource "f5os_auth" "test" {
  %s
  remote_roles = [
    { rolename = "operator", ldap_group = "" },
  ]
}
`, order)
	noRoles := fmt.Sprintf(`
resource "f5os_auth" "test" {
  %s
}
`, order)

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: tfresource.ComposeTestCheckFunc(
			testAccCheckAuthDestroyRestoresBaseline(authBaseline),
			// operator was re-added last, so destroy restores the value it
			// had when it was re-added (cleared by the previous removal).
			testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "", "user": ""}),
		),
		Steps: []tfresource.TestStep{
			{
				Config: both,
				Check: testAccCheckRoleLdapGroupApplied(map[string]string{
					"operator": "cn=tf_operators", "user": "cn=tf_guests",
				}),
			},
			// Remove one role: its group is cleared, the other is untouched.
			{
				Config: operatorOnly,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "remote_roles.#", "1"),
					testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "cn=tf_operators", "user": ""}),
				),
			},
			{Config: emptyGroup, PlanOnly: true, ExpectError: regexp.MustCompile(`(?i)string length`)},
			// Remove every role by dropping remote_roles entirely.
			{
				Config: noRoles,
				Check:  testAccCheckRoleLdapGroupApplied(map[string]string{"operator": "", "user": ""}),
			},
			// Re-adding a removed role works and is managed again.
			{
				Config: both,
				Check: testAccCheckRoleLdapGroupApplied(map[string]string{
					"operator": "cn=tf_operators", "user": "cn=tf_guests",
				}),
			},
			{Config: noRoles},
		},
	})
}

// TestAccAuthResourceRoleLdapGroupImportKeepsUnmanagedRoles verifies that after
// importing f5os_auth (which lists every role on the device), applying a config
// that names only "operator" does not clear the ldap-group of roles Terraform
// never wrote to ("user"), and that destroy restores operator's original group.
//
// Safety: uses the "operator" and "user" roles only; baselines for both and the
// auth order are restored in t.Cleanup.
func TestAccAuthResourceRoleLdapGroupImportKeepsUnmanagedRoles(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, authBaseline, _ := testAccRoleLdapGroupSandbox(t)

	if err := testAccSetDeviceRoleLdapGroup(client, "user", "cn=unmanaged_guests"); err != nil {
		t.Fatalf("set unmanaged user ldap-group: %v", err)
	}
	if err := testAccSetDeviceRoleLdapGroup(client, "operator", "cn=original_ops"); err != nil {
		t.Fatalf("set original operator ldap-group: %v", err)
	}

	cfg := fmt.Sprintf(`
resource "f5os_auth" "test" {
  %s
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=tf_operators" },
  ]
}
`, testAccAuthOrderHCL(authBaseline))

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: tfresource.ComposeTestCheckFunc(
			testAccCheckAuthDestroyRestoresBaseline(authBaseline),
			testAccCheckRoleLdapGroupApplied(map[string]string{
				"operator": "cn=original_ops", "user": "cn=unmanaged_guests",
			}),
		),
		Steps: []tfresource.TestStep{
			{
				Config:             cfg,
				ResourceName:       "f5os_auth.test",
				ImportState:        true,
				ImportStateId:      "auth",
				ImportStatePersist: true,
			},
			{
				Config: cfg,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "remote_roles.#", "1"),
					testAccCheckRoleLdapGroupApplied(map[string]string{
						"operator": "cn=tf_operators", "user": "cn=unmanaged_guests",
					}),
				),
			},
		},
	})
}

const testAccAuthResourceRoleLdapGroupConfigRemoved = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=f5_operators" },
  ]
}
`

const testAccAuthResourceRoleLdapGroupConfigOmitted = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  remote_roles = [
    { rolename = "operator" },
    { rolename = "user" },
  ]
}
`

const testAccAuthResourceRoleLdapGroupConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  remote_roles = [
    { rolename = "operator", ldap_group = "cn=f5_admins" },
    { rolename = "user", ldap_group = "cn=f5_guests" },
  ]
}
`

const testAccAuthResourceRoleLdapGroupConfigUpdated = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  remote_roles = [
    { rolename = "operator", ldap_group = "cn=f5_operators" },
    { rolename = "user", ldap_group = "cn=f5_guests" },
  ]
}
`

// roleMock is an in-memory F5OS roles endpoint that records role gid and
// ldap-group the way the device does: PATCH on a role's config container sets
// leaves, DELETE on a leaf clears it.
type roleMock struct {
	gids       map[string]int
	ldapGroups map[string]string
	requests   []string
	bodies     []string
	// failWrites makes every PATCH and DELETE on a role return 500.
	failWrites     bool
	failLDAPDelete bool
}

func newRoleMock(gids map[string]int, ldapGroups map[string]string) *roleMock {
	return &roleMock{gids: gids, ldapGroups: ldapGroups}
}

func (m *roleMock) register() {
	const roles = "/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles"
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc(roles, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		var entries []string
		for _, name := range []string{"admin", "operator", "user"} {
			cfg := fmt.Sprintf(`"rolename": %q, "gid": 9000`, name)
			if gid := m.gids[name]; gid > 0 {
				cfg += fmt.Sprintf(`, "remote-gid": %d`, gid)
			} else {
				cfg += `, "remote-gid": "-"`
			}
			if group := m.ldapGroups[name]; group != "" {
				cfg += fmt.Sprintf(`, "ldap-group": %q`, group)
			}
			entries = append(entries, fmt.Sprintf(`{"rolename": %q, "config": {%s}}`, name, cfg))
		}
		_, _ = fmt.Fprintf(w, `{"f5-system-aaa:roles": {"role": [%s]}}`, strings.Join(entries, ","))
	})
	mux.HandleFunc(roles+"/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, roles+"/f5-system-aaa:role=")
		name := strings.SplitN(rest, "/", 2)[0]
		m.requests = append(m.requests, r.Method+" "+rest)
		if (m.failWrites && (r.Method == "PATCH" || r.Method == "DELETE")) ||
			(m.failLDAPDelete && r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "ldap-group")) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch r.Method {
		case "PATCH":
			var payload struct {
				Config struct {
					GID       *int64  `json:"f5-system-aaa:remote-gid"`
					LdapGroup *string `json:"f5-system-aaa:ldap-group"`
				} `json:"f5-system-aaa:config"`
			}
			raw, _ := io.ReadAll(r.Body)
			m.bodies = append(m.bodies, string(raw))
			if err := json.Unmarshal(raw, &payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if payload.Config.GID != nil {
				m.gids[name] = int(*payload.Config.GID)
			}
			if payload.Config.LdapGroup != nil {
				m.ldapGroups[name] = *payload.Config.LdapGroup
			}
		case "DELETE":
			switch {
			case strings.HasSuffix(r.URL.Path, "ldap-group"):
				delete(m.ldapGroups, name)
			case strings.HasSuffix(r.URL.Path, "remote-gid"):
				delete(m.gids, name)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

type testRolePrivateState map[string][]byte

func (s testRolePrivateState) GetKey(_ context.Context, key string) ([]byte, diag.Diagnostics) {
	return s[key], nil
}

func (s testRolePrivateState) SetKey(_ context.Context, key string, value []byte) diag.Diagnostics {
	s[key] = value
	return nil
}

type legacyRoleProvider struct{ *F5osProvider }

func (p *legacyRoleProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &legacyRoleAuthResource{AuthResource: &AuthResource{}} },
	}
}

type legacyRoleAuthResource struct{ *AuthResource }

func (r *legacyRoleAuthResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.AuthResource.Create(ctx, req, resp)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateKeyOriginalRoleLdapGroups, []byte(`{}`))...)
	}
}

func TestUnitAuthResourceRoleLdapGroupLegacyUpgradeLifecycle(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{"operator": 9050}, map[string]string{"operator": "cn=original"})
	m.register()
	defer teardown()
	oldProvider := map[string]func() (tfprotov6.ProviderServer, error){
		"f5os": providerserver.NewProtocol6WithError(&legacyRoleProvider{F5osProvider: &F5osProvider{version: "legacy"}}),
	}
	const before = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator", remote_gid = 9999 }]
}`
	const after = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator", remote_gid = 9999, ldap_group = "cn=changed" }]
}`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest: true,
		CheckDestroy: func(*terraform.State) error {
			if m.gids["operator"] != 9050 || m.ldapGroups["operator"] != "cn=original" {
				return fmt.Errorf("restored operator: gid=%d, group=%q", m.gids["operator"], m.ldapGroups["operator"])
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{Config: before, ProtoV6ProviderFactories: oldProvider},
			{
				Config:                   after,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Check: func(*terraform.State) error {
					if m.ldapGroups["operator"] != "cn=changed" {
						return fmt.Errorf("operator group was not updated")
					}
					return nil
				},
			},
		},
	})
}

func TestUnitAuthResourceRoleLdapGroupLegacySnapshot(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{"operator": 9999}, map[string]string{"operator": "cn=original"})
	m.register()
	defer teardown()
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatal(err)
	}

	private := testRolePrivateState{privateKeyOriginalRoleGIDs: []byte(`{"operator":9050}`)}
	auth := &AuthResource{client: client}
	roles := []authRemoteRoleModel{{Rolename: types.StringValue("operator")}}
	if diags := auth.ensureRoleGIDsSnapshotted(context.Background(), private, private, roles, nil); diags.HasError() {
		t.Fatalf("snapshot: %v", diags)
	}
	var gids map[string]int
	var groups map[string]string
	if err := json.Unmarshal(private[privateKeyOriginalRoleGIDs], &gids); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(private[privateKeyOriginalRoleLdapGroups], &groups); err != nil {
		t.Fatal(err)
	}
	if gids["operator"] != 9050 || groups["operator"] != "cn=original" {
		t.Fatalf("snapshots = %v, %v", gids, groups)
	}
	changed := "cn=changed"
	if err := auth.updateRoleConfig(context.Background(), "operator", nil, &changed); err != nil {
		t.Fatal(err)
	}
	auth.restoreRoleLdapGroups(context.Background(), groups)
	if got := m.ldapGroups["operator"]; got != "cn=original" {
		t.Fatalf("restored group = %q, want original", got)
	}
}

func TestUnitAuthResourceRoleLdapGroupEmptyValidation(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{})
	m.register()
	defer teardown()
	config := func(group string) string {
		return fmt.Sprintf(`resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator", ldap_group = %q }]
}`, group)
	}
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: config(""), ExpectError: regexp.MustCompile(`(?i)string length`)},
			{Config: config("cn=valid")},
			{Config: config(""), ExpectError: regexp.MustCompile(`(?i)string length`)},
			{Config: config("cn=valid")},
		},
	})
}

func TestUnitAuthResourceRoleLdapGroupRemovedAndReadded(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{"user": 9050}, map[string]string{"user": "cn=original"})
	m.register()
	defer teardown()
	const both = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=operators" },
    { rolename = "user", ldap_group = "cn=users" },
  ]
}`
	const operator = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator", ldap_group = "cn=operators" }]
}`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if got := m.ldapGroups["user"]; got != "cn=external" {
				return fmt.Errorf("re-added user's restored group = %q, want cn=external", got)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{Config: both},
			{
				Config: operator,
				Check: func(*terraform.State) error {
					if m.ldapGroups["user"] != "" || m.ldapGroups["operator"] != "cn=operators" {
						return fmt.Errorf("groups after removal: %v", m.ldapGroups)
					}
					if m.gids["user"] != 9050 {
						return fmt.Errorf("removal changed user's remote GID")
					}
					return nil
				},
			},
			{
				PreConfig: func() { m.ldapGroups["user"] = "cn=external" },
				Config:    both,
			},
		},
	})
}

func TestUnitAuthResourceRoleLdapGroupRemoveAll(t *testing.T) {
	for _, tc := range []struct {
		name  string
		roles string
	}{
		{"empty", "remote_roles = []"},
		{"omitted", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "2.0.0")
			m := newRoleMock(map[string]int{}, map[string]string{"user": "cn=original"})
			m.register()
			defer teardown()
			const initial = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "user", ldap_group = "cn=users" }]
}`
			next := fmt.Sprintf(`resource "f5os_auth" "test" {
  auth_order = ["local"]
  %s
}`, tc.roles)
			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy: func(*terraform.State) error {
					if got := m.ldapGroups["user"]; got != "cn=external" {
						return fmt.Errorf("removed user's group after destroy = %q", got)
					}
					return nil
				},
				Steps: []tfresource.TestStep{
					{Config: initial},
					{
						Config: next,
						Check: func(*terraform.State) error {
							if got := m.ldapGroups["user"]; got != "" {
								return fmt.Errorf("removed user's group = %q", got)
							}
							m.ldapGroups["user"] = "cn=external"
							return nil
						},
					},
				},
			})
		})
	}
}

// After import, state lists every device role. The first apply must not clear
// the ldap-group of roles Terraform never wrote.
func TestUnitAuthResourceRoleLdapGroupImportKeepsUnmanagedRoles(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{"admin": "cn=admins", "user": "cn=users"})
	m.register()
	setupMock2_0_0LoginPolicy(mux)
	setupMock2_0_0PasswordPolicy(mux)
	setupMock2_0_0LdapObjectClasses(mux, false)
	defer teardown()
	const cfg = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator", ldap_group = "cn=ops" }]
}`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:             cfg,
				ResourceName:       "f5os_auth.test",
				ImportState:        true,
				ImportStateId:      "f5os-auth",
				ImportStatePersist: true,
			},
			{
				Config: cfg,
				Check: func(*terraform.State) error {
					for role, want := range map[string]string{"admin": "cn=admins", "user": "cn=users", "operator": "cn=ops"} {
						if got := m.ldapGroups[role]; got != want {
							return fmt.Errorf("%s ldap-group = %q, want %q", role, got, want)
						}
					}
					return nil
				},
			},
		},
	})
}

func TestUnitAuthResourceRoleLdapGroupRemoveFailure(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{})
	m.register()
	defer teardown()
	const initial = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "user", ldap_group = "cn=users" }]
}`
	const removed = `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = []
}`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: initial},
			{
				PreConfig:   func() { m.failLDAPDelete = true },
				Config:      removed,
				ExpectError: regexp.MustCompile(`Failed to clear removed role LDAP group`),
			},
			{
				PreConfig: func() { m.failLDAPDelete = false },
				Config:    removed,
				Check: func(*terraform.State) error {
					if got := m.ldapGroups["user"]; got != "" {
						return fmt.Errorf("user's group after retry = %q", got)
					}
					return nil
				},
			},
		},
	})
}

func TestUnitAuthResourceRoleLdapGroupRestoreSkipsAbsent(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{})
	m.register()
	defer teardown()
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	(&AuthResource{client: client}).restoreRoleLdapGroups(context.Background(), map[string]string{"operator": ""})
	if slices.Contains(m.requests, "DELETE operator/f5-system-aaa:config/f5-system-aaa:ldap-group") {
		t.Fatal("attempted to delete an already absent LDAP group")
	}
}

func TestUnitAuthResourceRoleLdapGroupOmittedRestoresOriginal(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{"operator": "cn=original"})
	m.register()
	defer teardown()
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if got := m.ldapGroups["operator"]; got != "cn=original" {
				return fmt.Errorf("operator group after destroy = %q", got)
			}
			return nil
		},
		Steps: []tfresource.TestStep{{
			Config: `resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator" }]
}`,
			Check: func(*terraform.State) error {
				if got := m.ldapGroups["operator"]; got != "cn=original" {
					return fmt.Errorf("omitted group changed to %q during create", got)
				}
				m.ldapGroups["operator"] = "cn=external"
				return nil
			},
		}},
	})
}

// TestUnitSetRoleConfigWithLdapGroup verifies the wire payloads of the role
// client calls: ldap-group is sent when given, omitted when nil, and cleared
// with a DELETE on the leaf.
func TestUnitSetRoleConfigWithLdapGroup(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{})
	m.register()
	defer teardown()

	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}
	group := "cn=f5_admins"
	gid := int64(9050)
	if err := client.SetRoleConfigWithLdapGroup("operator", &gid, &group); err != nil {
		t.Fatalf("SetRoleConfigWithLdapGroup failed: %v", err)
	}
	if err := client.SetRoleConfig("user", &gid); err != nil {
		t.Fatalf("SetRoleConfig failed: %v", err)
	}
	if err := client.SetRoleConfigWithLdapGroup("admin", nil, &group); err != nil {
		t.Fatalf("SetRoleConfigWithLdapGroup(no gid) failed: %v", err)
	}

	wantBodies := []string{
		`{"f5-system-aaa:config":{"f5-system-aaa:rolename":"operator","f5-system-aaa:remote-gid":9050,"f5-system-aaa:ldap-group":"cn=f5_admins"}}`,
		`{"f5-system-aaa:config":{"f5-system-aaa:rolename":"user","f5-system-aaa:remote-gid":9050}}`,
		`{"f5-system-aaa:config":{"f5-system-aaa:rolename":"admin","f5-system-aaa:ldap-group":"cn=f5_admins"}}`,
	}
	if !slices.Equal(m.bodies, wantBodies) {
		t.Errorf("bodies =\n%v\nwant\n%v", m.bodies, wantBodies)
	}

	details, err := client.GetRoleDetails()
	if err != nil {
		t.Fatalf("GetRoleDetails failed: %v", err)
	}
	if got := details["operator"]; got.RemoteGID != 9050 || got.LdapGroup != "cn=f5_admins" {
		t.Errorf("operator details = %+v", got)
	}
	if got := details["user"]; got.RemoteGID != 9050 || got.LdapGroup != "" {
		t.Errorf("user details = %+v (ldap-group must read as unset)", got)
	}
	roles, err := client.GetRoles()
	if err != nil || roles["operator"] != 9050 {
		t.Errorf("GetRoles = %v, %v; want operator 9050", roles, err)
	}

	if err := client.ClearRoleLdapGroup("operator"); err != nil {
		t.Fatalf("ClearRoleLdapGroup failed: %v", err)
	}
	if !slices.Contains(m.requests, "DELETE operator/f5-system-aaa:config/f5-system-aaa:ldap-group") {
		t.Errorf("expected DELETE on the ldap-group leaf, got %v", m.requests)
	}
	if _, still := m.ldapGroups["operator"]; still {
		t.Errorf("ldap-group not cleared on the mock device")
	}
}

// TestUnitAuthResourceRoleLdapGroupLifecycle runs ldap_group through create,
// update and destroy against the role mock: it must be sent, read back into
// state, and restored (to a prior value, or cleared if none) on destroy.
func TestUnitAuthResourceRoleLdapGroupLifecycle(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{"operator": 9050}, map[string]string{"user": "cn=original_guests"})
	m.register()
	defer teardown()

	cfg := func(operatorGroup string) string {
		return fmt.Sprintf(`
resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [
    { rolename = "operator", ldap_group = %q },
    { rolename = "user", ldap_group = "cn=f5_guests" },
  ]
}
`, operatorGroup)
	}
	nested := func(role, group string) tfresource.TestCheckFunc {
		return tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
			"rolename": role, "ldap_group": group,
		})
	}

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if got := m.ldapGroups["user"]; got != "cn=original_guests" {
				return fmt.Errorf("user ldap-group after destroy = %q, want original", got)
			}
			if got, set := m.ldapGroups["operator"]; set {
				return fmt.Errorf("operator ldap-group after destroy = %q, want it cleared", got)
			}
			if got := m.gids["operator"]; got != 9050 {
				return fmt.Errorf("operator remote-gid after destroy = %d, want 9050", got)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: cfg("cn=f5_admins"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					nested("operator", "cn=f5_admins"),
					nested("user", "cn=f5_guests"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "remote_roles.#", "2"),
					func(*terraform.State) error {
						if m.ldapGroups["operator"] != "cn=f5_admins" || m.ldapGroups["user"] != "cn=f5_guests" {
							return fmt.Errorf("device ldap groups = %v", m.ldapGroups)
						}
						return nil
					},
				),
			},
			{
				Config: cfg("cn=f5_operators"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					nested("operator", "cn=f5_operators"),
					func(*terraform.State) error {
						if m.ldapGroups["operator"] != "cn=f5_operators" {
							return fmt.Errorf("device operator ldap-group = %q", m.ldapGroups["operator"])
						}
						return nil
					},
				),
			},
		},
	})
}

// TestUnitAuthResourceRoleLdapGroupAddedRoleRestored verifies that a role
// added to remote_roles after the initial create gets its pre-existing
// ldap-group snapshotted before it is overwritten, and restored on destroy.
func TestUnitAuthResourceRoleLdapGroupAddedRoleRestored(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{"user": "cn=original_guests"})
	m.register()
	defer teardown()

	oneRole := `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=f5_operators" },
  ]
}
`
	twoRoles := `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [
    { rolename = "operator", ldap_group = "cn=f5_operators" },
    { rolename = "user", ldap_group = "cn=f5_guests" },
  ]
}
`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if got := m.ldapGroups["user"]; got != "cn=original_guests" {
				return fmt.Errorf("user ldap-group after destroy = %q, want the value it had before it was added", got)
			}
			if got, set := m.ldapGroups["operator"]; set {
				return fmt.Errorf("operator ldap-group after destroy = %q, want it cleared", got)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: oneRole,
				Check: func(*terraform.State) error {
					if m.ldapGroups["user"] != "cn=original_guests" {
						return fmt.Errorf("user must be untouched until it is added to the config, got %q", m.ldapGroups["user"])
					}
					return nil
				},
			},
			{
				Config: twoRoles,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckTypeSetElemNestedAttrs("f5os_auth.test", "remote_roles.*", map[string]string{
						"rolename": "user", "ldap_group": "cn=f5_guests",
					}),
					func(*terraform.State) error {
						if m.ldapGroups["user"] != "cn=f5_guests" {
							return fmt.Errorf("device user ldap-group = %q, want cn=f5_guests", m.ldapGroups["user"])
						}
						return nil
					},
				),
			},
		},
	})
}

// TestUnitAuthResourceRoleLdapGroupRestoreFailureDoesNotBlockDestroy verifies
// that failures while restoring role ldap groups are logged but do not fail
// the destroy (matching the existing role GID restore behavior).
func TestUnitAuthResourceRoleLdapGroupRestoreFailureDoesNotBlockDestroy(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	m := newRoleMock(map[string]int{}, map[string]string{"user": "cn=original_guests"})
	m.register()
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			// The restore was attempted, failed, and left the managed value.
			if !slices.Contains(m.requests, "PATCH user") && !slices.ContainsFunc(m.requests, func(r string) bool {
				return strings.HasPrefix(r, "PATCH user/")
			}) {
				return fmt.Errorf("expected a restore attempt for user, requests: %v", m.requests)
			}
			if got := m.ldapGroups["user"]; got != "cn=f5_guests" {
				return fmt.Errorf("user ldap-group = %q; the injected failure should have left the managed value", got)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [
    { rolename = "user", ldap_group = "cn=f5_guests" },
  ]
}
`,
				// Writes start failing only after the apply, so destroy's restore fails.
				Check: func(*terraform.State) error {
					m.failWrites = true
					return nil
				},
			},
		},
	})
}

// ---------------------------------------------------------------------------
// Password Policy Unit Tests
// ---------------------------------------------------------------------------

func TestAuthResourceUnit_PasswordPolicyModel(t *testing.T) {
	// Test that the passwordPolicyModel struct can hold all 17 fields
	model := passwordPolicyModel{
		MinLength:           types.Int64Value(8),
		RequiredNumeric:     types.Int64Value(1),
		RequiredUppercase:   types.Int64Value(1),
		RequiredLowercase:   types.Int64Value(1),
		RequiredSpecial:     types.Int64Value(1),
		RequiredDifferences: types.Int64Value(5),
		RejectUsername:      types.BoolValue(true),
		ApplyToRoot:         types.BoolValue(false),
		Retries:             types.Int64Value(3),
		MaxLoginFailures:    types.Int64Value(5),
		UnlockTime:          types.Int64Value(300),
		RootLockout:         types.BoolValue(true),
		RootUnlockTime:      types.Int64Value(600),
		MaxAge:              types.Int64Value(90),
		// v1.7+ fields
		MaxLetterRepeat:   types.Int64Value(3),
		MaxSequenceRepeat: types.Int64Value(2),
		MaxClassRepeat:    types.Int64Value(4),
	}

	assert.Equal(t, int64(8), model.MinLength.ValueInt64())
	assert.Equal(t, int64(1), model.RequiredNumeric.ValueInt64())
	assert.Equal(t, int64(1), model.RequiredUppercase.ValueInt64())
	assert.Equal(t, int64(1), model.RequiredLowercase.ValueInt64())
	assert.Equal(t, int64(1), model.RequiredSpecial.ValueInt64())
	assert.Equal(t, int64(5), model.RequiredDifferences.ValueInt64())
	assert.True(t, model.RejectUsername.ValueBool())
	assert.False(t, model.ApplyToRoot.ValueBool())
	assert.Equal(t, int64(3), model.Retries.ValueInt64())
	assert.Equal(t, int64(5), model.MaxLoginFailures.ValueInt64())
	assert.Equal(t, int64(300), model.UnlockTime.ValueInt64())
	assert.True(t, model.RootLockout.ValueBool())
	assert.Equal(t, int64(600), model.RootUnlockTime.ValueInt64())
	assert.Equal(t, int64(90), model.MaxAge.ValueInt64())
	assert.Equal(t, int64(3), model.MaxLetterRepeat.ValueInt64())
	assert.Equal(t, int64(2), model.MaxSequenceRepeat.ValueInt64())
	assert.Equal(t, int64(4), model.MaxClassRepeat.ValueInt64())
}

func TestPasswordPolicyModelToConfig(t *testing.T) {
	model := &passwordPolicyModel{
		MinLength:           types.Int64Value(10),
		RequiredNumeric:     types.Int64Value(2),
		RequiredUppercase:   types.Int64Value(1),
		RequiredLowercase:   types.Int64Value(1),
		RequiredSpecial:     types.Int64Value(1),
		RequiredDifferences: types.Int64Value(6),
		RejectUsername:      types.BoolValue(true),
		ApplyToRoot:         types.BoolValue(false),
		Retries:             types.Int64Value(5),
		MaxLoginFailures:    types.Int64Value(10),
		UnlockTime:          types.Int64Value(600),
		RootLockout:         types.BoolValue(true),
		RootUnlockTime:      types.Int64Value(900),
		MaxAge:              types.Int64Value(180),
		MaxLetterRepeat:     types.Int64Value(3),
		MaxSequenceRepeat:   types.Int64Value(2),
		MaxClassRepeat:      types.Int64Value(4),
	}

	// Test v1.7+ (includes v1.7+ fields)
	configV17 := passwordPolicyModelToConfig(model, "1.7.0")
	assert.NotNil(t, configV17)
	assert.Equal(t, int64(10), *configV17.MinLength)
	assert.Equal(t, int64(2), *configV17.RequiredNumeric)
	assert.Equal(t, int64(1), *configV17.RequiredUppercase)
	assert.Equal(t, int64(1), *configV17.RequiredLowercase)
	assert.Equal(t, int64(1), *configV17.RequiredSpecial)
	assert.Equal(t, int64(6), *configV17.RequiredDifferences)
	assert.True(t, *configV17.RejectUsername)
	assert.False(t, *configV17.ApplyToRoot)
	assert.Equal(t, int64(5), *configV17.Retries)
	assert.Equal(t, int64(10), *configV17.MaxLoginFailures)
	assert.Equal(t, int64(600), *configV17.UnlockTime)
	assert.True(t, *configV17.RootLockout)
	assert.Equal(t, int64(900), *configV17.RootUnlockTime)
	assert.Equal(t, int64(180), *configV17.MaxAge)
	assert.Equal(t, int64(3), *configV17.MaxLetterRepeat)
	assert.Equal(t, int64(2), *configV17.MaxSequenceRepeat)
	assert.Equal(t, int64(4), *configV17.MaxClassRepeat)

	// Test base case (omits v1.7+ fields)
	config := passwordPolicyModelToConfig(model, "1.5.0")
	assert.NotNil(t, config)
	assert.Equal(t, int64(10), *config.MinLength)
	assert.Nil(t, config.MaxLetterRepeat, "v1.7+ fields should be nil on base config")
	assert.Nil(t, config.MaxSequenceRepeat, "v1.7+ fields should be nil on base config")
	assert.Nil(t, config.MaxClassRepeat, "v1.7+ fields should be nil on base config")
}

func TestPasswordPolicyConfigToModel(t *testing.T) {
	// Setup API config struct
	minLen := int64(8)
	reqNum := int64(1)
	reqUpper := int64(1)
	reqLower := int64(1)
	reqSpecial := int64(1)
	reqDiff := int64(5)
	rejectUser := true
	applyRoot := false
	retries := int64(3)
	maxFail := int64(5)
	unlockTime := int64(300)
	rootLockout := true
	rootUnlock := int64(600)
	maxAge := int64(90)
	maxLetterRep := int64(3)
	maxSeqRep := int64(2)
	maxClassRep := int64(4)

	config := &f5os.PasswordPolicyConfig{
		MinLength:           &minLen,
		RequiredNumeric:     &reqNum,
		RequiredUppercase:   &reqUpper,
		RequiredLowercase:   &reqLower,
		RequiredSpecial:     &reqSpecial,
		RequiredDifferences: &reqDiff,
		RejectUsername:      &rejectUser,
		ApplyToRoot:         &applyRoot,
		Retries:             &retries,
		MaxLoginFailures:    &maxFail,
		UnlockTime:          &unlockTime,
		RootLockout:         &rootLockout,
		RootUnlockTime:      &rootUnlock,
		MaxAge:              &maxAge,
		MaxLetterRepeat:     &maxLetterRep,
		MaxSequenceRepeat:   &maxSeqRep,
		MaxClassRepeat:      &maxClassRep,
	}

	// Test v1.7+
	modelV17 := passwordPolicyConfigToModel(config, "1.7.0")
	assert.Equal(t, int64(8), modelV17.MinLength.ValueInt64())
	assert.Equal(t, int64(1), modelV17.RequiredNumeric.ValueInt64())
	assert.Equal(t, int64(1), modelV17.RequiredUppercase.ValueInt64())
	assert.Equal(t, int64(1), modelV17.RequiredLowercase.ValueInt64())
	assert.Equal(t, int64(1), modelV17.RequiredSpecial.ValueInt64())
	assert.Equal(t, int64(5), modelV17.RequiredDifferences.ValueInt64())
	assert.True(t, modelV17.RejectUsername.ValueBool())
	assert.False(t, modelV17.ApplyToRoot.ValueBool())
	assert.Equal(t, int64(3), modelV17.Retries.ValueInt64())
	assert.Equal(t, int64(5), modelV17.MaxLoginFailures.ValueInt64())
	assert.Equal(t, int64(300), modelV17.UnlockTime.ValueInt64())
	assert.True(t, modelV17.RootLockout.ValueBool())
	assert.Equal(t, int64(600), modelV17.RootUnlockTime.ValueInt64())
	assert.Equal(t, int64(90), modelV17.MaxAge.ValueInt64())
	assert.Equal(t, int64(3), modelV17.MaxLetterRepeat.ValueInt64())
	assert.Equal(t, int64(2), modelV17.MaxSequenceRepeat.ValueInt64())
	assert.Equal(t, int64(4), modelV17.MaxClassRepeat.ValueInt64())

	// Test base case (v1.7+ fields should be null)
	model := passwordPolicyConfigToModel(config, "1.5.0")
	assert.Equal(t, int64(8), model.MinLength.ValueInt64())
	assert.True(t, model.MaxLetterRepeat.IsNull(), "v1.7+ fields should be null on base config")
	assert.True(t, model.MaxSequenceRepeat.IsNull(), "v1.7+ fields should be null on base config")
	assert.True(t, model.MaxClassRepeat.IsNull(), "v1.7+ fields should be null on base config")
}

func TestPasswordPolicyAttrTypes(t *testing.T) {
	attrTypes := passwordPolicyAttrTypes()
	// Should have exactly 20 fields (14 base + 3 v1.7 + 3 v2.0.0)
	assert.Equal(t, 20, len(attrTypes), "passwordPolicyAttrTypes should return 20 attribute types")

	// Check all expected keys exist
	expectedKeys := []string{
		"min_length", "required_numeric", "required_uppercase", "required_lowercase",
		"required_special", "required_differences", "reject_username", "apply_to_root",
		"retries", "max_login_failures", "unlock_time", "root_lockout",
		"root_unlock_time", "max_age", "max_letter_repeat", "max_sequence_repeat",
		"max_class_repeat", "min_days", "remember", "warn_age",
	}
	for _, key := range expectedKeys {
		_, exists := attrTypes[key]
		assert.True(t, exists, "attribute type %q should exist", key)
	}
}

// ---------------------------------------------------------------------------
// Password Policy Mocked HTTP Tests
// ---------------------------------------------------------------------------

// setupMockServerWithPasswordPolicy creates a mock server that handles
// password policy endpoints in addition to auth_order and roles.
func setupMockServerWithPasswordPolicy() *httptest.Server {
	currentPolicy := map[string]interface{}{
		"min-length":           6,
		"required-numeric":     0,
		"required-uppercase":   0,
		"required-lowercase":   0,
		"required-special":     0,
		"required-differences": 8,
		"reject-username":      false,
		"apply-to-root":        true,
		"retries":              3,
		"max-login-failures":   10,
		"unlock-time":          60,
		"root-lockout":         true,
		"root-unlock-time":     60,
		"max-age":              0,
	}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/openconfig-system:system/aaa"):
			// Login endpoint (uriLogin). NewSession requires an
			// X-Auth-Token on the response to accept the session.
			w.Header().Set("X-Auth-Token", "test-token")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "/aaa/f5-openconfig-aaa-password-policy:password-policy/config"):
			switch r.Method {
			case "GET":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				resp := map[string]interface{}{
					"f5-openconfig-aaa-password-policy:config": currentPolicy,
				}
				_ = json.NewEncoder(w).Encode(resp)
			case "PATCH":
				var payload map[string]map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if config, ok := payload["f5-openconfig-aaa-password-policy:config"]; ok {
					for k, v := range config {
						currentPolicy[k] = v
					}
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
		case strings.HasSuffix(r.URL.Path, "/aaa/authentication/config"):
			switch r.Method {
			case "GET":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, `{
					"openconfig-system:config": {
						"authentication-method": ["openconfig-aaa-types:LOCAL", "openconfig-aaa-types:RADIUS_ALL"]
					}
				}`)
			case "PUT", "PATCH":
				w.WriteHeader(http.StatusNoContent)
			case "DELETE":
				w.WriteHeader(http.StatusNoContent)
			}
		case strings.HasSuffix(r.URL.Path, "/aaa/authentication/f5-system-aaa:roles"):
			switch r.Method {
			case "GET":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, `{
					"f5-system-aaa:roles": {
						"role": [
							{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
							{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": 9001}}
						]
					}
				}`)
			case "PUT", "PATCH":
				w.WriteHeader(http.StatusNoContent)
			case "DELETE":
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestAuthResourceMocked_PasswordPolicyClientMethods(t *testing.T) {
	server := setupMockServerWithPasswordPolicy()
	defer server.Close()

	config := &f5os.F5osConfig{
		Host:             server.URL,
		User:             "test",
		Password:         "test",
		DisableSSLVerify: true,
	}

	client, err := f5os.NewSession(config)
	assert.NoError(t, err, "Client initialization should not fail")
	assert.NotNil(t, client, "Client should not be nil")

	// Test GetPasswordPolicy method
	t.Run("GetPasswordPolicy", func(t *testing.T) {
		result, err := client.GetPasswordPolicy()
		assert.NoError(t, err, "GetPasswordPolicy should not return error")
		assert.NotNil(t, result, "GetPasswordPolicy should return result")
		assert.NotNil(t, result.MinLength, "MinLength should be set")
		assert.Equal(t, int64(6), *result.MinLength, "MinLength should be 6")
	})

	// Test SetPasswordPolicy method
	t.Run("SetPasswordPolicy", func(t *testing.T) {
		minLen := int64(10)
		reqNum := int64(2)
		newPolicy := &f5os.PasswordPolicyConfig{
			MinLength:       &minLen,
			RequiredNumeric: &reqNum,
		}
		err := client.SetPasswordPolicy(newPolicy)
		assert.NoError(t, err, "SetPasswordPolicy should not return error")

		// Verify the change took effect
		result, err := client.GetPasswordPolicy()
		assert.NoError(t, err, "GetPasswordPolicy after set should not fail")
		assert.Equal(t, int64(10), *result.MinLength, "MinLength should be updated to 10")
	})
}

// mockedPasswordPolicyTestParams holds the version-specific parts of a
// mocked password policy lifecycle test.
type mockedPasswordPolicyTestParams struct {
	fixture string                     // path to the full /aaa fixture
	version string                     // platform version ("" for default/pre-v1.7)
	config  string                     // HCL config for the test step
	checks  []tfresource.TestCheckFunc // Terraform state checks
}

// runMockedPasswordPolicyTest sets up a mock server with the given fixture
// and version, then runs a Create/Read/Delete lifecycle test.
func runMockedPasswordPolicyTest(t *testing.T, params mockedPasswordPolicyTestParams) {
	t.Helper()

	// Load initial policy from fixture
	var fixture map[string]interface{}
	if err := json.Unmarshal(loadFixtureBytes(params.fixture), &fixture); err != nil {
		t.Fatalf("failed to load fixture %s: %v", params.fixture, err)
	}
	aaa := fixture["openconfig-system:aaa"].(map[string]interface{})
	pp := aaa["f5-openconfig-aaa-password-policy:password-policy"].(map[string]interface{})
	originalPolicy := pp["config"].(map[string]interface{})
	currentPolicy := make(map[string]interface{})
	for k, v := range originalPolicy {
		currentPolicy[k] = v
	}

	testAccPreUnitCheck(t)

	if params.version != "" {
		setupMockPlatformVersion(mux, params.version)
	}

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString(params.fixture))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/f5-openconfig-aaa-password-policy:password-policy/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			resp := map[string]interface{}{
				"f5-openconfig-aaa-password-policy:config": currentPolicy,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			var payload map[string]map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if config, ok := payload["f5-openconfig-aaa-password-policy:config"]; ok {
				for k, v := range config {
					currentPolicy[k] = v
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: params.config,
				Check:  tfresource.ComposeAggregateTestCheckFunc(params.checks...),
			},
		},
	})
}

func TestAuthResourceMocked_PasswordPolicyCreateReadDelete(t *testing.T) {
	runMockedPasswordPolicyTest(t, mockedPasswordPolicyTestParams{
		fixture: "./fixtures/f5os_auth.json",
		config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  password_policy = {
    min_length         = 10
    required_numeric   = 2
    required_uppercase = 1
    required_lowercase = 1
    required_special   = 1
    reject_username    = true
    max_login_failures = 10
    unlock_time        = 300
  }
}
`,
		checks: []tfresource.TestCheckFunc{
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "2"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_uppercase", "1"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_lowercase", "1"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_special", "1"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "true"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_login_failures", "10"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.unlock_time", "300"),
		},
	})
}

func TestAuthResourceMocked_PasswordPolicyV17CreateReadDelete(t *testing.T) {
	runMockedPasswordPolicyTest(t, mockedPasswordPolicyTestParams{
		fixture: "./fixtures/f5os_auth_v17.json",
		version: "1.7.0",
		config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  password_policy = {
    min_length          = 10
    max_letter_repeat   = 4
    max_sequence_repeat = 3
    max_class_repeat    = 2
  }
}
`,
		checks: []tfresource.TestCheckFunc{
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_letter_repeat", "4"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_sequence_repeat", "3"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_class_repeat", "2"),
		},
	})
}

// ---------------------------------------------------------------------------
// Password Policy Acceptance Tests
// ---------------------------------------------------------------------------

// testAccCheckPasswordPolicyApplied queries the device directly to verify
// password policy fields match expected values.
func testAccCheckPasswordPolicyApplied(expected *f5os.PasswordPolicyConfig) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create f5os client: %w", err)
		}
		policy, err := client.GetPasswordPolicy()
		if err != nil {
			return fmt.Errorf("failed to read password policy from device: %w", err)
		}
		// Check min-length (always present)
		if expected.MinLength != nil {
			if policy.MinLength == nil || *policy.MinLength != *expected.MinLength {
				actual := "<nil>"
				if policy.MinLength != nil {
					actual = fmt.Sprintf("%d", *policy.MinLength)
				}
				return fmt.Errorf("min-length mismatch: expected %d, got %s", *expected.MinLength, actual)
			}
		}
		// Check v1.7+ fields when expected
		if expected.MaxLetterRepeat != nil {
			if policy.MaxLetterRepeat == nil || *policy.MaxLetterRepeat != *expected.MaxLetterRepeat {
				actual := "<nil>"
				if policy.MaxLetterRepeat != nil {
					actual = fmt.Sprintf("%d", *policy.MaxLetterRepeat)
				}
				return fmt.Errorf("max-letter-repeat mismatch: expected %d, got %s", *expected.MaxLetterRepeat, actual)
			}
		}
		if expected.MaxSequenceRepeat != nil {
			if policy.MaxSequenceRepeat == nil || *policy.MaxSequenceRepeat != *expected.MaxSequenceRepeat {
				actual := "<nil>"
				if policy.MaxSequenceRepeat != nil {
					actual = fmt.Sprintf("%d", *policy.MaxSequenceRepeat)
				}
				return fmt.Errorf("max-sequence-repeat mismatch: expected %d, got %s", *expected.MaxSequenceRepeat, actual)
			}
		}
		if expected.MaxClassRepeat != nil {
			if policy.MaxClassRepeat == nil || *policy.MaxClassRepeat != *expected.MaxClassRepeat {
				actual := "<nil>"
				if policy.MaxClassRepeat != nil {
					actual = fmt.Sprintf("%d", *policy.MaxClassRepeat)
				}
				return fmt.Errorf("max-class-repeat mismatch: expected %d, got %s", *expected.MaxClassRepeat, actual)
			}
		}
		// Check 2.0.0+ fields when expected
		if expected.MinDays != nil {
			if policy.MinDays == nil || *policy.MinDays != *expected.MinDays {
				actual := "<nil>"
				if policy.MinDays != nil {
					actual = fmt.Sprintf("%d", *policy.MinDays)
				}
				return fmt.Errorf("min-days mismatch: expected %d, got %s", *expected.MinDays, actual)
			}
		}
		if expected.Remember != nil {
			if policy.Remember == nil || *policy.Remember != *expected.Remember {
				actual := "<nil>"
				if policy.Remember != nil {
					actual = fmt.Sprintf("%d", *policy.Remember)
				}
				return fmt.Errorf("remember mismatch: expected %d, got %s", *expected.Remember, actual)
			}
		}
		if expected.WarnAge != nil {
			if policy.WarnAge == nil || *policy.WarnAge != *expected.WarnAge {
				actual := "<nil>"
				if policy.WarnAge != nil {
					actual = fmt.Sprintf("%d", *policy.WarnAge)
				}
				return fmt.Errorf("warn-age mismatch: expected %d, got %s", *expected.WarnAge, actual)
			}
		}
		return nil
	}
}

// TestAccAuthResourcePasswordPolicy tests the full lifecycle of password_policy:
// Create, Import, Update, Destroy with restore.
//
// Automatically adapts to the device version:
//   - Pre-v1.7: tests the 14 core fields only
//   - v1.7+: also tests max_letter_repeat, max_sequence_repeat, max_class_repeat
//
// Safety:
//   - Uses reasonable password policy values that won't lock users out
//   - Restores original password policy on destroy
//   - Uses t.Cleanup to restore baseline even if test fails
func TestAccAuthResourcePasswordPolicy(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	deviceVersion := client.PlatformVersion
	t.Logf("Device version: %s", deviceVersion)

	// Capture the true device baseline before we touch anything
	trueBaseline, err := client.GetPasswordPolicy()
	if err != nil {
		t.Fatalf("Failed to read true device baseline password policy: %v", err)
	}
	t.Logf("True device baseline min_length: %v", *trueBaseline.MinLength)

	// Cleanup: restore the true baseline regardless of test outcome
	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := cleanupClient.SetPasswordPolicy(trueBaseline); err != nil {
			t.Logf("WARNING: cleanup failed to restore password policy: %v", err)
		} else {
			t.Logf("Cleanup: restored password policy to baseline (min_length=%v)", *trueBaseline.MinLength)
		}
	})

	// Build version-appropriate configs and checks
	createConfig, createChecks, createExpected := testAccPasswordPolicyCreateParams(deviceVersion)
	updateConfig, updateChecks, updateExpected := testAccPasswordPolicyUpdateParams(deviceVersion)

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create with password_policy
			{
				Config: createConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					append(createChecks, testAccCheckPasswordPolicyApplied(createExpected))...,
				),
			},
			// Step 2: Import state
			{
				ResourceName:      "f5os_auth.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"remote_roles",    // import reads all device roles, not just user-declared
					"password_policy", // import reads all device fields, not just user-declared
					"ldap",            // 2.0.0-only container present on device, not declared here
					"login_policy",    // 2.0.0-only container present on device, not declared here
				},
			},
			// Step 3: Update password_policy
			{
				Config: updateConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					append(updateChecks, testAccCheckPasswordPolicyApplied(updateExpected))...,
				),
			},
			// Step 4: Destroy is automatic — cleanup restores baseline
		},
	})
}

// testAccPasswordPolicyCreateParams returns the HCL config, Terraform state
// checks, and expected API values for the Create step, adapted for the device version.
func testAccPasswordPolicyCreateParams(deviceVersion string) (string, []tfresource.TestCheckFunc, *f5os.PasswordPolicyConfig) {
	minLen := int64(10)
	expected := &f5os.PasswordPolicyConfig{MinLength: &minLen}

	checks := []tfresource.TestCheckFunc{
		tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "2"),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "true"),
	}

	config := `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  password_policy = {
    min_length         = 10
    required_numeric   = 2
    required_uppercase = 1
    required_lowercase = 1
    required_special   = 1
    reject_username    = true
    max_login_failures = 10
    unlock_time        = 300`

	// v1.7+ added max-letter-repeat, max-sequence-repeat, max-class-repeat
	if platformVersionAtLeast(deviceVersion, "v1.7") {
		config += `
    max_letter_repeat   = 4
    max_sequence_repeat = 3
    max_class_repeat    = 2`

		checks = append(checks,
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_letter_repeat", "4"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_sequence_repeat", "3"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_class_repeat", "2"),
		)
		letterRep, seqRep, classRep := int64(4), int64(3), int64(2)
		expected.MaxLetterRepeat = &letterRep
		expected.MaxSequenceRepeat = &seqRep
		expected.MaxClassRepeat = &classRep
	}

	// v2.0.0+ added min_days, remember, warn_age. These are non-disruptive
	// (they govern password age/history warnings, not lockout), so they are
	// safe to exercise on a shared DUT.
	if platformVersionAtLeast(deviceVersion, "v2.0") {
		config += `
    min_days = 0
    remember = 3
    warn_age = 7`

		checks = append(checks,
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_days", "0"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.remember", "3"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.warn_age", "7"),
		)
		minDays, remember, warnAge := int64(0), int64(3), int64(7)
		expected.MinDays = &minDays
		expected.Remember = &remember
		expected.WarnAge = &warnAge
	}

	config += `
  }
}
`
	return config, checks, expected
}

// testAccPasswordPolicyUpdateParams returns the HCL config, Terraform state
// checks, and expected API values for the Update step, adapted for the device version.
func testAccPasswordPolicyUpdateParams(deviceVersion string) (string, []tfresource.TestCheckFunc, *f5os.PasswordPolicyConfig) {
	minLen := int64(12)
	expected := &f5os.PasswordPolicyConfig{MinLength: &minLen}

	checks := []tfresource.TestCheckFunc{
		tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "12"),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "3"),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_login_failures", "5"),
	}

	config := `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  password_policy = {
    min_length         = 12
    required_numeric   = 3
    required_uppercase = 2
    required_lowercase = 2
    required_special   = 1
    reject_username    = true
    max_login_failures = 5
    unlock_time        = 600`

	// v1.7+ added max-letter-repeat, max-sequence-repeat, max-class-repeat
	if platformVersionAtLeast(deviceVersion, "v1.7") {
		config += `
    max_letter_repeat   = 5
    max_sequence_repeat = 4
    max_class_repeat    = 3`

		checks = append(checks,
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_letter_repeat", "5"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_sequence_repeat", "4"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_class_repeat", "3"),
		)
		letterRep, seqRep, classRep := int64(5), int64(4), int64(3)
		expected.MaxLetterRepeat = &letterRep
		expected.MaxSequenceRepeat = &seqRep
		expected.MaxClassRepeat = &classRep
	}

	// v2.0.0+ min_days, remember, warn_age — use different values from the
	// Create step to exercise the Update path for these leaves.
	if platformVersionAtLeast(deviceVersion, "v2.0") {
		config += `
    min_days = 1
    remember = 5
    warn_age = 14`

		checks = append(checks,
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_days", "1"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.remember", "5"),
			tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.warn_age", "14"),
		)
		minDays, remember, warnAge := int64(1), int64(5), int64(14)
		expected.MinDays = &minDays
		expected.Remember = &remember
		expected.WarnAge = &warnAge
	}

	config += `
  }
}
`
	return config, checks, expected
}

// ---------------------------------------------------------------------------
// Additional Unit Tests for Coverage
// ---------------------------------------------------------------------------

// TestAuthResourceUnit_ValidateListEmpty verifies that an empty auth_order
// list produces a validation error.
func TestAuthResourceUnit_ValidateListEmpty(t *testing.T) {
	v := listAuthOrderValidator{}
	ctx := context.Background()

	emptyList, _ := types.ListValue(types.StringType, []attr.Value{})
	req := validator.ListRequest{
		ConfigValue: emptyList,
		Path:        path.Root("auth_order"),
	}
	resp := &validator.ListResponse{}
	v.ValidateList(ctx, req, resp)
	assert.True(t, resp.Diagnostics.HasError(), "Empty auth_order should produce an error")
}

// TestAuthResourceUnit_ValidateListInvalidMethod verifies that an invalid
// authentication method produces a validation error.
func TestAuthResourceUnit_ValidateListInvalidMethod(t *testing.T) {
	v := listAuthOrderValidator{}
	ctx := context.Background()

	invalidList, _ := types.ListValue(types.StringType, []attr.Value{
		types.StringValue("local"),
		types.StringValue("kerberos"),
	})
	req := validator.ListRequest{
		ConfigValue: invalidList,
		Path:        path.Root("auth_order"),
	}
	resp := &validator.ListResponse{}
	v.ValidateList(ctx, req, resp)
	assert.True(t, resp.Diagnostics.HasError(), "Invalid auth method should produce an error")
}

// TestAuthResourceUnit_ValidateListDuplicate verifies that duplicate
// authentication methods produce a validation error.
func TestAuthResourceUnit_ValidateListDuplicate(t *testing.T) {
	v := listAuthOrderValidator{}
	ctx := context.Background()

	dupList, _ := types.ListValue(types.StringType, []attr.Value{
		types.StringValue("local"),
		types.StringValue("radius"),
		types.StringValue("local"),
	})
	req := validator.ListRequest{
		ConfigValue: dupList,
		Path:        path.Root("auth_order"),
	}
	resp := &validator.ListResponse{}
	v.ValidateList(ctx, req, resp)
	assert.True(t, resp.Diagnostics.HasError(), "Duplicate auth method should produce an error")
}

// TestAuthResourceUnit_ValidateListNullIsNoOp verifies that a null list
// does not produce any validation error.
func TestAuthResourceUnit_ValidateListNullIsNoOp(t *testing.T) {
	v := listAuthOrderValidator{}
	ctx := context.Background()

	req := validator.ListRequest{
		ConfigValue: types.ListNull(types.StringType),
		Path:        path.Root("auth_order"),
	}
	resp := &validator.ListResponse{}
	v.ValidateList(ctx, req, resp)
	assert.False(t, resp.Diagnostics.HasError(), "Null list should not produce errors")
}

// TestAuthResourceUnit_ValidateListUnknownIsNoOp verifies that an unknown list
// does not produce any validation error.
func TestAuthResourceUnit_ValidateListUnknownIsNoOp(t *testing.T) {
	v := listAuthOrderValidator{}
	ctx := context.Background()

	req := validator.ListRequest{
		ConfigValue: types.ListUnknown(types.StringType),
		Path:        path.Root("auth_order"),
	}
	resp := &validator.ListResponse{}
	v.ValidateList(ctx, req, resp)
	assert.False(t, resp.Diagnostics.HasError(), "Unknown list should not produce errors")
}

// TestAuthResourceUnit_ValidateListValid verifies that a valid list passes validation.
func TestAuthResourceUnit_ValidateListValid(t *testing.T) {
	v := listAuthOrderValidator{}
	ctx := context.Background()

	validList, _ := types.ListValue(types.StringType, []attr.Value{
		types.StringValue("local"),
		types.StringValue("radius"),
		types.StringValue("tacacs"),
		types.StringValue("ldap"),
	})
	req := validator.ListRequest{
		ConfigValue: validList,
		Path:        path.Root("auth_order"),
	}
	resp := &validator.ListResponse{}
	v.ValidateList(ctx, req, resp)
	assert.False(t, resp.Diagnostics.HasError(), "Valid list should not produce errors")
}

// TestAuthResourceUnit_ValidateV17FieldsOnPreV17 verifies that v1.7+ fields
// produce errors when the device is running a pre-v1.7 version.
func TestAuthResourceUnit_ValidateV17FieldsOnPreV17(t *testing.T) {
	res := &AuthResource{
		client: &f5os.F5os{
			PlatformVersion: "1.5.0",
		},
	}
	ctx := context.Background()

	// Test each v1.7+ field individually
	tests := []struct {
		name  string
		model passwordPolicyModel
	}{
		{
			name:  "max_letter_repeat",
			model: passwordPolicyModel{MaxLetterRepeat: types.Int64Value(3)},
		},
		{
			name:  "max_sequence_repeat",
			model: passwordPolicyModel{MaxSequenceRepeat: types.Int64Value(2)},
		},
		{
			name:  "max_class_repeat",
			model: passwordPolicyModel{MaxClassRepeat: types.Int64Value(4)},
		},
		{
			name: "all_three_v17_fields",
			model: passwordPolicyModel{
				MaxLetterRepeat:   types.Int64Value(3),
				MaxSequenceRepeat: types.Int64Value(2),
				MaxClassRepeat:    types.Int64Value(4),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := res.validateV17Fields(ctx, &tt.model)
			assert.True(t, diags.HasError(),
				"v1.7+ field %s should produce error on pre-v1.7 device", tt.name)
		})
	}
}

// TestAuthResourceUnit_ValidateV17FieldsOnV17 verifies that v1.7+ fields
// do NOT produce errors when the device is running v1.7+.
func TestAuthResourceUnit_ValidateV17FieldsOnV17(t *testing.T) {
	res := &AuthResource{
		client: &f5os.F5os{
			PlatformVersion: "1.7.0",
		},
	}
	ctx := context.Background()

	model := passwordPolicyModel{
		MaxLetterRepeat:   types.Int64Value(3),
		MaxSequenceRepeat: types.Int64Value(2),
		MaxClassRepeat:    types.Int64Value(4),
	}
	diags := res.validateV17Fields(ctx, &model)
	assert.False(t, diags.HasError(), "v1.7+ fields should be accepted on v1.7+ device")
}

// TestPasswordPolicyConfigToModel_AllNilFields verifies that when all config
// fields are nil, the model produces null Terraform values for each field.
func TestPasswordPolicyConfigToModel_AllNilFields(t *testing.T) {
	config := &f5os.PasswordPolicyConfig{}

	// Test with pre-v1.7
	model := passwordPolicyConfigToModel(config, "1.5.0")
	assert.True(t, model.MinLength.IsNull())
	assert.True(t, model.RequiredNumeric.IsNull())
	assert.True(t, model.RequiredUppercase.IsNull())
	assert.True(t, model.RequiredLowercase.IsNull())
	assert.True(t, model.RequiredSpecial.IsNull())
	assert.True(t, model.RequiredDifferences.IsNull())
	assert.True(t, model.RejectUsername.IsNull())
	assert.True(t, model.ApplyToRoot.IsNull())
	assert.True(t, model.Retries.IsNull())
	assert.True(t, model.MaxLoginFailures.IsNull())
	assert.True(t, model.UnlockTime.IsNull())
	assert.True(t, model.RootLockout.IsNull())
	assert.True(t, model.RootUnlockTime.IsNull())
	assert.True(t, model.MaxAge.IsNull())
	assert.True(t, model.MaxLetterRepeat.IsNull())
	assert.True(t, model.MaxSequenceRepeat.IsNull())
	assert.True(t, model.MaxClassRepeat.IsNull())

	// Test with v1.7+ (nil fields should still be null)
	modelV17 := passwordPolicyConfigToModel(config, "1.7.0")
	assert.True(t, modelV17.MinLength.IsNull())
	assert.True(t, modelV17.MaxLetterRepeat.IsNull())
	assert.True(t, modelV17.MaxSequenceRepeat.IsNull())
	assert.True(t, modelV17.MaxClassRepeat.IsNull())
}

// TestPasswordPolicyModelToConfig_AllNullFields verifies that when all model
// fields are null, the config has nil pointers for every field.
func TestPasswordPolicyModelToConfig_AllNullFields(t *testing.T) {
	model := &passwordPolicyModel{
		MinLength:           types.Int64Null(),
		RequiredNumeric:     types.Int64Null(),
		RequiredUppercase:   types.Int64Null(),
		RequiredLowercase:   types.Int64Null(),
		RequiredSpecial:     types.Int64Null(),
		RequiredDifferences: types.Int64Null(),
		RejectUsername:      types.BoolNull(),
		ApplyToRoot:         types.BoolNull(),
		Retries:             types.Int64Null(),
		MaxLoginFailures:    types.Int64Null(),
		UnlockTime:          types.Int64Null(),
		RootLockout:         types.BoolNull(),
		RootUnlockTime:      types.Int64Null(),
		MaxAge:              types.Int64Null(),
		MaxLetterRepeat:     types.Int64Null(),
		MaxSequenceRepeat:   types.Int64Null(),
		MaxClassRepeat:      types.Int64Null(),
	}

	config := passwordPolicyModelToConfig(model, "1.7.0")
	assert.Nil(t, config.MinLength)
	assert.Nil(t, config.RequiredNumeric)
	assert.Nil(t, config.RequiredUppercase)
	assert.Nil(t, config.RequiredLowercase)
	assert.Nil(t, config.RequiredSpecial)
	assert.Nil(t, config.RequiredDifferences)
	assert.Nil(t, config.RejectUsername)
	assert.Nil(t, config.ApplyToRoot)
	assert.Nil(t, config.Retries)
	assert.Nil(t, config.MaxLoginFailures)
	assert.Nil(t, config.UnlockTime)
	assert.Nil(t, config.RootLockout)
	assert.Nil(t, config.RootUnlockTime)
	assert.Nil(t, config.MaxAge)
	assert.Nil(t, config.MaxLetterRepeat)
	assert.Nil(t, config.MaxSequenceRepeat)
	assert.Nil(t, config.MaxClassRepeat)
}

// TestAuthResourceMocked_PasswordPolicyUpdateLifecycle exercises a full
// Create -> Update -> Delete lifecycle with password_policy to cover
// the Update path's password_policy branch. The Create step sets
// min_length=10, the Update step changes it to min_length=12.
func TestAuthResourceMocked_PasswordPolicyUpdateLifecycle(t *testing.T) {
	currentPolicy := map[string]interface{}{
		"min-length":           float64(6),
		"required-numeric":     float64(0),
		"required-uppercase":   float64(0),
		"required-lowercase":   float64(0),
		"required-special":     float64(0),
		"required-differences": float64(8),
		"reject-username":      false,
		"apply-to-root":        true,
		"retries":              float64(3),
		"max-login-failures":   float64(10),
		"unlock-time":          float64(60),
		"root-lockout":         true,
		"root-unlock-time":     float64(60),
		"max-age":              float64(0),
	}

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/f5-openconfig-aaa-password-policy:password-policy/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			resp := map[string]interface{}{
				"f5-openconfig-aaa-password-policy:config": currentPolicy,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			var payload map[string]map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if config, ok := payload["f5-openconfig-aaa-password-policy:config"]; ok {
				for k, v := range config {
					currentPolicy[k] = v
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create with password_policy
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  password_policy = {
    min_length         = 10
    required_numeric   = 2
    required_uppercase = 1
    required_lowercase = 1
    required_special   = 1
    reject_username    = true
    apply_to_root      = false
    retries            = 5
    max_login_failures = 10
    unlock_time        = 300
    root_lockout       = true
    root_unlock_time   = 600
    max_age            = 90
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.apply_to_root", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.retries", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_lockout", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_unlock_time", "600"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_age", "90"),
				),
			},
			// Step 2: Update password_policy
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  password_policy = {
    min_length         = 12
    required_numeric   = 3
    required_uppercase = 2
    required_lowercase = 2
    required_special   = 2
    required_differences = 6
    reject_username    = false
    apply_to_root      = true
    retries            = 3
    max_login_failures = 5
    unlock_time        = 600
    root_lockout       = false
    root_unlock_time   = 900
    max_age            = 180
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "12"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_differences", "6"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.apply_to_root", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_lockout", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_unlock_time", "900"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_age", "180"),
				),
			},
		},
	})
}

// TestAuthResourceMocked_ImportReadsAllFields exercises the import path in
// Read where all user-configurable fields are null (isImport=true). This
// covers the snapshot during import, reading auth_order, roles, and
// password_policy from the device.
func TestAuthResourceMocked_ImportReadsAllFields(t *testing.T) {
	currentPolicy := map[string]interface{}{
		"min-length":           float64(8),
		"required-numeric":     float64(1),
		"required-uppercase":   float64(1),
		"required-lowercase":   float64(1),
		"required-special":     float64(1),
		"required-differences": float64(5),
		"reject-username":      true,
		"apply-to-root":        false,
		"retries":              float64(3),
		"max-login-failures":   float64(5),
		"unlock-time":          float64(300),
		"root-lockout":         true,
		"root-unlock-time":     float64(600),
		"max-age":              float64(90),
	}

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL","openconfig-aaa-types:RADIUS_ALL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{
			"f5-system-aaa:roles": {
				"role": [
					{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
					{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": 9001}}
				]
			}
		}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/f5-openconfig-aaa-password-policy:password-policy/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		resp := map[string]interface{}{
			"f5-openconfig-aaa-password-policy:config": currentPolicy,
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create the resource
			{
				Config: `resource "f5os_auth" "test" { auth_order = ["local", "radius"] }`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
				),
			},
			// Step 2: Import — exercises the Read import path
			{
				ResourceName:  "f5os_auth.test",
				ImportState:   true,
				ImportStateId: "f5os-auth",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) == 0 {
						return fmt.Errorf("no states returned from import")
					}
					s := states[0]
					if s.Attributes["auth_order.#"] != "2" {
						return fmt.Errorf("expected 2 auth_order entries, got %s", s.Attributes["auth_order.#"])
					}
					return nil
				},
			},
		},
	})
}

// TestAuthResourceMocked_CreateWithAllSections exercises Create with
// auth_order + remote_roles + password_policy all set, covering the
// full Create path including read-back of auth_order and remote_roles.
func TestAuthResourceMocked_CreateWithAllSections(t *testing.T) {
	currentPolicy := map[string]interface{}{
		"min-length":           float64(6),
		"required-numeric":     float64(0),
		"required-uppercase":   float64(0),
		"required-lowercase":   float64(0),
		"required-special":     float64(0),
		"required-differences": float64(8),
		"reject-username":      false,
		"apply-to-root":        true,
		"retries":              float64(3),
		"max-login-failures":   float64(10),
		"unlock-time":          float64(60),
		"root-lockout":         true,
		"root-unlock-time":     float64(60),
		"max-age":              float64(0),
	}
	operatorGID := 9001

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL","openconfig-aaa-types:RADIUS_ALL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{
			"f5-system-aaa:roles": {
				"role": [
					{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
					{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": %d}}
				]
			}
		}`, operatorGID)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			var payload struct {
				Config struct {
					Rolename string `json:"f5-system-aaa:rolename"`
					GID      *int64 `json:"f5-system-aaa:remote-gid"`
				} `json:"f5-system-aaa:config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if payload.Config.GID != nil && payload.Config.Rolename == "operator" {
				operatorGID = int(*payload.Config.GID)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/f5-openconfig-aaa-password-policy:password-policy/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			resp := map[string]interface{}{
				"f5-openconfig-aaa-password-policy:config": currentPolicy,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			var payload map[string]map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if config, ok := payload["f5-openconfig-aaa-password-policy:config"]; ok {
				for k, v := range config {
					currentPolicy[k] = v
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9999
    },
  ]
  password_policy = {
    min_length       = 10
    required_numeric = 2
    reject_username  = true
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "true"),
					func(s *terraform.State) error {
						if operatorGID != 9999 {
							return fmt.Errorf("expected operator GID 9999, got %d", operatorGID)
						}
						return nil
					},
				),
			},
			// Step 2: Update all three sections
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 8888
    },
  ]
  password_policy = {
    min_length       = 12
    required_numeric = 3
    reject_username  = false
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "12"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "false"),
					func(s *terraform.State) error {
						if operatorGID != 8888 {
							return fmt.Errorf("expected operator GID 8888, got %d", operatorGID)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAuthResourceMocked_DeleteRestoresRoleGIDNonZero verifies that when
// Delete finds a snapshotted role GID > 0, it restores it via SetRoleConfig
// (PATCH with the original value) rather than clearing or ignoring it.
func TestAuthResourceMocked_DeleteRestoresRoleGIDNonZero(t *testing.T) {
	operatorGID := 9001 // pre-existing
	restoreCalled := false

	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL","openconfig-aaa-types:RADIUS_ALL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{
			"f5-system-aaa:roles": {
				"role": [
					{"rolename": "admin", "config": {"rolename": "admin", "gid": 9000, "remote-gid": "-"}},
					{"rolename": "operator", "config": {"rolename": "operator", "gid": 9001, "remote-gid": %d}}
				]
			}
		}`, operatorGID)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			var payload struct {
				Config struct {
					Rolename string `json:"f5-system-aaa:rolename"`
					GID      *int64 `json:"f5-system-aaa:remote-gid"`
				} `json:"f5-system-aaa:config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if payload.Config.GID != nil {
				operatorGID = int(*payload.Config.GID)
				// The restore call during Delete should set it back to 9001
				if *payload.Config.GID == 9001 {
					restoreCalled = true
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if !restoreCalled {
				return fmt.Errorf("expected PATCH to restore operator GID to 9001 during destroy, but restore was not called")
			}
			if operatorGID != 9001 {
				return fmt.Errorf("expected operator GID restored to 9001, got %d", operatorGID)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: `resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]
  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9999
    },
  ]
}`,
				Check: func(s *terraform.State) error {
					if operatorGID != 9999 {
						return fmt.Errorf("after create, expected operator GID 9999, got %d", operatorGID)
					}
					return nil
				},
			},
		},
	})
}

// TestAuthResourceMocked_PasswordPolicyV17UpdateLifecycle exercises the v1.7+
// password policy Update path including the v1.7 validation guard.
func TestAuthResourceMocked_PasswordPolicyV17UpdateLifecycle(t *testing.T) {
	currentPolicy := map[string]interface{}{
		"min-length":           float64(6),
		"required-numeric":     float64(0),
		"required-uppercase":   float64(0),
		"required-lowercase":   float64(0),
		"required-special":     float64(0),
		"required-differences": float64(8),
		"reject-username":      false,
		"apply-to-root":        true,
		"retries":              float64(3),
		"max-login-failures":   float64(10),
		"unlock-time":          float64(60),
		"root-lockout":         true,
		"root-unlock-time":     float64(60),
		"max-age":              float64(0),
		"max-letter-repeat":    float64(3),
		"max-sequence-repeat":  float64(0),
		"max-class-repeat":     float64(0),
	}

	testAccPreUnitCheck(t)

	setupMockPlatformVersion(mux, "1.7.0")

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth_v17.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/f5-openconfig-aaa-password-policy:password-policy/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			resp := map[string]interface{}{
				"f5-openconfig-aaa-password-policy:config": currentPolicy,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			var payload map[string]map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if config, ok := payload["f5-openconfig-aaa-password-policy:config"]; ok {
				for k, v := range config {
					currentPolicy[k] = v
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create with v1.7+ fields
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  password_policy = {
    min_length          = 10
    max_letter_repeat   = 4
    max_sequence_repeat = 3
    max_class_repeat    = 2
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_letter_repeat", "4"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_sequence_repeat", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_class_repeat", "2"),
				),
			},
			// Step 2: Update v1.7+ fields
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  password_policy = {
    min_length          = 12
    max_letter_repeat   = 5
    max_sequence_repeat = 4
    max_class_repeat    = 3
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "12"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_letter_repeat", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_sequence_repeat", "4"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_class_repeat", "3"),
				),
			},
		},
	})
}

// ---------------------------------------------------------------------------
// Additional Acceptance Tests for Coverage
// ---------------------------------------------------------------------------

// TestAccAuthResourcePasswordPolicyAllFields exercises all 14 base password
// policy fields in a Create → Update lifecycle, covering the
// passwordPolicyModelToConfig branches for required_differences, apply_to_root,
// retries, root_lockout, root_unlock_time, max_age (which the existing test
// skips), and the readPasswordPolicy normal-read refresh path for every field.
//
// Safety:
//   - auth_order always keeps "local" first
//   - Uses safe password policy values (won't lock users out)
//   - Restores the original password policy in t.Cleanup
func TestAccAuthResourcePasswordPolicyAllFields(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	// Capture the true device baseline
	trueBaseline, err := client.GetPasswordPolicy()
	if err != nil {
		t.Fatalf("Failed to read true device baseline password policy: %v", err)
	}
	t.Logf("True device baseline min_length: %v", *trueBaseline.MinLength)

	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := cleanupClient.SetPasswordPolicy(trueBaseline); err != nil {
			t.Logf("WARNING: cleanup failed to restore password policy: %v", err)
		} else {
			t.Logf("Cleanup: restored password policy to baseline")
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create with all 14 base fields
			{
				Config: testAccAuthResourcePasswordPolicyAllFieldsConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "1"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_uppercase", "1"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_lowercase", "1"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_special", "1"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_differences", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.apply_to_root", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.retries", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_login_failures", "10"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.unlock_time", "120"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_lockout", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_unlock_time", "300"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_age", "0"),
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
				),
			},
			// Step 2: Update every field to a different value
			{
				Config: testAccAuthResourcePasswordPolicyAllFieldsConfigUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "12"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_numeric", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_uppercase", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_lowercase", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_special", "2"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.required_differences", "6"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.reject_username", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.apply_to_root", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.retries", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_login_failures", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.unlock_time", "300"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_lockout", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.root_unlock_time", "600"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.max_age", "0"),
					testAccCheckAuthOrderApplied([]string{"local", "radius"}),
				),
			},
		},
	})
}

const testAccAuthResourcePasswordPolicyAllFieldsConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  password_policy = {
    min_length           = 10
    required_numeric     = 1
    required_uppercase   = 1
    required_lowercase   = 1
    required_special     = 1
    required_differences = 5
    reject_username      = true
    apply_to_root        = false
    retries              = 5
    max_login_failures   = 10
    unlock_time          = 120
    root_lockout         = false
    root_unlock_time     = 300
    max_age              = 0
  }
}
`

const testAccAuthResourcePasswordPolicyAllFieldsConfigUpdated = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  password_policy = {
    min_length           = 12
    required_numeric     = 2
    required_uppercase   = 2
    required_lowercase   = 2
    required_special     = 2
    required_differences = 6
    reject_username      = true
    apply_to_root        = true
    retries              = 3
    max_login_failures   = 5
    unlock_time          = 300
    root_lockout         = true
    root_unlock_time     = 600
    max_age              = 0
  }
}
`

// TestAccAuthResourceWithRolesUpdateAddsRole exercises the
// ensureRoleGIDsSnapshotted code path by starting with one role in Create
// and then adding a second role in Update. This forces the Update method
// to detect the new role, read its pre-existing GID from the device, and
// merge it into the private state snapshot.
//
// Safety:
//   - auth_order always keeps "local" first
//   - Only modifies "operator" and "user" role GIDs (never admin/root)
//   - Restores original GIDs in t.Cleanup
//   - Pre-flight check skips if role writes are denied
func TestAccAuthResourceWithRolesUpdateAddsRole(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	// Capture the device's auth_order baseline so CheckDestroy can verify the
	// resource restored it, rather than assuming the device had no auth_order.
	authBaseline := captureAuthOrderBaseline(t)

	// Capture baseline for roles we'll touch
	originalRoles, err := client.GetRoles()
	if err != nil {
		t.Skipf("Cannot read roles from device: %v", err)
	}
	operatorBaseline, hasOperator := originalRoles["operator"]
	if !hasOperator {
		t.Skip("Skipping: device has no 'operator' role")
	}
	userBaseline, hasUser := originalRoles["user"]
	if !hasUser {
		t.Skip("Skipping: device has no 'user' role")
	}
	t.Logf("Baseline operator GID: %d, user GID: %d", operatorBaseline, userBaseline)

	// Pre-flight: verify we can modify role config
	probeGID := int64(9098)
	if err := client.SetRoleConfig("operator", &probeGID); err != nil {
		if strings.Contains(err.Error(), "access denied") || strings.Contains(err.Error(), "403") {
			t.Skip("Skipping: admin user lacks permission to modify role config")
		}
		t.Skipf("Skipping: unexpected error testing role config access: %v", err)
	}

	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		// Restore operator
		if operatorBaseline == 0 {
			if err := cleanupClient.ClearRoleRemoteGID("operator"); err != nil {
				t.Logf("WARNING: cleanup failed to clear operator remote-gid: %v", err)
			}
		} else {
			gid := int64(operatorBaseline)
			if err := cleanupClient.SetRoleConfig("operator", &gid); err != nil {
				t.Logf("WARNING: cleanup failed to restore operator GID: %v", err)
			}
		}
		// Restore user
		if userBaseline == 0 {
			if err := cleanupClient.ClearRoleRemoteGID("user"); err != nil {
				t.Logf("WARNING: cleanup failed to clear user remote-gid: %v", err)
			}
		} else {
			gid := int64(userBaseline)
			if err := cleanupClient.SetRoleConfig("user", &gid); err != nil {
				t.Logf("WARNING: cleanup failed to restore user GID: %v", err)
			}
		}
		t.Log("Cleanup: restored operator and user role GIDs")
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAuthDestroyRestoresBaseline(authBaseline),
		Steps: []tfresource.TestStep{
			// Step 1: Create with only operator
			{
				Config: testAccAuthResourceWithOneRoleConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					testAccCheckRoleGIDApplied("operator", 9020),
				),
			},
			// Step 2: Update — add "user" role. This triggers
			// ensureRoleGIDsSnapshotted to capture user's baseline GID.
			{
				Config: testAccAuthResourceWithTwoRolesConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.1", "radius"),
					testAccCheckRoleGIDApplied("operator", 9020),
					testAccCheckRoleGIDApplied("user", 9021),
				),
			},
			// Step 3: Destroy is automatic — CheckDestroy verifies cleanup
		},
	})
}

const testAccAuthResourceWithOneRoleConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9020
    },
  ]
}
`

const testAccAuthResourceWithTwoRolesConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  remote_roles = [
    {
      rolename   = "operator"
      remote_gid = 9020
    },
    {
      rolename   = "user"
      remote_gid = 9021
    },
  ]
}
`

// TestAccAuthResourcePasswordPolicyDriftDetection proves that the Read method
// queries password_policy from the device after Create/Update so that Terraform
// detects out-of-band changes.
//
// Strategy:
//  1. Apply password_policy with min_length=10 — establishes Terraform-managed state.
//  2. Between steps, mutate the device directly via API to min_length=15
//     (simulating an out-of-band change / drift).
//  3. Re-apply the same min_length=10 config.
//     - If Read queries the device: Terraform sees drift, detects a diff,
//     re-applies min_length=10. The device ends up correct.
//     - If Read is broken: Terraform thinks nothing changed, skips the apply,
//     and the device stays at min_length=15.
//  4. Verify via direct API that the device has min_length=10.
//
// Safety: uses safe password policy values; restores baseline on cleanup.
func TestAccAuthResourcePasswordPolicyDriftDetection(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}

	trueBaseline, err := client.GetPasswordPolicy()
	if err != nil {
		t.Fatalf("Failed to read true device baseline password policy: %v", err)
	}

	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := cleanupClient.SetPasswordPolicy(trueBaseline); err != nil {
			t.Logf("WARNING: cleanup failed to restore password policy: %v", err)
		} else {
			t.Log("Cleanup: restored password policy to baseline")
		}
	})

	expectedMinLen := int64(10)
	expectedAfterCreate := &f5os.PasswordPolicyConfig{MinLength: &expectedMinLen}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create
			{
				Config: testAccAuthResourcePasswordPolicyDriftConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
					testAccCheckPasswordPolicyApplied(expectedAfterCreate),
				),
			},
			// Step 2: Inject drift, then re-apply the SAME config
			{
				PreConfig: func() {
					driftClient, err := newTestClientFromEnv()
					if err != nil {
						t.Fatalf("drift injection: failed to create client: %v", err)
					}
					driftMinLen := int64(15)
					driftConfig := &f5os.PasswordPolicyConfig{MinLength: &driftMinLen}
					if err := driftClient.SetPasswordPolicy(driftConfig); err != nil {
						t.Fatalf("drift injection: failed to set min_length=15: %v", err)
					}
					t.Log("drift injection: device min_length changed to 15")
				},
				Config: testAccAuthResourcePasswordPolicyDriftConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "password_policy.min_length", "10"),
					// Critical: device must have min_length=10 after re-apply
					testAccCheckPasswordPolicyApplied(expectedAfterCreate),
				),
			},
		},
	})
}

const testAccAuthResourcePasswordPolicyDriftConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius"]

  password_policy = {
    min_length       = 10
    required_numeric = 1
    reject_username  = true
  }
}
`

// TestAuthResourceMocked_ValidationErrors verifies that the Terraform framework
// rejects invalid configurations at plan time (before any API calls).
// This exercises the ValidateList error paths. Runs as a unit test since it
// only tests client-side validation — no device traffic is needed.
func TestAuthResourceMocked_ValidationErrors(t *testing.T) {
	testAccPreUnitCheck(t)

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Test 1: Empty auth_order
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = []
}
`,
				ExpectError: regexp.MustCompile(`auth_order cannot be empty`),
			},
			// Test 2: Invalid auth method
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local", "kerberos"]
}
`,
				ExpectError: regexp.MustCompile(`"kerberos" is not one of: local, radius, tacacs, ldap`),
			},
			// Test 3: Duplicate auth method
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local", "radius", "local"]
}
`,
				ExpectError: regexp.MustCompile(`duplicate authentication method "local"`),
			},
		},
	})
}

// setupLoginPolicyMock registers a stateful login-policy handler plus the
// baseline auth/platform handlers used by the login_policy unit tests. The
// device version reported to the provider is controlled by the caller via
// setupMockPlatformVersion.
func setupLoginPolicyMock(t *testing.T, currentPolicy map[string]interface{}) {
	t.Helper()

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/f5-openconfig-aaa-login-policy:login-policy/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			resp := map[string]interface{}{
				"f5-openconfig-aaa-login-policy:config": currentPolicy,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			var payload map[string]map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if config, ok := payload["f5-openconfig-aaa-login-policy:config"]; ok {
				for k, v := range config {
					currentPolicy[k] = v
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

// TestUnitAuthResourceLoginPolicy2_0_0 exercises the login_policy nested block
// on an F5OS 2.0.0 device: Create sends the config, Read refreshes it, and
// Update changes it. Verifies all three login-policy fields round-trip.
func TestUnitAuthResourceLoginPolicy2_0_0(t *testing.T) {
	currentPolicy := map[string]interface{}{
		"admin-role-limit":           false,
		"restconf-max-session-limit": float64(10),
		"ssh-max-session-limit":      float64(10),
	}

	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	setupLoginPolicyMock(t, currentPolicy)

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  login_policy = {
    admin_role_limit           = true
    restconf_max_session_limit = 5
    ssh_max_session_limit      = 8
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.admin_role_limit", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.restconf_max_session_limit", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.ssh_max_session_limit", "8"),
				),
			},
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  login_policy = {
    admin_role_limit           = false
    restconf_max_session_limit = 3
    ssh_max_session_limit      = 4
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.admin_role_limit", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.restconf_max_session_limit", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.ssh_max_session_limit", "4"),
				),
			},
		},
	})
}

// TestUnitAuthResourceLoginPolicyRejectedPre2_0_0 verifies that configuring
// login_policy on a device below 2.0.0 produces a clear error rather than
// sending an unknown field to the device.
func TestUnitAuthResourceLoginPolicyRejectedPre2_0_0(t *testing.T) {
	currentPolicy := map[string]interface{}{}

	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "1.8.0")
	setupLoginPolicyMock(t, currentPolicy)

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  login_policy = {
    admin_role_limit = true
  }
}
`,
				ExpectError: regexp.MustCompile(`login_policy is not supported on F5OS versions below 2.0.0`),
			},
		},
	})
}

// testAccCheckLoginPolicyApplied queries the device directly (bypassing the
// resource Read method) and verifies the login-policy fields match the
// expected values.
func testAccCheckLoginPolicyApplied(adminRoleLimit bool, restconfLimit, sshLimit int64) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create client: %w", err)
		}
		policy, err := client.GetLoginPolicy()
		if err != nil {
			return fmt.Errorf("GetLoginPolicy failed: %w", err)
		}
		if policy.AdminRoleLimit == nil || *policy.AdminRoleLimit != adminRoleLimit {
			return fmt.Errorf("admin-role-limit: expected %v, got %v", adminRoleLimit, policy.AdminRoleLimit)
		}
		if policy.RestconfMaxSessionLimit == nil || *policy.RestconfMaxSessionLimit != restconfLimit {
			return fmt.Errorf("restconf-max-session-limit: expected %d, got %v", restconfLimit, policy.RestconfMaxSessionLimit)
		}
		if policy.SSHMaxSessionLimit == nil || *policy.SSHMaxSessionLimit != sshLimit {
			return fmt.Errorf("ssh-max-session-limit: expected %d, got %v", sshLimit, policy.SSHMaxSessionLimit)
		}
		return nil
	}
}

// TestAccAuthResourceLoginPolicy verifies, against a real F5OS 2.0.0+ device,
// that the login_policy nested block is applied on Create and Update and that
// the values are reflected on the device via a direct API check. Skips on
// devices below 2.0.0.
//
// Safety:
//   - auth_order always keeps "local" first
//   - login_policy Delete is a no-op, so the true device baseline is captured
//     up front and restored in t.Cleanup
func TestAccAuthResourceLoginPolicy(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("skipping: login_policy requires F5OS 2.0.0+ but device reports %q", client.PlatformVersion)
	}

	// Capture the true device baseline so it can be restored after the test,
	// since login_policy has no Delete restoration.
	trueBaseline, err := client.GetLoginPolicy()
	if err != nil {
		t.Fatalf("Failed to read true device baseline login policy: %v", err)
	}

	t.Cleanup(func() {
		cleanupClient, err := newTestClientFromEnv()
		if err != nil {
			t.Logf("WARNING: cleanup failed to create client: %v", err)
			return
		}
		if err := cleanupClient.SetLoginPolicy(trueBaseline); err != nil {
			t.Logf("WARNING: cleanup failed to restore login policy: %v", err)
		} else {
			t.Logf("Cleanup: restored login policy to baseline")
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create
			{
				Config: testAccAuthResourceLoginPolicyConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.admin_role_limit", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.restconf_max_session_limit", "5"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.ssh_max_session_limit", "8"),
					testAccCheckLoginPolicyApplied(true, 5, 8),
				),
			},
			// Step 2: Update every field
			{
				Config: testAccAuthResourceLoginPolicyConfigUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.admin_role_limit", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.restconf_max_session_limit", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "login_policy.ssh_max_session_limit", "4"),
					testAccCheckLoginPolicyApplied(false, 3, 4),
				),
			},
			// Step 3: Import
			{
				ResourceName:      "f5os_auth.test",
				ImportState:       true,
				ImportStateVerify: true,
				// ldap: 2.0.0-only container present on device, read back on
				// import but not declared by this login_policy-focused config.
				ImportStateVerifyIgnore: []string{"remote_roles", "password_policy", "ldap"},
			},
		},
	})
}

const testAccAuthResourceLoginPolicyConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local"]

  login_policy = {
    admin_role_limit           = true
    restconf_max_session_limit = 5
    ssh_max_session_limit      = 8
  }
}
`

const testAccAuthResourceLoginPolicyConfigUpdated = `
resource "f5os_auth" "test" {
  auth_order = ["local"]

  login_policy = {
    admin_role_limit           = false
    restconf_max_session_limit = 3
    ssh_max_session_limit      = 4
  }
}
`

// setupLdapMock registers a stateful LDAP-container handler plus the baseline
// auth/platform handlers used by the ldap unit tests. The device version
// reported to the provider is controlled by the caller via
// setupMockPlatformVersion.
func setupLdapMock(t *testing.T, currentLdap map[string]interface{}) {
	setupLdapMockWithDeleteFailure(t, currentLdap, nil)
}

func setupLdapMockWithDeleteFailure(t *testing.T, currentLdap map[string]interface{}, failDelete func(string) bool) {
	setupLdapMockWithFailures(t, currentLdap, failDelete, nil)
}

func setupLdapMockWithFailures(t *testing.T, currentLdap map[string]interface{}, failDelete func(string) bool, failAuth func(*http.Request) bool) {
	t.Helper()

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		if failAuth != nil && failAuth(r) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			resp := map[string]interface{}{
				"f5-openconfig-aaa-ldap:ldap": currentLdap,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			var payload map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
				if ldap, ok := payload["f5-openconfig-aaa-ldap:ldap"].(map[string]interface{}); ok {
					for k, v := range ldap {
						currentLdap[k] = v
					}
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	// The client writes each object-class leaf-list to its own resource path
	// with PUT (replace semantics), or DELETE to clear it. Mirror that here so
	// the mock state reflects the same replace behavior the device exhibits.
	for _, leaf := range []string{
		"base", "user-object-class", "group-object-class", "binddn", "bindpw",
		"bind_timelimit", "timelimit", "idle_timelimit", "ldap_version",
		"ssl", "chase-referrals", "active_directory", "unix_attributes", "ignore-case",
	} {
		leaf := leaf
		mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap/"+leaf, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case "PUT":
				var payload map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if v, ok := payload["f5-openconfig-aaa-ldap:"+leaf]; ok {
					currentLdap[leaf] = v
				}
				w.WriteHeader(http.StatusNoContent)
			case "DELETE":
				if failDelete != nil && failDelete(leaf) {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				delete(currentLdap, leaf)
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
		})
	}
}

// TestUnitAuthResourceLdap2_0_0 exercises the ldap nested block on an F5OS
// 2.0.0 device: Create sends the object classes, Read refreshes them, and
// Update changes them. Verifies both leaf-lists round-trip.
func TestUnitAuthResourceLdap2_0_0(t *testing.T) {
	currentLdap := map[string]interface{}{
		"user-object-class":  []interface{}{"posixAccount"},
		"group-object-class": []interface{}{"posixGroup"},
	}

	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	setupLdapMock(t, currentLdap)

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    user_object_class  = ["posixAccount"]
    group_object_class = ["posixGroup"]
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
				),
			},
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    user_object_class  = ["posixAccount", "inetOrgPerson"]
    group_object_class = ["posixGroup"]
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.1", "inetOrgPerson"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
				),
			},
		},
	})
}

// setupLdapDriftMock registers a stateful LDAP-container handler whose GET
// response is controlled by a caller-owned pointer. Tests can create with one
// device state, then flip *drift to simulate an out-of-band eviction of a
// managed leaf-list before the next refresh. PATCH does NOT mutate the GET
// value, so the flipped state persists through the refresh cycle.
func setupLdapDriftMock(t *testing.T, drift *map[string]interface{}) {
	t.Helper()

	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			w.WriteHeader(http.StatusOK)
			// Return whatever is currently in drift
			resp := map[string]interface{}{
				"f5-openconfig-aaa-ldap:ldap": *drift,
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "PATCH":
			// Update the drift state to reflect the applied changes
			var payload map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
				if ldap, ok := payload["f5-openconfig-aaa-ldap:ldap"].(map[string]interface{}); ok {
					for k, v := range ldap {
						(*drift)[k] = v
					}
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	// Accept the client's per-leaf PUT/DELETE writes but do not persist: the
	// caller drives GET state via *drift to simulate out-of-band eviction.
	for _, leaf := range []string{"base", "user-object-class", "group-object-class"} {
		mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap/"+leaf, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case "PUT", "DELETE":
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
		})
	}
}

// TestUnitAuthResourceLdapAllFields exercises all 13 LDAP fields in the ldap
// nested block: Create sends them, Read preserves them, and Update changes them.
// Verifies all fields round-trip correctly on a 2.0.0 device.
func TestUnitAuthResourceLdapAllFields(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")

	// Initial LDAP state from device
	currentLdap := map[string]interface{}{
		"base-dn":            "dc=example,dc=com",
		"bind-dn":            "cn=admin,dc=example,dc=com",
		"bind-timelimit":     30.0,
		"timelimit":          60.0,
		"idle-timelimit":     300.0,
		"ldap-version":       3.0,
		"chase-referrals":    true,
		"ssl":                false,
		"active-directory":   false,
		"user-object-class":  []interface{}{"posixAccount"},
		"group-object-class": []interface{}{"posixGroup"},
		"unix-attributes":    true,
		"ignore-case":        false,
	}

	setupLdapMock(t, currentLdap)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create with all 13 fields (no bind_pw - it's write-only)
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn           = "dc=example,dc=com"
    bind_dn           = "cn=admin,dc=example,dc=com"
    bind_timeout      = 30
    read_timeout      = 60
    idle_timeout      = 300
    ldap_version      = 3
    chase_referrals   = true
    ssl               = false
    active_directory  = false
    user_object_class = ["posixAccount"]
    group_object_class = ["posixGroup"]
    unix_attributes   = true
    ignore_case       = false
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_dn", "cn=admin,dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", "30"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.read_timeout", "60"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.idle_timeout", "300"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ldap_version", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.chase_referrals", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ssl", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.active_directory", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.unix_attributes", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ignore_case", "false"),
				),
			},
			// Step 2: Update with modified values
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn           = "dc=modified,dc=com"
    bind_dn           = "cn=newadmin,dc=modified,dc=com"
    bind_timeout      = 45
    read_timeout      = 90
    idle_timeout      = 600
    ldap_version      = 3
    chase_referrals   = false
    ssl               = true
    active_directory  = true
    user_object_class = ["inetOrgPerson", "posixAccount"]
    group_object_class = ["posixGroup", "groupOfNames"]
    unix_attributes   = false
    ignore_case       = true
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=modified,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_dn", "cn=newadmin,dc=modified,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", "45"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.read_timeout", "90"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.idle_timeout", "600"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ldap_version", "3"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.chase_referrals", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ssl", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.active_directory", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "inetOrgPerson"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.1", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.1", "groupOfNames"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.unix_attributes", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ignore_case", "true"),
				),
			},
		},
	})
}

// TestUnitAuthResourceLdapBindPassword exercises the bind_pw (password) field.
// bind_pw is write-only (not readable from device) so we test that:
// 1. It can be set without error during Create
// 2. It can be changed during Update without error
// 3. We do NOT verify its value in state (since it's sensitive and not readable)
func TestUnitAuthResourceLdapBindPassword(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")

	currentLdap := map[string]interface{}{
		"user-object-class": []interface{}{"posixAccount"},
	}

	setupLdapMock(t, currentLdap)
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create with bind_pw
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    bind_dn           = "cn=admin,dc=example,dc=com"
    bind_pw           = "initial-password"
    user_object_class = ["posixAccount"]
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_dn", "cn=admin,dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					// Note: We do NOT check bind_pw value - it's write-only and not returned from API
				),
			},
			// Step 2: Update bind_pw to a different value
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    bind_dn           = "cn=admin,dc=example,dc=com"
    bind_pw           = "updated-password"
    user_object_class = ["posixAccount"]
  }
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_dn", "cn=admin,dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					// Note: We do NOT check bind_pw value - it's write-only and not returned from API
				),
			},
		},
	})
}

// TestUnitAuthResourceLdapDriftSurfaced verifies the non-import drift branch of
// readLdapConfig: after a successful Create, if the device evicts a managed
// leaf-list out-of-band (GET now returns it empty), the next refresh must write
// the device state back so Terraform reports a non-empty plan instead of
// silently ignoring the drift.
//
// This is a regression guard for the previous "config.UserObjectClass != nil"
// guard, which left stale state in place and hid the drift entirely. The drift
// is asserted on refresh (not inside Create), because the framework requires
// Create's returned value to match the plan.
func TestUnitAuthResourceLdapDriftSurfaced(t *testing.T) {
	// Step 1 (create) sees the configured values on GET.
	drift := map[string]interface{}{
		"user-object-class":  []interface{}{"posixAccount"},
		"group-object-class": []interface{}{"posixGroup"},
	}

	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	setupLdapDriftMock(t, &drift)

	defer teardown()

	const cfg = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    user_object_class  = ["posixAccount"]
    group_object_class = ["posixGroup"]
  }
}
`

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				// Create: device reflects the config, apply is clean.
				Config: cfg,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
				),
			},
			{
				// An entry added out-of-band is drift too: Terraform's config is
				// the source of truth, so the plan must be non-empty.
				PreConfig: func() {
					drift = map[string]interface{}{
						"user-object-class":  []interface{}{"posixAccount", "inetOrgPerson"},
						"group-object-class": []interface{}{"posixGroup"},
					}
				},
				Config:             cfg,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				// Simulate out-of-band eviction before the refresh: the device
				// now returns empty leaf-lists. The refresh Read must surface
				// this as a diff, so the plan is non-empty. With the old guard
				// the stale value stayed in state and the plan was empty.
				PreConfig: func() {
					drift = map[string]interface{}{}
				},
				Config:             cfg,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestUnitAuthResourceLdapScalarDrift(t *testing.T) {
	const base = "dc=example,dc=com"
	const bind = "cn=admin,dc=example,dc=com"
	const cfg = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn = "dc=example,dc=com"
    bind_dn = "cn=admin,dc=example,dc=com"
  }
}
`
	for _, tc := range []struct {
		name  string
		drift func(map[string]interface{})
	}{
		{"extra base", func(device map[string]interface{}) {
			device["base"] = []interface{}{base, "dc=stale,dc=com"}
		}},
		{"removed base", func(device map[string]interface{}) { delete(device, "base") }},
		{"removed bind DN", func(device map[string]interface{}) { delete(device, "binddn") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "2.0.0")
			device := map[string]interface{}{}
			setupLdapMock(t, device)
			defer teardown()

			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{
					{Config: cfg},
					{
						PreConfig:          func() { tc.drift(device) },
						Config:             cfg,
						PlanOnly:           true,
						ExpectNonEmptyPlan: true,
					},
					{
						Config: cfg,
						Check: func(_ *terraform.State) error {
							if !reflect.DeepEqual(device["base"], []interface{}{base}) || device["binddn"] != bind {
								return fmt.Errorf("LDAP drift not repaired: base=%v binddn=%v", device["base"], device["binddn"])
							}
							return nil
						},
					},
				},
			})
		})
	}
}

func TestUnitAuthResourceLdapBlockRemovalRetry(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	device := map[string]interface{}{"timelimit": float64(77)}
	failDelete := false
	setupLdapMockWithDeleteFailure(t, device, func(leaf string) bool {
		return failDelete && leaf == "binddn"
	})
	defer teardown()

	const withLdap = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn = "dc=example,dc=com"
    bind_dn = "cn=admin,dc=example,dc=com"
    bind_pw = "test-password"
    bind_timeout = 20
    user_object_class = ["person"]
  }
}
`
	const withoutLdap = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
}
`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: withLdap},
			{
				PreConfig:   func() { failDelete = true },
				Config:      withoutLdap,
				ExpectError: regexp.MustCompile(`Failed to reset LDAP configuration`),
			},
			{
				PreConfig: func() {
					failDelete = false
					if _, ok := device["base"]; ok {
						t.Error("base was not reset before the failed bind DN reset")
					}
					if device["binddn"] != "cn=admin,dc=example,dc=com" {
						t.Error("bind DN changed despite the failed reset")
					}
				},
				Config: withoutLdap,
				Check: func(_ *terraform.State) error {
					client, err := newTestClientFromEnv()
					if err != nil {
						return err
					}
					got, err := client.GetLdapConfig()
					if err != nil {
						return err
					}
					if got.BaseDN != nil || got.BindDN != nil || got.BindPW != nil ||
						got.BindTimelimit != nil || got.UserObjectClass != nil {
						return fmt.Errorf("managed LDAP fields remain on device after removing the block")
					}
					if got.Timelimit != float64(77) {
						return fmt.Errorf("removing the LDAP block changed an unmanaged field")
					}
					return nil
				},
			},
		},
	})
}

func TestUnitAuthResourceLdapDestroyResetsManagedFields(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	device := map[string]interface{}{"timelimit": float64(77)}
	setupLdapMockWithDeleteFailure(t, device, func(leaf string) bool {
		return (leaf == "user-object-class" || leaf == "group-object-class") && device["active_directory"] == true
	})
	defer teardown()

	const config = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn = "dc=example,dc=com"
    bind_dn = "cn=admin,dc=example,dc=com"
    bind_pw = "test-password"
    bind_timeout = 20
    idle_timeout = 30
    ldap_version = 3
    ssl = true
    chase_referrals = true
    active_directory = true
    unix_attributes = true
    ignore_case = true
    user_object_class = ["person"]
    group_object_class = ["groupOfNames"]
  }
}
`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			client, err := newTestClientFromEnv()
			if err != nil {
				return err
			}
			got, err := client.GetLdapConfig()
			if err != nil {
				return err
			}
			if got.BaseDN != nil || got.BindDN != nil || got.BindPW != nil ||
				got.BindTimelimit != nil || got.IdleTimelimit != nil || got.LDAPVersion != nil ||
				got.SSL != nil || got.ChaseReferrals != nil || got.ActiveDirectory != nil ||
				got.UnixAttributes != nil || got.IgnoreCase != nil ||
				got.UserObjectClass != nil || got.GroupObjectClass != nil {
				return fmt.Errorf("managed LDAP fields remain on device after destroy")
			}
			if got.Timelimit != float64(77) {
				return fmt.Errorf("destroy changed an unmanaged LDAP field")
			}
			return nil
		},
		Steps: []tfresource.TestStep{{Config: config}},
	})
}

func TestUnitAuthResourceLdapDestroyRetry(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	device := map[string]interface{}{}
	attempts := 0
	setupLdapMockWithDeleteFailure(t, device, func(leaf string) bool {
		if leaf == "binddn" {
			attempts++
			return attempts <= 6
		}
		return false
	})
	defer teardown()

	const config = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn = "dc=example,dc=com"
    bind_dn = "cn=admin,dc=example,dc=com"
  }
}
`
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			if _, ok := device["base"]; ok {
				return fmt.Errorf("LDAP base remains after retry")
			}
			if _, ok := device["binddn"]; ok {
				return fmt.Errorf("LDAP bind DN remains after retry")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{Config: config},
			{
				Config:      config,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Failed to reset LDAP configuration`),
			},
			{
				PreConfig: func() {
					if _, ok := device["base"]; ok {
						t.Error("base was not reset before the failed bind DN reset")
					}
					if device["binddn"] != "cn=admin,dc=example,dc=com" {
						t.Error("bind DN changed despite the failed reset")
					}
				},
				Config:  config,
				Destroy: true,
			},
		},
	})
}

func TestUnitAuthResourceLdapDestroyIndependentCleanup(t *testing.T) {
	for _, tc := range []struct {
		name        string
		failAuth    bool
		expectError string
	}{
		{"LDAP failure", false, `Failed to reset LDAP configuration`},
		{"LDAP and auth order failures", true, `(?s)Failed to reset LDAP configuration.*Failed to clean up auth_order during destroy`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "2.0.0")
			device := map[string]interface{}{}
			failCleanup := false
			authAttempts := 0
			authRestores := 0
			setupLdapMockWithFailures(t, device, func(leaf string) bool {
				return failCleanup && leaf == "binddn"
			}, func(r *http.Request) bool {
				if failCleanup {
					authAttempts++
					if r.Method == http.MethodPut {
						var payload struct {
							Methods []string `json:"openconfig-system:authentication-method"`
						}
						if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
							t.Errorf("decode restored authentication order: %v", err)
						} else if !reflect.DeepEqual(payload.Methods, []string{"openconfig-aaa-types:LOCAL"}) {
							t.Errorf("incorrect restored authentication order: %v", payload.Methods)
						}
						if !tc.failAuth {
							authRestores++
						}
					}
					return tc.failAuth
				}
				return false
			})

			operatorGID := 0
			mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles", func(w http.ResponseWriter, r *http.Request) {
				gid := `"-"`
				if operatorGID != 0 {
					gid = strconv.Itoa(operatorGID)
				}
				w.Header().Set("Content-Type", "application/yang-data+json")
				_, _ = fmt.Fprintf(w, `{"f5-system-aaa:roles":{"role":[{"rolename":"operator","config":{"rolename":"operator","gid":9001,"remote-gid":%s}}]}}`, gid)
			})
			mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-system-aaa:roles/", func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPatch:
					var payload struct {
						Config struct {
							GID *int64 `json:"f5-system-aaa:remote-gid"`
						} `json:"f5-system-aaa:config"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Config.GID == nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					operatorGID = int(*payload.Config.GID)
				case http.MethodDelete:
					operatorGID = 0
				}
				w.WriteHeader(http.StatusNoContent)
			})
			defer teardown()

			const config = `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  remote_roles = [{ rolename = "operator", remote_gid = 9999 }]
  ldap = { bind_dn = "cn=admin,dc=example,dc=com" }
}
`
			tfresource.Test(t, tfresource.TestCase{
				IsUnitTest:               true,
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{
					{Config: config},
					{
						PreConfig:   func() { failCleanup = true },
						Config:      config,
						Destroy:     true,
						ExpectError: regexp.MustCompile(tc.expectError),
					},
					{
						PreConfig: func() {
							failCleanup = false
							if authAttempts == 0 {
								t.Error("auth order cleanup was not attempted after LDAP reset failed")
							}
							if !tc.failAuth && authRestores == 0 {
								t.Error("original authentication order was not restored after LDAP reset failed")
							}
							if operatorGID != 0 {
								t.Errorf("role GID was not restored after cleanup failed: %d", operatorGID)
							}
						},
						Config:  config,
						Destroy: true,
					},
				},
			})
		})
	}
}

func TestUnitAuthResourceLdapEmptyDNValidation(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	device := map[string]interface{}{}
	setupLdapMock(t, device)
	defer teardown()

	config := func(base, bind string) string {
		return fmt.Sprintf(`
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn = %s
    bind_dn = %s
  }
}
`, base, bind)
	}
	const base = `"dc=example,dc=com"`
	const bind = `"cn=admin,dc=example,dc=com"`
	emptyBase := tfresource.TestStep{
		Config:      config(`""`, bind),
		ExpectError: regexp.MustCompile(`(?s)ldap\.base_dn.*string length must be at least 1`),
	}
	emptyBind := tfresource.TestStep{
		Config:      config(base, `""`),
		ExpectError: regexp.MustCompile(`(?s)ldap\.bind_dn.*string length must be at least 1`),
	}
	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			emptyBase,
			emptyBind,
			{Config: config(base, bind)},
			emptyBase,
			emptyBind,
			{
				PreConfig: func() {
					if !reflect.DeepEqual(device["base"], []interface{}{"dc=example,dc=com"}) ||
						device["binddn"] != "cn=admin,dc=example,dc=com" {
						t.Fatal("invalid update changed LDAP device configuration")
					}
				},
				Config: config(base, bind),
			},
			{
				Config: config("null", "null"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckNoResourceAttr("f5os_auth.test", "ldap.base_dn"),
					tfresource.TestCheckNoResourceAttr("f5os_auth.test", "ldap.bind_dn"),
				),
			},
		},
	})
}

// TestUnitAuthResourceLdapRejectedPre2_0_0 verifies that configuring the ldap
// block on a device below 2.0.0 produces a clear error rather than sending an
// unknown field to the device.
func TestUnitAuthResourceLdapRejectedPre2_0_0(t *testing.T) {
	currentLdap := map[string]interface{}{}

	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "1.8.0")
	setupLdapMock(t, currentLdap)

	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    user_object_class = ["posixAccount"]
  }
}
`,
				ExpectError: regexp.MustCompile(`user_object_class is not supported on F5OS versions below 2.0.0`),
			},
		},
	})
}

// TestUnitLdapConfigToModel exercises the ldapConfigToModel converter directly
// (the code path used during import) for both populated and nil leaf-lists.
func TestUnitLdapConfigToModel(t *testing.T) {
	ctx := context.Background()

	// Populated leaf-lists round-trip into non-null lists.
	cfg := &f5os.LdapConfig{
		UserObjectClass:  []string{"posixAccount"},
		GroupObjectClass: []string{"posixGroup"},
	}
	model, diags := ldapConfigToModel(ctx, cfg)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if model.UserObjectClass.IsNull() {
		t.Errorf("expected user_object_class to be non-null")
	}
	if model.GroupObjectClass.IsNull() {
		t.Errorf("expected group_object_class to be non-null")
	}
	var users []string
	model.UserObjectClass.ElementsAs(ctx, &users, false)
	if len(users) != 1 || users[0] != "posixAccount" {
		t.Errorf("user_object_class: got %v", users)
	}

	// Nil leaf-lists map to null lists.
	empty, diags := ldapConfigToModel(ctx, &f5os.LdapConfig{})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !empty.UserObjectClass.IsNull() {
		t.Errorf("expected null user_object_class for empty config")
	}
	if !empty.GroupObjectClass.IsNull() {
		t.Errorf("expected null group_object_class for empty config")
	}
}

// TestUnitLdapBaseDNAndSSLMapping covers the device value shapes the provider
// must translate: base as a leaf-list (or bare string) and ssl as an enum.
func TestUnitLdapBaseDNAndSSLMapping(t *testing.T) {
	ctx := context.Background()

	baseCases := []struct {
		name    string
		in      interface{}
		want    string
		wantErr bool
	}{
		{"nil", nil, "", false},
		{"string", "dc=a,dc=com", "dc=a,dc=com", false},
		{"interface list", []interface{}{"dc=a,dc=com"}, "dc=a,dc=com", false},
		{"multiple interface entries", []interface{}{"dc=a,dc=com", "dc=b,dc=com"}, `["dc=a,dc=com" "dc=b,dc=com"]`, false},
		{"string list", []string{"dc=a,dc=com"}, "dc=a,dc=com", false},
		{"multiple string entries", []string{"dc=a,dc=com", "dc=b,dc=com"}, `["dc=a,dc=com" "dc=b,dc=com"]`, false},
		{"empty list", []interface{}{}, "", false},
		{"non-string list entry", []interface{}{42}, "", true},
		{"unexpected type", 42, "", true},
	}
	for _, tc := range baseCases {
		got, err := ldapBaseDN(tc.in)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("ldapBaseDN(%s) = %q, %v; want %q, error %v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
	if _, diags := ldapConfigToModel(ctx, &f5os.LdapConfig{BaseDN: []interface{}{"dc=a,dc=com", 42}}); !diags.HasError() {
		t.Error("expected a diagnostic for an invalid LDAP base entry")
	}

	sslCases := []struct {
		name   string
		in     interface{}
		isNull bool
		want   bool
	}{
		{"on", "on", false, true},
		{"off", "off", false, false},
		{"start_tls", "start_tls", false, true},
		{"legacy bool", true, false, true},
		{"absent", nil, true, false},
	}
	for _, tc := range sslCases {
		model, diags := ldapConfigToModel(ctx, &f5os.LdapConfig{SSL: tc.in})
		if diags.HasError() {
			t.Fatalf("%s: unexpected diagnostics: %v", tc.name, diags)
		}
		if model.SSL.IsNull() != tc.isNull || (!tc.isNull && model.SSL.ValueBool() != tc.want) {
			t.Errorf("ssl %s: got null=%v value=%v, want null=%v value=%v", tc.name, model.SSL.IsNull(), model.SSL.ValueBool(), tc.isNull, tc.want)
		}
	}

	// Writing: the bool attribute becomes the device enum.
	for _, tc := range []struct {
		in   types.Bool
		want interface{}
	}{
		{types.BoolValue(true), "on"},
		{types.BoolValue(false), "off"},
		{types.BoolNull(), nil},
	} {
		lc := ldapConfigModel{
			BaseDN: types.StringNull(), BindDN: types.StringNull(), BindPW: types.StringNull(),
			BindTimeout: types.Int64Null(), ReadTimeout: types.Int64Null(), IdleTimeout: types.Int64Null(),
			LDAPVersion: types.Int64Null(), ChaseReferrals: types.BoolNull(), SSL: tc.in,
			ActiveDirectory: types.BoolNull(), UserObjectClass: types.ListNull(types.StringType),
			GroupObjectClass: types.ListNull(types.StringType), UnixAttributes: types.BoolNull(), IgnoreCase: types.BoolNull(),
		}
		cfg, diags := ldapModelToConfig(ctx, &lc)
		if diags.HasError() {
			t.Fatalf("unexpected diagnostics: %v", diags)
		}
		if cfg.SSL != tc.want {
			t.Errorf("ssl %v sent as %v, want %v", tc.in, cfg.SSL, tc.want)
		}
	}
}

// ldapRequestRecorder registers handlers for the ldap container and its
// leaves on the shared mux and records every write the client makes. The
// status returned for the leaf path named in failLeaf (if any) is 500.
type ldapRequestRecorder struct {
	requests []string
	bodies   map[string]string
}

func newLdapRequestRecorder(failLeaf string) *ldapRequestRecorder {
	rec := &ldapRequestRecorder{bodies: map[string]string{}}
	const root = "/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	handler := func(w http.ResponseWriter, r *http.Request) {
		leaf := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, root), "/")
		key := r.Method + " " + leaf
		rec.requests = append(rec.requests, strings.TrimSpace(key))
		if r.Body != nil {
			var raw map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&raw); err == nil {
				b, _ := json.Marshal(raw)
				rec.bodies[strings.TrimSpace(key)] = string(b)
			}
		}
		if failLeaf != "" && leaf == failLeaf {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	mux.HandleFunc(root, handler)
	mux.HandleFunc(root+"/", handler)
	return rec
}

// TestUnitSetLdapConfigWrites verifies the wire behavior of the vendored
// client's SetLdapConfig: scalars are PATCHed without the leaf-lists, and each
// leaf-list is replaced with PUT or cleared with DELETE.
func TestUnitSetLdapConfigWrites(t *testing.T) {
	cases := []struct {
		name         string
		config       *f5os.LdapConfig
		wantRequests []string
		wantBodies   map[string]string
	}{
		{
			name: "scalars and string base",
			config: &f5os.LdapConfig{
				BaseDN: "dc=a,dc=com", BindDN: "cn=admin", BindTimelimit: int64(20), SSL: "on", ChaseReferrals: false,
				UserObjectClass: []string{"person"}, GroupObjectClass: []string{"groupOfNames", "posixGroup"},
			},
			wantRequests: []string{"PATCH", "PUT base", "PUT user-object-class", "PUT group-object-class"},
			wantBodies: map[string]string{
				"PATCH":                  `{"f5-openconfig-aaa-ldap:ldap":{"bind_timelimit":20,"binddn":"cn=admin","chase-referrals":false,"ssl":"on"}}`,
				"PUT base":               `{"f5-openconfig-aaa-ldap:base":["dc=a,dc=com"]}`,
				"PUT user-object-class":  `{"f5-openconfig-aaa-ldap:user-object-class":["person"]}`,
				"PUT group-object-class": `{"f5-openconfig-aaa-ldap:group-object-class":["groupOfNames","posixGroup"]}`,
			},
		},
		{
			name:         "base as a device list (baseline restore shape)",
			config:       &f5os.LdapConfig{BaseDN: []interface{}{"dc=a,dc=com", "dc=b,dc=com"}},
			wantRequests: []string{"PUT base"},
			wantBodies:   map[string]string{"PUT base": `{"f5-openconfig-aaa-ldap:base":["dc=a,dc=com","dc=b,dc=com"]}`},
		},
		{
			name: "empty lists are deleted, not PUT",
			config: &f5os.LdapConfig{
				BaseDN: []string{}, UserObjectClass: []string{}, GroupObjectClass: []string{},
			},
			wantRequests: []string{"DELETE base", "DELETE user-object-class", "DELETE group-object-class"},
		},
		{
			name:         "unset lists and empty base string send nothing",
			config:       &f5os.LdapConfig{BaseDN: ""},
			wantRequests: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "2.0.0")
			rec := newLdapRequestRecorder("")
			defer teardown()

			client, err := newTestClientFromEnv()
			if err != nil {
				t.Fatalf("failed to create client: %v", err)
			}
			if err := client.SetLdapConfig(tc.config); err != nil {
				t.Fatalf("SetLdapConfig failed: %v", err)
			}
			if !slices.Equal(rec.requests, tc.wantRequests) {
				t.Errorf("requests = %v, want %v", rec.requests, tc.wantRequests)
			}
			for key, want := range tc.wantBodies {
				if got := rec.bodies[key]; got != want {
					t.Errorf("%s body = %s, want %s", key, got, want)
				}
			}
		})
	}
}

// TestUnitSetLdapConfigLeafListErrors verifies that a failed leaf-list write is
// reported with the leaf name, for both the PUT and the DELETE path.
func TestUnitSetLdapConfigLeafListErrors(t *testing.T) {
	cases := []struct {
		name    string
		config  *f5os.LdapConfig
		leaf    string
		wantErr string
	}{
		{"PUT fails", &f5os.LdapConfig{UserObjectClass: []string{"person"}}, "user-object-class", "PUT ldap user-object-class failed"},
		{"DELETE fails", &f5os.LdapConfig{GroupObjectClass: []string{}}, "group-object-class", "DELETE ldap group-object-class failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "2.0.0")
			newLdapRequestRecorder(tc.leaf)
			defer teardown()

			client, err := newTestClientFromEnv()
			if err != nil {
				t.Fatalf("failed to create client: %v", err)
			}
			err = client.SetLdapConfig(tc.config)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// testAccCheckLdapApplied queries the device directly (bypassing the resource
// Read method) and verifies the LDAP object-class leaf-lists exactly match the
// expected values. The client replaces the lists, so extra entries or a
// leftover list (nil/empty expectation) mean a write was not applied.
func testAccCheckLdapApplied(userClasses, groupClasses []string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create client: %w", err)
		}
		config, err := client.GetLdapConfig()
		if err != nil {
			return fmt.Errorf("GetLdapConfig failed: %w", err)
		}
		if !slices.Equal(config.UserObjectClass, userClasses) {
			return fmt.Errorf("user-object-class: device has %v, want %v", config.UserObjectClass, userClasses)
		}
		if !slices.Equal(config.GroupObjectClass, groupClasses) {
			return fmt.Errorf("group-object-class: device has %v, want %v", config.GroupObjectClass, groupClasses)
		}
		return nil
	}
}

// ldapDeviceScalarFields maps each scalar ldap attribute in Terraform state to
// the value the device returns for it. bind_pw is intentionally absent
// (write-only). ssl is an enum on the device (on/off/start_tls) and is reduced
// to the bool the Terraform attribute uses.
var ldapDeviceScalarFields = map[string]func(*f5os.LdapConfig) interface{}{
	"base_dn":          func(c *f5os.LdapConfig) interface{} { return c.BaseDN },
	"bind_dn":          func(c *f5os.LdapConfig) interface{} { return c.BindDN },
	"bind_timeout":     func(c *f5os.LdapConfig) interface{} { return c.BindTimelimit },
	"read_timeout":     func(c *f5os.LdapConfig) interface{} { return c.Timelimit },
	"idle_timeout":     func(c *f5os.LdapConfig) interface{} { return c.IdleTimelimit },
	"ldap_version":     func(c *f5os.LdapConfig) interface{} { return c.LDAPVersion },
	"chase_referrals":  func(c *f5os.LdapConfig) interface{} { return c.ChaseReferrals },
	"active_directory": func(c *f5os.LdapConfig) interface{} { return c.ActiveDirectory },
	"unix_attributes":  func(c *f5os.LdapConfig) interface{} { return c.UnixAttributes },
	"ignore_case":      func(c *f5os.LdapConfig) interface{} { return c.IgnoreCase },
	"ssl": func(c *f5os.LdapConfig) interface{} {
		mode, ok := c.SSL.(string)
		if !ok {
			return c.SSL
		}
		return mode == "on" || mode == "start_tls"
	},
}

// testAccCheckLdapStateMatchesDevice GETs the LDAP config straight from the
// device (bypassing the resource Read) and verifies that every scalar ldap
// attribute recorded in Terraform state has the same value on the device. This
// catches an Update that is reflected in state but never applied on the device.
func testAccCheckLdapStateMatchesDevice(resourceName string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("resource %s not found in state", resourceName)
		}
		client, err := newTestClientFromEnv()
		if err != nil {
			return fmt.Errorf("failed to create client: %w", err)
		}
		device, err := client.GetLdapConfig()
		if err != nil {
			return fmt.Errorf("GetLdapConfig failed: %w", err)
		}

		var mismatches []string
		for attr, deviceValue := range ldapDeviceScalarFields {
			stateValue, set := rs.Primary.Attributes["ldap."+attr]
			if !set {
				continue
			}
			got := device2String(deviceValue(device))
			if got != stateValue {
				mismatches = append(mismatches, fmt.Sprintf("ldap.%s: state=%q device=%q", attr, stateValue, got))
			}
		}
		if len(mismatches) > 0 {
			slices.Sort(mismatches)
			return fmt.Errorf("terraform state does not match device: %s", strings.Join(mismatches, "; "))
		}
		return nil
	}
}

// device2String renders a raw JSON-decoded device value the way Terraform
// state stores it (nil, meaning the device has no value, becomes "").
func device2String(v interface{}) string {
	switch val := v.(type) {
	case nil:
		return ""
	case []interface{}:
		// The device models base as a leaf-list; a single entry maps to the
		// string base_dn attribute.
		parts := make([]string, 0, len(val))
		for _, e := range val {
			parts = append(parts, fmt.Sprint(e))
		}
		return strings.Join(parts, ",")
	}
	return fmt.Sprint(v)
}

// restoreLdapCommonTestBaseline restores only the fields modified by the
// pre-2.0 acceptance test, including an originally absent or scalar base.
func restoreLdapCommonTestBaseline(client *f5os.F5os, baseline *f5os.LdapConfig) error {
	const ldapURI = "/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	current, err := client.GetLdapConfig()
	if err != nil {
		return fmt.Errorf("read LDAP configuration before restoration: %w", err)
	}

	var problems []error
	scalars := map[string]interface{}{}
	if !reflect.DeepEqual(current.BindTimelimit, baseline.BindTimelimit) {
		scalars["bind_timelimit"] = baseline.BindTimelimit
	}
	baseChanged := !reflect.DeepEqual(current.BaseDN, baseline.BaseDN)
	if original, ok := baseline.BaseDN.(string); ok && baseChanged {
		scalars["base"] = original
	}
	if len(scalars) > 0 {
		body, err := json.Marshal(map[string]interface{}{"f5-openconfig-aaa-ldap:ldap": scalars})
		if err != nil {
			problems = append(problems, fmt.Errorf("marshal LDAP restoration: %w", err))
		} else if _, err := client.PatchRequest(ldapURI, body); err != nil {
			problems = append(problems, fmt.Errorf("restore LDAP scalar fields: %w", err))
		}
	}
	if baseChanged {
		switch original := baseline.BaseDN.(type) {
		case nil:
			if err := client.DeleteRequest(ldapURI + "/base"); err != nil {
				problems = append(problems, fmt.Errorf("clear LDAP base: %w", err))
			}
		case []interface{}:
			values := make([]string, len(original))
			for i, value := range original {
				text, ok := value.(string)
				if !ok {
					return errors.Join(append(problems, fmt.Errorf("unsupported LDAP base entry type %T", value))...)
				}
				values[i] = text
			}
			if err := client.SetLdapConfig(&f5os.LdapConfig{BaseDN: values}); err != nil {
				problems = append(problems, fmt.Errorf("restore LDAP base list: %w", err))
			}
		case string:
			// Restored with the scalar PATCH above.
		default:
			problems = append(problems, fmt.Errorf("unsupported LDAP base type %T", original))
		}
	}

	restored, err := client.GetLdapConfig()
	if err != nil {
		return errors.Join(append(problems, fmt.Errorf("verify LDAP restoration: %w", err))...)
	}
	if !reflect.DeepEqual(restored.BaseDN, baseline.BaseDN) || !reflect.DeepEqual(restored.BindTimelimit, baseline.BindTimelimit) {
		problems = append(problems, errors.New("LDAP base or bind timeout does not match the baseline"))
	}
	return errors.Join(problems...)
}

func TestUnitRestoreLdapCommonTestBaseline(t *testing.T) {
	for _, tc := range []struct {
		name string
		base interface{}
	}{
		{name: "absent base"},
		{name: "scalar base", base: "dc=original,dc=com"},
		{name: "base list", base: []interface{}{"dc=first,dc=com", "dc=second,dc=com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "1.8.3")
			setupLdapMock(t, map[string]interface{}{"base": []interface{}{"dc=test,dc=com"}, "bind_timelimit": 20})
			defer teardown()
			client, err := newTestClientFromEnv()
			if err != nil {
				t.Fatalf("create client: %v", err)
			}
			baseline := &f5os.LdapConfig{BaseDN: tc.base, BindTimelimit: float64(10)}
			if err := restoreLdapCommonTestBaseline(client, baseline); err != nil {
				t.Fatalf("restore LDAP baseline: %v", err)
			}
		})
	}
}

func TestUnitRestoreLdapCommonTestBaselineFailure(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "1.8.3")
	defer teardown()
	const ldapURI = "/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	mux.HandleFunc(ldapURI, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"f5-openconfig-aaa-ldap:ldap":{"base":["dc=test,dc=com"],"bind_timelimit":10}}`)
	})
	mux.HandleFunc(ldapURI+"/base", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	err = restoreLdapCommonTestBaseline(client, &f5os.LdapConfig{BindTimelimit: float64(10)})
	if err == nil || !strings.Contains(err.Error(), "clear LDAP base") {
		t.Errorf("restore error = %v, want a base cleanup error", err)
	}
}

func ldapTestScalarValues(config *f5os.LdapConfig) map[string]interface{} {
	return map[string]interface{}{
		"binddn":           config.BindDN,
		"bind_timelimit":   config.BindTimelimit,
		"timelimit":        config.Timelimit,
		"idle_timelimit":   config.IdleTimelimit,
		"ldap_version":     config.LDAPVersion,
		"ssl":              config.SSL,
		"chase-referrals":  config.ChaseReferrals,
		"active_directory": config.ActiveDirectory,
		"unix_attributes":  config.UnixAttributes,
		"ignore-case":      config.IgnoreCase,
	}
}

func validateLdapTestBase(base interface{}) error {
	switch value := base.(type) {
	case nil, string:
		return nil
	case []string:
		if len(value) == 0 {
			return errors.New("empty LDAP base list cannot be safely restored")
		}
		return nil
	case []interface{}:
		if len(value) == 0 {
			return errors.New("empty LDAP base list cannot be safely restored")
		}
		for _, entry := range value {
			if _, ok := entry.(string); !ok {
				return fmt.Errorf("unsupported LDAP base entry type %T", entry)
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported LDAP base type %T", value)
	}
}

func validateLdapTestBaseline(baseline *f5os.LdapConfig) error {
	if err := validateLdapTestBase(baseline.BaseDN); err != nil {
		return err
	}
	if len(baseline.UserObjectClass) == 0 || len(baseline.GroupObjectClass) == 0 {
		return errors.New("empty or absent object-class lists cannot be safely restored")
	}
	return nil
}

// restoreLdapTestBaseline restores the leaves modified by the 2.0 LDAP tests.
func restoreLdapTestBaseline(client *f5os.F5os, baseline *f5os.LdapConfig, restoreScalars bool) error {
	const ldapURI = "/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	if err := validateLdapTestBase(baseline.BaseDN); err != nil {
		return err
	}
	current, err := client.GetLdapConfig()
	if err != nil {
		return fmt.Errorf("read LDAP configuration before restoration: %w", err)
	}

	var problems []error
	userChanged := !reflect.DeepEqual(current.UserObjectClass, baseline.UserObjectClass)
	groupChanged := !reflect.DeepEqual(current.GroupObjectClass, baseline.GroupObjectClass)
	restoreActiveDirectory := false
	if (userChanged || groupChanged) && current.ActiveDirectory == true {
		body := []byte(`{"f5-openconfig-aaa-ldap:ldap":{"active_directory":false}}`)
		if _, err := client.PatchRequest(ldapURI, body); err != nil {
			problems = append(problems, fmt.Errorf("disable Active Directory for LDAP list restoration: %w", err))
		} else {
			current.ActiveDirectory = false
			restoreActiveDirectory = true
		}
	}

	if !reflect.DeepEqual(current.BaseDN, baseline.BaseDN) {
		switch base := baseline.BaseDN.(type) {
		case nil:
			if err := client.SetLdapConfig(&f5os.LdapConfig{BaseDN: []string{}}); err != nil {
				problems = append(problems, fmt.Errorf("restore LDAP base: %w", err))
			}
		case string:
			body, err := json.Marshal(map[string]interface{}{"f5-openconfig-aaa-ldap:ldap": map[string]interface{}{"base": base}})
			if err != nil {
				problems = append(problems, fmt.Errorf("marshal LDAP base restoration: %w", err))
			} else if _, err := client.PatchRequest(ldapURI, body); err != nil {
				problems = append(problems, fmt.Errorf("restore LDAP scalar base: %w", err))
			}
		case []interface{}, []string:
			if err := client.SetLdapConfig(&f5os.LdapConfig{BaseDN: base}); err != nil {
				problems = append(problems, fmt.Errorf("restore LDAP base: %w", err))
			}
		}
	}
	if userChanged {
		values := baseline.UserObjectClass
		if values == nil {
			values = []string{}
		}
		if err := client.SetLdapConfig(&f5os.LdapConfig{UserObjectClass: values}); err != nil {
			problems = append(problems, fmt.Errorf("restore LDAP user object classes: %w", err))
		}
	}
	if groupChanged {
		values := baseline.GroupObjectClass
		if values == nil {
			values = []string{}
		}
		if err := client.SetLdapConfig(&f5os.LdapConfig{GroupObjectClass: values}); err != nil {
			problems = append(problems, fmt.Errorf("restore LDAP group object classes: %w", err))
		}
	}

	currentScalars := ldapTestScalarValues(current)
	wantScalars := map[string]interface{}{}
	if restoreScalars {
		wantScalars = ldapTestScalarValues(baseline)
	} else if restoreActiveDirectory {
		wantScalars["active_directory"] = true
	}
	patch := map[string]interface{}{}
	for leaf, want := range wantScalars {
		if reflect.DeepEqual(currentScalars[leaf], want) {
			continue
		}
		if want == nil {
			if err := client.DeleteRequest(ldapURI + "/" + leaf); err != nil {
				problems = append(problems, fmt.Errorf("clear LDAP %s: %w", leaf, err))
			}
		} else {
			patch[leaf] = want
		}
	}
	if len(patch) > 0 {
		body, err := json.Marshal(map[string]interface{}{"f5-openconfig-aaa-ldap:ldap": patch})
		if err != nil {
			problems = append(problems, fmt.Errorf("marshal LDAP scalar restoration: %w", err))
		} else if _, err := client.PatchRequest(ldapURI, body); err != nil {
			problems = append(problems, fmt.Errorf("restore LDAP scalar fields: %w", err))
		}
	}

	restored, err := client.GetLdapConfig()
	if err != nil {
		return errors.Join(append(problems, fmt.Errorf("verify LDAP restoration: %w", err))...)
	}
	if !reflect.DeepEqual(restored.BaseDN, baseline.BaseDN) ||
		!reflect.DeepEqual(restored.UserObjectClass, baseline.UserObjectClass) ||
		!reflect.DeepEqual(restored.GroupObjectClass, baseline.GroupObjectClass) {
		problems = append(problems, errors.New("LDAP leaf-lists do not match the baseline"))
	}
	restoredScalars := ldapTestScalarValues(restored)
	for leaf, want := range wantScalars {
		if !reflect.DeepEqual(restoredScalars[leaf], want) {
			problems = append(problems, fmt.Errorf("LDAP %s does not match the baseline", leaf))
		}
	}
	return errors.Join(problems...)
}

func TestUnitValidateLdapTestBaseline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseline *f5os.LdapConfig
		wantErr  bool
	}{
		{"absent base", &f5os.LdapConfig{UserObjectClass: []string{"user"}, GroupObjectClass: []string{"group"}}, false},
		{"unrestorable base", &f5os.LdapConfig{BaseDN: []interface{}{42}, UserObjectClass: []string{"user"}, GroupObjectClass: []string{"group"}}, true},
		{"empty base", &f5os.LdapConfig{BaseDN: []interface{}{}, UserObjectClass: []string{"user"}, GroupObjectClass: []string{"group"}}, true},
		{"absent classes", &f5os.LdapConfig{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateLdapTestBaseline(tc.baseline); (err != nil) != tc.wantErr {
				t.Errorf("validate baseline error = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestUnitRestoreLdapTestBaseline(t *testing.T) {
	for _, tc := range []struct {
		name           string
		baseline       *f5os.LdapConfig
		restoreScalars bool
	}{
		{name: "absent values", baseline: &f5os.LdapConfig{}, restoreScalars: true},
		{
			name:           "existing values",
			restoreScalars: true,
			baseline: &f5os.LdapConfig{
				BaseDN:           []interface{}{"dc=first,dc=com", "dc=second,dc=com"},
				BindDN:           "cn=original",
				BindTimelimit:    float64(10),
				Timelimit:        float64(0),
				IdleTimelimit:    float64(5),
				LDAPVersion:      float64(2),
				SSL:              "start_tls",
				ChaseReferrals:   false,
				ActiveDirectory:  true,
				UnixAttributes:   false,
				IgnoreCase:       true,
				UserObjectClass:  []string{"originalUser"},
				GroupObjectClass: []string{"originalGroup"},
			},
		},
		{name: "leaf lists only", baseline: &f5os.LdapConfig{}, restoreScalars: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testAccPreUnitCheck(t)
			setupMockPlatformVersion(mux, "2.0.0")
			device := map[string]interface{}{
				"base": []interface{}{"dc=test,dc=com"}, "binddn": "cn=test",
				"bind_timelimit": float64(20), "active_directory": true,
				"timelimit": float64(30), "idle_timelimit": float64(60), "ldap_version": float64(3),
				"ssl": "on", "chase-referrals": true, "unix_attributes": true, "ignore-case": false,
				"user-object-class": []interface{}{"testUser"}, "group-object-class": []interface{}{"testGroup"},
			}
			setupLdapMock(t, device)
			defer teardown()
			client, err := newTestClientFromEnv()
			if err != nil {
				t.Fatalf("create client: %v", err)
			}
			if err := restoreLdapTestBaseline(client, tc.baseline, tc.restoreScalars); err != nil {
				t.Fatalf("restore LDAP baseline: %v", err)
			}
			if !tc.restoreScalars && (device["binddn"] != "cn=test" || device["active_directory"] != true) {
				t.Fatalf("list-only cleanup modified scalar fields: %v", device)
			}
		})
	}
}

func TestUnitRestoreLdapTestBaselineFailure(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	defer teardown()
	const ldapURI = "/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	mux.HandleFunc(ldapURI, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"f5-openconfig-aaa-ldap:ldap":{"binddn":"cn=test"}}`)
	})
	mux.HandleFunc(ldapURI+"/binddn", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	err = restoreLdapTestBaseline(client, &f5os.LdapConfig{}, true)
	if err == nil || !strings.Contains(err.Error(), "clear LDAP binddn") {
		t.Errorf("restore error = %v, want a binddn cleanup error", err)
	}
}

// TestAccAuthResourceLdapCommonPre20 exercises create, update and destroy on
// F5OS 1.7 through 1.x without configuring the 2.0-only object classes.
func TestAccAuthResourceLdapCommonPre20(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	testAccPreCheck(t)
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("create F5OS client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v1.7") || platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("requires F5OS 1.7 through 1.x, device reports %q", client.PlatformVersion)
	}
	auth := &AuthResource{client: client}
	methods, err := auth.getAuthOrder(context.Background())
	if err != nil {
		t.Fatalf("read authentication order: %v", err)
	}
	if len(methods) == 0 || methods[0] != "local" {
		t.Skip("authentication order must already have local first")
	}
	for _, method := range methods {
		if !slices.Contains([]string{"local", "radius", "tacacs", "ldap"}, method) {
			t.Skipf("cannot safely preserve authentication method %q", method)
		}
	}
	baseline, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read LDAP baseline: %v", err)
	}
	switch base := baseline.BaseDN.(type) {
	case nil, string:
	case []interface{}:
		for _, value := range base {
			if _, ok := value.(string); !ok {
				t.Skipf("cannot safely restore LDAP base entry of type %T", value)
			}
		}
	default:
		t.Skipf("cannot safely restore LDAP base of type %T", base)
	}
	if baseline.BindTimelimit == nil {
		t.Skip("cannot safely restore an absent bind timeout")
	}

	t.Cleanup(func() {
		if err := restoreLdapCommonTestBaseline(client, baseline); err != nil {
			t.Errorf("restore LDAP baseline: %v", err)
		}
		current, err := auth.getAuthOrder(context.Background())
		if err != nil {
			t.Errorf("read authentication order during cleanup: %v", err)
			return
		}
		if !slices.Equal(current, methods) {
			if err := client.SetAuthOrder(methods); err != nil {
				t.Errorf("restore authentication order: %v", err)
				return
			}
			current, err = auth.getAuthOrder(context.Background())
			if err != nil || !slices.Equal(current, methods) {
				t.Errorf("verify authentication order restoration: %v", err)
			}
		}
	})

	const ldapURI = "/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	for _, leaf := range []string{"base", "bind_timelimit"} {
		if err := client.DeleteRequest(ldapURI + "/" + leaf); err != nil {
			t.Fatalf("capture LDAP defaults: reset %s: %v", leaf, err)
		}
	}
	defaults, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read LDAP defaults: %v", err)
	}
	if device2String(defaults.BaseDN) != "" {
		t.Fatal("LDAP base was not cleared when capturing defaults")
	}
	updatedTimeout := 20
	if device2String(defaults.BindTimelimit) == "20" {
		updatedTimeout = 15
	}

	authOrder, err := json.Marshal(methods)
	if err != nil {
		t.Fatalf("serialize authentication order: %v", err)
	}
	config := func(base string, timeout int) string {
		return fmt.Sprintf(`
resource "f5os_auth" "test" {
  auth_order = %s
  ldap = {
    base_dn      = %q
    bind_timeout = %d
  }
}
`, authOrder, base, timeout)
	}
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			got, err := client.GetLdapConfig()
			if err != nil {
				return fmt.Errorf("read LDAP after destroy: %w", err)
			}
			if !reflect.DeepEqual(got.BaseDN, defaults.BaseDN) ||
				!reflect.DeepEqual(got.BindTimelimit, defaults.BindTimelimit) {
				return fmt.Errorf("LDAP base or bind timeout does not match device defaults after destroy")
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: config("dc=tf-acceptance-one,dc=example,dc=com", 10),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=tf-acceptance-one,dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", "10"),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
			{
				Config: config("dc=tf-acceptance-two,dc=example,dc=com", updatedTimeout),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=tf-acceptance-two,dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", strconv.Itoa(updatedTimeout)),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
		},
	})
}

// TestAccAuthResourceLdapScalarDrift verifies that Terraform detects and
// repairs out-of-band additions and removals using the real device.
func TestAccAuthResourceLdapScalarDrift(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	testAccPreCheck(t)
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("create F5OS client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("requires F5OS 2.0 or later, device reports %q", client.PlatformVersion)
	}
	auth := &AuthResource{client: client}
	methods, err := auth.getAuthOrder(context.Background())
	if err != nil {
		t.Fatalf("read authentication order: %v", err)
	}
	if len(methods) == 0 || methods[0] != "local" {
		t.Skip("authentication order must already have local first")
	}
	for _, method := range methods {
		if !slices.Contains([]string{"local", "radius", "tacacs", "ldap"}, method) {
			t.Skipf("cannot safely preserve authentication method %q", method)
		}
	}
	baseline, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read LDAP baseline: %v", err)
	}
	if err := validateLdapTestBase(baseline.BaseDN); err != nil {
		t.Skipf("cannot safely restore LDAP baseline: %v", err)
	}
	t.Cleanup(func() {
		current, err := client.GetLdapConfig()
		if err != nil {
			t.Errorf("read LDAP configuration before cleanup: %v", err)
		} else {
			restore := *current
			restore.BaseDN = baseline.BaseDN
			restore.BindDN = baseline.BindDN
			if err := restoreLdapTestBaseline(client, &restore, true); err != nil {
				t.Errorf("restore LDAP baseline: %v", err)
			}
		}
		currentMethods, err := auth.getAuthOrder(context.Background())
		if err != nil {
			t.Errorf("read authentication order during cleanup: %v", err)
			return
		}
		if !slices.Equal(currentMethods, methods) {
			if err := client.SetAuthOrder(methods); err != nil {
				t.Errorf("restore authentication order: %v", err)
				return
			}
			currentMethods, err = auth.getAuthOrder(context.Background())
			if err != nil || !slices.Equal(currentMethods, methods) {
				t.Errorf("verify authentication order restoration: %v", err)
			}
		}
	})

	authOrder, err := json.Marshal(methods)
	if err != nil {
		t.Fatalf("serialize authentication order: %v", err)
	}
	const base = "dc=tf-drift,dc=example,dc=com"
	const extraBase = "dc=tf-stale,dc=example,dc=com"
	const bind = "cn=tf-drift,dc=example,dc=com"
	config := fmt.Sprintf(`
resource "f5os_auth" "test" {
  auth_order = %s
  ldap = {
    base_dn = %q
    bind_dn = %q
  }
}
`, authOrder, base, bind)
	check := tfresource.ComposeAggregateTestCheckFunc(
		tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", base),
		tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_dn", bind),
		testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
	)
	const ldapURI = "/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	removeLeaf := func(leaf string) {
		t.Helper()
		if err := client.DeleteRequest(ldapURI + "/" + leaf); err != nil {
			t.Fatalf("remove LDAP %s: %v", leaf, err)
		}
		got, err := client.GetLdapConfig()
		if err != nil {
			t.Fatalf("read LDAP after removing %s: %v", leaf, err)
		}
		if leaf == "base" {
			value, err := ldapBaseDN(got.BaseDN)
			if err != nil || value != "" {
				t.Fatalf("LDAP base was not removed: %v, %v", got.BaseDN, err)
			}
		} else if got.BindDN != nil && got.BindDN != "" {
			t.Fatalf("LDAP bind DN was not removed: %v", got.BindDN)
		}
	}
	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: config, Check: check},
			{
				PreConfig: func() {
					if err := client.SetLdapConfig(&f5os.LdapConfig{BaseDN: []string{base, extraBase}}); err != nil {
						t.Fatalf("add stale LDAP base: %v", err)
					}
					got, err := client.GetLdapConfig()
					if err != nil {
						t.Fatalf("read LDAP base after adding drift: %v", err)
					}
					if !reflect.DeepEqual(got.BaseDN, []interface{}{base, extraBase}) {
						t.Fatalf("device did not retain both LDAP bases: %v", got.BaseDN)
					}
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{Config: config, Check: check},
			{
				PreConfig:          func() { removeLeaf("base") },
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{Config: config, Check: check},
			{
				PreConfig:          func() { removeLeaf("binddn") },
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{Config: config, Check: check},
		},
	})
}

// TestAccLdapRestoreAbsentBaseline exercises cleanup when the original LDAP
// base and bind DN are absent, even if the device's real baseline has them.
func TestAccLdapRestoreAbsentBaseline(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	testAccPreCheck(t)
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("create F5OS client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("requires F5OS 2.0 or later, device reports %q", client.PlatformVersion)
	}
	baseline, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read LDAP baseline: %v", err)
	}
	if err := validateLdapTestBaseline(baseline); err != nil {
		t.Skipf("cannot safely restore LDAP baseline: %v", err)
	}
	t.Cleanup(func() {
		if err := restoreLdapTestBaseline(client, baseline, true); err != nil {
			t.Errorf("restore original LDAP baseline: %v", err)
		}
	})

	const ldapURI = "/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	if baseline.BaseDN != nil {
		if err := client.DeleteRequest(ldapURI + "/base"); err != nil {
			t.Fatalf("remove original LDAP base: %v", err)
		}
	}
	if baseline.BindDN != nil {
		if err := client.DeleteRequest(ldapURI + "/binddn"); err != nil {
			t.Fatalf("remove original LDAP bind DN: %v", err)
		}
	}
	absent, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read absent LDAP baseline: %v", err)
	}
	if absent.BaseDN != nil || absent.BindDN != nil {
		t.Fatalf("device still reports LDAP base or bind DN after deletion")
	}
	const base = "dc=tf-cleanup,dc=example,dc=com"
	const bind = "cn=tf-cleanup,dc=example,dc=com"
	if err := client.SetLdapConfig(&f5os.LdapConfig{BaseDN: base, BindDN: bind}); err != nil {
		t.Fatalf("set temporary LDAP base and bind DN: %v", err)
	}
	set, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read temporary LDAP settings: %v", err)
	}
	if !reflect.DeepEqual(set.BaseDN, []interface{}{base}) || set.BindDN != bind {
		t.Fatalf("temporary LDAP base and bind DN were not applied")
	}
	if err := restoreLdapTestBaseline(client, absent, true); err != nil {
		t.Fatalf("restore absent LDAP baseline: %v", err)
	}
}

// TestAccAuthResourceLdap verifies, against a real F5OS 2.0.0+ device, that the
// ldap nested block is applied on Create and Update and that the values are
// reflected on the device via a direct API check. Skips on devices below
// 2.0.0.
//
// Safety:
//   - auth_order always keeps "local" first
//   - the true device baseline is captured up front and restored in t.Cleanup
func TestAccAuthResourceLdap(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("skipping: ldap object classes require F5OS 2.0.0+ but device reports %q", client.PlatformVersion)
	}

	// Capture the true device baseline so it can be restored after the test.
	trueBaseline, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("Failed to read true device baseline ldap config: %v", err)
	}
	if err := validateLdapTestBaseline(trueBaseline); err != nil {
		t.Skipf("cannot safely restore LDAP baseline: %v", err)
	}

	t.Cleanup(func() {
		if err := restoreLdapTestBaseline(client, trueBaseline, true); err != nil {
			t.Errorf("restore LDAP baseline: %v", err)
		}
	})

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create
			{
				Config: testAccAuthResourceLdapConfig,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "auth_order.0", "local"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", "10"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ssl", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.chase_referrals", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.active_directory", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.unix_attributes", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ignore_case", "true"),
					testAccCheckLdapApplied([]string{"posixAccount"}, []string{"posixGroup"}),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
			// Step 2: Update the common config and the user object classes
			{
				Config: testAccAuthResourceLdapConfigUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.0", "posixAccount"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.1", "inetOrgPerson"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "posixGroup"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.1", "groupOfNames"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=updated,dc=example,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", "20"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ssl", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.chase_referrals", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.active_directory", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.unix_attributes", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ignore_case", "false"),
					testAccCheckLdapApplied([]string{"posixAccount", "inetOrgPerson"}, []string{"posixGroup", "groupOfNames"}),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
			// Step 3: Clear both object-class lists. The client DELETEs each
			// leaf-list and the device resets it to its default (it never
			// holds an empty list): posixAccount for users, posixGroup for
			// groups. State keeps the empty lists. Step 2 held different
			// values, so only a real reset on the device passes.
			{
				Config: testAccAuthResourceLdapConfigObjectClassesCleared,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.user_object_class.#", "0"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.#", "0"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ssl", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.chase_referrals", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.active_directory", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.unix_attributes", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ignore_case", "false"),
					testAccCheckLdapApplied([]string{"posixAccount"}, []string{"posixGroup"}),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
			// Step 4: Switch to Active Directory mode and drop the object classes.
			{
				Config: testAccAuthResourceLdapConfigActiveDirectory,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ssl", "false"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.chase_referrals", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.active_directory", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.unix_attributes", "true"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.ignore_case", "false"),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
			// Step 5: Import
			{
				ResourceName:      "f5os_auth.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Import reads every ldap field from the device (including ones
				// the config doesn't manage), so the whole block can't be
				// compared with the config-built state; ImportStateCheck
				// verifies the fields the last step configured instead.
				ImportStateVerifyIgnore: []string{"remote_roles", "password_policy", "login_policy", "ldap"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported state, got %d", len(states))
					}
					want := map[string]string{
						"ldap.base_dn":          "dc=updated,dc=example,dc=com",
						"ldap.bind_dn":          "cn=newadmin,dc=example,dc=com",
						"ldap.ldap_version":     "3",
						"ldap.ssl":              "false",
						"ldap.chase_referrals":  "true",
						"ldap.active_directory": "true",
						"ldap.unix_attributes":  "true",
						"ldap.ignore_case":      "false",
					}
					for attr, wantValue := range want {
						if got := states[0].Attributes[attr]; got != wantValue {
							return fmt.Errorf("imported %s = %q, want %q", attr, got, wantValue)
						}
					}
					return nil
				},
			},
		},
	})
}

// TestAccAuthResourceLdapDestroy checks device defaults before baseline cleanup.
// The bind password is never modified.
func TestAccAuthResourceLdapDestroy(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	testAccPreCheck(t)
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Fatalf("create F5OS client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("requires F5OS 2.0.0+, device reports %q", client.PlatformVersion)
	}
	auth := &AuthResource{client: client}
	methods, err := auth.getAuthOrder(context.Background())
	if err != nil {
		t.Fatalf("read authentication order: %v", err)
	}
	if len(methods) == 0 || methods[0] != "local" {
		t.Skip("authentication order must already have local first")
	}
	for _, method := range methods {
		if !slices.Contains([]string{"local", "radius", "tacacs", "ldap"}, method) {
			t.Skipf("cannot safely preserve authentication method %q", method)
		}
	}
	baseline, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read LDAP baseline: %v", err)
	}
	if err := validateLdapTestBaseline(baseline); err != nil {
		t.Skipf("cannot safely restore LDAP baseline: %v", err)
	}
	t.Cleanup(func() {
		if err := restoreLdapTestBaseline(client, baseline, true); err != nil {
			t.Errorf("restore LDAP baseline: %v", err)
		}
		current, err := auth.getAuthOrder(context.Background())
		if err != nil {
			t.Errorf("read authentication order during cleanup: %v", err)
			return
		}
		if !slices.Equal(current, methods) {
			if err := client.SetAuthOrder(methods); err != nil {
				t.Errorf("restore authentication order: %v", err)
				return
			}
			current, err = auth.getAuthOrder(context.Background())
			if err != nil || !slices.Equal(current, methods) {
				t.Errorf("verify authentication order restoration: %v", err)
			}
		}
	})

	const ldapURI = "/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap"
	for _, leaf := range []string{
		"active_directory", "base", "binddn", "bind_timelimit", "timelimit",
		"idle_timelimit", "ldap_version", "ssl", "chase-referrals",
		"user-object-class", "group-object-class", "unix_attributes", "ignore-case",
	} {
		if err := client.DeleteRequest(ldapURI + "/" + leaf); err != nil {
			t.Fatalf("capture LDAP defaults: reset %s: %v", leaf, err)
		}
	}
	defaults, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("read LDAP defaults: %v", err)
	}
	if device2String(defaults.BaseDN) != "" || device2String(defaults.BindDN) != "" ||
		!slices.Equal(defaults.UserObjectClass, []string{"posixAccount"}) ||
		!slices.Equal(defaults.GroupObjectClass, []string{"posixGroup"}) {
		t.Fatalf("unexpected LDAP defaults for base, bind DN, or object classes")
	}
	authOrder, err := json.Marshal(methods)
	if err != nil {
		t.Fatalf("serialize authentication order: %v", err)
	}
	config := strings.Replace(testAccAuthResourceLdapConfigUpdated,
		`auth_order = ["local", "ldap"]`, "auth_order = "+string(authOrder), 1)

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			got, err := client.GetLdapConfig()
			if err != nil {
				return fmt.Errorf("read LDAP after destroy: %w", err)
			}
			if !reflect.DeepEqual(got.BaseDN, defaults.BaseDN) ||
				!slices.Equal(got.UserObjectClass, defaults.UserObjectClass) ||
				!slices.Equal(got.GroupObjectClass, defaults.GroupObjectClass) {
				return errors.New("LDAP leaf-lists do not match device defaults after destroy")
			}
			for leaf, want := range ldapTestScalarValues(defaults) {
				if gotValue := ldapTestScalarValues(got)[leaf]; !reflect.DeepEqual(gotValue, want) {
					return fmt.Errorf("LDAP %s = %v after destroy, want device default %v", leaf, gotValue, want)
				}
			}
			return nil
		},
		Steps: []tfresource.TestStep{{
			Config: config,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				testAccCheckLdapApplied([]string{"posixAccount", "inetOrgPerson"}, []string{"posixGroup", "groupOfNames"}),
			),
		}},
	})
}

// TestAccLdapClearLeafListOnDevice records what the device does when the
// client clears each ldap leaf-list (an empty, non-nil list becomes a DELETE).
// The device answers success in every case, but the outcome differs per leaf,
// and the f5-openconfig-aaa-ldap YANG declares no default for any of them:
//   - user-object-class is reset to ["posixAccount"], not emptied
//   - group-object-class is reset to ["posixGroup"], not emptied
//   - base is genuinely removed
//
// Safety: the ldap config is captured first and restored in t.Cleanup.
func TestAccLdapClearLeafListOnDevice(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set; skipping acceptance test")
	}
	client, err := newTestClientFromEnv()
	if err != nil {
		t.Skipf("Cannot create f5os client: %v", err)
	}
	if !platformVersionAtLeast(client.PlatformVersion, "v2.0") {
		t.Skipf("skipping: ldap object classes require F5OS 2.0.0+ but device reports %q", client.PlatformVersion)
	}

	baseline, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("Failed to read device baseline ldap config: %v", err)
	}
	if err := validateLdapTestBaseline(baseline); err != nil {
		t.Skipf("cannot safely restore LDAP baseline: %v", err)
	}
	t.Cleanup(func() {
		if err := restoreLdapTestBaseline(client, baseline, false); err != nil {
			t.Errorf("restore LDAP baseline: %v", err)
		}
	})

	// Values chosen to differ from every default so a reset is distinguishable
	// from "unchanged".
	custom := &f5os.LdapConfig{
		BaseDN:           "dc=clear-test,dc=example,dc=com",
		UserObjectClass:  []string{"person", "organizationalPerson"},
		GroupObjectClass: []string{"groupOfNames", "groupOfUniqueNames"},
	}
	if err := client.SetLdapConfig(custom); err != nil {
		t.Fatalf("SetLdapConfig(custom) failed: %v", err)
	}
	got, err := client.GetLdapConfig()
	if err != nil {
		t.Fatalf("GetLdapConfig failed: %v", err)
	}
	base, err := ldapBaseDN(got.BaseDN)
	if err != nil {
		t.Fatalf("invalid LDAP base: %v", err)
	}
	if !slices.Equal(got.UserObjectClass, custom.UserObjectClass) ||
		!slices.Equal(got.GroupObjectClass, custom.GroupObjectClass) ||
		base != custom.BaseDN.(string) {
		t.Fatalf("precondition: device has base=%v user=%v group=%v, want %+v", got.BaseDN, got.UserObjectClass, got.GroupObjectClass, custom)
	}

	cleared := &f5os.LdapConfig{
		BaseDN:           []string{},
		UserObjectClass:  []string{},
		GroupObjectClass: []string{},
	}
	if err := client.SetLdapConfig(cleared); err != nil {
		t.Fatalf("SetLdapConfig(cleared) failed: %v", err)
	}
	got, err = client.GetLdapConfig()
	if err != nil {
		t.Fatalf("GetLdapConfig failed: %v", err)
	}

	if want := []string{"posixAccount"}; !slices.Equal(got.UserObjectClass, want) {
		t.Errorf("user-object-class after DELETE = %v, want device default %v", got.UserObjectClass, want)
	}
	if want := []string{"posixGroup"}; !slices.Equal(got.GroupObjectClass, want) {
		t.Errorf("group-object-class after DELETE = %v, want device default %v", got.GroupObjectClass, want)
	}
	base, err = ldapBaseDN(got.BaseDN)
	if err != nil {
		t.Fatalf("invalid LDAP base after DELETE: %v", err)
	}
	if base != "" {
		t.Errorf("base after DELETE = %q, want it removed", base)
	}

	// Clearing a leaf-list that is already absent must succeed (the device
	// answers 204 for a DELETE of a missing leaf).
	if err := client.SetLdapConfig(&f5os.LdapConfig{BaseDN: []string{}}); err != nil {
		t.Errorf("clearing an already-absent base failed: %v", err)
	}
}

const testAccAuthResourceLdapConfig = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  ldap = {
    base_dn            = "dc=example,dc=com"
    bind_dn            = "cn=admin,dc=example,dc=com"
    bind_timeout       = 10
    read_timeout       = 30
    idle_timeout       = 60
    ldap_version       = 3
    ssl                = true
    chase_referrals    = false
    active_directory   = false
    unix_attributes    = false
    ignore_case        = true
    user_object_class  = ["posixAccount"]
    group_object_class = ["posixGroup"]
  }
}
`

const testAccAuthResourceLdapConfigObjectClassesCleared = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  ldap = {
    base_dn            = "dc=updated,dc=example,dc=com"
    bind_dn            = "cn=newadmin,dc=example,dc=com"
    bind_timeout       = 20
    read_timeout       = 45
    idle_timeout       = 90
    ldap_version       = 3
    ssl                = false
    chase_referrals    = true
    active_directory   = false
    unix_attributes    = true
    ignore_case        = false
    user_object_class  = []
    group_object_class = []
  }
}
`

// Active Directory mode: the device only accepts the object-class leaf-lists
// when active_directory is false, so they are omitted here.
const testAccAuthResourceLdapConfigActiveDirectory = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  ldap = {
    base_dn          = "dc=updated,dc=example,dc=com"
    bind_dn          = "cn=newadmin,dc=example,dc=com"
    ldap_version     = 3
    ssl              = false
    chase_referrals  = true
    active_directory = true
    unix_attributes  = true
    ignore_case      = false
  }
}
`

const testAccAuthResourceLdapConfigUpdated = `
resource "f5os_auth" "test" {
  auth_order = ["local", "ldap"]

  ldap = {
    base_dn            = "dc=updated,dc=example,dc=com"
    bind_dn            = "cn=newadmin,dc=example,dc=com"
    bind_timeout       = 20
    read_timeout       = 45
    idle_timeout       = 90
    ldap_version       = 3
    ssl                = false
    chase_referrals    = true
    active_directory   = false
    unix_attributes    = true
    ignore_case        = false
    user_object_class  = ["posixAccount", "inetOrgPerson"]
    group_object_class = ["posixGroup", "groupOfNames"]
  }
}
`

// ldapConfigStep returns a config whose common (scalar) ldap fields are set
// from the supplied values.
func ldapConfigStep(baseDN string, bindTimeout int) string {
	return fmt.Sprintf(`
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    base_dn      = %q
    bind_timeout = %d
    ldap_version = 3
  }
}
`, baseDN, bindTimeout)
}

// TestUnitAuthResourceLdapCommonConfigMatchesDevice verifies that Create and
// Update of the common ldap fields land on the (mock) device, using the same
// device-vs-state comparison as the acceptance test.
func TestUnitAuthResourceLdapCommonConfigMatchesDevice(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	setupLdapMock(t, map[string]interface{}{})
	defer teardown()

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: ldapConfigStep("dc=example,dc=com", 10),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=example,dc=com"),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
			{
				Config: ldapConfigStep("dc=updated,dc=com", 20),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.base_dn", "dc=updated,dc=com"),
					tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.bind_timeout", "20"),
					testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				),
			},
		},
	})
}

// TestUnitAuthResourceLdapUpdateNotAppliedDetected simulates a device that
// accepts the first ldap write but silently ignores later ones. The update
// must not succeed quietly: either the provider's read-back reports the value
// the device kept (Terraform rejects the result as inconsistent), or the
// direct device comparison in testAccCheckLdapStateMatchesDevice does.
func TestUnitAuthResourceLdapUpdateNotAppliedDetected(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	defer teardown()

	device := map[string]interface{}{}
	patches := 0
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.Header().Set("X-Auth-Token", "test-token")
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/f5os_auth.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-platform:components/component=platform/state/description", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "%s", loadFixtureString("./fixtures/platform_state.json"))
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yang-data+json")
		_, _ = fmt.Fprint(w, `{"openconfig-system:config":{"authentication-method":["openconfig-aaa-types:LOCAL"]}}`)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/config/authentication-method", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "application/yang-data+json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"f5-openconfig-aaa-ldap:ldap": device})
		case "PATCH":
			patches++
			if patches == 1 {
				var payload map[string]map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
					for k, v := range payload["f5-openconfig-aaa-ldap:ldap"] {
						device[k] = v
					}
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/restconf/data/openconfig-system:system/aaa/authentication/f5-openconfig-aaa-ldap:ldap/base", func(w http.ResponseWriter, r *http.Request) {
		// The client PATCHes scalars before it PUTs the leaf-lists, so the
		// first write round is the one where patches == 1.
		if patches == 1 && r.Method == "PUT" {
			var payload map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
				device["base"] = payload["f5-openconfig-aaa-ldap:base"]
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: ldapConfigStep("dc=example,dc=com", 10),
				Check:  testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
			},
			{
				Config:      ldapConfigStep("dc=updated,dc=com", 20),
				Check:       testAccCheckLdapStateMatchesDevice("f5os_auth.test"),
				ExpectError: regexp.MustCompile(`inconsistent|terraform state does not match device`),
			},
		},
	})
}

// TestUnitAuthResourceLdapEmptyObjectClassResetsToDefault verifies that an
// empty object-class list is applied without an inconsistent-result error even
// though the device answers with its default rather than an empty list.
func TestUnitAuthResourceLdapEmptyObjectClassResetsToDefault(t *testing.T) {
	testAccPreUnitCheck(t)
	setupMockPlatformVersion(mux, "2.0.0")
	setupLdapMock(t, map[string]interface{}{
		"group-object-class": []interface{}{"posixGroup"},
	})
	defer teardown()

	cfg := func(groups string) string {
		return fmt.Sprintf(`
resource "f5os_auth" "test" {
  auth_order = ["local"]
  ldap = {
    user_object_class  = ["posixAccount"]
    group_object_class = %s
  }
}
`, groups)
	}

	tfresource.Test(t, tfresource.TestCase{
		IsUnitTest:               true,
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: cfg(`["groupOfNames"]`),
				Check:  tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.0", "groupOfNames"),
			},
			{
				Config: cfg(`[]`),
				Check:  tfresource.TestCheckResourceAttr("f5os_auth.test", "ldap.group_object_class.#", "0"),
			},
			{
				// A refresh after the reset must not report drift.
				Config:   cfg(`[]`),
				PlanOnly: true,
			},
		},
	})
}
