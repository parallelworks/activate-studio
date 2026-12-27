package chat

import "testing"

// A model endpoint on this computer is any of 127.0.0.0/8 or localhost,
// whose models are labelled as served here; an address elsewhere is not,
// nor a name that only begins like one.
func TestAModelEndpointOnThisComputerIsAnyLoopbackAddress(t *testing.T) {
	for base, here := range map[string]bool{
		"http://127.0.0.1:8000/v1":              true,
		"http://127.0.0.2:8000/v1":              true,
		"http://127.255.0.9/v1":                 true,
		"http://localhost:11434/v1":             true,
		"localhost:8000":                        true,
		"https://llm.northwind.example/v1":      false,
		"http://127.0.0.1.northwind.example/v1": false,
		"http://10.0.0.5:8000/v1":               false,
	} {
		if got := localBaseRe.MatchString(base); got != here {
			t.Errorf("%s: on this computer %v, want %v", base, got, here)
		}
	}
}
