package fiskaltrust

// Plain checks, no regexp: a package-level regexp is compiled at every start
// of the module, and the till starts it once per event (wasmrun
// TestStartup_NoHeavyInitialiser).

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func isHex(c byte) bool {
	return isDigit(c) || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

// isUUID: 8-4-4-4-12 hex digits.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if s[i] != '-' {
				return false
			}
		} else if !isHex(s[i]) {
			return false
		}
	}
	return true
}

// isToken: 1 to 256 printable ASCII characters, no space or control.
func isToken(s string) bool {
	if len(s) < 1 || len(s) > 256 {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// isDecimal is the JSON number grammar json.Number accepts, without an
// exponent: no leading zeros.
func isDecimal(s string) bool {
	if s != "" && s[0] == '-' {
		s = s[1:]
	}
	n := 0
	for n < len(s) && isDigit(s[n]) {
		n++
	}
	if n == 0 || (n > 1 && s[0] == '0') {
		return false
	}
	if n == len(s) {
		return true
	}
	frac := s[n+1:]
	if s[n] != '.' || frac == "" {
		return false
	}
	for i := range len(frac) {
		if !isDigit(frac[i]) {
			return false
		}
	}
	return true
}
