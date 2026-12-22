package plugins

// UpdateStatus describes the last check of an installed package. Version and
// Digest identify the candidate, never the package currently installed.
type UpdateStatus struct {
	ID        string `json:"id"`
	Revision  string `json:"revision"`
	Automatic bool   `json:"automatic"`
	CheckedAt int64  `json:"checked_at"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Digest    string `json:"digest,omitempty"`
	Error     string `json:"error,omitempty"`
}
