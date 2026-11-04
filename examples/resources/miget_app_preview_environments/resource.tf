resource "miget_app_preview_environments" "web" {
  app_id         = miget_app.web.id
  enabled        = true
  trigger_mode   = "pull_request"
  trigger_filter = "label"
  trigger_label  = "preview"

  retention_days      = 3
  cleanup_on_pr_close = true
  clone_variables     = true
}
