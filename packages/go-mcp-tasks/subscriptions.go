package mcptasks

import "maps"

type TaskSubscriptionNotifications struct {
	TaskIDs []string `json:"taskIds,omitzero"`
}

type TaskSubscriptionAcknowledgedNotifications = TaskSubscriptionNotifications

// ContributeTaskFilter copies the filter, preserving other notification
// categories and deduplicating task IDs in caller order.
func ContributeTaskFilter(filter map[string]any, taskIDs []string) map[string]any {
	result := maps.Clone(filter)
	if result == nil {
		result = map[string]any{}
	}
	prior, _ := filter["notifications"].(map[string]any)
	notifications := maps.Clone(prior)
	if notifications == nil {
		notifications = map[string]any{}
	}
	seen := make(map[string]bool, len(taskIDs))
	ids := make([]string, 0, len(taskIDs))
	for _, id := range taskIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	notifications["taskIds"] = ids
	result["notifications"] = notifications
	return result
}

func ReadAcceptedTaskIDs(filter map[string]any) []string {
	notifications, _ := filter["notifications"].(map[string]any)
	switch values := notifications["taskIds"].(type) {
	case []string:
		return append([]string{}, values...)
	case []any:
		ids := make([]string, 0, len(values))
		for _, value := range values {
			id, ok := value.(string)
			if !ok {
				return []string{}
			}
			ids = append(ids, id)
		}
		return ids
	default:
		return []string{}
	}
}
