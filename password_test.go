package main

import (
	"encoding/hex"
	"testing"
)

func TestLegacyScryptRFC7914(t *testing.T) {
	const expected = "77d6576238657b203b19ca42c18a0497f16b4844e3074ae8dfdffa3fede21442" +
		"fcd0069ded0948f8326a753a0fc81f17e8d3e0fb2e0d3628cf35e20c38d18906"
	key, err := legacyScrypt("", []byte{}, 16, 1, 64)
	if err != nil || hex.EncodeToString(key) != expected {
		t.Fatalf("RFC 7914 test vector: got %x, error %v", key, err)
	}
}

func TestPasswordRoundTrip(t *testing.T) {
	hash, err := hashPassword("Проверка пароль 123")
	if err != nil {
		t.Fatal(err)
	}
	if !checkPassword("Проверка пароль 123", hash) {
		t.Fatal("the original password was rejected")
	}
	if checkPassword("другой пароль", hash) {
		t.Fatal("an incorrect password was accepted")
	}
}

func TestFlaskUsernameNormalization(t *testing.T) {
	for input, expected := range map[string]string{
		" НОВЫЙ ": "новый",
		"Straße":  "strasse",
		"ΣΩΣ":     "σωσ",
		"İnci":    "i\u0307nci",
		"ꭰꮐ":      "ᎠᏀ",
	} {
		if actual := normalizeUsername(input); actual != expected {
			t.Errorf("%q normalized to %q, want %q", input, actual, expected)
		}
	}
}
