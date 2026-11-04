variable "tunnel_psk" {
  type      = string
  sensitive = true
}

resource "miget_vpc" "main" {
  name        = "main"
  region_code = "eu-east-1"
  cidr_v4     = "10.224.0.0/16"
}

resource "miget_vpc_site_connection" "aws" {
  vpc_id       = miget_vpc.main.id
  name         = "aws-main"
  remote_cidrs = ["10.0.0.0/16"]
  peer_asn     = 65000

  tunnels = [{
    remote_gateway = "203.0.113.10"
    psk            = var.tunnel_psk
  }]
}

output "customer_gateway_ip" {
  value = miget_vpc_site_connection.aws.public_ip
}
