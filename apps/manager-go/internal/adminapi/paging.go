package adminapi

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/mcp-platform/manager/internal/foundation/logreader"
)

type historyQuery struct {
	mcpID         string
	current       bool
	repoID        string
	limit, offset int
	paged         bool
}

func parseHistoryQuery(values url.Values) (historyQuery, error) {
	q := historyQuery{repoID: values.Get("repoId"), mcpID: values.Get("mcpId"), limit: 100, paged: values.Has("repoId") || values.Has("mcpId") || values.Has("current") || values.Has("limit") || values.Has("offset")}
	if values.Has("current") {
		if values.Get("current") != "true" && values.Get("current") != "false" {
			return q, fmt.Errorf("current must be true or false")
		}
		q.current = values.Get("current") == "true"
		if q.current && (q.repoID == "" || q.mcpID == "") {
			return q, fmt.Errorf("current lookup requires repoId and mcpId")
		}
	}
	if len(q.mcpID) > 256 {
		return q, fmt.Errorf("mcpId is too long")
	}
	if len(q.repoID) > 256 {
		return q, fmt.Errorf("repoId is too long")
	}
	for _, field := range []struct {
		name     string
		target   *int
		min, max int
	}{{"limit", &q.limit, 1, 1000}, {"offset", &q.offset, 0, 10000}} {
		if values.Has(field.name) {
			value, err := strconv.Atoi(values.Get(field.name))
			if err != nil || value < field.min || value > field.max {
				return q, fmt.Errorf("%s must be an integer between %d and %d", field.name, field.min, field.max)
			}
			*field.target = value
		}
	}
	return q, nil
}
func parseLogCursor(values url.Values) (logreader.Cursor, bool, error) {
	c := logreader.Cursor{Generation: values.Get("generation")}
	present := values.Has("byteOffset") || values.Has("lineOffset") || values.Has("generation")
	if !present {
		return c, false, nil
	}
	if !values.Has("byteOffset") {
		return c, true, fmt.Errorf("byteOffset is required for a log cursor")
	}
	var err error
	c.ByteOffset, err = strconv.ParseInt(values.Get("byteOffset"), 10, 64)
	if err != nil || c.ByteOffset < 0 {
		return c, true, fmt.Errorf("byteOffset must be a nonnegative integer")
	}
	if values.Has("lineOffset") {
		c.LineOffset, err = strconv.Atoi(values.Get("lineOffset"))
		if err != nil || c.LineOffset < 0 {
			return c, true, fmt.Errorf("lineOffset must be a nonnegative integer")
		}
	}
	if len(c.Generation) > 128 {
		return c, true, fmt.Errorf("generation is too long")
	}
	return c, true, nil
}
