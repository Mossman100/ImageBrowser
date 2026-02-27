package jobs

import "time"

func NeedsEnqueue(existingSource *time.Time, existingState string, newSource time.Time) bool {
	if existingSource == nil {
		return true
	}
	if existingState == "failed" {
		return true
	}
	return existingSource.UTC() != newSource.UTC()
}
