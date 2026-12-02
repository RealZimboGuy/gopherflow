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

func TestParseConfigRejectsHugeDays(t *testing.T) {
	for _, name := range []string{VarArchiveAfterDays, VarDeleteArchivedAfterDays} {
		for _, v := range []string{"36501", "9223372036854775807", "99999999999999999999"} {
			c := ParseConfig(map[string]string{name: v})
			got := c.ArchiveAfterDays
			if name == VarDeleteArchivedAfterDays {
				got = c.DeleteArchivedAfterDays
			}
			if got != 0 || len(c.Problems) != 1 {
				t.Errorf("%s=%s: value %d problems %v", name, v, got, c.Problems)
			}
		}
		c := ParseConfig(map[string]string{name: "36500"})
		if len(c.Problems) != 0 || (c.ArchiveAfterDays != 36500 && c.DeleteArchivedAfterDays != 36500) {
			t.Errorf("%s=36500 should be accepted: %+v", name, c)
		}
	}
}

func TestParseConfigCapsInterval(t *testing.T) {
	for _, v := range []string{"525601", "9223372036854775807"} {
		c := ParseConfig(map[string]string{VarRunIntervalMinutes: v})
		if c.RunIntervalMinutes != 60 || len(c.Problems) != 1 {
			t.Errorf("%s: %+v", v, c)
		}
	}
	if c := ParseConfig(map[string]string{VarRunIntervalMinutes: "525600"}); c.RunIntervalMinutes != 525600 || len(c.Problems) != 0 {
		t.Errorf("max should be accepted: %+v", c)
	}
}

func TestParseConfigCapsMaxActions(t *testing.T) {
	c := ParseConfig(map[string]string{VarMaxActionsPerWorkflow: "1000001"})
	if c.MaxActionsPerWorkflow != 0 || len(c.Problems) != 1 {
		t.Errorf("%+v", c)
	}
	if c := ParseConfig(map[string]string{VarMaxActionsPerWorkflow: "1000000"}); c.MaxActionsPerWorkflow != 1000000 || len(c.Problems) != 0 {
		t.Errorf("%+v", c)
	}
}

func TestParseConfigBatchSizeAbove500Clamped(t *testing.T) {
	c := ParseConfig(map[string]string{VarBatchSize: "9000"})
	if c.BatchSize != 500 || len(c.Problems) != 0 {
		t.Errorf("%+v", c)
	}
}
