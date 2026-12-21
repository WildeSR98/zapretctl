package winws

import (
	"reflect"
	"testing"
)

func TestArgsAfterExe(t *testing.T) {
	exe := `C:\z\bin\winws.exe`
	tests := []struct {
		line string
		want []string
	}{
		{
			`"C:\z\bin\winws.exe" --wf-tcp=80,443 --wf-udp=443`,
			[]string{"--wf-tcp=80,443", "--wf-udp=443"},
		},
		{
			`C:\z\bin\winws.exe --wf-tcp=80,443 --hostlist="C:\my dir\list.txt"`,
			[]string{"--wf-tcp=80,443", `--hostlist=C:\my dir\list.txt`},
		},
		{`"C:\z\bin\winws.exe"`, nil},
	}
	for _, tc := range tests {
		got := argsAfterExe(tc.line, exe)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: получено %q, ожидалось %q", tc.line, got, tc.want)
		}
	}
}

func TestTakeSnapshot(t *testing.T) {
	snaps, err := TakeSnapshot()
	if err != nil {
		t.Fatalf("WMI-запрос не удался: %v", err)
	}
	t.Logf("сейчас запущено winws.exe: %d", len(snaps))
}
