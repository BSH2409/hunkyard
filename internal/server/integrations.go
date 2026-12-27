package server

type IntegrationStatus struct {
	Agent    string `json:"agent"`
	Status   string `json:"status"`
	Location string `json:"location"`
	Hint     string `json:"hint"`
	Hash     string `json:"hash,omitempty"`
}

var AvailableIntegrationsFn func() []string

var DetectInstalledIntegrationsFn func(projectDir, homeDir string) []IntegrationStatus

func availableIntegrations() []string {
	if AvailableIntegrationsFn != nil {
		return AvailableIntegrationsFn()
	}
	return nil
}

func detectInstalledIntegrations(projectDir, homeDir string) []IntegrationStatus {
	if DetectInstalledIntegrationsFn != nil {
		return DetectInstalledIntegrationsFn(projectDir, homeDir)
	}
	return nil
}
