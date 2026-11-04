resource "miget_vpc" "main" {
  name        = "main"
  label       = "Main network"
  region_code = "eu-east-1"
  cidr_v4     = "10.224.0.0/16"
}
