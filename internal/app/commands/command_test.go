package commands

import "testing"

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input  string
		name   string
		target string
		is     bool
	}{
		{input: "/connect", name: "connect", is: true},
		{input: "/new@Assistant_Bot", name: "new", target: "assistant_bot", is: true},
		{input: "/unknown@other_bot", target: "other_bot", is: true},
		{input: "show services"},
		{input: ""},
		{input: "   "},
	}
	for _, test := range tests {
		command, is := Parse(test.input)
		if command.Name != test.name || command.Target != test.target || is != test.is {
			t.Errorf("Parse(%q) = %#v, %v", test.input, command, is)
		}
	}
}
