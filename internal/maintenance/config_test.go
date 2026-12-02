package maintenance

import (
	"reflect"
	"testing"
)

func TestParseConfigDefaults(t *testing.T) {
	c := ParseConfig(nil)
	want := Config{ArchiveAfterDays: 30, DeleteArchivedAfterDays: 365, RunIntervalMinutes: 60, BatchSize: 500, MaxActionsPerWorkflow: 1000}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
	if got := ParseConfig(DefaultStateVars()); !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultStateVars parsed to %+v, want %+v", got, want)
	}
}

func TestParseConfigZeroDisables(t *testing.T) {
	c := ParseConfig(map[string]string{
		VarArchiveAfterDays: "0", VarDeleteArchivedAfterDays: "", VarMaxActionsPerWorkflow: "0",
		VarRunIntervalMinutes: "0", VarBatchSize: "",
	})
	if c.ArchiveAfterDays != 0 || c.DeleteArchivedAfterDays != 0 || c.MaxActionsPerWorkflow != 0 {
		t.Errorf("steps should be off: %+v", c)
	}
	if c.RunIntervalMinutes != 60 || c.BatchSize != 500 {
		t.Errorf("interval and batch should fall back to defaults: %+v", c)
	}
	if len(c.Problems) != 0 {
		t.Errorf("unexpected problems: %v", c.Problems)
	}
}

func TestParseConfigInvalid(t *testing.T) {
	c := ParseConfig(map[string]string{
		VarArchiveAfterDays: "abc", VarDeleteArchivedAfterDays: "-5", VarRunIntervalMinutes: "x", VarBatchSize: "-1",
	})
	if c.ArchiveAfterDays != 0 || c.DeleteArchivedAfterDays != 0 {
		t.Errorf("invalid steps should be off: %+v", c)
	}
	if c.RunIntervalMinutes != 60 || c.BatchSize != 500 {
		t.Errorf("invalid interval and batch should use defaults: %+v", c)
	}
	want := []string{
		`archiveAfterDays: invalid value "abc"`,
		`deleteArchivedAfterDays: invalid value "-5"`,
		`runIntervalMinutes: invalid value "x"`,
		`batchSize: invalid value "-1"`,
	}
	if !reflect.DeepEqual(c.Problems, want) {
		t.Errorf("problems = %q, want %q", c.Problems, want)
	}
}
