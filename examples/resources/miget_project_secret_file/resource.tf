resource "miget_project" "main" {
  name = "shop"
}

resource "miget_project_secret_file" "config" {
  project_id = miget_project.main.id
  filename   = "config.json"
  text       = jsonencode({ feature = true })
}
