resource "miget_project" "main" {
  name = "docs"
}

resource "miget_static_site" "docs" {
  name       = "acme-docs"
  label      = "Docs"
  project_id = miget_project.main.id

  deployment = {
    source_type = "zip"
  }
}

resource "miget_static_site_domain" "apex" {
  static_site_id = miget_static_site.docs.id
  name           = "example.com"
}

resource "miget_static_site_domain" "www" {
  static_site_id = miget_static_site.docs.id
  name           = "www.example.com"
}
