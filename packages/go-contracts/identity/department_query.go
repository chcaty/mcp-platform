package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// departmentQueryRequest is the FastDB /v1/query body.
type departmentQueryRequest struct {
	Database string         `json:"database"`
	SQL      string         `json:"sql"`
	Params   map[string]any `json:"params"`
}

// departmentQueryResponse is the FastDB result shape.
type departmentQueryResponse struct {
	Columns []struct {
		Name string `json:"name"`
	} `json:"columns"`
	Rows [][]any `json:"rows"`
}

// query reads the mappings of the given WeCom department ids.
func (r *FastDBDepartmentResolver) query(ctx context.Context, wecomIDs []int) (map[int]*DepartmentMatch, error) {
	if len(wecomIDs) == 0 {
		return map[int]*DepartmentMatch{}, nil
	}
	params := make(map[string]any, len(wecomIDs))
	placeholders := make([]string, 0, len(wecomIDs))
	for index, id := range wecomIDs {
		name := "wecom_" + strconv.Itoa(index)
		params[name] = id
		placeholders = append(placeholders, ":"+name)
	}
	body, err := json.Marshal(departmentQueryRequest{
		Database: r.database,
		SQL: "SELECT dept_id, dept_name, wecom_department_id FROM public.department " +
			"WHERE wecom_department_id IN (" + strings.Join(placeholders, ", ") + ") ORDER BY dept_id ASC",
		Params: params,
	})
	if err != nil {
		return nil, err
	}

	queryCtx := ctx
	if r.timeout > 0 {
		var cancel context.CancelFunc
		queryCtx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	request, err := http.NewRequestWithContext(queryCtx, http.MethodPost, r.serviceURL+"/v1/query", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("authorization", "Bearer "+r.accessToken)
	request.Header.Set("content-type", "application/json")
	request.Header.Set("accept", "application/json")

	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("department mapping service is unreachable: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Department mapping service returned HTTP %d", response.StatusCode)
	}
	var payload departmentQueryResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("FastDB department query returned an invalid result shape: %w", err)
	}

	index := map[string]int{}
	for position, column := range payload.Columns {
		index[column.Name] = position
	}
	deptIndex, hasDept := index["dept_id"]
	nameIndex, hasName := index["dept_name"]
	wecomIndex, hasWecom := index["wecom_department_id"]
	if payload.Rows == nil || !hasDept || !hasName || !hasWecom {
		return nil, errors.New("FastDB department query returned an invalid result shape")
	}

	result := make(map[int]*DepartmentMatch, len(payload.Rows))
	for _, row := range payload.Rows {
		wecomID, err := departmentInteger(cell(row, wecomIndex), "wecom_department_id")
		if err != nil {
			return nil, err
		}
		departmentID, err := departmentInteger(cell(row, deptIndex), "dept_id")
		if err != nil {
			return nil, err
		}
		rawName, ok := cell(row, nameIndex).(string)
		if !ok || strings.TrimSpace(rawName) == "" {
			return nil, errors.New("FastDB returned an invalid dept_name")
		}
		// The query orders by dept_id, so the first row wins when several rows
		// share a WeCom id, exactly like the TypeScript resolver.
		if _, seen := result[wecomID]; !seen {
			result[wecomID] = &DepartmentMatch{DepartmentID: departmentID, DepartmentName: strings.TrimSpace(rawName)}
		}
	}
	return result, nil
}

// cell reads one column out of a row, returning nil when the row is short.
func cell(row []any, index int) any {
	if index < 0 || index >= len(row) {
		return nil
	}
	return row[index]
}

// departmentInteger accepts the JSON numbers FastDB returns, refusing anything
// that is not a non-negative integer. A negative or fractional id would be
// silently unusable downstream.
func departmentInteger(value any, label string) (int, error) {
	number, ok := value.(float64)
	if !ok {
		if parsed, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(value))); err == nil {
			number = float64(parsed)
		} else {
			return 0, fmt.Errorf("FastDB returned an invalid %s", label)
		}
	}
	if number < 0 || number != float64(int64(number)) {
		return 0, fmt.Errorf("FastDB returned an invalid %s", label)
	}
	return int(number), nil
}

// uniqueDepartmentIDs drops duplicates while preserving token order: the first
// listed department is the one that wins a match.
func uniqueDepartmentIDs(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
