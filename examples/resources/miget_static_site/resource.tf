resource "miget_project" "main" {
  name = "docs"
}

resource "miget_static_site" "docs" {
  name       = "acme-docs"
  label      = "Docs"
  project_id = miget_project.main.id

  deployment = {
    source_type = "github"
    repository  = "acme/docs"
    branch      = "main"
    generator   = "auto"
    spa_mode    = false
  }

  build_env = {
    SITE_URL = "https://docs.example.com"
  }
}

resource "miget_static_site" "uploads" {
  name       = "acme-assets"
  label      = "Assets"
  project_id = miget_project.main.id

  deployment = {
    source_type = "sftp"
  }
}
