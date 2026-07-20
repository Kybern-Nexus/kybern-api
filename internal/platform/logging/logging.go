package logging

import (
	"log/slog"
	"os"
)

func New(environment string) *slog.Logger {
	options := &slog.HandlerOptions{Level: slog.LevelInfo}
	if environment == "development" || environment == "test" {
		options.Level = slog.LevelDebug
	}

	return slog.New(slog.NewJSONHandler(os.Stdout, options))
}
