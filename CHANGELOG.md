## 1.16.0 (Unreleased)

BREAKING CHANGES:
FEATURES:
BUG FIXES:
IMPROVEMENTS:

## 1.15.0

BREAKING CHANGES:
* `f5os_auth`: Empty strings are no longer accepted for `ldap.base_dn` or `ldap.bind_dn`. Remove the attribute or set it to `null` to leave it unmanaged
* `f5os_auth`: Empty `remote_roles[].ldap_group` values are rejected. Omit the attribute to retain the device value
FEATURES:
* Added `f5os_server_group` resource to manage AAA server groups (`system aaa server-groups`) of type `LDAP`, `RADIUS`, or `TACACS`, so the group that `f5os_ldap_server` and authentication methods depend on can be managed in Terraform instead of by hand. Creating a group that already exists is refused (import it instead), and changing the type of, or deleting, a group that still has servers is refused because the device would otherwise convert or delete those servers
* Added `f5os_portgroups` resource to manage the mode of several rSeries port groups in a single request. The device requires adjacent port groups to share a mode and rejects a change to one of them on its own, which made `f5os_portgroup` unable to change pairs such as ports 1 and 2; `f5os_portgroups` sends every change together, so the device validates and applies them as one change and the appliance reboots once instead of once per port group. Only port groups that differ from the device are written, so a configuration that already matches writes nothing and does not reboot
* Added `f5os_allowed_ip` resource to manage entries of the allow list (System > Security > Allowed IP Addresses). Each entry is a named IPv4 or IPv6 source address with an optional prefix length and port. Entries are managed independently, one resource per entry, and are imported by name. Creating an entry whose name is already on the device is refused, and changing the address family replaces the entry's configuration on the device
BUG FIXES:
* `f5os_auth`: Destroy now resets managed LDAP common configuration to device defaults instead of leaving the last applied values behind. This includes clearing a managed bind password; imported readable LDAP values are treated as managed
* `f5os_auth`: Removing the `ldap` block now resets its managed LDAP common configuration fields to device defaults instead of leaving them on the device
* `f5os_auth`: Destroy now attempts LDAP, authentication order, and role cleanup independently; LDAP or authentication order cleanup errors retain the resource for retry
* `f5os_auth`: Fixed `ldap` updates not being applied on the device while Terraform state showed them applied. The device models `base`, `user-object-class`, and `group-object-class` as leaf-lists, and PATCH merges list entries, so changed values were appended to the old ones. These lists are now replaced with PUT. `Read` now refreshes the managed scalar fields (`base_dn`, `bind_dn`, timeouts, `ldap_version`, `chase_referrals`, `active_directory`, `unix_attributes`, `ignore_case`, `ssl`) and the full object-class lists from the device, so values the device did not apply or that were changed out-of-band show up as drift. `base_dn` is now read correctly from the device's list-shaped `base`, including on import
* `f5os_auth`: Missing managed LDAP base or bind DNs and additional device-side base entries now show up as drift, even when the first base entry matches the configured value. When multiple base entries exist, state displays them together and applying the configured `base_dn` replaces the device list
* `f5os_auth`: Fixed `ldap.ssl` being sent to the device as a boolean. The device models `ssl` as an enumeration, so `true` is now written as `on` and `false` as `off`; a device set to `start_tls` is read back as `true`
* `f5os_auth`: Setting `ldap.user_object_class` or `ldap.group_object_class` to an empty list no longer fails with "inconsistent result after apply". The device cannot hold an empty list and resets it to its own value (observed as `posixAccount` and `posixGroup`), so the empty list is kept in state without reporting drift
* `f5os_auth`: `remote_roles[].ldap_group` is now sent to the device (`ldap-group` leaf of the role config) and read back into state. Previously it was silently dropped from the request, so the device was unchanged and apply failed with "Provider produced inconsistent result after apply". The attribute is now `Optional`/`Computed` like `remote_gid`, and the original `ldap-group` of each managed role is restored on destroy
* `f5os_auth`: Existing resources now capture missing LDAP group snapshots on update without overwriting original role GIDs. Removing a role from `remote_roles` clears its LDAP group, including when all roles are removed
IMPROVEMENTS:
* `f5os_auth`: Destroy restores the original LDAP group for each still-managed role, even if the group was omitted from configuration or changed outside Terraform. Already-absent groups are not deleted again

