# An allowed IP entry is imported by its name. Import it before writing a
# configuration for an entry that already exists on the device; creating it
# would be refused.
terraform import f5os_allowed_ip.example ssh-jump-host
