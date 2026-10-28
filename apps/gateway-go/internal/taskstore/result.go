package taskstore

import (
	"encoding/json"
	"fmt"

	"github.com/mcp-platform/contracts"
)

// Task results cross a JSON boundary in PostgreSQL and on the MCP wire. Keep
// that boundary explicit in both stores: invalid results cannot become NULL or
// remain aliased to caller-owned maps and slices.
func encodeTaskResult(result any) ([]byte, error) {
	if result == nil {
		return nil, nil
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode task result: %w", err)
	}
	return data, nil
}

func cloneTaskRecord(record contracts.TaskRecord) (contracts.TaskRecord, error) {
	data, err := encodeTaskResult(record.Result)
	if err != nil {
		return contracts.TaskRecord{}, err
	}
	result, err := decodeTaskResult(data)
	if err != nil {
		return contracts.TaskRecord{}, err
	}
	record.Result = result
	return record, nil
}

func decodeTaskResult(data []byte) (any, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var result any
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode task result: %w", err)
	}
	return result, nil
}
