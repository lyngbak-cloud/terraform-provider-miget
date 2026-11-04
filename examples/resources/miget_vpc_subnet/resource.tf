resource "miget_vpc" "main" {
  name        = "main"
  region_code = "eu-east-1"
  cidr_v4     = "10.224.0.0/16"
}

resource "miget_vpc_subnet" "private" {
  vpc_id  = miget_vpc.main.id
  name    = "private"
  cidr_v4 = "10.224.16.0/24"
  public  = false
}
