variable "registry_token" {
  type      = string
  sensitive = true
}

resource "miget_container_registry_credential" "ghcr" {
  name     = "ghcr"
  registry = "github"
  username = "octocat"
  token    = var.registry_token
}
