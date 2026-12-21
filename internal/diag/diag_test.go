package diag

import "testing"

// TestActiveServices читает активные службы через SCM API на службах, которые
// работают в любой Windows. Не требует прав администратора.
func TestActiveServices(t *testing.T) {
	services := activeServices()
	for _, name := range []string{"eventlog", "rpcss"} {
		if _, ok := services[name]; !ok {
			t.Errorf("службы %s нет среди активных (%d записей)", name, len(services))
		}
	}
}
