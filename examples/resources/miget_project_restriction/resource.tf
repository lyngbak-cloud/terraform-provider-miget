resource "miget_project_restriction" "developers" {
  project_id = miget_project.main.id
  role_name  = "developers"
}

resource "miget_project_restriction" "alice" {
  project_id = miget_project.main.id
  user_email = "alice@example.com"
}
