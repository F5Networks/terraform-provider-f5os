# Change several port groups in one request.
#
# Adjacent port groups, for example the two QSFP ports 1 and 2, must share a
# mode, and the device rejects a change to only one of them. Listing every port
# group involved here sends them together, so the change is accepted and the
# appliance reboots once instead of once per port group.
#
# Which port groups are adjacent depends on the appliance; the device reports
# the pairs in its error message when one is missing.
resource "f5os_portgroups" "example" {
  portgroups = {
    "1" = { mode = "MODE_100GB" }
    "2" = { mode = "MODE_100GB" }

    "10" = { mode = "MODE_4x25GB" }
    "11" = { mode = "MODE_4x25GB" }

    # The DDM poll frequency can be set per port group. It is not a reboot.
    "5" = {
      mode               = "MODE_25GB"
      ddm_poll_frequency = 60
    }
  }
}
