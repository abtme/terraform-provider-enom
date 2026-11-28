# Register ns1.example.net at the registry with its address, so that other
# domains (e.g. .com/.net ones) can use it as a name server.
resource "enom_registered_nameserver" "ns1" {
  name = "ns1.example.net"
  ip   = "192.0.2.1"
}
