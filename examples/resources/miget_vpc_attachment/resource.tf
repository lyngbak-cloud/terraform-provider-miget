resource "miget_vpc" "main" {
  name        = "main"
  region_code = "eu-east-1"
  cidr_v4     = "10.224.0.0/16"
}

resource "miget_vpc_attachment" "api" {
  vpc_id          = miget_vpc.main.id
  subnet_id       = miget_vpc.main.default_subnet_id
  attachable_type = "App"
  attachable_id   = miget_app.api.id
}

resource "miget_vpc_attachment" "db" {
  vpc_id          = miget_vpc.main.id
  subnet_id       = miget_vpc.main.default_subnet_id
  attachable_type = "Addon"
  attachable_id   = miget_app_addon.db.uuid
}

resource "miget_vpc_attachment" "gateway" {
  vpc_id          = miget_vpc.main.id
  subnet_id       = miget_vpc.main.default_subnet_id
  attachable_type = "App"
  attachable_id   = miget_app.gateway.id
  static_ip       = true
}
