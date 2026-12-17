package core

import "testing"

func TestVersionParsing(t *testing.T) {
	for _, v := range []string{"3.8", "3.5a", "next-3.6", "3.10"} {
		if !meetsVersion(v, MinTmux) {
			t.Error(v)
		}
	}
	for _, v := range []string{"master", "3.4", "3.bad", ""} {
		if meetsVersion(v, MinTmux) {
			t.Error(v)
		}
	}
	if meetsVersion("0.99.1", "0.155.0") || !meetsVersion("2.1.169", "2.1.169") {
		t.Fatal("CLI comparison")
	}
}
