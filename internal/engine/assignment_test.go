package engine

import (
	"testing"
	"vibeq/internal/config"
)

func TestAssignmentsCannotSupplyCommandsOrCircularWork(t *testing.T) {
	cfg := config.Default()
	for _, bad := range []string{
		`{"deliverables":[{"key":"a","profile":"default","prompt":"write","check":"false"}]}`,
		`{"parent_check":"false","deliverables":[{"key":"a","profile":"default","prompt":"write"}]}`,
		`{"deliverables":[{"key":"a","profile":"unknown","prompt":"write"}]}`,
		`{"deliverables":[{"key":"a","profile":"default","prompt":"write","depends_on":["missing"]}]}`,
		`{"deliverables":[{"key":"a","profile":"default","prompt":"write","depends_on":["a"]}]}`,
		`{"deliverables":[{"key":"a","profile":"default","prompt":"write","depends_on":["b"]},{"key":"b","profile":"default","prompt":"read","depends_on":["a"]}]}`,
		`{"deliverables":[{"key":"a","profile":"default","prompt":"write"},{"key":"a","profile":"default","prompt":"read"}]}`,
		`{"deliverables":[]}`,
	} {
		if _, err := parseAssignment(bad, cfg); err == nil {
			t.Errorf("accepted invalid response %s", bad)
		}
	}
}