## 1.14.0

BREAKING CHANGES:
* `f5os_tls_cert_key`: Setting `certificate = ""` or `key = ""` (explicit empty strings) now selects the F5OS 2.0.0+ import workflow instead of silently falling through to the self-signed workflow. On 2.0.0+ devices this surfaces as a deterministic "at least one of certificate or key must be non-empty" error from the client; on pre-2.0.0 devices it surfaces as the "Unsupported attribute" version-gate error. Users who intentionally set these attributes to `""` (including via conditional / null-coalescing HCL patterns) must remove them to keep using the self-signed workflow
FEATURES:
* Added `f5os_vlans`, `f5os_config_restore`, `f5os_portgroup`, and `f5os_ldap_server` resources
* Added guided i-Series to r-Series migration workflows covering VLAN creation, system settings, LAGs, tenant deployment, license activation, plus overview/checklist documentation
* `f5os_interface`: Added optional `description` attribute for F5OS 2.0.0+ interfaces (openconfig-interfaces:interfaces/interface/config/description); version-gated so writes on pre-2.0.0 devices return a clear "Unsupported attribute" error before any RESTCONF call. An explicit empty string is preserved on the wire (`"description":""`) as the F5OS idiom for clearing a description rather than being treated as unset. Also exposes read-only `phyport` state attribute reported by F5OS 2.0.0+ ethernet interfaces (`openconfig-if-ethernet:ethernet/state/f5-if-ethernet:phyport`)
* `f5os_tenant`: Added `max_nodes` (Optional/Computed) attribute for F5OS 2.0.0+ tenants; version-gated so it is not sent to devices below 2.0.0. Also exposes read-only `mgmt_vlan`, `mgmt_vlan_accessible`, and `clustering_as_service` state attributes reported by F5OS 2.0.0+
* `f5os_auth`: Added `login_policy` nested block (`admin_role_limit`, `restconf_max_session_limit`, `ssh_max_session_limit`) backed by the `f5-openconfig-aaa-login-policy` module; version-gated to F5OS 2.0.0+ (configuring it on older devices returns a clear error)
* `f5os_auth`: Extended `password_policy` with F5OS 2.0.0+ fields `min_days`, `remember`, and `warn_age`; version-gated so configuring them on devices below 2.0.0 returns a clear error
* `f5os_auth`: Added `ldap` nested block (`user_object_class`, `group_object_class` lists) backed by the `f5-openconfig-aaa-ldap` module; version-gated to F5OS 2.0.0+ (configuring it on older devices returns a clear error)
* `f5os_ntp_server`: Added `association_type` (String), `version` (Int64), and `port` (Int64) config attributes backed by the F5OS 2.0.0+ additive NTP server leaves; version-gated so configuring them on devices below 2.0.0 returns a clear "Unsupported attribute" error before any RESTCONF payload is sent. These attributes are `Optional+Computed`: users may set them explicitly, or the device populates them with its own defaults (observed on 1.8.x as well) and the value is mirrored into state so `terraform import` round-trips cleanly and out-of-band device changes surface as drift. Also exposes read-only `stratum` (Int64), `authenticated` (Bool), and `state_address` (String) attributes populated from the device's NTP server state container on 2.0.0+ (null on older devices)
* `f5os_tls_cert_key`: Added `certificate` and `key` attributes to import an existing PEM-encoded certificate/key pair instead of generating a self-signed certificate. Setting either attribute switches the resource into import mode: the `create-self-signed-cert` RPC is skipped and the material is PATCHed onto the `f5-openconfig-aaa-tls:tls/config` container. Also exposes read-only `state_certificate` populated from the device's `state.certificate` leaf (accepts both bare and module-prefixed JSON leaf names). All three attributes are version-gated to F5OS 2.0.0+; supplying them on older devices returns a clear "Unsupported attribute" error before any device write. `ImportState` is now enabled: `terraform import f5os_tls_cert_key.<label> <name>` adopts an existing device-side certificate into state, and `Read` refreshes `state_certificate` from the device on every plan cycle
BUG FIXES:
* `f5os_tenant`: Fixed 2.0.0 tenant state handling so removed legacy leaves no longer cause panics or stale state during refresh
* `f5os_logging`: On destroy, explicitly reset `include_hostname` to `false` via PUT instead of relying on DELETE of the `f5-openconfig-system-logging:config` container. On some F5OS versions DELETE did not clear the leaf, leaving `include-hostname` set to `true` after the resource was destroyed. Includes a DELETE fallback for older F5OS versions where PUT on the container leaf is not supported
* `f5os_tls_cert_key`: `Read` now unconditionally clears `state_certificate` on devices below F5OS 2.0.0. Previously a value populated by an earlier 2.0.0+ read (or a device swap / downgrade) could persist in state indefinitely, masking drift and confusing support/debug escalations
IMPROVEMENTS:
* Added proxy support documentation and ensured provider `custom_headers` are also injected into HTTPS proxy CONNECT tunnel requests
* `f5os_tls_cert_key`: Clarified the version-gate error message so it plainly states that `certificate`/`key` (TLS import workflow) require F5OS 2.0.0+ while the self-signed workflow remains available on older versions
* CI/CD: Bumped Go toolchain from 1.25.10 to 1.25.12 to remediate standard library vulnerabilities GO-2026-5856 (crypto/tls), GO-2026-5039 (net/textproto), and GO-2026-5037 (crypto/x509) flagged by `govulncheck`
* CI/CD: Re-enabled the GitHub Actions `govulncheck` job as blocking (removed `continue-on-error`) now that the toolchain upgrade clears all known standard library vulnerabilities
* CI/CD: Pinned `GOTOOLCHAIN=go1.25.12` on the `govulncheck` install step in both GitHub Actions and GitLab CI so the scanner is built with a toolchain able to parse the module's `go 1.25` sources

