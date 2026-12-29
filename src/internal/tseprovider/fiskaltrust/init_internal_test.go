package fiskaltrust

import "testing"

// mayInit is the second line of defence behind precheck (which already refuses
// production and unknown environments): pin its own gate so it cannot open if
// precheck is ever loosened.
func TestMayInitGate(t *testing.T) {
	const box = "11111111-2222-4333-8444-555555555555"
	cases := []struct {
		name  string
		env   string
		allow bool
		sent  bool
		want  bool
	}{
		{"sandbox fresh", EnvSandbox, false, false, true},
		{"sandbox already sent", EnvSandbox, false, true, false},
		{"production without switch", EnvProduction, false, false, false},
		{"production with switch", EnvProduction, true, false, true},
		{"production with switch already sent", EnvProduction, true, true, false},
		{"unknown environment", "staging", true, false, false},
		{"empty environment", "", true, false, false},
	}
	for _, c := range cases {
		st := NewMemStore()
		if c.sent {
			st.Set(InitSentKey(c.env, box), "x")
		}
		p := New(Config{Environment: c.env, CashBoxID: box, AllowProductionInit: c.allow, Store: st}, nil)
		if got := p.mayInit(); got != c.want {
			t.Errorf("%s: mayInit = %v, want %v", c.name, got, c.want)
		}
	}
}
