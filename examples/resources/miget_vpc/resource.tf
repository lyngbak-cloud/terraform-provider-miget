resource "miget_vpc" "main" {
  name        = "main"
  label       = "Main network"
  region_code = "eu"
  cidr_v4     = "10.224.0.0/16"
}
