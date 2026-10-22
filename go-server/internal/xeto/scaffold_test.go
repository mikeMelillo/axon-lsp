package xeto

import "testing"

func TestFuncScaffoldContext(t *testing.T) {
	for _, test := range []struct {
		source string
		want   bool
	}{
		{"+Funcs {\n Foo: Func", true},
		{"+Funcs {\n existing: Func {}\n Foo: Func ", true},
		{"Foo: Func", false},
		{"Other: Dict {\n Foo: Func", false},
		{"+Funcs {\n outer: Func {\n Foo: Func", false},
		{"+Funcs {\n // Foo: Func", false},
		{"+Funcs {\n f: Func { <axon:---\n Foo: Func", false},
		{"+Funcs {\n f: Func <doc:\"\n Foo: Func", false},
		{"+Funcs {\n Foo: FuncSubtype", false},
		{"+Funcs {\n Foo: Func {}", false},
	} {
		if got := CanScaffoldFunc(test.source, ""); got != test.want {
			t.Errorf("%q: got %t want %t", test.source, got, test.want)
		}
	}
	if CanScaffoldFunc("+Funcs {\n Foo: Func", " { }") {
		t.Fatal("must not duplicate existing body")
	}
}
