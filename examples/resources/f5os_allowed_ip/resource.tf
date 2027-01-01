# Allow a management subnet to connect. The prefix_length sets the subnet size.
resource "f5os_allowed_ip" "mgmt_subnet" {
  name          = "mgmt-subnet"
  address       = "192.0.2.0"
  prefix_length = 24
}

# Allow one host to connect on a single port. Without prefix_length the device
# uses 32 for an IPv4 address.
resource "f5os_allowed_ip" "ssh_jump_host" {
  name    = "ssh-jump-host"
  address = "192.0.2.10"
  port    = 22
}

# IPv6 entries use the same attributes. Without prefix_length the device uses 128.
resource "f5os_allowed_ip" "ipv6_monitor" {
  name    = "ipv6-monitor"
  address = "2001:db8::10"
  port    = 443
}
