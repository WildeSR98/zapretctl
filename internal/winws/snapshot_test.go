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

func TestStrategyOfHost(t *testing.T) {
	const exe = `"C:\ProgramData\zapretctl\zapretctl.exe"`
	if got, ok := strategyOfHost(exe + ` loghost "general (ALT)" C:\z\utils\logs\winws-x.log C:\z\bin\winws2.exe --wf-tcp=80 --lua-init=@"C:\z\lua\a.lua"`); !ok || got != "general (ALT)" {
		t.Errorf("general (ALT): %q, %v", got, ok)
	}
	for _, line := range []string{
		// Движок без стратегии: exec.Command передаёт пустое имя как "".
		exe + ` loghost "" C:\z\utils\logs\winws-x.log C:\z\bin\winws2.exe`,
		exe + ` status`,
		exe + ` loghost`,
	} {
		if got, ok := strategyOfHost(line); ok {
			t.Errorf("%q: не должно быть стратегии, получено %q", line, got)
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
