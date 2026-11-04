resource "miget_project" "main" {
  name = "shop"
}

resource "miget_resource" "main" {
  plan_code_name = "hobby-1c-1g"
  region_code    = "eu-east-1"
}

resource "miget_app" "web" {
  label        = "web"
  service_name = "web"
  project_id   = miget_project.main.id
  resource_id  = miget_resource.main.id
}

resource "miget_service" "shared" {
  label        = "shared"
  service_type = "shared_storage"
  project_id   = miget_project.main.id
  resource_id  = miget_resource.main.id
}

resource "miget_service_mount" "web" {
  service_id  = miget_service.shared.id
  app_id      = miget_app.web.id
  mount_point = "/shared"
}
