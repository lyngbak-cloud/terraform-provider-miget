resource "miget_resource" "main" {
  plan_code_name = "hobby-1c-1g"
  region_code    = "eu-east-1"
}

resource "miget_bucket" "assets" {
  label       = "assets"
  resource_id = miget_resource.main.id
  visibility  = "private_access"
}
