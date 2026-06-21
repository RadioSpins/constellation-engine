package constellation

import (
	"testing"
)

func TestParseEnvInt_validValue(t *testing.T) {
	t.Setenv("RADIOSPINS_TEST_INT", "42")
	v, ok, set := parseEnvInt("RADIOSPINS_TEST_INT")
	if v != 42 || !ok || !set {
		t.Errorf("expected (42,true,true), got (%d,%v,%v)", v, ok, set)
	}
}

func TestParseEnvInt_unset(t *testing.T) {
	v, ok, set := parseEnvInt("RADIOSPINS_TEST_INT_UNSET")
	if v != 0 || ok || set {
		t.Errorf("unset must be (0,false,false), got (%d,%v,%v)", v, ok, set)
	}
}

func TestParseEnvInt_setButInvalid(t *testing.T) {
	t.Setenv("RADIOSPINS_TEST_INT", "not-a-number")
	v, ok, set := parseEnvInt("RADIOSPINS_TEST_INT")
	// set=true (the operator set it) but ok=false (it didn't parse) → misconfig.
	if v != 0 || ok || !set {
		t.Errorf("set-but-invalid must be (0,false,true), got (%d,%v,%v)", v, ok, set)
	}
}

func TestParseEnvInt_setButNegative(t *testing.T) {
	t.Setenv("RADIOSPINS_TEST_INT", "-5")
	v, ok, set := parseEnvInt("RADIOSPINS_TEST_INT")
	if v != 0 || ok || !set {
		t.Errorf("set-but-negative must be (0,false,true), got (%d,%v,%v)", v, ok, set)
	}
}

func TestParseEnvFloat_setButInvalid(t *testing.T) {
	t.Setenv("RADIOSPINS_TEST_FLOAT", "abc")
	v, ok, set := parseEnvFloat("RADIOSPINS_TEST_FLOAT")
	if v != 0 || ok || !set {
		t.Errorf("set-but-invalid must be (0,false,true), got (%v,%v,%v)", v, ok, set)
	}
}

func TestParseEnvFloat_validValue(t *testing.T) {
	t.Setenv("RADIOSPINS_TEST_FLOAT", "3.5")
	v, ok, set := parseEnvFloat("RADIOSPINS_TEST_FLOAT")
	if v != 3.5 || !ok || !set {
		t.Errorf("expected (3.5,true,true), got (%v,%v,%v)", v, ok, set)
	}
}
