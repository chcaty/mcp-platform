package contracts

// ActionAvailability describes an operation at the time a record is read.
// Commands must still authorize the caller and validate their latest inputs.
type ActionAvailability struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
}

type BuildActions struct {
	Cancel ActionAvailability `json:"cancel"`
	Retry  ActionAvailability `json:"retry"`
	Deploy ActionAvailability `json:"deploy"`
}

type DeploymentActions struct {
	Retry    ActionAvailability `json:"retry"`
	Rollback ActionAvailability `json:"rollback"`
	Remove   ActionAvailability `json:"remove"`
}

type PipelineActions struct {
	Cancel ActionAvailability `json:"cancel"`
	Retry  ActionAvailability `json:"retry"`
}
