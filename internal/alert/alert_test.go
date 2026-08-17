package alert

import "testing"

func TestAlertString(t *testing.T) {
	a := New("NEG_INVENTORY", Critical, "store-001", "negative weight", nil)
	if got := a.String(); got != "[critical][NEG_INVENTORY][store-001] negative weight" {
		t.Fatalf("unexpected string: %s", got)
	}
	global := New("PRICE_MUTATION", Warning, "", "price jumped", nil)
	if got := global.String(); got != "[warning][PRICE_MUTATION] price jumped" {
		t.Fatalf("unexpected string: %s", got)
	}
}

func TestSetCounts(t *testing.T) {
	var s Set
	s.Add(
		New("A", Info, "", "", nil),
		New("B", Warning, "", "", nil),
		New("C", Critical, "", "", nil),
		New("D", Critical, "", "", nil),
	)
	if s.Len() != 4 {
		t.Fatalf("len = %d", s.Len())
	}
	if s.CountBySeverity(Critical) != 2 {
		t.Fatalf("critical = %d", s.CountBySeverity(Critical))
	}
	if !s.HasCritical() {
		t.Fatal("expected has critical")
	}
	if s.CountBySeverity(Info) != 1 {
		t.Fatalf("info = %d", s.CountBySeverity(Info))
	}
}
