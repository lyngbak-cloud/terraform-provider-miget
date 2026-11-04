resource "miget_project" "main" {
  name = "shop"
}

resource "miget_project_env_var" "log_level" {
  project_id = miget_project.main.id
  key        = "LOG_LEVEL"
  value      = "info"
}
