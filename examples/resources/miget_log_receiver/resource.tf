variable "opensearch_password" {
  type      = string
  sensitive = true
}

resource "miget_log_receiver" "search" {
  name     = "search"
  endpoint = "https://search.example.com:9200"

  settings = {
    index      = "logs-{app}-{date}"
    parse_json = true
  }

  credentials = {
    type     = "basic"
    username = "log-writer"
    password = var.opensearch_password
  }

  apps = {
    (miget_app.internal.id) = "off"
  }
}

resource "miget_log_receiver" "private" {
  name          = "private-search"
  default_on    = false
  target_app_id = miget_app.opensearch.id
  target_port   = 9200
  target_scheme = "http"

  settings = {
    index = "logs-{project}"
  }

  projects = {
    (miget_project.shop.id) = "on"
  }
}
