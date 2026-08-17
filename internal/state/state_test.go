package state

import "testing"

func TestCommitIsIdempotent(t *testing.T) {
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	rec1, created, err := m.Commit("run-x", "out/report.json", "commit")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if !created {
		t.Fatal("expected first commit to create marker")
	}
	rec2, created, err := m.Commit("run-x", "out/report.json", "commit")
	if err != nil {
		t.Fatalf("commit2: %v", err)
	}
	if created {
		t.Fatal("expected second commit to be no-op")
	}
	if rec1.RunID != rec2.RunID {
		t.Fatal("run ids differ")
	}
	_, ok, err := m.Committed("run-x")
	if err != nil || !ok {
		t.Fatalf("expected committed, err=%v ok=%v", err, ok)
	}
}

func TestCommittedAbsent(t *testing.T) {
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	_, ok, err := m.Committed("never")
	if err != nil || ok {
		t.Fatalf("expected absent, err=%v ok=%v", err, ok)
	}
}
