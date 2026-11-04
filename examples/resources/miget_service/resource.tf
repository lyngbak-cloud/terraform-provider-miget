resource "miget_project" "main" {
  name = "shop"
}

resource "miget_resource" "main" {
  plan_code_name = "hobby-1c-1g"
  region_code    = "eu-east-1"
}

resource "miget_service" "db" {
  label        = "db"
  service_type = "postgres"
  project_id   = miget_project.main.id
  resource_id  = miget_resource.main.id
}
