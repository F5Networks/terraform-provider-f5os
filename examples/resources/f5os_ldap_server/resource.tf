# Basic LDAPS example. The server group must exist first, for example one
# managed with f5os_server_group.
resource "f5os_server_group" "ldap" {
  name = "ldap-servers"
  type = "LDAP"
}

resource "f5os_ldap_server" "example" {
  server_group = f5os_server_group.ldap.name
  address      = "192.0.2.10"
  auth_port    = 636
  type         = "ldaps"
}

# Example with default LDAP port (389).
resource "f5os_ldap_server" "example_standard" {
  server_group = f5os_server_group.ldap.name
  address      = "192.0.2.11"
  type         = "ldap"
}

# Example with minimal configuration (uses device defaults for port and type).
resource "f5os_ldap_server" "example_minimal" {
  server_group = f5os_server_group.ldap.name
  address      = "192.0.2.12"
}
