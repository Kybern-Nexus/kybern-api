package migration

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/golang-migrate/migrate/v4"
)

func TestParseCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want Command
	}{
		{
			name: "all pending up migrations",
			args: []string{"up"},
			want: Command{Direction: DirectionUp},
		},
		{
			name: "bounded up migrations",
			args: []string{"up", "2"},
			want: Command{Direction: DirectionUp, Steps: 2},
		},
		{
			name: "bounded down migrations",
			args: []string{"down", "1"},
			want: Command{Direction: DirectionDown, Steps: 1},
		},
		{
			name: "current version",
			args: []string{"version"},
			want: Command{Direction: DirectionVersion},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCommand(tt.args)
			if err != nil {
				t.Fatalf("ParseCommand() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("ParseCommand() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseCommandRejectsUnsafeOrInvalidInput(t *testing.T) {
	tests := [][]string{
		nil,
		{"unknown"},
		{"up", "0"},
		{"up", "one"},
		{"up", "1", "2"},
		{"down"},
		{"down", "0"},
		{"down", "-1"},
		{"down", "1", "2"},
		{"version", "1"},
	}

	for _, args := range tests {
		t.Run(testName(args), func(t *testing.T) {
			if _, err := ParseCommand(args); err == nil {
				t.Fatalf("ParseCommand(%q) error = nil, want an error", args)
			}
		})
	}
}

func TestExecute(t *testing.T) {
	tests := []struct {
		name      string
		command   Command
		wantUp    bool
		wantSteps int
	}{
		{
			name:    "up all",
			command: Command{Direction: DirectionUp},
			wantUp:  true,
		},
		{
			name:      "up steps",
			command:   Command{Direction: DirectionUp, Steps: 3},
			wantSteps: 3,
		},
		{
			name:      "down steps",
			command:   Command{Direction: DirectionDown, Steps: 2},
			wantSteps: -2,
		},
		{
			name:    "version does not migrate",
			command: Command{Direction: DirectionVersion},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &fakeMigrator{}
			if err := execute(m, tt.command); err != nil {
				t.Fatalf("execute() error = %v", err)
			}
			if m.upCalled != tt.wantUp {
				t.Errorf("Up() called = %t, want %t", m.upCalled, tt.wantUp)
			}
			if m.steps != tt.wantSteps {
				t.Errorf("Steps() argument = %d, want %d", m.steps, tt.wantSteps)
			}
		})
	}
}

func TestCurrentStateHandlesEmptyDatabase(t *testing.T) {
	m := &fakeMigrator{versionErr: migrate.ErrNilVersion}

	state, err := currentState(m)
	if err != nil {
		t.Fatalf("currentState() error = %v", err)
	}
	if !state.Empty {
		t.Errorf("currentState().Empty = false, want true")
	}
}

func TestCurrentStateReportsDirtyVersion(t *testing.T) {
	m := &fakeMigrator{version: 7, dirty: true}

	state, err := currentState(m)
	if err != nil {
		t.Fatalf("currentState() error = %v", err)
	}
	if state.Version != 7 || !state.Dirty || state.Empty {
		t.Errorf("currentState() = %#v, want dirty version 7", state)
	}
}

func TestExecuteReturnsMigrationError(t *testing.T) {
	wantErr := errors.New("migration failed")
	m := &fakeMigrator{upErr: wantErr}

	err := execute(m, Command{Direction: DirectionUp})
	if !errors.Is(err, wantErr) {
		t.Fatalf("execute() error = %v, want %v", err, wantErr)
	}
}

func TestNormalizeExecutionError(t *testing.T) {
	boundedUp := Command{Direction: DirectionUp, Steps: 3}

	tests := []struct {
		name    string
		command Command
		err     error
		wantErr bool
	}{
		{
			name:    "no change is successful",
			command: Command{Direction: DirectionUp},
			err:     migrate.ErrNoChange,
		},
		{
			name:    "bounded up short limit is successful",
			command: boundedUp,
			err:     migrate.ErrShortLimit{Short: 2},
		},
		{
			name:    "bounded up when current is successful",
			command: boundedUp,
			err:     fs.ErrNotExist,
		},
		{
			name: "down short limit remains an error",
			command: Command{
				Direction: DirectionDown,
				Steps:     3,
			},
			err:     migrate.ErrShortLimit{Short: 2},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := normalizeExecutionError(tt.command, tt.err)
			if (err != nil) != tt.wantErr {
				t.Errorf(
					"normalizeExecutionError() error = %v, wantErr %t",
					err,
					tt.wantErr,
				)
			}
		})
	}
}

func testName(args []string) string {
	if len(args) == 0 {
		return "missing"
	}
	name := args[0]
	for _, arg := range args[1:] {
		name += "_" + arg
	}
	return name
}

type fakeMigrator struct {
	upCalled   bool
	steps      int
	version    uint
	dirty      bool
	upErr      error
	stepsErr   error
	versionErr error
}

func (m *fakeMigrator) Up() error {
	m.upCalled = true
	return m.upErr
}

func (m *fakeMigrator) Steps(steps int) error {
	m.steps = steps
	return m.stepsErr
}

func (m *fakeMigrator) Version() (uint, bool, error) {
	return m.version, m.dirty, m.versionErr
}
