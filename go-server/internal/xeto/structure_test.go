package xeto

import "testing"

func TestStructuralBraces(t *testing.T) {
	for _, source := range []string{
		"+Funcs {\n f: Func\n}",
		"+Funcs {\n f: Func {\n <axon:---\n return {a: 1}\n --->\n }\n}",
		"+Funcs {\n f: Func { text: Str \"}\" } // {\n}",
		"+Funcs {\n f: Func <doc:\"{ }\"> { returns: Dict }\n}",
	} {
		if errors := ValidateStructure(source, true); len(errors) != 0 {
			t.Errorf("valid source: %s: %#v", source, errors)
		}
	}
	if errors := ValidateStructure("// 😀\n}", false); len(errors) != 1 || errors[0].Line != 1 || errors[0].Character != 0 {
		t.Fatalf("extra brace must retain host position: %#v", errors)
	}
	for _, source := range []string{"+Funcs {", "+Funcs {\n f: Func {"} {
		if errors := ValidateStructure(source, false); len(errors) != 0 {
			t.Fatal("missing closer must wait for save", errors)
		}
		if errors := ValidateStructure(source, true); len(errors) == 0 {
			t.Fatal("missing closer lost")
		}
		if errors := ValidateStructure(source+"\n}\n}", false); len(errors) == 0 && source == "+Funcs {" {
			t.Fatal("extra closer lost")
		}
	}
	errors := ValidateStructure("+Funcs {\n f: Func {", true)
	if len(errors) != 2 || errors[1].Line != 1 || errors[1].Character != 1 || errors[1].Length != 1 {
		t.Fatalf("function anchor lost: %#v", errors)
	}
}
