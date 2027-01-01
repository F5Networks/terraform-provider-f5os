# A server group is imported by its name. Import before adding a configuration
# for a group that already exists on the device; creating it would be refused.
terraform import f5os_server_group.example corp-ldap