SECURITY:
* Upgraded `golang.org/x/net` from v0.55.0 to v0.56.0 to remediate GO-2026-5942 (panic parsing invalid SVCB/HTTPS DNS records in `golang.org/x/net/dns/dnsmessage`)
* Upgraded `golang.org/x/text` from v0.24.0 to v0.39.0 to remediate GO-2026-5970 (infinite loop on invalid input in `golang.org/x/text`)
* Upgraded transitive dependencies pulled in by the above: `golang.org/x/crypto` v0.37.0 → v0.53.0, `golang.org/x/sys` v0.44.0 → v0.46.0, `golang.org/x/mod` v0.17.0 → v0.37.0, `google.golang.org/protobuf` v1.34.1 → v1.36.10, `github.com/google/go-cmp` v0.6.0 → v0.7.0

## 1.12.0

BREAKING CHANGES:
* Minimum Go version is now 1.25 (upgraded from 1.23). Contributors and CI environments must use Go 1.25+.

FEATURES:
* `f5os_lag`: LAG resource now accepts LACP or STATIC mode
* CI/CD: Split acceptance tests into 22 sequential per-resource jobs with `resource_group` mutex for safe shared-device testing
* CI/CD: Added coverage threshold enforcement (75%) to both GitHub Actions and GitLab CI via shared `scripts/check-coverage.sh`
* CI/CD: Added `cve-scan` job using `govulncheck` — runs on every MR, push to default branch, tag, and schedule; failures block the pipeline

BUG FIXES:
* `f5os_user`: Password update now uses admin set-password endpoint, fixing failures when provider does not have the user's old password

IMPROVEMENTS:
* Aligned GitHub Actions unit test job timeout with GitLab CI (30m to 65m)
* CI/CD: Made GitHub Actions `govulncheck` job non-blocking (`continue-on-error`) pending Go toolchain upgrade to 1.25.11
* Removed redundant `go:build` CI job (compilation already covered by lint and unit test jobs)
* Added unit tests for `common.go` utility functions
* Added unit tests for `f5os_tenant_image` data source
* Increased unit test coverage across all resources to 80%+ target:
  - `f5os_auth_resource`: 80%
  - `f5os_logging_resource`: 80%
  - `f5os_snmp_resource`: 0.8% → 80%
  - `f5os_ntp_server_resource`: 2.8% → 80%
  - `f5os_qkview_resource`: 1.5% → 80%
  - `f5os_system_resource`: 0.8% → 80%
  - `f5os_tls_cert_key_resource`: 4.9% → 80%
  - `attribute_plan_modifier`: 0% → 80%
  - `config_backup_resource`: 74.2% → 80%
  - `device_info_data_source`: 73.1% → 80%
  - `interface_resource`: 2.9% → 80%
  - `lag_resource`: 1.8% → 80%
  - `license_resource`: 4.8% → 80%
  - `partition_resource`: 1.4% → 80%
  - `partition_change_password_resource`: added coverage
  - `primarykey_resource`: 2.7% → 80%
  - `tenant_resource`: 1.4% → 80%
  - `tenant_image_resource`: 2.8% → 80%
  - `user_resource`: expanded coverage
  - `user_password_change_resource`: added coverage
  - `vlan_resource`: 3.3% → 80%

