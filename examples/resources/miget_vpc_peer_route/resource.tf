resource "miget_vpc" "main" {
  name        = "main"
  region_code = "eu-east-1"
  cidr_v4     = "10.224.0.0/16"
}

resource "miget_vpc_vpn_gateway" "tailscale" {
  vpc_id   = miget_vpc.main.id
  kind     = "tailscale"
  auth_key = var.tailscale_auth_key
}

resource "miget_vpc_peer_route" "office" {
  vpc_id       = miget_vpc_vpn_gateway.tailscale.vpc_id
  cidr         = "192.168.10.0/24"
  gateway_kind = "tailscale"
  description  = "office network"
}

variable "tailscale_auth_key" {
  type      = string
  sensitive = true
}
