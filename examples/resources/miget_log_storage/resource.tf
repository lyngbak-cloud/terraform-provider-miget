resource "miget_log_storage" "workspace" {
  scope = "workspace"
  value = "off"

  depends_on = [
    miget_log_receiver.search,
    miget_log_storage.web,
  ]
}

resource "miget_log_storage" "web" {
  scope    = "app"
  scope_id = miget_app.web.id
  value    = "on"
}
