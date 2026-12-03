package repository

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
)

func TestIsDuplicateKey(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"postgres unique", &pq.Error{Code: "23505"}, true},
		{"postgres other", &pq.Error{Code: "23502"}, false},
		{"mysql duplicate", &mysql.MySQLError{Number: 1062}, true},
		{"mysql other", &mysql.MySQLError{Number: 1048}, false},
		{"sqlite unique", errors.New("constraint failed: UNIQUE constraint failed: workflow.external_id (2067)"), true},
		{"wrapped postgres", fmt.Errorf("save: %w", &pq.Error{Code: "23505"}), true},
		{"plain", errors.New("connection refused"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsDuplicateKey(c.err); got != c.want {
				t.Errorf("IsDuplicateKey(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

// TestSaveDuplicateExternalIDIsDuplicateKey checks the real SQLite error once migration 000007 is in place.
func TestSaveDuplicateExternalIDIsDuplicateKey(t *testing.T) {
	repo, _ := newWorkflowRepo(t)
	if _, err := repo.Save(newWorkflow("ext-unique")); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	_, err := repo.Save(newWorkflow("ext-unique"))
	if err == nil {
		t.Fatal("second Save with the same external id succeeded, want a unique violation")
	}
	if !IsDuplicateKey(err) {
		t.Errorf("IsDuplicateKey(%v) = false", err)
	}
}
