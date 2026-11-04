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


resource "miget_app_secret_file" "config" {
  app_id   = miget_app.web.id
  filename = "config.json"
  text     = jsonencode({ feature = true })
}
