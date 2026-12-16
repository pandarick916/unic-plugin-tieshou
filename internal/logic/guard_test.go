package logic

import "testing"

func TestLooksLikeSecret(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{name: "plain Chinese", text: "请把这段话润色一下，意思别变。", want: false},
		{name: "plain English", text: "Could you send me the report by Friday?", want: false},
		{name: "URL", text: "https://example.com/products/press-on-nails", want: false},
		{name: "password prose", text: "Please reset the password for my account.", want: false},
		{name: "short password assignment", text: `password = "hello"`, want: false},
		{name: "private key", text: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc", want: true},
		{name: "openai key", text: "sk-1234567890abcdefghijklmnop", want: true},
		{name: "github token", text: "ghp_1234567890abcdefghijklmnop", want: true},
		{name: "aws key", text: "AKIAIOSFODNN7EXAMPLE", want: true},
		{name: "jwt", text: "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.signature123456", want: true},
		{name: "quoted password", text: `password = "correct-horse-battery-staple"`, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LooksLikeSecret(tc.text); got != tc.want {
				t.Fatalf("LooksLikeSecret(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}
