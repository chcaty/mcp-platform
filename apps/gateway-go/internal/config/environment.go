package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// parseEnvironment maps tagged fields using env. Defaults are initialized by
// load before parsing. The previous parser retained defaults for malformed
// numeric values, so only numeric conversion failures are recoverable.
// Schema errors and future unsupported field types must still stop startup.
func parseEnvironment(c *Config) error {
	if raw, ok := os.LookupEnv("GATEWAY_AUTHORIZATION_MAX_STALE_MS"); ok && strings.TrimSpace(raw) != "" {
		if ms, err := strconv.ParseInt(raw, 10, 64); err == nil && (ms < 0 || ms > math.MaxInt64/int64(time.Millisecond)) {
			return fmt.Errorf("invalid GATEWAY_AUTHORIZATION_MAX_STALE_MS")
		}
		value, err := parseDuration(raw)
		if err != nil || value < 0 {
			return fmt.Errorf("invalid GATEWAY_AUTHORIZATION_MAX_STALE_MS")
		}
	}
	err := env.ParseWithOptions(c, env.Options{
		FuncMap: map[reflect.Type]env.ParserFunc{
			reflect.TypeOf(time.Duration(0)): func(raw string) (any, error) { return parseDuration(raw) },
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
		case reflect.TypeOf(int(0)), reflect.TypeOf(float64(0)), reflect.TypeOf(time.Duration(0)):
			// Do not log the supplied value: configuration can contain credentials.
			slog.Warn("invalid numeric environment setting; retaining default", "field", conversion.Name)
		default:
			return fmt.Errorf("invalid environment field %s: %w", conversion.Name, fieldErr)
		}
	}
	return nil
}

// parseDuration preserves the existing *_MS convention as well as Go duration syntax.
func parseDuration(raw string) (time.Duration, error) {
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Duration(ms) * time.Millisecond, nil
	}
	return time.ParseDuration(raw)
}
