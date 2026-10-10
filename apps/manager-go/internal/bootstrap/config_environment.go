package bootstrap

import (
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// parseEnvironment maps tagged numeric fields onto initialized defaults.
// Manager historically trims numeric input and tolerates conversion failures.
// Keep that policy here; schema errors must still fail startup.
func parseEnvironment(cfg *Config) error {
	err := env.ParseWithOptions(cfg, env.Options{
		FuncMap: map[reflect.Type]env.ParserFunc{
			reflect.TypeOf(int(0)): func(raw string) (any, error) {
				return strconv.Atoi(strings.TrimSpace(raw))
			},
			reflect.TypeOf(time.Duration(0)): func(raw string) (any, error) {
				return parseDuration(strings.TrimSpace(raw))
			},
		},
	})
	if err == nil {
		return nil
	}
	var aggregate env.AggregateError
	if !errors.As(err, &aggregate) {
		return err
	}
	for _, fieldErr := range aggregate.Errors {
		var conversion env.ParseError
		if !errors.As(fieldErr, &conversion) {
			return fieldErr
		}
		switch conversion.Type {
		case reflect.TypeOf(int(0)), reflect.TypeOf(time.Duration(0)):
			// Never log supplied values, which may contain credentials.
			slog.Warn("invalid numeric environment setting; retaining default", "field", conversion.Name)
		default:
			return fmt.Errorf("invalid environment field %s: %w", conversion.Name, fieldErr)
		}
	}
	return nil
}

// parseDuration accepts millisecond counts and Go duration syntax.
func parseDuration(raw string) (time.Duration, error) {
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Duration(ms) * time.Millisecond, nil
	}
	return time.ParseDuration(raw)
}
