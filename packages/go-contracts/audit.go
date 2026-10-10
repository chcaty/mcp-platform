package contracts

import "encoding/json"

// AuditEventRow renders one event as the argument list of
// AuditEventInsertSQL, mirroring `auditEventRow(event, source)` in
// the removed packages/contracts/src/audit-log.ts.
//
// It is shared so both services write identical rows: the flattened columns are
// what the Console filters on, and the JSONB `payload` is the whole event, so a
// fact with no column of its own still survives the round trip.
//
// `source` is stamped only when the caller left it unset — a Manager and a
// Gateway write into the same table and must remain distinguishable.
func AuditEventRow(event *AuditEvent, source string) ([]any, error) {
	enriched := event
	if enriched.Source == "" {
		if source == "" {
			source = AuditSourceManager
		}
		copied := *event
		copied.Source = source
		enriched = &copied
	}

	var duration any
	if enriched.DurationMs != nil {
		duration = *enriched.DurationMs
	}
	request, err := marshalJSONOrNil(enriched.Request)
	if err != nil {
		return nil, err
	}
	authentication, err := marshalJSONOrNil(enriched.Authentication)
	if err != nil {
		return nil, err
	}
	payload, err := marshalJSONOrNil(enriched)
	if err != nil {
		return nil, err
	}

	return []any{
		enriched.Timestamp,
		enriched.Source,
		enriched.RequestID,
		enriched.Subject,
		nullableString(enriched.Username),
		enriched.Action,
		nullableString(enriched.ServerID),
		nullableString(enriched.Target),
		enriched.Allowed,
		duration,
		nullableString(enriched.Error),
		request,
		authentication,
		payload,
	}, nil
}

// marshalJSONOrNil encodes a value for a nullable JSONB column. A nil value and
// the JSON literal `null` both become an untyped nil — SQL NULL — which is what
// the TypeScript `?? null` produces. Returning a typed nil []byte would compare
// unequal to nil while still being sent as NULL, so the difference would only
// show up in a test.
func marshalJSONOrNil(value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if string(data) == "null" {
		return nil, nil
	}
	return data, nil
}

// nullableString maps the empty string onto SQL NULL, matching how the
// TypeScript implementation writes optional text columns.
func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
