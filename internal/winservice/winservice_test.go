package winservice

import "testing"

// TestQuery читает состояние через SCM API на службе, которая есть в любой
// Windows. Не требует прав администратора.
func TestQuery(t *testing.T) {
	state, installed, err := Query("EventLog")
	if err != nil || !installed || state == "" {
		t.Fatalf("Query(EventLog): %q, installed=%v, err=%v", state, installed, err)
	}
	switch state {
	case "RUNNING", "STOPPED", "START_PENDING", "STOP_PENDING":
	default:
		t.Errorf("неожиданное состояние EventLog: %q", state)
	}
	if state, installed, err := Query("zapretctl-no-such-service"); err != nil || installed {
		t.Errorf("несуществующая служба: %q, installed=%v, err=%v", state, installed, err)
	}
}

func TestBinaryPath(t *testing.T) {
	if p := BinaryPath("EventLog"); p == "" {
		t.Error("пустой BinaryPathName у службы EventLog")
	}
}
