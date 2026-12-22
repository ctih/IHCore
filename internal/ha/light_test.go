package ha

import "testing"

func TestLight(t *testing.T) {
	if s := LightState(60); s != `{"state":"ON","brightness":60}` {
		t.Error(s)
	}
	if s := LightState(0); s != `{"state":"OFF"}` {
		t.Error(s)
	}
	for in, want := range map[string]int{
		`{"state":"ON"}`: 100, `{"state":"OFF"}`: 0, `{"state":"ON","brightness":35}`: 35,
		`{"state":"ON","brightness":300}`: 100, `ON`: -1, `{}`: -1,
	} {
		got, ok := LightCommand([]byte(in))
		if !ok {
			got = -1
		}
		if got != want {
			t.Errorf("%s: %d, want %d", in, got, want)
		}
	}
}
