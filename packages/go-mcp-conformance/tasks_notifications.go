package mcpconformance

// RunTasksStatusNotifications preserves the upstream scenario's current
// SKIPPED verdict. The official harness has not yet been rewritten to observe
// subscriptions/listen, the channel that carries notifications/tasks.
func RunTasksStatusNotifications() []Check {
	check := newCheck("tasks-status-notifications", "TasksStatusNotificationsScenario", "Status notifications conformance pending subscriptions/listen rewrite", nil)
	check.Status = "SKIPPED"
	check.ErrorMessage = "Official scenario is pending a subscriptions/listen observation harness"
	return []Check{check}
}
