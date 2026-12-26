package fiskaltrust

import (
	"regexp"
	"strings"
	"testing"
)

// The checks in syntax.go replace these expressions, which cost an Android
// till most of the plugin's start-up time. They must accept exactly the same.
var (
	uuidWant    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	tokenWant   = regexp.MustCompile(`^[\x21-\x7e]{1,256}$`)
	decimalWant = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)
)

const okUUID = "11111111-2222-4333-8444-55555555abCD"

func sameAsExpressions(t *testing.T, s string) {
	t.Helper()
	if got, want := isUUID(s), uuidWant.MatchString(s); got != want {
		t.Errorf("isUUID(%q) = %v, want %v", s, got, want)
	}
	if got, want := isToken(s), tokenWant.MatchString(s); got != want {
		t.Errorf("isToken(len %d, %q) = %v, want %v", len(s), s, got, want)
	}
	if got, want := isDecimal(s), decimalWant.MatchString(s); got != want {
		t.Errorf("isDecimal(%q) = %v, want %v", s, got, want)
	}
}

func TestSyntax_SameAsTheExpressions(t *testing.T) {
	if !isUUID(okUUID) || !isToken("a!~") || !isDecimal("-12.30") {
		t.Fatal("a valid value is refused")
	}
	for _, s := range []string{
		"", "-", ".", "0", "-0", "00", "01", "-01", "1.", ".5", "0.5", "1.20", "1.2.3", "1e3", "+1", "--1", "1-", "10", "1\n", "\n1",
		"12.30 ", "١", okUUID + "\n", okUUID + "0", okUUID[1:], strings.ReplaceAll(okUUID, "-", ""), strings.Replace(okUUID, "1", "g", 1),
		strings.Replace(okUUID, "-", "1", 1), "1" + okUUID[1:8] + "1" + okUUID[9:], "a b", "a\tb", "a\x7f", "ä", "a\x00",
		strings.Repeat("x", 256), strings.Repeat("x", 257),
	} {
		sameAsExpressions(t, s)
	}
}

func FuzzSyntax(f *testing.F) {
	f.Add(okUUID)
	f.Add("-12.30")
	f.Add("tok-1")
	f.Fuzz(func(t *testing.T, s string) { sameAsExpressions(t, s) })
}
