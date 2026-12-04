package model

// SparkCapability describes one panel capability, not a grant to execute it.
type SparkCapability struct {
	ID               string `json:"id"`
	State            string `json:"state"`
	SupportedVersion int    `json:"supported_version,omitempty"`
	LatestVersion    int    `json:"latest_version,omitempty"`
}
