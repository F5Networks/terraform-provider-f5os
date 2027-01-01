# Auth resource can be imported using a fixed identifier.
# On F5OS 2.0.0 and later the import also reads the ldap block from the device
# (bind_pw is write-only and is not imported).
terraform import f5os_auth.example auth