SECURITY:
* Upgraded Go from 1.23.6 to 1.25.10
* Upgraded `golang.org/x/net` from v0.39.0 to v0.55.0 to remediate CVE vulnerabilities
* Upgraded `golang.org/x/sys` from v0.32.0 to v0.44.0 to remediate CVE vulnerabilities
* Upgraded `google.golang.org/grpc` from v1.65.0 to v1.79.3 to remediate CVE vulnerabilities

## 1.11.1

FEATURES:
* `f5os_auth`: Added `password_policy` support for managing password policy configuration
* `schemadiff`: New tool to diff and report on schema changes between F5OS versions
* CI/CD: Added support for scheduled releases

BUG FIXES:
* `f5os_system`: Only manage optional system settings that are explicitly configured
* `f5os_system`: Prevent panic on nil SshdIdleTimeout type assertion during state read
* `f5os_dns`: Read method now properly refreshes state from device
* `f5os_dns`: Delete preserves device config instead of incorrectly removing entries
* `f5os_dns`: Delete stale entries on update before patching
* `f5os_dns`: Fix null search domain entry handling
* `f5os_dns`: Fix null read response handling
* `f5os_tenant`: Deployment file now properly mapped in Read/state refresh
* `f5os_tenant`: Type attribute now properly mapped in Read/state refresh
* `f5os_tenant`: VLANs now properly mapped in Read/state refresh
* `f5os_tenant_image`: Fix panic on nil map during importWait
* `f5os_tenant_image`: Read/Import now preserves all config attributes in state
* `f5os_tenant_image`: GetImage error no longer silently swallowed during Create
* `f5os_tenant_image`: Fix broken timeout calculation for upload path
* `f5os_tenant_image`: Add conflict validator between upload_from_path and remote_path
* `f5os_tenant_image`: Update is no longer a silent no-op
* `f5os_tenant_image`: Fix Remote Import insecure attribute handling
* `f5os_tenant_image`: Fix protocol, remote_user, remote_password, and remote_port properties
* `f5os_ntp_server`: Fix duplicate NTPServerModel type definition
* `f5os_ntp_server`: CreateNTPServerPayload no longer drops key_id=0 due to omitempty
* `f5os_ntp_server`: Added Terraform import support
* `f5os_ntp_server`: Fix ntp_service and ntp_authentication not being written to device
* `f5os_primarykey`: Fix force_update=false skip logic that never triggered
* `f5os_primarykey`: Fix SDK JSON deserialization bug causing empty status
* `f5os_primarykey`: Stabilize post-apply refresh for async primary key migration
* `f5os_user`: Role update now removes old role assignment, eliminating state drift
* `f5os_user`: Fix revert of role GID changes during delete
* `f5os_auth`: Fix auth_order not populating during import
* `f5os_auth`: Fix SetRoleConfig failure
* `f5os_auth`: Fix restore of original auth_order during delete
* `f5os_auth`: Fix device role filtering
* `f5os_auth`: Query auth resource after create/update for accurate state
* `f5os_auth`: Fix JSON parsing on F5OS 1.8.3
* `f5os_snmp`: Delete now properly resets MIB fields

IMPROVEMENTS:
* Added unit and acceptance tests for partition_change_password resource
* Added configurable PollInterval to f5osclient, reducing unit test runtime from ~24 minutes to ~7 minutes
* Documentation updates

## 1.5.1

BREAKING CHANGES:
FEATURES:
* **resources/f5os_user_password_change:** New Resource added for changing F5OS user passwords.
IMPROVEMENTS:

## 1.5.0

BREAKING CHANGES:
FEATURES:
* **data-sources/f5os_device_info:** New Data source added.
IMPROVEMENTS:
