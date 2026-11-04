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

  deployment = {
    method    = "container_registry"
    image_url = "docker.io/hashicorp/http-echo"
    tag       = "1.0"
    args      = ["-listen=:5000", "-text=hello from miget"]
  }

  env = {
    LOG_LEVEL = "info"
  }

  domains = ["example.com", "www.example.com"]

  ports = [
    { internal_port = 8080, protocol = "tcp", public = false },
  ]
}
