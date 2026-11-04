resource "miget_project" "main" {
  name = "analytics"
}

resource "miget_stack" "mailpit" {
  repository_url = "https://github.com/deployable-sh/stacks"
  branch         = "main"
  compose_path   = "mailpit"
  resource_id    = "00000000-0000-0000-0000-000000000000"
  project_id     = miget_project.main.id
  label          = "Mailpit"

  env_var_overrides = {
    mailpit = {
      MP_UI_AUTH = "admin:change-me"
    }
  }
}
