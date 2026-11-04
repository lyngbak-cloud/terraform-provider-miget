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


resource "miget_app_port" "metrics" {
  app_id        = miget_app.web.id
  internal_port = 9090
  protocol      = "tcp"
  public        = false
}
