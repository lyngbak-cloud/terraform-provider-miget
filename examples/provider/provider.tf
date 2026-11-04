terraform {
  required_providers {
    miget = {
      source = "lyngbak-cloud/miget"
    }
  }
}

provider "miget" {
  api_token    = var.miget_api_token
  workspace_id = var.miget_workspace_id
}

variable "miget_api_token" {
  type      = string
  sensitive = true
}

variable "miget_workspace_id" {
  type = string
}
