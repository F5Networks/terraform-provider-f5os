# Example: Configure authentication order and role GID / LDAP group mappings
variable "ldap_bind_password" {
  type      = string
  sensitive = true
}

resource "f5os_auth" "aaa" {
  auth_order = ["local", "ldap", "radius"]

  # remote_gid maps a role to a group ID for remote authentication.
  # ldap_group maps a role to an LDAP group filter and, for LDAP only,
  # supersedes remote_gid. The original values are restored on destroy.
  remote_roles = [
    { rolename = "admin", remote_gid = 9000 },
    { rolename = "operator", remote_gid = 9001 },
    { rolename = "user", ldap_group = "cn=f5_guests" },
  ]

  password_policy = {
    min_length         = 8
    required_numeric   = 1
    required_uppercase = 1
    required_lowercase = 1
    required_special   = 1
    reject_username    = true
    max_login_failures = 5
    unlock_time        = 300
    max_age            = 90

    # min_days, remember, and warn_age are only supported on F5OS 2.0.0 and later.
    min_days = 1
    remember = 5
    warn_age = 14
  }

  # login_policy is only supported on F5OS 2.0.0 and later.
  login_policy = {
    admin_role_limit           = true
    restconf_max_session_limit = 10
    ssh_max_session_limit      = 10
  }

  # ldap common settings. Only the fields you set are managed.
  # The object-class lists are only supported on F5OS 2.0.0 and later.
  # Setting a list to [] resets it to the device's own value.
  ldap = {
    base_dn            = "dc=example,dc=com"
    bind_dn            = "cn=admin,dc=example,dc=com"
    bind_pw            = var.ldap_bind_password # write-only; never read back
    bind_timeout       = 10
    read_timeout       = 30
    idle_timeout       = 60
    ldap_version       = 3
    ssl                = true # device ssl mode "on"; "start_tls" is not settable
    chase_referrals    = true
    active_directory   = false
    unix_attributes    = true
    ignore_case        = false
    user_object_class  = ["posixAccount"]
    group_object_class = ["posixGroup"]
  }
}
