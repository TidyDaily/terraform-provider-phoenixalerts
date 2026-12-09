resource "phoenixalerts_maintenance_window" "db_upgrade" {
  service_ids = [phoenixalerts_service.api.id]
  starts_at   = "2026-12-20T02:00:00Z"
  ends_at     = "2026-12-20T04:00:00Z"
  description = "Database upgrade"
}
