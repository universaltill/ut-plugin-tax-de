package fiskaltrust

import "testing"

// The init operation id must depend on the stored first-attempt moment: an
// earlier init for the same CashBox from another till (other moment) is
// already stored at fiskaltrust, and reusing its id with a new body answers
// 409 "operation body does not match" forever (sandbox run 2026-12-06).
func TestInitOperationIDFollowsMoment(t *testing.T) {
	cb := "afacbc83-f7ce-40bf-be45-7175474cd3ca"
	a := initOperationID(cb, "2026-12-05T10:00:00Z")
	if a != initOperationID(cb, "2026-12-05T10:00:00Z") {
		t.Fatal("same CashBox and moment must replay under the same operation id")
	}
	if a == initOperationID(cb, "2026-12-06T23:17:44Z") {
		t.Fatal("a different first-attempt moment must use a different operation id")
	}
	if a == initOperationID("00000000-0000-0000-0000-000000000000", "2026-12-05T10:00:00Z") {
		t.Fatal("a different CashBox must use a different operation id")
	}
}
