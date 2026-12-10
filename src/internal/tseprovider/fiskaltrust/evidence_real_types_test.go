package fiskaltrust

import "testing"

// Sandbox run 2026-12-10: the real /sign 201 carries its TSE evidence under
// 0x4445_2000_0000_00NN (e.g. ...0019 start time, ...001a log time, ...001b
// algorithm), not the 0x4445_2000_0010_00NN the swagger-derived constants name.
// The signature lengths of the real answer match (24, 24, 18 chars). Both
// spellings must read as evidence.
func TestParseEvidence_RealSandboxTypeSpelling(t *testing.T) {
	for _, base := range []uint64{0x4445_2000_0000_0000, 0x4445_2000_0010_0000} {
		sigs := []SignatureItem{
			{FtSignatureType: SigTypeKassenSichV, FtSignatureFormat: 3, Data: "V0;1;2"},
			{FtSignatureType: base | 0x17, FtSignatureFormat: 0x10001, Data: "7"},
			{FtSignatureType: base | 0x18, FtSignatureFormat: 0x10001, Data: "42"},
			{FtSignatureType: base | 0x19, FtSignatureFormat: 0x10001, Data: "2026-12-10T18:58:54.123Z"},
			{FtSignatureType: base | 0x1a, FtSignatureFormat: 0x10001, Data: "2026-12-10T18:58:55.123Z"},
			{FtSignatureType: base | 0x1b, FtSignatureFormat: 0x10001, Data: "ecdsa-plain-SHA384"},
			{FtSignatureType: base | 0x1d, FtSignatureFormat: 0x1000d, Data: "c2ln"},
			{FtSignatureType: 0x4445_2000_0000_0023, FtSignatureFormat: 1, Data: "SERIAL"},
		}
		ev, ok := parseEvidence(sigs)
		if !ok {
			t.Fatalf("base %#x: evidence refused", base)
		}
		if ev.TransactionNumber != 7 || ev.SignatureCounter != 42 || ev.SignatureAlgorithm != "ecdsa-plain-SHA384" || ev.Signature != "c2ln" {
			t.Errorf("base %#x: wrong evidence %+v", base, ev)
		}
	}
}
