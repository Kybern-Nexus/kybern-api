// Package migration runs the SQL migrations embedded in the migration binary.
package migration

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"

	"github.com/golang-migrate/migrate/v4"
)

type Direction string

const (
	DirectionUp      Direction = "up"
	DirectionDown    Direction = "down"
	DirectionVersion Direction = "version"
)

type Command struct {
	Direction Direction
	Steps     int
}

type State struct {
	Version uint
	Dirty   bool
	Empty   bool
}

var ErrHelp = errors.New("migration help requested")

func ParseCommand(args []string) (Command, error) {
	if len(args) == 0 {
		return Command{}, errors.New("a command is required")
	}

	switch args[0] {
	case "help", "-h", "--help":
		if len(args) != 1 {
			return Command{}, errors.New("help does not accept arguments")
		}
		return Command{}, ErrHelp
	case string(DirectionVersion):
		if len(args) != 1 {
			return Command{}, errors.New("version does not accept arguments")
		}
		return Command{Direction: DirectionVersion}, nil
	case string(DirectionUp):
		steps, err := optionalSteps(args[1:])
		if err != nil {
			return Command{}, fmt.Errorf("up: %w", err)
		}
		return Command{Direction: DirectionUp, Steps: steps}, nil
	case string(DirectionDown):
		if len(args) != 2 {
			return Command{}, errors.New(
				"down requires exactly one positive step count",
			)
		}
		steps, err := positiveSteps(args[1])
		if err != nil {
			return Command{}, fmt.Errorf("down: %w", err)
		}
		return Command{Direction: DirectionDown, Steps: steps}, nil
	default:
		return Command{}, fmt.Errorf("unknown command %q", args[0])
	}
}

func optionalSteps(args []string) (int, error) {
	switch len(args) {
	case 0:
		return 0, nil
	case 1:
		return positiveSteps(args[0])
	default:
		return 0, errors.New("accepts at most one step count")
	}
}

func positiveSteps(value string) (int, error) {
	steps, err := strconv.Atoi(value)
	if err != nil {
		return 0, errors.New("step count must be an integer")
	}
	if steps < 1 {
		return 0, errors.New("step count must be greater than zero")
	}
	return steps, nil
}

type migrator interface {
	Up() error
	Steps(int) error
	Version() (uint, bool, error)
}

func execute(m migrator, command Command) error {
	switch command.Direction {
	case DirectionUp:
		if command.Steps == 0 {
			return m.Up()
		}
		return m.Steps(command.Steps)
	case DirectionDown:
		return m.Steps(-command.Steps)
	case DirectionVersion:
		return nil
	default:
		return fmt.Errorf(
			"unsupported migration direction %q",
			command.Direction,
		)
	}
}

func normalizeExecutionError(command Command, err error) error {
	if err == nil || errors.Is(err, migrate.ErrNoChange) {
		return nil
	}

	// A bounded up command means "apply at most N". The migration library
	// reports a short limit after applying every available migration, and
	// reports fs.ErrNotExist when the database is already current.
	var shortLimit migrate.ErrShortLimit
	if command.Direction == DirectionUp && command.Steps > 0 &&
		(errors.As(err, &shortLimit) || errors.Is(err, fs.ErrNotExist)) {
		return nil
	}
	return err
}

func currentState(m migrator) (State, error) {
	version, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return State{Empty: true}, nil
	}
	if err != nil {
		return State{}, fmt.Errorf("read migration version: %w", err)
	}
	return State{Version: version, Dirty: dirty}, nil
}

type Engine struct {
	migrator *migrate.Migrate
}

func New(databaseURL string, migrationFiles fs.FS) (*Engine, error) {
	m, err := newMigrator(databaseURL, migrationFiles)
	if err != nil {
		return nil, err
	}
	return &Engine{migrator: m}, nil
}

func (e *Engine) Run(
	ctx context.Context,
	command Command,
) (State, error) {
	done := make(chan struct{})
	defer close(done)

	go func() {
		select {
		case <-ctx.Done():
			e.migrator.GracefulStop <- true
		case <-done:
		}
	}()

	err := normalizeExecutionError(command, execute(e.migrator, command))
	if err != nil {
		return State{}, fmt.Errorf("run %s migration: %w", command.Direction, err)
	}
	if ctx.Err() != nil {
		return State{}, fmt.Errorf("migration interrupted: %w", ctx.Err())
	}

	return currentState(e.migrator)
}

func (e *Engine) Close() error {
	sourceErr, databaseErr := e.migrator.Close()
	return errors.Join(sourceErr, databaseErr)
}
