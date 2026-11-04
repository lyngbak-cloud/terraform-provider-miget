resource "miget_vpc" "main" {
  name        = "main"
  region_code = "eu-east-1"
  cidr_v4     = "10.224.0.0/16"
}

resource "miget_vpc_vpn_gateway" "wireguard" {
  vpc_id = miget_vpc.main.id
  kind   = "wireguard"
}

resource "miget_vpc_vpn_user" "laptop" {
  vpc_id = miget_vpc_vpn_gateway.wireguard.vpc_id
  name   = "laptop"

  lifecycle {
    replace_triggered_by = [miget_vpc_vpn_gateway.wireguard.id]
  }
}

output "laptop_wireguard_config" {
  value     = miget_vpc_vpn_user.laptop.config
  sensitive = true
}
