package wiki

import "testing"

func TestParseDate(t *testing.T) {
	if _, ok := ParseDate("2026-03-05"); !ok {
		t.Errorf("valid date rejected")
	}
	if _, ok := ParseDate("2026-3-5"); !ok {
		t.Errorf("non-zero-padded date rejected (Python strptime accepts it)")
	}
	if _, ok := ParseDate("2026-03-05T12:00:00Z"); !ok {
		t.Errorf("timestamp not truncated to the date")
	}
	if _, ok := ParseDate("2026-13-05"); ok {
		t.Errorf("month 13 accepted")
	}
	if _, ok := ParseDate(""); ok {
		t.Errorf("empty date accepted")
	}
	if _, ok := ParseDate("not-a-date"); ok {
		t.Errorf("garbage accepted")
	}
}
