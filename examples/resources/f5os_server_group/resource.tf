# Example: an LDAP server group with a server in it, used for authentication.
resource "f5os_server_group" "ldap" {
  name = "corp-ldap"
  type = "LDAP"
}

# Servers are added to the group with their own resources. Referencing the
# group's name makes Terraform create the group first and destroy it last.
resource "f5os_ldap_server" "primary" {
  server_group = f5os_server_group.ldap.name
  address      = "192.0.2.10"
  auth_port    = 636
  type         = "ldaps"
}

# RADIUS and TACACS groups are created the same way.
resource "f5os_server_group" "radius" {
  name = "corp-radius"
  type = "RADIUS"
}

resource "f5os_server_group" "tacacs" {
  name = "corp-tacacs"
  type = "TACACS"
}
